package escanea

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"modulo/kit/sale"
)

//go:embed screens
var files embed.FS

var pages = template.Must(template.ParseFS(files, "screens/*.html"))

type optionalStock struct {
	Set   bool
	Value *int
}

func (s *optionalStock) UnmarshalJSON(data []byte) error {
	s.Set = true
	return json.Unmarshal(data, &s.Value)
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", s.showCustomer)
	mux.HandleFunc("GET /team", s.showTeam)
	mux.HandleFunc("GET /products/{code}", s.showProduct)
	mux.HandleFunc("GET /photos/{code}", s.showPhoto)
	mux.HandleFunc("GET /carts/{id}", s.showCart)
	mux.HandleFunc("POST /proposals", s.sale.AsCustomer(s.log, s.proposeCustomer))
	mux.HandleFunc("POST /team/proposals", s.sale.AsTeam(s.log, s.proposeTeam))
	mux.HandleFunc("POST /team/quote", s.sale.AsTeam(s.log, s.quoteTeam))
	mux.HandleFunc("GET /team/discounts", s.sale.AsTeam(s.log, s.listTeamDiscounts))
	mux.HandleFunc("GET /panel", s.showPanel)
	mux.HandleFunc("GET /panel/lookup/{code}", s.sale.AsMerchant(s.log, s.lookupProduct))
	mux.HandleFunc("GET /panel/products", s.sale.AsMerchant(s.log, s.listProducts))
	mux.HandleFunc("PUT /panel/products/{code}", s.sale.AsMerchant(s.log, s.saveProduct))
	mux.HandleFunc("DELETE /panel/products/{code}", s.sale.AsMerchant(s.log, s.deleteProduct))
	mux.HandleFunc("GET /panel/sales", s.sale.AsMerchant(s.log, s.listSales))
	mux.HandleFunc("GET /panel/stats", s.sale.AsMerchant(s.log, s.panelStats))
	mux.HandleFunc("GET /panel/exit/{folio}", s.sale.AsMerchant(s.log, s.panelExit))
	mux.HandleFunc("POST /panel/exit/{folio}", s.sale.AsMerchant(s.log, s.markPanelExit))
	mux.HandleFunc("GET /panel/settings", s.sale.AsMerchant(s.log, s.getPanelSettings))
	mux.HandleFunc("PUT /panel/settings", s.sale.AsMerchant(s.log, s.savePanelSettings))
	mux.HandleFunc("GET /vendor/{file}", serveVendorFile)
	mux.HandleFunc("GET /{script}", serveScreenFile)
}

