package escanea_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/internal/escanea"
	"modulo/kit/sale"
	"modulo/kit/saletest"
	"modulo/migrations"
)

const sampleCode = "7501000111206"

type module struct {
	core   *saletest.Core
	db     *pgxpool.Pool
	store  *escanea.Service
	routes *http.ServeMux
}

func newModule(t *testing.T) module {
	t.Helper()
	db, core := saletest.DB(t, migrations.FS), saletest.NewCore(t)
	origins := sale.Origins{Customer: "https://sale.example", Team: "https://cobros.example", Merchant: "https://negocio.example"}
	store := escanea.New(db, core.Client(t, "escanea"), origins, nil, slog.New(slog.DiscardHandler))
	routes := http.NewServeMux()
	store.Routes(routes)
	return module{core: core, db: db, store: store, routes: routes}
}

func (m module) request(method, path, body, pass string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if pass != "" {
		r.Header.Set("Authorization", "Bearer "+pass)
	}
	m.routes.ServeHTTP(w, r)
	return w
}

func (m module) addProduct(t *testing.T, install uuid.UUID, code, name string, price int64, stock *int, restricted bool) {
	t.Helper()
	_, err := m.db.Exec(t.Context(), `
		INSERT INTO products (install_id, code, name, price_cents, stock, restricted)
		VALUES ($1, $2, $3, $4, $5, $6)`, install, code, name, price, stock, restricted)
	if err != nil {
		t.Fatal(err)
	}
}

func jsonBody(t *testing.T, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestNormalizeCode(t *testing.T) {
	for _, test := range []struct {
		name string
		in   string
		want string
	}{
		{"EAN-8", "96385074", "96385074"},
		{"EAN-13", sampleCode, sampleCode},
		{"UPC-A", "036000291452", "0036000291452"},
		{"GTIN-14 con cero inicial", "07501000111206", sampleCode},
		{"GTIN-14", "10012345000017", "10012345000017"},
		{"espacios", " 7501000111206 ", sampleCode},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := escanea.NormalizeCode(test.in)
			if err != nil || got != test.want {
				t.Fatalf("NormalizeCode(%q) = %q, %v; quería %q", test.in, got, err, test.want)
			}
		})
	}

	for _, code := range []string{"7501000111205", "7501000ABCDE6", "1234567890", "      "} {
		if got, err := escanea.NormalizeCode(code); err == nil {
			t.Errorf("NormalizeCode(%q) = %q, quería un error", code, got)
		}
	}
}

func TestProposalCalculaConPreciosDelServidorYSumaRepetidos(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	clientCartID := uuid.New()
	stock := 10
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, &stock, false)

	body := fmt.Sprintf(`{"install_id":%q,"cart_id":%q,"lines":[{"code":%q,"qty":1,"price_cents":1},{"code":%q,"qty":1,"price_cents":1}],"total_cents":1}`,
		install, clientCartID, sampleCode, sampleCode)
	w := m.request(http.MethodPost, "/proposals", body, "pass")
	if w.Code != http.StatusCreated {
		t.Fatalf("propuesta: %d %s", w.Code, w.Body)
	}

	proposals := m.core.Proposals()
	if len(proposals) != 1 {
		t.Fatalf("SALE recibió %d propuestas", len(proposals))
	}
	got := proposals[0]
	if got.AmountCents != 9100 || got.Screen != sale.CustomerScreen || got.SessionToken != "pass" {
		t.Errorf("SALE recibió %+v", got)
	}
	if !regexp.MustCompile(`^Escanea [A-Z2-9]{4} · 2 art\.$`).MatchString(got.Concept) || len([]rune(got.Concept)) > 40 {
		t.Errorf("concepto inesperado: %q", got.Concept)
	}
	if len(got.Metadata) != 1 {
		t.Fatalf("metadata inesperada: %#v", got.Metadata)
	}
	cartID, err := uuid.Parse(got.Metadata["cart_id"])
	if err != nil {
		t.Fatalf("cart_id: %v", err)
	}
	if cartID != clientCartID {
		t.Fatalf("SALE recibió cart_id %s; el cliente envió %s", cartID, clientCartID)
	}
	var savedTotal int64
	var savedName string
	var savedPrice int64
	var savedQty int
	if err := m.db.QueryRow(t.Context(), `
		SELECT c.total_cents, l.name, l.unit_cents, l.qty
		FROM carts c JOIN cart_lines l ON l.cart_id = c.id AND l.install_id = c.install_id
		WHERE c.id = $1 AND c.install_id = $2`, cartID, install).Scan(&savedTotal, &savedName, &savedPrice, &savedQty); err != nil {
		t.Fatal(err)
	}
	if savedTotal != 9100 || savedName != "Pan de molde" || savedPrice != 4550 || savedQty != 2 {
		t.Errorf("carrito guardado: total=%d línea=%q/%d/%d", savedTotal, savedName, savedPrice, savedQty)
	}
}

