package escanea_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"modulo/kit/sale"
)

type paymentTotals struct {
	Count       int64 `json:"count"`
	AmountCents int64 `json:"amount_cents"`
}

type panelStats struct {
	Days    int           `json:"days"`
	Since   *time.Time    `json:"since"`
	All     paymentTotals `json:"all"`
	Escanea struct {
		paymentTotals
		Customer paymentTotals `json:"customer"`
		Team     paymentTotals `json:"team"`
	} `json:"escanea"`
	SharePercent int `json:"share_percent"`
	Points       []struct {
		PointID      *uuid.UUID `json:"point_id"`
		PointName    string     `json:"point_name"`
		AllCount     int64      `json:"all_count"`
		EscaneaCount int64      `json:"escanea_count"`
		AllCents     int64      `json:"all_cents"`
		EscaneaCents int64      `json:"escanea_cents"`
	} `json:"points"`
	Payers struct {
		Identified       int64 `json:"identified"`
		Returning        int64 `json:"returning"`
		ReturningPercent int   `json:"returning_percent"`
	} `json:"payers"`
}

func addPaidCart(t *testing.T, m module, install uuid.UUID, screen, folio string, createdAt, paidAt time.Time) (uuid.UUID, uuid.UUID) {
	t.Helper()
	cartID, paymentID := uuid.New(), uuid.New()
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO carts (id, install_id, folio, screen, subtotal_cents, total_cents, created_at, payment_id, paid_at)
		VALUES ($1, $2, $3, $4, 10000, 10000, $5, $6, $7)`,
		cartID, install, folio, screen, createdAt, paymentID, paidAt); err != nil {
		t.Fatal(err)
	}
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO cart_lines (cart_id, install_id, code, name, unit_cents, qty)
		VALUES ($1, $2, $3, 'Pan', 5000, 2)`, cartID, install, sampleCode); err != nil {
		t.Fatal(err)
	}
	return cartID, paymentID
}

