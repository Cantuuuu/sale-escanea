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
	mux.HandleFunc("GET /products/{code}", s.showProduct)
	mux.HandleFunc("GET /carts/{id}", s.showCart)
	mux.HandleFunc("POST /proposals", s.proposeCustomer)
	mux.HandleFunc("GET /panel", s.showPanel)
	mux.HandleFunc("GET /panel/products", s.sale.AsMerchant(s.log, s.listProducts))
	mux.HandleFunc("PUT /panel/products/{code}", s.sale.AsMerchant(s.log, s.saveProduct))
	mux.HandleFunc("DELETE /panel/products/{code}", s.sale.AsMerchant(s.log, s.deleteProduct))
	mux.HandleFunc("GET /panel/sales", s.sale.AsMerchant(s.log, s.listSales))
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
	})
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
		SELECT paid_at IS NOT NULL FROM carts WHERE id = $1 AND install_id = $2`, cartID, installID).Scan(&paid)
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

func (s *Service) proposeCustomer(w http.ResponseWriter, r *http.Request) {
	var order Order
	if !sale.ReadJSON(w, r, &order) {
		return
	}
	proposalID, err := s.Propose(r.Context(), sale.CustomerScreen, sale.Pass(r), order)
	var validation *ValidationError
	if errors.As(err, &validation) {
		sale.ReplyError(w, http.StatusBadRequest, validation.Message)
		return
	}
	sale.ReplyProposal(w, s.log, proposalID, err)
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
	})
}

func (s *Service) saveProduct(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var input struct {
		Name       string        `json:"name"`
		PriceCents int64         `json:"price_cents"`
		Stock      optionalStock `json:"stock"`
		Restricted bool          `json:"restricted"`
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
	_, err = s.db.Exec(r.Context(), `
		INSERT INTO products (install_id, code, name, price_cents, stock, restricted)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (install_id, code) DO UPDATE
		SET name = excluded.name, price_cents = excluded.price_cents,
			stock = CASE WHEN $7 THEN excluded.stock ELSE products.stock END,
			restricted = excluded.restricted, updated_at = now()`,
		merchant.InstallID, code, input.Name, input.PriceCents, input.Stock.Value, input.Restricted, input.Stock.Set)
	if err != nil {
		s.fail(w, "guardar producto", err)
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
			SELECT id, folio, total_cents, paid_at, point_name
			FROM carts
			WHERE install_id = $1 AND paid_at IS NOT NULL
			ORDER BY paid_at DESC
			LIMIT 50
		)
		SELECT c.id, c.folio, c.total_cents, c.paid_at, c.point_name,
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
		ID         uuid.UUID  `json:"id"`
		Folio      string     `json:"folio"`
		TotalCents int64      `json:"total_cents"`
		PaidAt     time.Time  `json:"paid_at"`
		PointName  string     `json:"point_name"`
		Lines      []saleLine `json:"lines"`
	}
	sales := make([]saleRecord, 0, 50)
	var currentID uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		var record saleRecord
		var pointName pgtype.Text
		var line saleLine
		if err := rows.Scan(&id, &record.Folio, &record.TotalCents, &record.PaidAt, &pointName,
			&line.Code, &line.Name, &line.UnitCents, &line.Qty); err != nil {
			s.fail(w, "leer ventas", err)
			return
		}
		if id != currentID {
			record.ID = id
			if pointName.Valid {
				record.PointName = pointName.String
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
		SELECT code, name, price_cents, stock, restricted
		FROM products WHERE install_id = $1 AND code = $2`, installID, code).
		Scan(&p.Code, &p.Name, &p.PriceCents, &stock, &p.Restricted)
	if stock.Valid {
		value := int(stock.Int32)
		p.Stock = &value
	}
	return p, err
}

func (s *Service) readProducts(r *http.Request, installID uuid.UUID) ([]product, error) {
	rows, err := s.db.Query(r.Context(), `
		SELECT code, name, price_cents, stock, restricted
		FROM products WHERE install_id = $1 ORDER BY name, code`, installID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	products := make([]product, 0)
	for rows.Next() {
		var p product
		var stock pgtype.Int4
		if err := rows.Scan(&p.Code, &p.Name, &p.PriceCents, &stock, &p.Restricted); err != nil {
			return nil, err
		}
		if stock.Valid {
			value := int(stock.Int32)
			p.Stock = &value
		}
		products = append(products, p)
	}
	return products, rows.Err()
}

func serveScreenFile(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("script") {
	case "customer.js", "customer.css", "panel.js", "panel.css", "scanner.js":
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

func (s *Service) fail(w http.ResponseWriter, action string, err error) {
	s.log.Error(action, "error", err)
	sale.ReplyError(w, http.StatusInternalServerError, "Algo falló. Intenta otra vez.")
}