func TestProposalRejectsRepeatedCartIDWithoutCallingSALE(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	clientCartID := uuid.New()
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, nil, false)
	body := jsonBody(t, map[string]any{
		"install_id": install,
		"cart_id":    clientCartID,
		"lines":      []escanea.Line{{Code: sampleCode, Qty: 1}},
	})

	first := m.request(http.MethodPost, "/proposals", body, "pass")
	if first.Code != http.StatusCreated {
		t.Fatalf("primera propuesta: %d %s", first.Code, first.Body)
	}
	second := m.request(http.MethodPost, "/proposals", body, "pass")
	if second.Code != http.StatusBadRequest || !strings.Contains(second.Body.String(), "Este carrito ya se envió. Vuelve a intentarlo.") {
		t.Fatalf("carrito repetido: %d %s", second.Code, second.Body)
	}
	if got := len(m.core.Proposals()); got != 1 {
		t.Errorf("SALE recibió %d propuestas; quería 1", got)
	}
}

func TestCartStatusRouteIsScopedToInstall(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	clientCartID := uuid.New()
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, nil, false)
	body := jsonBody(t, map[string]any{
		"install_id": install,
		"cart_id":    clientCartID,
		"lines":      []escanea.Line{{Code: sampleCode, Qty: 1}},
	})
	if w := m.request(http.MethodPost, "/proposals", body, "pass"); w.Code != http.StatusCreated {
		t.Fatalf("propuesta: %d %s", w.Code, w.Body)
	}

	statusPath := fmt.Sprintf("/carts/%s?install_id=%s", clientCartID, install)
	w := m.request(http.MethodGet, statusPath, "", "")
	var response map[string]bool
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response) != 1 || response["paid"] {
		t.Fatalf("estado sin pagar: %d %s", w.Code, w.Body)
	}

	otherInstallPath := fmt.Sprintf("/carts/%s?install_id=%s", clientCartID, uuid.New())
	if w = m.request(http.MethodGet, otherInstallPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("carrito desde otra tienda: %d %s", w.Code, w.Body)
	}

	receiver, err := sale.Receiver(m.db, slog.New(slog.DiscardHandler), "escanea", saletest.Secret, sale.Handlers{sale.PaymentPaid: escanea.RecordPayment})
	if err != nil {
		t.Fatal(err)
	}
	paid := sale.Payment{InstallID: install, PaymentID: uuid.New(), Metadata: map[string]string{"cart_id": clientCartID.String()}}
	if status := saletest.SendEvent(t, receiver, "evt_cart_status", sale.PaymentPaid, paid); status != http.StatusNoContent {
		t.Fatalf("pago: %d", status)
	}
	w = m.request(http.MethodGet, statusPath, "", "")
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil || len(response) != 1 || !response["paid"] {
		t.Fatalf("estado pagado: %d %s", w.Code, w.Body)
	}
}