func (s *Service) showCustomer(w http.ResponseWriter, r *http.Request) {
	installID, err := sale.InstallID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var hasProducts bool
	if err := s.db.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM products WHERE install_id = $1)`, installID).Scan(&hasProducts); err != nil {
		s.fail(w, "abrir catálogo", err)
		return
	}
	sale.Render(w, s.log, pages, "customer.html", s.origins.Customer, map[string]any{
		"HasProducts": hasProducts,
		"InstallID":   installID,
	})
}

func (s *Service) showTeam(w http.ResponseWriter, r *http.Request) {
	installID, err := sale.InstallID(r)
	if err != nil || installID == uuid.Nil {
		http.NotFound(w, r)
		return
	}
	var hasProducts bool
	if err := s.db.QueryRow(r.Context(), `SELECT EXISTS (SELECT 1 FROM products WHERE install_id = $1)`, installID).Scan(&hasProducts); err != nil {
		s.fail(w, "abrir pantalla de caja", err)
		return
	}
	sale.Render(w, s.log, pages, "team.html", s.origins.Team, map[string]any{
		"HasProducts": hasProducts,
		"InstallID":   installID,
	})
}

func (s *Service) showProduct(w http.ResponseWriter, r *http.Request) {
	installID, err := sale.InstallID(r)
	if err != nil {
		sale.ReplyError(w, http.StatusNotFound, "No encontramos esta tienda.")
		return
	}
	code, err := NormalizeCode(r.PathValue("code"))
	if err != nil {
		sale.ReplyError(w, http.StatusNotFound, "El código de barras no es válido.")
		return
	}
	p, err := s.readProduct(r, installID, code)
	if errors.Is(err, pgx.ErrNoRows) {
		sale.ReplyError(w, http.StatusNotFound, fmt.Sprintf("No encontramos el código %s. Pásalo en caja.", code))
		return
	}
	if err != nil {
		s.fail(w, "buscar producto", err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{
		"code": p.Code, "name": p.Name, "price_cents": p.PriceCents, "restricted": p.Restricted,
		"photo_version": p.PhotoVersion,
	})
}

func (s *Service) showPhoto(w http.ResponseWriter, r *http.Request) {
	installID, err := sale.InstallID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	code, err := NormalizeCode(r.PathValue("code"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var photo []byte
	var photoType string
	err = s.db.QueryRow(r.Context(), `
		SELECT photo, photo_type FROM products
		WHERE install_id = $1 AND code = $2 AND photo IS NOT NULL`, installID, code).
		Scan(&photo, &photoType)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, "leer foto de producto", err)
		return
	}
	w.Header().Set("Content-Type", photoType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
	w.Header().Set("Content-Security-Policy", "default-src 'none'")
	if _, err := w.Write(photo); err != nil {
		s.log.Error("responder foto de producto", "error", err)
	}
}

func (s *Service) showCart(w http.ResponseWriter, r *http.Request) {
	installID, err := sale.InstallID(r)
	if err != nil {
		sale.ReplyError(w, http.StatusNotFound, "No encontramos este carrito.")
		return
	}
	cartID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		sale.ReplyError(w, http.StatusNotFound, "No encontramos este carrito.")
		return
	}
	var paid bool
	err = s.db.QueryRow(r.Context(), `
		SELECT paid_at IS NOT NULL OR closed_outside_at IS NOT NULL
		FROM carts WHERE id = $1 AND install_id = $2`, cartID, installID).Scan(&paid)
	if errors.Is(err, pgx.ErrNoRows) {
		sale.ReplyError(w, http.StatusNotFound, "No encontramos este carrito.")
		return
	}
	if err != nil {
		s.fail(w, "consultar carrito", err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]bool{"paid": paid})
}

func (s *Service) showPanel(w http.ResponseWriter, _ *http.Request) {
	sale.Render(w, s.log, pages, "panel.html", s.origins.Merchant, nil)
}

func (s *Service) lookupProduct(w http.ResponseWriter, r *http.Request, _ sale.Merchant) {
	code, err := NormalizeCode(r.PathValue("code"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "El código de barras no es válido.")
		return
	}
	if s.off == nil {
		sale.ReplyError(w, http.StatusBadGateway, "No pudimos consultar Open Food Facts. Escribe el nombre.")
		return
	}
	suggestion, err := s.off.Lookup(r.Context(), code)
	if errors.Is(err, ErrNotFound) {
		sale.ReplyError(w, http.StatusNotFound, "Open Food Facts no conoce este código. Escribe el nombre.")
		return
	}
	if err != nil {
		s.log.Error("consultar sugerencia de Open Food Facts", "error", err)
		sale.ReplyError(w, http.StatusBadGateway, "No pudimos consultar Open Food Facts. Escribe el nombre.")
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{
		"name": suggestion.Name, "brand": suggestion.Brand, "has_photo": suggestion.ImageURL != "",
	})
}

func (s *Service) proposeCustomer(w http.ResponseWriter, r *http.Request, customer sale.Customer) {
	s.propose(w, r, sale.CustomerScreen, customer.InstallID)
}

func (s *Service) proposeTeam(w http.ResponseWriter, r *http.Request, team sale.Team) {
	s.propose(w, r, sale.TeamScreen, team.InstallID)
}

// propose always uses the store SALE verified from the pass, never the install_id the screen sent.
func (s *Service) propose(w http.ResponseWriter, r *http.Request, screen sale.Screen, installID uuid.UUID) {
	var order Order
	if !sale.ReadJSON(w, r, &order) {
		return
	}
	order.InstallID = installID
	proposalID, err := s.Propose(r.Context(), screen, sale.Pass(r), order)
	if s.replyValidation(w, err) {
		return
	}
	sale.ReplyProposal(w, s.log, proposalID, err)
}

func (s *Service) quoteTeam(w http.ResponseWriter, r *http.Request, team sale.Team) {
	var input struct {
		Lines []Line `json:"lines"`
	}
	if !sale.ReadJSON(w, r, &input) {
		return
	}
	prepared, err := s.prepareLines(r.Context(), team.InstallID, input.Lines)
	if s.replyValidation(w, err) {
		return
	}
	if err != nil {
		s.fail(w, "cotizar carrito de caja", err)
		return
	}
	type quoteLine struct {
		Code         string `json:"code"`
		Name         string `json:"name"`
		UnitCents    int64  `json:"unit_cents"`
		Qty          int    `json:"qty"`
		Restricted   bool   `json:"restricted"`
		PhotoVersion int64  `json:"photo_version"`
	}
	lines := make([]quoteLine, 0, len(prepared.Lines))
	for _, line := range prepared.Lines {
		lines = append(lines, quoteLine{
			Code: line.Code, Name: line.Name, UnitCents: line.UnitCents, Qty: line.Qty,
			Restricted: line.Restricted, PhotoVersion: line.PhotoVersion,
		})
	}
	sale.Reply(w, http.StatusOK, map[string]any{
		"lines": lines, "subtotal_cents": prepared.SubtotalCents, "unknown": prepared.Unknown,
	})
}

func (s *Service) listTeamDiscounts(w http.ResponseWriter, r *http.Request, team sale.Team) {
	discounts, err := s.readTeamDiscounts(r.Context(), team.InstallID)
	if err != nil {
		s.fail(w, "leer descuentos de caja", err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{"team_discounts": discounts})
}

func (s *Service) listProducts(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	products, err := s.readProducts(r, merchant.InstallID)
	if err != nil {
		s.fail(w, "leer catálogo", err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{
		"products":          products,
		"test_amount_cents": merchant.TestAmountCents,
		"install_id":        merchant.InstallID,
	})
}

func (s *Service) saveProduct(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var input struct {
		Name       string        `json:"name"`
		PriceCents int64         `json:"price_cents"`
		Stock      optionalStock `json:"stock"`
		Restricted bool          `json:"restricted"`
		Photo      string        `json:"photo"`
	}
	if !sale.ReadJSON(w, r, &input) {
		return
	}
	code, err := NormalizeCode(r.PathValue("code"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "El código de barras no es válido.")
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if utf8.RuneCountInString(input.Name) < 1 || utf8.RuneCountInString(input.Name) > 40 {
		sale.ReplyError(w, http.StatusBadRequest, "El nombre debe tener de 1 a 40 caracteres.")
		return
	}
	if input.PriceCents < 1 {
		sale.ReplyError(w, http.StatusBadRequest, "El precio debe ser mayor a cero.")
		return
	}
	if input.Stock.Value != nil && *input.Stock.Value < 0 {
		sale.ReplyError(w, http.StatusBadRequest, "Las existencias no pueden ser negativas.")
		return
	}
	if input.Photo != "" && input.Photo != "openfoodfacts" && input.Photo != "remove" {
		sale.ReplyError(w, http.StatusBadRequest, "La foto elegida no es válida.")
		return
	}
	var photo []byte
	var photoType, photoSource any
	var photoUpdatedAt any
	if input.Photo == "openfoodfacts" {
		if s.off == nil {
			sale.ReplyError(w, http.StatusBadGateway, "No pudimos traer la foto. Guarda sin foto o intenta otra vez.")
			return
		}
		suggestion, err := s.off.Lookup(r.Context(), code)
		var fetchedType string
		if err == nil {
			photo, fetchedType, err = s.off.Image(r.Context(), suggestion.ImageURL)
		}
		if err != nil {
			s.log.Error("traer foto de producto desde Open Food Facts", "error", err)
			sale.ReplyError(w, http.StatusBadGateway, "No pudimos traer la foto. Guarda sin foto o intenta otra vez.")
			return
		}
		photoType = fetchedType
		photoSource = "https://world.openfoodfacts.org/product/" + code
		photoUpdatedAt = time.Now()
	}
	_, err = s.db.Exec(r.Context(), `
		INSERT INTO products (install_id, code, name, price_cents, stock, restricted, photo, photo_type, photo_source, photo_updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $8, $9, $10, $11)
		ON CONFLICT (install_id, code) DO UPDATE
		SET name = excluded.name, price_cents = excluded.price_cents,
			stock = CASE WHEN $7 THEN excluded.stock ELSE products.stock END,
			restricted = excluded.restricted, updated_at = now(),
			photo = CASE WHEN $12 = '' THEN products.photo WHEN $12 = 'remove' THEN NULL ELSE excluded.photo END,
			photo_type = CASE WHEN $12 = '' THEN products.photo_type WHEN $12 = 'remove' THEN NULL ELSE excluded.photo_type END,
			photo_source = CASE WHEN $12 = '' THEN products.photo_source WHEN $12 = 'remove' THEN NULL ELSE excluded.photo_source END,
			photo_updated_at = CASE WHEN $12 = '' THEN products.photo_updated_at WHEN $12 = 'remove' THEN NULL ELSE excluded.photo_updated_at END`,
		merchant.InstallID, code, input.Name, input.PriceCents, input.Stock.Value, input.Restricted, input.Stock.Set,
		photo, photoType, photoSource, photoUpdatedAt, input.Photo)
	if err != nil {
		s.fail(w, "guardar producto", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) getPanelSettings(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	discounts, err := s.readTeamDiscounts(r.Context(), merchant.InstallID)
	if err != nil {
		s.fail(w, "leer ajustes de caja", err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{"team_discounts": discounts})
}

func (s *Service) savePanelSettings(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var input struct {
		TeamDiscounts []int `json:"team_discounts"`
	}
	if !sale.ReadJSON(w, r, &input) {
		return
	}
	if input.TeamDiscounts == nil {
		sale.ReplyError(w, http.StatusBadRequest, "Elige hasta 4 descuentos.")
		return
	}
	if err := validateTeamDiscounts(input.TeamDiscounts); s.replyValidation(w, err) {
		return
	}
	discounts := make([]int32, len(input.TeamDiscounts))
	for i, value := range input.TeamDiscounts {
		discounts[i] = int32(value)
	}
	_, err := s.db.Exec(r.Context(), `
		INSERT INTO settings (install_id, team_discounts) VALUES ($1, $2)
		ON CONFLICT (install_id) DO UPDATE SET team_discounts = excluded.team_discounts`,
		merchant.InstallID, discounts)
	if err != nil {
		s.fail(w, "guardar ajustes de caja", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) deleteProduct(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	code, err := NormalizeCode(r.PathValue("code"))
	if err != nil {
		sale.ReplyError(w, http.StatusBadRequest, "El código de barras no es válido.")
		return
	}
	if _, err := s.db.Exec(r.Context(), `DELETE FROM products WHERE install_id = $1 AND code = $2`, merchant.InstallID, code); err != nil {
		s.fail(w, "borrar producto", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) listSales(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	rows, err := s.db.Query(r.Context(), `
		WITH recent AS (
			SELECT id, folio, screen, subtotal_cents, discount_percent, total_cents, paid_at, point_name, exited_at
			FROM carts
			WHERE install_id = $1 AND paid_at IS NOT NULL
			ORDER BY paid_at DESC
			LIMIT 50
		)
		SELECT c.id, c.folio, c.screen, c.subtotal_cents, c.discount_percent, c.total_cents, c.paid_at, c.point_name, c.exited_at,
			l.code, l.name, l.unit_cents, l.qty
		FROM recent c
		JOIN cart_lines l ON l.cart_id = c.id AND l.install_id = $1
		ORDER BY c.paid_at DESC, c.id, l.code`, merchant.InstallID)
	if err != nil {
		s.fail(w, "leer ventas", err)
		return
	}
	defer rows.Close()

	type saleLine struct {
		Code      string `json:"code"`
		Name      string `json:"name"`
		UnitCents int64  `json:"unit_cents"`
		Qty       int    `json:"qty"`
	}
	type saleRecord struct {
		ID              uuid.UUID  `json:"id"`
		Folio           string     `json:"folio"`
		Screen          string     `json:"screen"`
		SubtotalCents   int64      `json:"subtotal_cents"`
		DiscountPercent int        `json:"discount_percent"`
		TotalCents      int64      `json:"total_cents"`
		PaidAt          time.Time  `json:"paid_at"`
		PointName       string     `json:"point_name"`
		ExitedAt        *time.Time `json:"exited_at"`
		Lines           []saleLine `json:"lines"`
	}
	sales := make([]saleRecord, 0, 50)
	var currentID uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		var record saleRecord
		var pointName pgtype.Text
		var exitedAt pgtype.Timestamptz
		var line saleLine
		if err := rows.Scan(&id, &record.Folio, &record.Screen, &record.SubtotalCents, &record.DiscountPercent,
			&record.TotalCents, &record.PaidAt, &pointName, &exitedAt,
			&line.Code, &line.Name, &line.UnitCents, &line.Qty); err != nil {
			s.fail(w, "leer ventas", err)
			return
		}
		if id != currentID {
			record.ID = id
			if pointName.Valid {
				record.PointName = pointName.String
			}
			if exitedAt.Valid {
				value := exitedAt.Time
				record.ExitedAt = &value
			}
			record.Lines = make([]saleLine, 0, 4)
			sales = append(sales, record)
			currentID = id
		}
		sales[len(sales)-1].Lines = append(sales[len(sales)-1].Lines, line)
	}
	if err := rows.Err(); err != nil {
		s.fail(w, "leer ventas", err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{"sales": sales})
}

func (s *Service) readProduct(r *http.Request, installID uuid.UUID, code string) (product, error) {
	var p product
	var stock pgtype.Int4
	err := s.db.QueryRow(r.Context(), `
		SELECT code, name, price_cents, stock, restricted,
			CASE WHEN photo IS NULL THEN 0 ELSE COALESCE(FLOOR(EXTRACT(EPOCH FROM photo_updated_at))::bigint, 0) END
		FROM products WHERE install_id = $1 AND code = $2`, installID, code).
		Scan(&p.Code, &p.Name, &p.PriceCents, &stock, &p.Restricted, &p.PhotoVersion)
	if stock.Valid {
		value := int(stock.Int32)
		p.Stock = &value
	}
	return p, err
}

func (s *Service) readProducts(r *http.Request, installID uuid.UUID) ([]product, error) {
	rows, err := s.db.Query(r.Context(), `
		SELECT code, name, price_cents, stock, restricted,
			CASE WHEN photo IS NULL THEN 0 ELSE COALESCE(FLOOR(EXTRACT(EPOCH FROM photo_updated_at))::bigint, 0) END,
			photo_source
		FROM products WHERE install_id = $1 ORDER BY name, code`, installID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	products := make([]product, 0)
	for rows.Next() {
		var p product
		var stock pgtype.Int4
		var photoSource pgtype.Text
		if err := rows.Scan(&p.Code, &p.Name, &p.PriceCents, &stock, &p.Restricted, &p.PhotoVersion, &photoSource); err != nil {
			return nil, err
		}
		if stock.Valid {
			value := int(stock.Int32)
			p.Stock = &value
		}
		if photoSource.Valid {
			p.PhotoSource = photoSource.String
		}
		products = append(products, p)
	}
	return products, rows.Err()
}

func serveScreenFile(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("script") {
	case "customer.js", "customer.css", "panel.js", "panel.css", "team.js", "team.css", "scanner.js":
		http.ServeFileFS(w, r, files, "screens/"+r.PathValue("script"))
	default:
		http.NotFound(w, r)
	}
}

func serveVendorFile(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("file") != "zxing-0.21.3.min.js" {
		http.NotFound(w, r)
		return
	}
	http.ServeFileFS(w, r, files, "screens/vendor/"+r.PathValue("file"))
}

func (s *Service) replyValidation(w http.ResponseWriter, err error) bool {
	var validation *ValidationError
	if !errors.As(err, &validation) {
		return false
	}
	sale.ReplyError(w, http.StatusBadRequest, validation.Message)
	return true
}

func (s *Service) fail(w http.ResponseWriter, action string, err error) {
	s.log.Error(action, "error", err)
	sale.ReplyError(w, http.StatusInternalServerError, "Algo falló. Intenta otra vez.")
}