func addPaymentRecord(t *testing.T, m module, install uuid.UUID, amount int64, cartID, pointID, pointName any, payerCode string, paidAt time.Time) uuid.UUID {
	t.Helper()
	paymentID := uuid.New()
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO payments (payment_id, install_id, amount_cents, concept, cart_id, point_id, point_name, payer_ref, paid_at)
		VALUES ($1, $2, $3, 'Pago de prueba', $4, $5, $6, $7, $8)`,
		paymentID, install, amount, cartID, pointID, pointName, payerCode, paidAt); err != nil {
		t.Fatal(err)
	}
	return paymentID
}

func TestPanelStatsSummarizesPaymentsByWindowAndLatestPointName(t *testing.T) {
	m := newModule(t)
	install, otherInstall := uuid.New(), uuid.New()
	pointA, pointB := uuid.New(), uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	firstCode, secondCode := uuid.NewString(), uuid.NewString()
	cartCustomer, paymentCustomer := addPaidCart(t, m, install, "customer", "ABCD", now.Add(-48*time.Hour), now.Add(-48*time.Hour))
	cartTeam, paymentTeam := addPaidCart(t, m, install, "team", "EFGH", now.Add(-24*time.Hour), now.Add(-24*time.Hour))
	for _, row := range []struct {
		paymentID uuid.UUID
		cartID    any
		pointID   any
		pointName any
		amount    int64
		code      string
		paidAt    time.Time
	}{
		{paymentCustomer, cartCustomer, pointA, "Caja anterior", 4500, firstCode, now.Add(-48 * time.Hour)},
		{paymentTeam, cartTeam, pointA, "Caja actual", 1, firstCode, now.Add(-24 * time.Hour)},
	} {
		if _, err := m.db.Exec(t.Context(), `
			INSERT INTO payments (payment_id, install_id, amount_cents, concept, cart_id, point_id, point_name, payer_ref, paid_at)
			VALUES ($1, $2, $3, '', $4, $5, $6, $7, $8)`,
			row.paymentID, install, row.amount, row.cartID, row.pointID, row.pointName, row.code, row.paidAt); err != nil {
			t.Fatal(err)
		}
	}
	addPaymentRecord(t, m, install, 2000, nil, pointB, "Mesa", secondCode, now.Add(-72*time.Hour))
	addPaymentRecord(t, m, install, 1000, nil, nil, nil, "", now.Add(-96*time.Hour))
	addPaymentRecord(t, m, install, 900, nil, uuid.New(), "Antigua", uuid.NewString(), now.Add(-8*24*time.Hour))
	addPaymentRecord(t, m, otherInstall, 50000, nil, pointB, "Ajeno", uuid.NewString(), now.Add(-24*time.Hour))

	m.core.SignIn(&sale.Merchant{InstallID: install})
	w := m.request(http.MethodGet, "/panel/stats", "", "merchant-pass")
	if w.Code != http.StatusOK {
		t.Fatalf("resumen de 7 días: %d %s", w.Code, w.Body)
	}
	var got panelStats
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Days != 7 || got.All.Count != 4 || got.All.AmountCents != 7501 ||
		got.Escanea.Count != 2 || got.Escanea.AmountCents != 4501 ||
		got.Escanea.Customer.Count != 1 || got.Escanea.Customer.AmountCents != 4500 ||
		got.Escanea.Team.Count != 1 || got.Escanea.Team.AmountCents != 1 ||
		got.SharePercent != 60 || got.Payers.Identified != 2 || got.Payers.Returning != 1 ||
		got.Payers.ReturningPercent != 50 {
		t.Errorf("resumen inesperado: %+v", got)
	}
	if len(got.Points) != 3 ||
		got.Points[0].PointID == nil || *got.Points[0].PointID != pointA || got.Points[0].PointName != "Caja actual" ||
		got.Points[0].AllCents != 4501 || got.Points[0].EscaneaCents != 4501 ||
		got.Points[1].PointID == nil || *got.Points[1].PointID != pointB || got.Points[1].PointName != "Mesa" ||
		got.Points[2].PointID != nil || got.Points[2].PointName != "Sin QR" {
		t.Errorf("puntos inesperados: %+v", got.Points)
	}

	w = m.request(http.MethodGet, "/panel/stats?days=30", "", "merchant-pass")
	if w.Code != http.StatusOK {
		t.Fatalf("resumen de 30 días: %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Days != 30 || got.All.Count != 5 || got.All.AmountCents != 8401 ||
		got.Payers.Identified != 3 || got.Payers.Returning != 1 || got.Payers.ReturningPercent != 33 {
		t.Errorf("resumen de 30 días inesperado: %+v", got)
	}
}

func TestPanelStatsReportsEarliestPaymentAcrossFullHistoryAndInstall(t *testing.T) {
	m := newModule(t)
	install, otherInstall := uuid.New(), uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	earliest := now.Add(-40 * 24 * time.Hour)
	addPaymentRecord(t, m, install, 100, nil, nil, nil, uuid.NewString(), earliest)
	addPaymentRecord(t, m, install, 100, nil, nil, nil, uuid.NewString(), now.Add(-time.Hour))
	addPaymentRecord(t, m, otherInstall, 100, nil, nil, nil, uuid.NewString(), now.Add(-50*24*time.Hour))

	m.core.SignIn(&sale.Merchant{InstallID: install})
	w := m.request(http.MethodGet, "/panel/stats?days=7", "", "merchant-pass")
	if w.Code != http.StatusOK {
		t.Fatalf("resumen: %d %s", w.Code, w.Body)
	}
	var got panelStats
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Since == nil || !got.Since.Equal(earliest) {
		t.Errorf("inicio del historial inesperado: %v", got.Since)
	}

	m.core.SignIn(&sale.Merchant{InstallID: uuid.New()})
	w = m.request(http.MethodGet, "/panel/stats", "", "merchant-pass")
	if w.Code != http.StatusOK {
		t.Fatalf("resumen vacío: %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Since != nil {
		t.Errorf("un comercio sin pagos recibió un inicio de historial: %v", got.Since)
	}
}

func TestPanelStatsRoundsPercentagesLimitsPointsAndRejectsInvalidDays(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	for i := range 21 {
		addPaymentRecord(t, m, install, int64(1000-i), nil, uuid.New(), fmt.Sprintf("QR %02d", i), "", now)
	}
	addPaymentRecord(t, m, install, 1, nil, nil, nil, "", now)
	m.core.SignIn(&sale.Merchant{InstallID: install})

	w := m.request(http.MethodGet, "/panel/stats?days=7", "", "merchant-pass")
	if w.Code != http.StatusOK {
		t.Fatalf("resumen: %d %s", w.Code, w.Body)
	}
	var got panelStats
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.All.Count != 22 || got.SharePercent != 0 || got.Payers.ReturningPercent != 0 || len(got.Points) != 20 {
		t.Errorf("límites o porcentajes inesperados: %+v", got)
	}
	if got.Points[0].AllCents != 1000 || got.Points[19].AllCents != 981 {
		t.Errorf("puntos sin ordenar o límite incorrecto: primero=%d último=%d", got.Points[0].AllCents, got.Points[19].AllCents)
	}

	if w = m.request(http.MethodGet, "/panel/stats?days=8", "", "merchant-pass"); w.Code != http.StatusBadRequest {
		t.Errorf("días inválidos: %d %s", w.Code, w.Body)
	}
	if w = m.request(http.MethodGet, "/panel/stats?days=", "", "merchant-pass"); w.Code != http.StatusBadRequest {
		t.Errorf("días vacíos: %d %s", w.Code, w.Body)
	}
}

func TestPanelStatsRoundsHalfUpAndHandlesNoPayments(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	cartID, paymentID := addPaidCart(t, m, install, "customer", "ABCD", now, now)
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO payments (payment_id, install_id, amount_cents, concept, cart_id, paid_at)
		VALUES ($1, $2, 1, '', $3, $4)`, paymentID, install, cartID, now); err != nil {
		t.Fatal(err)
	}
	addPaymentRecord(t, m, install, 7, nil, nil, nil, "", now)
	m.core.SignIn(&sale.Merchant{InstallID: install})

	w := m.request(http.MethodGet, "/panel/stats?days=7", "", "merchant-pass")
	if w.Code != http.StatusOK {
		t.Fatalf("resumen: %d %s", w.Code, w.Body)
	}
	var got panelStats
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.All.AmountCents != 8 || got.Escanea.AmountCents != 1 || got.SharePercent != 13 {
		t.Errorf("el porcentaje no redondeó como se esperaba: %+v", got)
	}

	emptyInstall := uuid.New()
	m.core.SignIn(&sale.Merchant{InstallID: emptyInstall})
	w = m.request(http.MethodGet, "/panel/stats", "", "merchant-pass")
	if w.Code != http.StatusOK {
		t.Fatalf("resumen vacío: %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.All.Count != 0 || got.SharePercent != 0 || got.Payers.Identified != 0 || got.Payers.ReturningPercent != 0 {
		t.Errorf("resumen vacío inesperado: %+v", got)
	}
}