func TestProposalValidaCodigosProductosYCantidades(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, nil, false)
	m.addProduct(t, install, "96385074", "Producto solo en caja", 100, nil, true)

	for _, test := range []struct {
		name  string
		lines []escanea.Line
		want  string
	}{
		{"desconocido", []escanea.Line{{Code: "036000291452", Qty: 1}}, "No encontramos el código 0036000291452. Pásalo en caja."},
		{"restringido", []escanea.Line{{Code: "96385074", Qty: 1}}, "Producto solo en caja se paga en caja."},
		{"cantidad cero", []escanea.Line{{Code: sampleCode, Qty: 0}}, ""},
		{"cantidad cien", []escanea.Line{{Code: sampleCode, Qty: 100}}, ""},
		{"cantidad repetida mayor a 99", []escanea.Line{{Code: sampleCode, Qty: 50}, {Code: sampleCode, Qty: 50}}, ""},
		{"más de 50 líneas", repeatedLines(sampleCode, 51), ""},
		{"código inválido", []escanea.Line{{Code: "7501000111205", Qty: 1}}, ""},
		{"sin líneas", nil, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			w := m.request(http.MethodPost, "/proposals", jsonBody(t, map[string]any{"install_id": install, "lines": test.lines}), "pass")
			if w.Code != http.StatusBadRequest {
				t.Fatalf("respuesta %d: %s", w.Code, w.Body)
			}
			if test.want != "" && !strings.Contains(w.Body.String(), test.want) {
				t.Errorf("mensaje %q no aparece en %s", test.want, w.Body)
			}
		})
	}
	if got := len(m.core.Proposals()); got != 0 {
		t.Errorf("SALE recibió %d propuestas inválidas", got)
	}
	var carts int
	if err := m.db.QueryRow(t.Context(), `SELECT count(*) FROM carts WHERE install_id = $1`, install).Scan(&carts); err != nil || carts != 0 {
		t.Errorf("guardó %d carritos inválidos: %v", carts, err)
	}
}

func repeatedLines(code string, n int) []escanea.Line {
	lines := make([]escanea.Line, n)
	for i := range lines {
		lines[i] = escanea.Line{Code: code, Qty: 1}
	}
	return lines
}

func TestProposalRechazadaPorSALENoDejaCarrito(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	m.addProduct(t, install, sampleCode, "Pan", 100, nil, false)
	m.core.Reject("Este QR está en pausa.")

	w := m.request(http.MethodPost, "/proposals", jsonBody(t, map[string]any{
		"install_id": install, "lines": []escanea.Line{{Code: sampleCode, Qty: 1}},
	}), "pass")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Este QR está en pausa.") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var carts int
	if err := m.db.QueryRow(t.Context(), `SELECT count(*) FROM carts`).Scan(&carts); err != nil || carts != 0 {
		t.Errorf("guardó %d carritos que SALE rechazó: %v", carts, err)
	}
}

