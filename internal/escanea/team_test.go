package escanea_test

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"modulo/internal/escanea"
	"modulo/kit/sale"
)

func TestCustomerCannotRequestTeamDiscount(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, nil, false)

	body := jsonBody(t, map[string]any{
		"install_id":       install,
		"cart_id":          uuid.New(),
		"discount_percent": 10,
		"lines":            []escanea.Line{{Code: sampleCode, Qty: 2}},
	})
	w := m.request(http.MethodPost, "/proposals", body, "customer-pass")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Los descuentos solo los da la caja.") {
		t.Fatalf("descuento customer: %d %s", w.Code, w.Body)
	}
	if got := len(m.core.Proposals()); got != 0 {
		t.Fatalf("SALE recibió %d propuestas", got)
	}
}

func TestCustomerPassIsRejectedOnTeamRoutes(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, nil, false)
	m.core.SignIn(&sale.Merchant{InstallID: install})
	if w := m.request(http.MethodPut, "/panel/settings", `{"team_discounts":[50]}`, "merchant-pass"); w.Code != http.StatusNoContent {
		t.Fatalf("guardar descuentos: %d %s", w.Code, w.Body)
	}
	// Only the customer screen can vouch for this pass: it is not a team pass.
	m.core.OpenAsCustomer(&sale.Customer{InstallID: install})

	order := jsonBody(t, map[string]any{
		"install_id":       install,
		"cart_id":          uuid.New(),
		"discount_percent": 50,
		"lines":            []escanea.Line{{Code: sampleCode, Qty: 1}},
	})
	for _, route := range []struct {
		method, path, body string
	}{
		{http.MethodPost, "/team/proposals", order},
		{http.MethodPost, "/team/quote", order},
		{http.MethodGet, "/team/discounts", ""},
	} {
		w := m.request(route.method, route.path, route.body, "customer-pass")
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s con pase de cliente: %d %s", route.method, route.path, w.Code, w.Body)
		}
	}
	if got := len(m.core.Proposals()); got != 0 {
		t.Fatalf("SALE recibió %d propuestas con un pase de cliente", got)
	}
	var carts int
	if err := m.db.QueryRow(t.Context(), `SELECT count(*) FROM carts`).Scan(&carts); err != nil || carts != 0 {
		t.Errorf("guardó %d carritos con un pase de cliente: %v", carts, err)
	}
}

func TestTeamProposalDiscountsRestrictedProductsAndSavesAmounts(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, nil, false)
	m.addProduct(t, install, "96385074", "Cerveza", 3000, nil, true)
	m.core.SignIn(&sale.Merchant{InstallID: install})

	w := m.request(http.MethodPut, "/panel/settings", `{"team_discounts":[10]}`, "merchant-pass")
	if w.Code != http.StatusNoContent {
		t.Fatalf("guardar descuentos: %d %s", w.Code, w.Body)
	}

	cartID := uuid.New()
	body := jsonBody(t, map[string]any{
		"install_id":       install,
		"cart_id":          cartID,
		"discount_percent": 10,
		"lines": []escanea.Line{
			{Code: sampleCode, Qty: 2},
			{Code: "96385074", Qty: 1},
		},
	})
	w = m.request(http.MethodPost, "/team/proposals", body, "team-pass")
	if w.Code != http.StatusCreated {
		t.Fatalf("propuesta de caja: %d %s", w.Code, w.Body)
	}

	proposals := m.core.Proposals()
	if len(proposals) != 1 {
		t.Fatalf("SALE recibió %d propuestas", len(proposals))
	}
	proposal := proposals[0]
	if proposal.Screen != sale.TeamScreen || proposal.AmountCents != 10890 || proposal.SessionToken != "team-pass" {
		t.Errorf("propuesta enviada a SALE: %+v", proposal)
	}
	if !strings.Contains(proposal.Concept, " · 3 art. · -10%") || len([]rune(proposal.Concept)) > 40 {
		t.Errorf("concepto inesperado: %q", proposal.Concept)
	}
	if proposal.Metadata["cart_id"] != cartID.String() {
		t.Errorf("cart_id en metadata = %q", proposal.Metadata["cart_id"])
	}

	var screen string
	var subtotal, total int64
	var discount int
	if err := m.db.QueryRow(t.Context(), `
		SELECT screen, subtotal_cents, discount_percent, total_cents
		FROM carts WHERE id=$1 AND install_id=$2`, cartID, install).
		Scan(&screen, &subtotal, &discount, &total); err != nil {
		t.Fatal(err)
	}
	if screen != "team" || subtotal != 12100 || discount != 10 || total != 10890 {
		t.Errorf("carrito: screen=%q subtotal=%d discount=%d total=%d", screen, subtotal, discount, total)
	}
}