func TestPanelExitNormalizesFolioMarksPaidCartAndRejectsSecondExit(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	cartID, _ := addPaidCart(t, m, install, "team", "ABCD", now, now)
	m.core.SignIn(&sale.Merchant{InstallID: install})

	w := m.request(http.MethodGet, "/panel/exit/%20abcd%20", "", "merchant-pass")
	if w.Code != http.StatusOK {
		t.Fatalf("buscar folio normalizado: %d %s", w.Code, w.Body)
	}
	var record struct {
		Folio      string     `json:"folio"`
		Paid       bool       `json:"paid"`
		PaidAt     *time.Time `json:"paid_at"`
		TotalCents int64      `json:"total_cents"`
		Screen     string     `json:"screen"`
		Lines      []struct {
			Name string `json:"name"`
			Qty  int    `json:"qty"`
		} `json:"lines"`
		ExitedAt *time.Time `json:"exited_at"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record.Folio != "ABCD" || !record.Paid || record.PaidAt == nil ||
		record.TotalCents != 10000 || record.Screen != "team" || len(record.Lines) != 1 ||
		record.Lines[0].Name != "Pan" || record.Lines[0].Qty != 2 || record.ExitedAt != nil {
		t.Errorf("consulta de salida inesperada: %+v", record)
	}

	w = m.request(http.MethodPost, "/panel/exit/abcd", "", "merchant-pass")
	if w.Code != http.StatusOK {
		t.Fatalf("marcar salida: %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record.ExitedAt == nil {
		t.Fatal("la salida no quedó registrada")
	}
	w = m.request(http.MethodPost, "/panel/exit/ABCD", "", "merchant-pass")
	secondExitBody := w.Body.String()
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Este folio ya salió a las ") {
		t.Errorf("segunda salida: %d %s", w.Code, w.Body)
	}
	w = m.request(http.MethodGet, "/panel/sales", "", "merchant-pass")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"exited_at":"`) {
		t.Errorf("ventas sin hora de salida: %d %s", w.Code, w.Body)
	}

	var exitedAt pgtype.Timestamptz
	if err := m.db.QueryRow(t.Context(), `SELECT exited_at FROM carts WHERE id = $1 AND install_id = $2`, cartID, install).Scan(&exitedAt); err != nil {
		t.Fatal(err)
	}
	if !exitedAt.Valid {
		t.Error("la hora de salida no se guardó")
		return
	}
	location, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		t.Fatal(err)
	}
	expectedTime := exitedAt.Time.In(location).Format("15:04")
	if !strings.Contains(secondExitBody, "Este folio ya salió a las "+expectedTime) {
		t.Errorf("segunda salida no usó hora de Ciudad de México: %s", secondExitBody)
	}
}