func TestPaymentPaidActualizaCarritoYDescuentaStockUnaSolaVez(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	stock := 10
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, &stock, false)
	if _, err := m.store.Propose(t.Context(), sale.CustomerScreen, "pass", escanea.Order{
		InstallID: install, Lines: []escanea.Line{{Code: sampleCode, Qty: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	cartID := m.core.Proposals()[0].Metadata["cart_id"]
	point := &sale.Point{ID: uuid.New(), Name: "Caja"}
	paid := sale.Payment{InstallID: install, PaymentID: uuid.New(), AmountCents: 1, Metadata: map[string]string{"cart_id": cartID}, Point: point}
	receiver, err := sale.Receiver(m.db, slog.New(slog.DiscardHandler), "escanea", saletest.Secret, sale.Handlers{sale.PaymentPaid: escanea.RecordPayment})
	if err != nil {
		t.Fatal(err)
	}
	for _, eventID := range []string{"evt_paid", "evt_paid", "evt_paid_again"} {
		if status := saletest.SendEvent(t, receiver, eventID, sale.PaymentPaid, paid); status != http.StatusNoContent {
			t.Fatalf("%s: %d", eventID, status)
		}
	}
	otherInstall := sale.Payment{InstallID: uuid.New(), PaymentID: uuid.New(), Metadata: paid.Metadata}
	if status := saletest.SendEvent(t, receiver, "evt_other_install", sale.PaymentPaid, otherInstall); status != http.StatusNoContent {
		t.Fatalf("pago ajeno: %d", status)
	}
	if status := saletest.SendEvent(t, receiver, "evt_without_cart", sale.PaymentPaid, sale.Payment{InstallID: install, PaymentID: uuid.New()}); status != http.StatusNoContent {
		t.Fatalf("sin carrito: %d", status)
	}

	var gotStock int
	var gotPayment, gotPoint uuid.UUID
	var gotPointName string
	var total int64
	if err := m.db.QueryRow(t.Context(), `SELECT stock FROM products WHERE install_id = $1 AND code = $2`, install, sampleCode).Scan(&gotStock); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `
		SELECT payment_id, point_id, point_name, total_cents
		FROM carts WHERE id = $1 AND install_id = $2`, cartID, install).Scan(&gotPayment, &gotPoint, &gotPointName, &total); err != nil {
		t.Fatal(err)
	}
	if gotStock != 8 || gotPayment != paid.PaymentID || gotPoint != point.ID || gotPointName != point.Name || total != 9100 {
		t.Errorf("stock=%d payment=%s point=%s/%q total=%d", gotStock, gotPayment, gotPoint, gotPointName, total)
	}
}

func TestSaveProductWithoutStockKeepsPaidDecrement(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	stock := 10
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, &stock, false)
	if _, err := m.store.Propose(t.Context(), sale.CustomerScreen, "pass", escanea.Order{
		InstallID: install, Lines: []escanea.Line{{Code: sampleCode, Qty: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	cartID := m.core.Proposals()[0].Metadata["cart_id"]
	receiver, err := sale.Receiver(m.db, slog.New(slog.DiscardHandler), "escanea", saletest.Secret, sale.Handlers{sale.PaymentPaid: escanea.RecordPayment})
	if err != nil {
		t.Fatal(err)
	}
	paid := sale.Payment{
		InstallID: install, PaymentID: uuid.New(), Metadata: map[string]string{"cart_id": cartID},
	}
	if status := saletest.SendEvent(t, receiver, "evt_edit_after_sale", sale.PaymentPaid, paid); status != http.StatusNoContent {
		t.Fatalf("pago: %d", status)
	}

	m.core.SignIn(&sale.Merchant{InstallID: install})
	w := m.request(http.MethodPut, "/panel/products/"+sampleCode,
		`{"name":"Pan actualizado","price_cents":5000,"restricted":false}`, "merchant-pass")
	if w.Code != http.StatusNoContent {
		t.Fatalf("actualizar solo precio: %d %s", w.Code, w.Body)
	}
	var gotStock, gotPrice int64
	if err := m.db.QueryRow(t.Context(), `
		SELECT COALESCE(stock, -999), price_cents FROM products WHERE install_id=$1 AND code=$2`,
		install, sampleCode).Scan(&gotStock, &gotPrice); err != nil {
		t.Fatal(err)
	}
	if gotStock != 8 || gotPrice != 5000 {
		t.Errorf("stock=%d precio=%d; quería stock=8 y precio=5000", gotStock, gotPrice)
	}

	w = m.request(http.MethodPut, "/panel/products/"+sampleCode,
		`{"name":"Pan actualizado","price_cents":5000,"stock":null,"restricted":false}`, "merchant-pass")
	if w.Code != http.StatusNoContent {
		t.Fatalf("quitar control de existencias: %d %s", w.Code, w.Body)
	}
	var stockIsNull bool
	if err := m.db.QueryRow(t.Context(), `
		SELECT stock IS NULL FROM products WHERE install_id=$1 AND code=$2`, install, sampleCode).Scan(&stockIsNull); err != nil {
		t.Fatal(err)
	}
	if !stockIsNull {
		t.Error("stock explícitamente null no quitó el control de existencias")
	}

	w = m.request(http.MethodPut, "/panel/products/96385074",
		`{"name":"Galletas","price_cents":100,"restricted":false}`, "merchant-pass")
	if w.Code != http.StatusNoContent {
		t.Fatalf("crear sin stock: %d %s", w.Code, w.Body)
	}
	if err := m.db.QueryRow(t.Context(), `
		SELECT stock IS NULL FROM products WHERE install_id=$1 AND code=$2`, install, "96385074").Scan(&stockIsNull); err != nil {
		t.Fatal(err)
	}
	if !stockIsNull {
		t.Error("producto nuevo sin stock no quedó sin control de existencias")
	}
}

func TestSaveProductRejectsExplicitNegativeStock(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	stock := 10
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, &stock, false)
	m.core.SignIn(&sale.Merchant{InstallID: install})

	w := m.request(http.MethodPut, "/panel/products/"+sampleCode,
		`{"name":"Pan de molde","price_cents":5000,"stock":-1,"restricted":false}`, "merchant-pass")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("stock negativo: %d %s", w.Code, w.Body)
	}
	var gotStock int
	if err := m.db.QueryRow(t.Context(), `
		SELECT stock FROM products WHERE install_id=$1 AND code=$2`, install, sampleCode).Scan(&gotStock); err != nil {
		t.Fatal(err)
	}
	if gotStock != 10 {
		t.Errorf("stock guardado: %d; quería conservar 10", gotStock)
	}
}

func TestPaymentPaidAllowsNegativeStockAndReceivesEvent(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	stock := 1
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, &stock, false)
	if _, err := m.store.Propose(t.Context(), sale.CustomerScreen, "pass", escanea.Order{
		InstallID: install, Lines: []escanea.Line{{Code: sampleCode, Qty: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	cartID := m.core.Proposals()[0].Metadata["cart_id"]
	receiver, err := sale.Receiver(m.db, slog.New(slog.DiscardHandler), "escanea", saletest.Secret, sale.Handlers{sale.PaymentPaid: escanea.RecordPayment})
	if err != nil {
		t.Fatal(err)
	}
	const eventID = "evt_negative_stock"
	paid := sale.Payment{
		InstallID: install, PaymentID: uuid.New(), Metadata: map[string]string{"cart_id": cartID},
	}
	if status := saletest.SendEvent(t, receiver, eventID, sale.PaymentPaid, paid); status != http.StatusNoContent {
		t.Fatalf("pago con stock insuficiente: %d", status)
	}

	var gotStock int
	if err := m.db.QueryRow(t.Context(), `SELECT stock FROM products WHERE install_id=$1 AND code=$2`, install, sampleCode).Scan(&gotStock); err != nil {
		t.Fatal(err)
	}
	var received bool
	if err := m.db.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM received_events WHERE module=$1 AND event_id=$2)`, "escanea", eventID).Scan(&received); err != nil {
		t.Fatal(err)
	}
	if gotStock != -1 || !received {
		t.Errorf("stock=%d, evento recibido=%t", gotStock, received)
	}
}

func TestCustomerProductsYCarritoVacio(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	productInstall := uuid.New()
	stock := 10
	m.addProduct(t, productInstall, sampleCode, "Pan", 100, &stock, false)
	w := m.request(http.MethodGet, "/products/"+sampleCode+"?install_id="+productInstall.String(), "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("producto público: %d %s", w.Code, w.Body)
	}
	var publicProduct map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &publicProduct); err != nil {
		t.Fatal(err)
	}
	if publicProduct["code"] != sampleCode || publicProduct["name"] != "Pan" || publicProduct["price_cents"] != float64(100) || publicProduct["restricted"] != false {
		t.Errorf("producto público inesperado: %#v", publicProduct)
	}
	if _, includesStock := publicProduct["stock"]; includesStock {
		t.Errorf("la ruta pública expuso existencias: %#v", publicProduct)
	}

	w = m.request(http.MethodGet, "/products/"+sampleCode+"?install_id="+install.String(), "", "")
	if w.Code != http.StatusNotFound {
		t.Errorf("producto ajeno: %d %s", w.Code, w.Body)
	}
	w = m.request(http.MethodGet, "/", "", "")
	if w.Code != http.StatusNotFound || w.Body.String() != "404 page not found\n" {
		t.Errorf("customer sin instalación: %d %s", w.Code, w.Body)
	}
	w = m.request(http.MethodGet, "/?install_id="+install.String(), "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Esta tienda todavía no tiene productos.") || strings.Contains(w.Body.String(), "customer.js") {
		t.Errorf("pantalla vacía: %d %s", w.Code, w.Body)
	}
	if w = m.request(http.MethodGet, "/", "", ""); w.Code != http.StatusNotFound {
		t.Errorf("sin instalación: %d", w.Code)
	}
}

func TestVendorScannerAssetIsWhitelisted(t *testing.T) {
	m := newModule(t)
	w := m.request(http.MethodGet, "/vendor/zxing-0.21.3.min.js", "", "")
	if w.Code != http.StatusOK || w.Body.Len() < 300_000 {
		t.Fatalf("ZXing: %d, %d bytes", w.Code, w.Body.Len())
	}
	if w = m.request(http.MethodGet, "/vendor/other.js", "", ""); w.Code != http.StatusNotFound {
		t.Errorf("archivo no permitido: %d", w.Code)
	}
}

func TestMerchantRoutesNecesitanPaseYSoloVenSuInstalacion(t *testing.T) {
	m := newModule(t)
	install, other := uuid.New(), uuid.New()
	m.addProduct(t, install, sampleCode, "Pan", 100, nil, false)
	m.addProduct(t, other, "96385074", "Galletas", 200, nil, false)

	for _, route := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/panel/products", ""},
		{http.MethodGet, "/panel/sales", ""},
		{http.MethodPut, "/panel/products/" + sampleCode, `{"name":"Otro","price_cents":300,"stock":null,"restricted":false}`},
		{http.MethodDelete, "/panel/products/" + sampleCode, ""},
	} {
		for _, pass := range []string{"", "invalid-pass"} {
			if w := m.request(route.method, route.path, route.body, pass); w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
				t.Errorf("%s %s con pase %q: %d %s", route.method, route.path, pass, w.Code, w.Body)
			}
		}
	}

	m.core.SignIn(&sale.Merchant{InstallID: install, TestAmountCents: 1})
	w := m.request(http.MethodGet, "/panel/products", "", "merchant-pass")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"test_amount_cents":1`) || strings.Contains(w.Body.String(), "Galletas") {
		t.Fatalf("productos del comercio: %d %s", w.Code, w.Body)
	}

	w = m.request(http.MethodPut, "/panel/products/"+sampleCode, fmt.Sprintf(
		`{"name":"Pan actualizado","price_cents":300,"stock":null,"restricted":false,"install_id":%q}`, other),
		"merchant-pass")
	if w.Code != http.StatusNoContent {
		t.Fatalf("actualización: %d %s", w.Code, w.Body)
	}
	var ownName, otherName string
	if err := m.db.QueryRow(t.Context(), `SELECT name FROM products WHERE install_id=$1 AND code=$2`, install, sampleCode).Scan(&ownName); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `SELECT name FROM products WHERE install_id=$1 AND code=$2`, other, "96385074").Scan(&otherName); err != nil {
		t.Fatal(err)
	}
	if ownName != "Pan actualizado" || otherName != "Galletas" {
		t.Errorf("se alteró otra instalación: propio=%q ajeno=%q", ownName, otherName)
	}
}

func TestCartStatusCountsAsPaidWhenClosedOutsideSALE(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	clientCartID := uuid.New()
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, nil, false)
	body := jsonBody(t, map[string]any{
		"cart_id": clientCartID,
		"lines":   []escanea.Line{{Code: sampleCode, Qty: 1}},
	})
	if w := m.request(http.MethodPost, "/proposals", body, "pass"); w.Code != http.StatusCreated {
		t.Fatalf("propuesta: %d %s", w.Code, w.Body)
	}
	receiver, err := sale.Receiver(m.db, slog.New(slog.DiscardHandler), "escanea", saletest.Secret, sale.Handlers{
		escanea.PaymentClosedOutside: escanea.RecordClosedOutside,
	})
	if err != nil {
		t.Fatal(err)
	}
	closed := sale.Payment{InstallID: install, PaymentID: uuid.New(), PaidAt: time.Now().UTC(), Metadata: map[string]string{"cart_id": clientCartID.String()}}
	if status := saletest.SendEvent(t, receiver, "evt_cart_closed", escanea.PaymentClosedOutside, closed); status != http.StatusNoContent {
		t.Fatalf("cerrado fuera: %d", status)
	}

	w := m.request(http.MethodGet, fmt.Sprintf("/carts/%s?install_id=%s", clientCartID, install), "", "")
	var response map[string]bool
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil || !response["paid"] {
		t.Fatalf("un carrito cobrado fuera de SALE debe darse por cerrado para limpiar la pantalla: %d %s", w.Code, w.Body)
	}
}