func TestTeamRejectsUnavailableDiscount(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, nil, false)
	body := jsonBody(t, map[string]any{
		"install_id":       install,
		"cart_id":          uuid.New(),
		"discount_percent": 10,
		"lines":            []escanea.Line{{Code: sampleCode, Qty: 1}},
	})

	w := m.request(http.MethodPost, "/team/proposals", body, "team-pass")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Ese descuento no está disponible.") {
		t.Fatalf("descuento no configurado: %d %s", w.Code, w.Body)
	}
	if got := len(m.core.Proposals()); got != 0 {
		t.Fatalf("SALE recibió %d propuestas", got)
	}
}

func TestTeamQuoteNormalizesAndReportsUnknownAndRestricted(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.addProduct(t, install, "0036000291452", "Galletas", 350, nil, true)
	body := jsonBody(t, map[string]any{
		"install_id": install,
		"lines": []escanea.Line{
			{Code: "036000291452", Qty: 2},
			{Code: "96385074", Qty: 1},
		},
	})

	w := m.request(http.MethodPost, "/team/quote", body, "")
	if w.Code != http.StatusOK {
		t.Fatalf("cotización: %d %s", w.Code, w.Body)
	}
	var response struct {
		Lines []struct {
			Code       string `json:"code"`
			Name       string `json:"name"`
			UnitCents  int64  `json:"unit_cents"`
			Qty        int    `json:"qty"`
			Restricted bool   `json:"restricted"`
		} `json:"lines"`
		SubtotalCents int64    `json:"subtotal_cents"`
		Unknown       []string `json:"unknown"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Lines) != 1 || response.Lines[0].Code != "0036000291452" ||
		response.Lines[0].Name != "Galletas" || response.Lines[0].UnitCents != 350 ||
		response.Lines[0].Qty != 2 || !response.Lines[0].Restricted {
		t.Errorf("líneas cotizadas: %+v", response.Lines)
	}
	if response.SubtotalCents != 700 || len(response.Unknown) != 1 || response.Unknown[0] != "96385074" {
		t.Errorf("subtotal=%d unknown=%v", response.SubtotalCents, response.Unknown)
	}
}

func TestTeamSettingsValidateAndStayWithinMerchant(t *testing.T) {
	m := newModule(t)
	install, other := uuid.New(), uuid.New()
	for _, route := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/panel/settings", ""},
		{http.MethodPut, "/panel/settings", `{"team_discounts":[10]}`},
	} {
		if w := m.request(route.method, route.path, route.body, ""); w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
			t.Errorf("%s %s sin pase: %d %s", route.method, route.path, w.Code, w.Body)
		}
	}

	m.core.SignIn(&sale.Merchant{InstallID: install})
	validBody := fmt.Sprintf(`{"install_id":%q,"team_discounts":[10,20]}`, other)
	if w := m.request(http.MethodPut, "/panel/settings", validBody, "merchant-pass"); w.Code != http.StatusNoContent {
		t.Fatalf("guardar descuentos: %d %s", w.Code, w.Body)
	}
	w := m.request(http.MethodGet, "/panel/settings", "", "merchant-pass")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"team_discounts":[10,20]`) {
		t.Fatalf("ajustes propios: %d %s", w.Code, w.Body)
	}

	for _, discounts := range [][]int{{0}, {51}, {10, 10}, {20, 10}, {1, 2, 3, 4, 5}} {
		body := jsonBody(t, map[string]any{"team_discounts": discounts})
		if w := m.request(http.MethodPut, "/panel/settings", body, "merchant-pass"); w.Code != http.StatusBadRequest {
			t.Errorf("porcentajes %v: %d %s", discounts, w.Code, w.Body)
		}
	}

	for installID, want := range map[uuid.UUID][]int{install: {10, 20}, other: {}} {
		m.core.SignInTeam(&sale.Team{InstallID: installID})
		w = m.request(http.MethodGet, "/team/discounts", "", "team-pass")
		if w.Code != http.StatusOK {
			t.Fatalf("descuentos públicos: %d %s", w.Code, w.Body)
		}
		var response struct {
			TeamDiscounts []int `json:"team_discounts"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(response.TeamDiscounts) != fmt.Sprint(want) {
			t.Errorf("descuentos de %s = %v; quería %v", installID, response.TeamDiscounts, want)
		}
	}
}

func TestTeamScreenUsesTeamOrigin(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.addProduct(t, install, sampleCode, "Pan de molde", 4550, nil, false)
	w := m.request(http.MethodGet, "/team?install_id="+install.String(), "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Security-Policy"), "https://cobros.example") ||
		!strings.Contains(w.Body.String(), "Código de barras o QR del carrito") {
		t.Fatalf("pantalla team: %d %s", w.Code, w.Body)
	}
}

func TestTeamScreenWithoutProductsDoesNotAnnounceReady(t *testing.T) {
	m := newModule(t)
	w := m.request(http.MethodGet, "/team?install_id="+uuid.NewString(), "", "")
	if w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), "Esta tienda todavía no tiene productos. Dalos de alta en el panel.") ||
		strings.Contains(w.Body.String(), "team.js") {
		t.Fatalf("pantalla team sin catálogo: %d %s", w.Code, w.Body)
	}
}

func TestTeamDiscountRoundingAndLongestConcept(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.addProduct(t, install, "96385074", "Galletas", 999, nil, false)
	m.core.SignIn(&sale.Merchant{InstallID: install})
	if w := m.request(http.MethodPut, "/panel/settings", `{"team_discounts":[15,50]}`, "merchant-pass"); w.Code != http.StatusNoContent {
		t.Fatalf("guardar descuentos: %d %s", w.Code, w.Body)
	}

	order := map[string]any{
		"install_id":       install,
		"cart_id":          uuid.New(),
		"discount_percent": 15,
		"lines":            []escanea.Line{{Code: "96385074", Qty: 1}},
	}
	w := m.request(http.MethodPost, "/team/proposals", jsonBody(t, order), "team-pass")
	if w.Code != http.StatusCreated {
		t.Fatalf("propuesta redondeada: %d %s", w.Code, w.Body)
	}
	if got := m.core.Proposals()[0].AmountCents; got != 849 {
		t.Fatalf("total con 15%% de 999 centavos = %d; quería 849", got)
	}

	lines := make([]escanea.Line, 50)
	for i := range lines {
		code := testEAN8(1_000_000 + i)
		m.addProduct(t, install, code, "P", 1, nil, false)
		lines[i] = escanea.Line{Code: code, Qty: 99}
	}
	order["cart_id"] = uuid.New()
	order["discount_percent"] = 50
	order["lines"] = lines
	w = m.request(http.MethodPost, "/team/proposals", jsonBody(t, order), "team-pass")
	if w.Code != http.StatusCreated {
		t.Fatalf("propuesta larga: %d %s", w.Code, w.Body)
	}
	concept := m.core.Proposals()[1].Concept
	if !strings.HasPrefix(concept, "Escanea ") || !strings.HasSuffix(concept, " · 4950 art. · -50%") || len([]rune(concept)) > 40 {
		t.Errorf("concepto más largo: %q", concept)
	}

	m.addProduct(t, install, sampleCode, "Precio grande", math.MaxInt64, nil, false)
	order["cart_id"] = uuid.New()
	order["discount_percent"] = 50
	order["lines"] = []escanea.Line{{Code: sampleCode, Qty: 1}}
	w = m.request(http.MethodPost, "/team/proposals", jsonBody(t, order), "team-pass")
	if w.Code != http.StatusCreated {
		t.Fatalf("propuesta con total grande: %d %s", w.Code, w.Body)
	}
	if got := m.core.Proposals()[2].AmountCents; got != 4611686018427387903 {
		t.Fatalf("total de precio grande = %d", got)
	}
}

func TestTeamDiscountKeepsTotalAtLeastOneCent(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.addProduct(t, install, "96385074", "Galletas", 1, nil, false)
	m.core.SignIn(&sale.Merchant{InstallID: install})
	if w := m.request(http.MethodPut, "/panel/settings", `{"team_discounts":[50]}`, "merchant-pass"); w.Code != http.StatusNoContent {
		t.Fatalf("guardar descuento: %d %s", w.Code, w.Body)
	}

	cartID := uuid.New()
	order := map[string]any{
		"install_id":       install,
		"cart_id":          cartID,
		"discount_percent": 50,
		"lines":            []escanea.Line{{Code: "96385074", Qty: 1}},
	}
	w := m.request(http.MethodPost, "/team/proposals", jsonBody(t, order), "team-pass")
	if w.Code != http.StatusCreated {
		t.Fatalf("propuesta de un centavo: %d %s", w.Code, w.Body)
	}
	if got := m.core.Proposals()[0].AmountCents; got != 1 {
		t.Fatalf("total propuesto = %d; quería 1", got)
	}

	var subtotal, total int64
	var discountPercent int
	if err := m.db.QueryRow(t.Context(), `
		SELECT subtotal_cents, total_cents, discount_percent
		FROM carts WHERE id = $1 AND install_id = $2`, cartID, install).
		Scan(&subtotal, &total, &discountPercent); err != nil {
		t.Fatal(err)
	}
	if subtotal != 1 || total != 1 || subtotal-total != 0 || discountPercent != 50 {
		t.Errorf("carrito: subtotal=%d total=%d descuento=%d%%", subtotal, total, discountPercent)
	}
}

func testEAN8(value int) string {
	body := fmt.Sprintf("%07d", value)
	sum, weight := 0, 3
	for i := len(body) - 1; i >= 0; i-- {
		sum += int(body[i]-'0') * weight
		if weight == 3 {
			weight = 1
		} else {
			weight = 3
		}
	}
	return fmt.Sprintf("%s%d", body, (10-sum%10)%10)
}