func TestPanelExitRejectsUnpaidOldAndOtherInstallFolios(t *testing.T) {
	m := newModule(t)
	install, otherInstall := uuid.New(), uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	unpaidID := uuid.New()
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO carts (id, install_id, folio, screen, subtotal_cents, total_cents, created_at)
		VALUES ($1, $2, 'EFGH', 'customer', 100, 100, $3)`, unpaidID, install, now); err != nil {
		t.Fatal(err)
	}
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO cart_lines (cart_id, install_id, code, name, unit_cents, qty)
		VALUES ($1, $2, $3, 'Pan', 100, 1)`, unpaidID, install, sampleCode); err != nil {
		t.Fatal(err)
	}
	addPaidCart(t, m, install, "customer", "JKMN", now.Add(-25*time.Hour), now.Add(-25*time.Hour))
	addPaidCart(t, m, otherInstall, "customer", "QRST", now, now)

	m.core.SignIn(&sale.Merchant{InstallID: install})
	w := m.request(http.MethodPost, "/panel/exit/efgh", "", "merchant-pass")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Este folio no tiene pago confirmado.") {
		t.Errorf("salida sin pago: %d %s", w.Code, w.Body)
	}
	w = m.request(http.MethodGet, "/panel/exit/JKMN", "", "merchant-pass")
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "No encontramos ese folio en las últimas 24 horas.") {
		t.Errorf("folio vencido: %d %s", w.Code, w.Body)
	}
	w = m.request(http.MethodGet, "/panel/exit/QRST", "", "merchant-pass")
	if w.Code != http.StatusNotFound {
		t.Errorf("folio ajeno: %d %s", w.Code, w.Body)
	}
	for _, folio := range []string{"ab", "ABO1", "A%20BC"} {
		w = m.request(http.MethodGet, "/panel/exit/"+folio, "", "merchant-pass")
		if w.Code != http.StatusBadRequest {
			t.Errorf("folio inválido %q: %d %s", folio, w.Code, w.Body)
		}
	}
}

func TestPanelStatsAndExitRequireMerchantPass(t *testing.T) {
	m := newModule(t)
	for _, route := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/panel/stats"},
		{http.MethodGet, "/panel/exit/ABCD"},
		{http.MethodPost, "/panel/exit/ABCD"},
	} {
		for _, pass := range []string{"", "invalid-pass"} {
			w := m.request(route.method, route.path, "", pass)
			if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
				t.Errorf("%s %s sin pase válido: %d %s", route.method, route.path, w.Code, w.Body)
			}
		}
	}
}

func TestPanelResponsesOmitPayerRef(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.core.SignInTeam(&sale.Team{InstallID: install})
	now := time.Now().UTC().Truncate(time.Second)
	m.addProduct(t, install, sampleCode, "Pan", 100, nil, false)
	cartID, _ := addPaidCart(t, m, install, "customer", "ABCD", now, now)
	addPaymentRecord(t, m, install, 100, cartID, nil, nil, "", now)
	m.core.SignIn(&sale.Merchant{InstallID: install})

	routes := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/panel/stats", ""},
		{http.MethodGet, "/panel/sales", ""},
		{http.MethodGet, "/panel/exit/ABCD", ""},
		{http.MethodGet, "/panel/products", ""},
		{http.MethodGet, "/products/" + sampleCode + "?install_id=" + install.String(), ""},
		{http.MethodPost, "/team/quote", fmt.Sprintf(`{"install_id":%q,"lines":[{"code":%q,"qty":1}]}`, install, sampleCode)},
	}
	for _, route := range routes {
		w := m.request(route.method, route.path, route.body, "merchant-pass")
		if w.Code < 200 || w.Code >= 300 {
			t.Errorf("%s %s: status %d", route.method, route.path, w.Code)
		}
		if strings.Contains(w.Body.String(), `"payer_ref"`) {
			t.Errorf("%s %s expuso el campo payer_ref", route.method, route.path)
		}
	}
}

func TestPanelExitLetsOutACartClosedOutsideSALE(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	cartID := uuid.New()
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO carts (id, install_id, folio, screen, subtotal_cents, total_cents, created_at, closed_outside_at)
		VALUES ($1, $2, 'WXYZ', 'team', 100, 100, $3, $3)`, cartID, install, now); err != nil {
		t.Fatal(err)
	}
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO cart_lines (cart_id, install_id, code, name, unit_cents, qty)
		VALUES ($1, $2, $3, 'Pan', 100, 1)`, cartID, install, sampleCode); err != nil {
		t.Fatal(err)
	}
	m.core.SignIn(&sale.Merchant{InstallID: install})

	var record struct {
		Paid            bool       `json:"paid"`
		ClosedOutsideAt *time.Time `json:"closed_outside_at"`
		ExitedAt        *time.Time `json:"exited_at"`
	}
	w := m.request(http.MethodGet, "/panel/exit/wxyz", "", "merchant-pass")
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &record) != nil || record.Paid || record.ClosedOutsideAt == nil {
		t.Fatalf("consulta de folio cobrado fuera: %d %s", w.Code, w.Body)
	}
	w = m.request(http.MethodPost, "/panel/exit/wxyz", "", "merchant-pass")
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &record) != nil || record.ExitedAt == nil {
		t.Fatalf("salida de folio cobrado fuera: %d %s", w.Code, w.Body)
	}
}
