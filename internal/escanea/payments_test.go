package escanea_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"modulo/internal/escanea"
	"modulo/kit/sale"
	"modulo/kit/saletest"
)

func paymentEvents(t *testing.T, m module) http.Handler {
	t.Helper()
	handler, err := sale.Receiver(m.db, slog.New(slog.DiscardHandler), "escanea", saletest.Secret, sale.Handlers{
		sale.PaymentPaid:    escanea.RecordPayment,
		sale.PayerForgotten: escanea.ForgetPayer,
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func sendEvent(t *testing.T, handler http.Handler, id, kind string, payment sale.Payment) {
	t.Helper()
	if status := saletest.SendEvent(t, handler, id, kind, payment); status != http.StatusNoContent {
		t.Fatalf("evento %s: %d", kind, status)
	}
}

func TestRecordPaymentKeepsStockIdempotentAndMatchesAlreadyPaidCart(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	stock := 5
	m.addProduct(t, install, sampleCode, "Pan", 4550, &stock, false)
	if _, err := m.store.Propose(t.Context(), sale.CustomerScreen, "pass", escanea.Order{
		InstallID: install, Lines: []escanea.Line{{Code: sampleCode, Qty: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	cartID, err := uuid.Parse(m.core.Proposals()[0].Metadata["cart_id"])
	if err != nil {
		t.Fatal(err)
	}

	handler := paymentEvents(t, m)
	paymentID := uuid.New()
	anonymousCode := uuid.NewString()
	point := &sale.Point{ID: uuid.New(), Name: "Caja"}
	paid := sale.Payment{
		InstallID: install, PaymentID: paymentID, AmountCents: 1, Concept: "Escanea",
		Metadata: map[string]string{"cart_id": cartID.String()}, PayerRef: anonymousCode,
		Point: point,
	}
	sendEvent(t, handler, "payment-first", sale.PaymentPaid, paid)
	sendEvent(t, handler, "payment-first", sale.PaymentPaid, paid)
	sendEvent(t, handler, "payment-same-id", sale.PaymentPaid, paid)

	secondPayment := paid
	secondPayment.PaymentID = uuid.New()
	sendEvent(t, handler, "payment-already-paid-cart", sale.PaymentPaid, secondPayment)

	var storedPayments, associatedPayments int
	var gotStock int
	var gotAmount int64
	var gotConcept string
	var gotPayer bool
	var gotPoint bool
	if err := m.db.QueryRow(t.Context(), `
		SELECT count(*), count(*) FILTER (WHERE cart_id = $2)
		FROM payments WHERE install_id = $1`, install, cartID).Scan(&storedPayments, &associatedPayments); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `SELECT stock FROM products WHERE install_id = $1 AND code = $2`, install, sampleCode).Scan(&gotStock); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `
		SELECT amount_cents, concept, payer_ref = $2, point_id = $3 AND point_name = $4
		FROM payments WHERE payment_id = $1`, paymentID, anonymousCode, point.ID, point.Name).
		Scan(&gotAmount, &gotConcept, &gotPayer, &gotPoint); err != nil {
		t.Fatal(err)
	}
	if storedPayments != 2 || associatedPayments != 2 || gotStock != 3 || gotAmount != 1 || gotConcept != "Escanea" || !gotPayer || !gotPoint {
		t.Errorf("pagos=%d asociados=%d existencias=%d monto=%d concepto=%q código guardado=%t QR guardado=%t",
			storedPayments, associatedPayments, gotStock, gotAmount, gotConcept, gotPayer, gotPoint)
	}
}

func TestRecordPaymentDoesNotAssociateUnknownOrOtherInstallCart(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	otherInstall := uuid.New()
	stock := 4
	m.addProduct(t, install, sampleCode, "Pan", 4550, &stock, false)
	if _, err := m.store.Propose(t.Context(), sale.CustomerScreen, "pass", escanea.Order{
		InstallID: install, Lines: []escanea.Line{{Code: sampleCode, Qty: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	cartID, err := uuid.Parse(m.core.Proposals()[0].Metadata["cart_id"])
	if err != nil {
		t.Fatal(err)
	}

	handler := paymentEvents(t, m)
	sendEvent(t, handler, "payment-other-install", sale.PaymentPaid, sale.Payment{
		InstallID: otherInstall, PaymentID: uuid.New(), AmountCents: 250, Concept: "Otro módulo",
		Metadata: map[string]string{"cart_id": cartID.String()},
	})
	sendEvent(t, handler, "payment-random-cart", sale.PaymentPaid, sale.Payment{
		InstallID: install, PaymentID: uuid.New(), AmountCents: 375, Concept: "Sin carrito",
		Metadata: map[string]string{"cart_id": uuid.NewString()},
	})
	sendEvent(t, handler, "payment-empty-metadata", sale.PaymentPaid, sale.Payment{
		InstallID: install, PaymentID: uuid.New(), AmountCents: 125, Concept: "Cobro de otra pantalla",
		Metadata: map[string]string{},
	})

	var unpaid bool
	var gotStock int
	var unmatched, noPoint int
	if err := m.db.QueryRow(t.Context(), `
		SELECT paid_at IS NULL FROM carts WHERE id = $1 AND install_id = $2`, cartID, install).Scan(&unpaid); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `SELECT stock FROM products WHERE install_id = $1 AND code = $2`, install, sampleCode).Scan(&gotStock); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `
		SELECT count(*) FILTER (WHERE cart_id IS NULL), count(*) FILTER (WHERE point_id IS NULL AND point_name IS NULL)
		FROM payments`).Scan(&unmatched, &noPoint); err != nil {
		t.Fatal(err)
	}
	if !unpaid || gotStock != 4 || unmatched != 3 || noPoint != 3 {
		t.Errorf("carrito impago=%t existencias=%d pagos sin carrito=%d sin QR=%d", unpaid, gotStock, unmatched, noPoint)
	}
}

func TestForgetPayerOnlyClearsMatchingInstallAndIgnoresEmptyReference(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	otherInstall := uuid.New()
	anonymousCode := uuid.NewString()
	paymentID := uuid.New()
	for _, row := range []struct {
		id      uuid.UUID
		install uuid.UUID
	}{
		{id: paymentID, install: install},
		{id: uuid.New(), install: otherInstall},
	} {
		if _, err := m.db.Exec(t.Context(), `
			INSERT INTO payments (payment_id, install_id, amount_cents, concept, payer_ref, paid_at)
			VALUES ($1, $2, 1, '', $3, now())`, row.id, row.install, anonymousCode); err != nil {
			t.Fatal(err)
		}
	}

	handler := paymentEvents(t, m)
	sendEvent(t, handler, "forget-one-install", sale.PayerForgotten, sale.Payment{
		InstallID: install, PayerRef: anonymousCode,
	})
	sendEvent(t, handler, "forget-empty-reference", sale.PayerForgotten, sale.Payment{
		InstallID: otherInstall,
	})

	var forgottenStillSet, otherStillSet bool
	if err := m.db.QueryRow(t.Context(), `SELECT payer_ref <> '' FROM payments WHERE payment_id = $1`, paymentID).Scan(&forgottenStillSet); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `
		SELECT payer_ref <> '' FROM payments WHERE install_id = $1`, otherInstall).Scan(&otherStillSet); err != nil {
		t.Fatal(err)
	}
	if forgottenStillSet || !otherStillSet {
		t.Errorf("la solicitud no quedó aislada por instalación: objetivo=%t otro=%t", forgottenStillSet, otherStillSet)
	}
}

func TestForgottenPayerBeforeLatePaymentDoesNotRestoreItOrCrossInstall(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	otherInstall := uuid.New()
	payerRef := uuid.NewString()
	handler := paymentEvents(t, m)

	sendEvent(t, handler, "forget-before-late-payment", sale.PayerForgotten, sale.Payment{
		InstallID: install, PayerRef: payerRef,
	})
	latePaymentID := uuid.New()
	sendEvent(t, handler, "late-payment-after-forget", sale.PaymentPaid, sale.Payment{
		InstallID: install, PaymentID: latePaymentID, AmountCents: 100, PayerRef: payerRef,
	})
	otherPaymentID := uuid.New()
	sendEvent(t, handler, "same-reference-other-install", sale.PaymentPaid, sale.Payment{
		InstallID: otherInstall, PaymentID: otherPaymentID, AmountCents: 100, PayerRef: payerRef,
	})

	var lateReferenceRestored, otherInstallReferenceStored bool
	if err := m.db.QueryRow(t.Context(), `
		SELECT payer_ref <> '' FROM payments WHERE payment_id = $1`, latePaymentID).Scan(&lateReferenceRestored); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `
		SELECT payer_ref = $2 FROM payments WHERE payment_id = $1`, otherPaymentID, payerRef).Scan(&otherInstallReferenceStored); err != nil {
		t.Fatal(err)
	}
	if lateReferenceRestored || !otherInstallReferenceStored {
		t.Errorf("retención o separación incorrecta: pago olvidado=%t otra instalación=%t",
			lateReferenceRestored, otherInstallReferenceStored)
	}

	m.core.SignIn(&sale.Merchant{InstallID: install})
	w := m.request(http.MethodGet, "/panel/stats", "", "merchant-pass")
	if w.Code != http.StatusOK {
		t.Fatalf("resumen: %d %s", w.Code, w.Body)
	}
	var stats panelStats
	if err := json.Unmarshal(w.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Payers.Identified != 0 {
		t.Errorf("pagos identificados tras el olvido=%d", stats.Payers.Identified)
	}
}

func TestExpiredForgottenPayerReferenceCanBeSavedAgain(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	payerRef := uuid.NewString()
	handler := paymentEvents(t, m)

	sendEvent(t, handler, "forget-expired-reference", sale.PayerForgotten, sale.Payment{
		InstallID: install, PayerRef: payerRef,
	})
	if _, err := m.db.Exec(t.Context(), `
		UPDATE forgotten_payers SET forgotten_at = now() - interval '25 hours'
		WHERE install_id = $1 AND payer_ref = $2`, install, payerRef); err != nil {
		t.Fatal(err)
	}

	paymentID := uuid.New()
	sendEvent(t, handler, "payment-after-forget-expired", sale.PaymentPaid, sale.Payment{
		InstallID: install, PaymentID: paymentID, AmountCents: 100, PayerRef: payerRef,
	})
	var referenceStored bool
	if err := m.db.QueryRow(t.Context(), `
		SELECT payer_ref = $2 FROM payments WHERE payment_id = $1`, paymentID, payerRef).Scan(&referenceStored); err != nil {
		t.Fatal(err)
	}
	if !referenceStored {
		t.Error("no se guardó la referencia después de vencer la retención")
	}
}

func TestRepeatedForgottenPayerRefreshesRetention(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	payerRef := uuid.NewString()
	handler := paymentEvents(t, m)

	sendEvent(t, handler, "first-forget-reference", sale.PayerForgotten, sale.Payment{
		InstallID: install, PayerRef: payerRef,
	})
	if _, err := m.db.Exec(t.Context(), `
		UPDATE forgotten_payers SET forgotten_at = now() - interval '25 hours'
		WHERE install_id = $1 AND payer_ref = $2`, install, payerRef); err != nil {
		t.Fatal(err)
	}
	sendEvent(t, handler, "repeat-forget-reference", sale.PayerForgotten, sale.Payment{
		InstallID: install, PayerRef: payerRef,
	})

	var refreshed bool
	if err := m.db.QueryRow(t.Context(), `
		SELECT forgotten_at > now() - interval '24 hours'
		FROM forgotten_payers WHERE install_id = $1 AND payer_ref = $2`, install, payerRef).Scan(&refreshed); err != nil {
		t.Fatal(err)
	}
	if !refreshed {
		t.Error("el olvido repetido no renovó la retención")
	}
}

func TestRecordPaymentClearsReferencesOlderThanNinetyDays(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	stalePaymentID := uuid.New()
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO payments (payment_id, install_id, amount_cents, concept, payer_ref, paid_at)
		VALUES ($1, $2, 100, '', $3, now() - interval '91 days')`,
		stalePaymentID, install, uuid.NewString()); err != nil {
		t.Fatal(err)
	}

	handler := paymentEvents(t, m)
	currentPaymentID := uuid.New()
	sendEvent(t, handler, "payment-triggers-retention", sale.PaymentPaid, sale.Payment{
		InstallID: install, PaymentID: currentPaymentID, AmountCents: 50, Concept: "Mostrador",
		PayerRef: uuid.NewString(),
	})

	var staleStillSet, currentStillSet bool
	if err := m.db.QueryRow(t.Context(), `SELECT payer_ref <> '' FROM payments WHERE payment_id = $1`, stalePaymentID).Scan(&staleStillSet); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `SELECT payer_ref <> '' FROM payments WHERE payment_id = $1`, currentPaymentID).Scan(&currentStillSet); err != nil {
		t.Fatal(err)
	}
	if staleStillSet || !currentStillSet {
		t.Errorf("retención incorrecta: antiguo=%t actual=%t", staleStillSet, currentStillSet)
	}
}

func TestPurgeExpiredPayerRefsAcrossInstallations(t *testing.T) {
	m := newModule(t)
	oldPaymentID, recentPaymentID := uuid.New(), uuid.New()
	oldInstall, recentInstall := uuid.New(), uuid.New()
	oldForgottenRef, recentForgottenRef := uuid.NewString(), uuid.NewString()
	for _, row := range []struct {
		paymentID uuid.UUID
		installID uuid.UUID
		paidAt    string
	}{
		{oldPaymentID, oldInstall, "91 days"},
		{recentPaymentID, recentInstall, "1 day"},
	} {
		if _, err := m.db.Exec(t.Context(), `
			INSERT INTO payments (payment_id, install_id, amount_cents, concept, payer_ref, paid_at)
			VALUES ($1, $2, 1, '', $3, now() - $4::interval)`,
			row.paymentID, row.installID, uuid.NewString(), row.paidAt); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []struct {
		installID uuid.UUID
		payerRef  string
		forgotten string
	}{
		{oldInstall, oldForgottenRef, "25 hours"},
		{recentInstall, recentForgottenRef, "1 hour"},
	} {
		if _, err := m.db.Exec(t.Context(), `
			INSERT INTO forgotten_payers (install_id, payer_ref, forgotten_at)
			VALUES ($1, $2, now() - $3::interval)`,
			row.installID, row.payerRef, row.forgotten); err != nil {
			t.Fatal(err)
		}
	}

	if err := escanea.PurgeExpiredPayerRefs(t.Context(), m.db); err != nil {
		t.Fatalf("limpiar referencias vencidas: %v", err)
	}

	var oldReferenceRemains, recentReferenceRemains bool
	for _, row := range []struct {
		paymentID uuid.UUID
		remains   *bool
	}{
		{oldPaymentID, &oldReferenceRemains},
		{recentPaymentID, &recentReferenceRemains},
	} {
		if err := m.db.QueryRow(t.Context(), `
			SELECT payer_ref <> '' FROM payments WHERE payment_id = $1`, row.paymentID).Scan(row.remains); err != nil {
			t.Fatal(err)
		}
	}
	if oldReferenceRemains || !recentReferenceRemains {
		t.Errorf("la limpieza no respetó la antigüedad: antigua=%t reciente=%t", oldReferenceRemains, recentReferenceRemains)
	}

	var oldForgottenRemains, recentForgottenRemains bool
	for _, row := range []struct {
		installID uuid.UUID
		payerRef  string
		remains   *bool
	}{
		{oldInstall, oldForgottenRef, &oldForgottenRemains},
		{recentInstall, recentForgottenRef, &recentForgottenRemains},
	} {
		if err := m.db.QueryRow(t.Context(), `
			SELECT EXISTS (
				SELECT 1 FROM forgotten_payers WHERE install_id = $1 AND payer_ref = $2
			)`, row.installID, row.payerRef).Scan(row.remains); err != nil {
			t.Fatal(err)
		}
	}
	if oldForgottenRemains || !recentForgottenRemains {
		t.Errorf("la limpieza de olvidos no respetó la antigüedad: antigua=%t reciente=%t",
			oldForgottenRemains, recentForgottenRemains)
	}
}

func TestPaymentCartForeignKeySetsOnlyCartIDNull(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	m.addProduct(t, install, sampleCode, "Pan", 100, nil, false)
	if _, err := m.store.Propose(t.Context(), sale.CustomerScreen, "pass", escanea.Order{
		InstallID: install, Lines: []escanea.Line{{Code: sampleCode, Qty: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	cartID, err := uuid.Parse(m.core.Proposals()[0].Metadata["cart_id"])
	if err != nil {
		t.Fatal(err)
	}
	paymentID := uuid.New()
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO payments (payment_id, install_id, amount_cents, concept, cart_id, paid_at)
		VALUES ($1, $2, 100, '', $3, now())`, paymentID, install, cartID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.db.Exec(t.Context(), `DELETE FROM carts WHERE id = $1 AND install_id = $2`, cartID, install); err != nil {
		t.Fatal(err)
	}

	var storedCartID pgtype.UUID
	var storedInstallID uuid.UUID
	if err := m.db.QueryRow(t.Context(), `
		SELECT cart_id, install_id FROM payments WHERE payment_id = $1`, paymentID).Scan(&storedCartID, &storedInstallID); err != nil {
		t.Fatal(err)
	}
	if storedCartID.Valid || storedInstallID != install {
		t.Errorf("cart_id nulo=%t install_id conservado=%t", !storedCartID.Valid, storedInstallID == install)
	}
}

func TestRecordPaymentUsesEventTime(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	handler := paymentEvents(t, m)
	paymentID := uuid.New()
	sendEvent(t, handler, "payment-event-time", sale.PaymentPaid, sale.Payment{
		InstallID: install, PaymentID: paymentID, AmountCents: 1,
	})

	var paidAt time.Time
	if err := m.db.QueryRow(t.Context(), `SELECT paid_at FROM payments WHERE payment_id = $1`, paymentID).Scan(&paidAt); err != nil {
		t.Fatal(err)
	}
	if time.Since(paidAt) > time.Minute || paidAt.After(time.Now().Add(time.Second)) {
		t.Errorf("se guardó una hora inesperada para el evento")
	}
}

func TestClosedOutsideTakesStockWithoutCountingAPayment(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	stock := 5
	m.addProduct(t, install, sampleCode, "Pan", 4550, &stock, false)
	if _, err := m.store.Propose(t.Context(), sale.CustomerScreen, "pass", escanea.Order{
		InstallID: install, Lines: []escanea.Line{{Code: sampleCode, Qty: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	cartID := m.core.Proposals()[0].Metadata["cart_id"]
	receiver, err := sale.Receiver(m.db, slog.New(slog.DiscardHandler), "escanea", saletest.Secret, sale.Handlers{
		escanea.PaymentClosedOutside: escanea.RecordClosedOutside,
	})
	if err != nil {
		t.Fatal(err)
	}
	closed := sale.Payment{InstallID: install, PaymentID: uuid.New(), PaidAt: time.Now().UTC(), Metadata: map[string]string{"cart_id": cartID}}
	for _, eventID := range []string{"evt_closed", "evt_closed_retry"} {
		if status := saletest.SendEvent(t, receiver, eventID, escanea.PaymentClosedOutside, closed); status != http.StatusNoContent {
			t.Fatalf("evento %s: %d", eventID, status)
		}
	}

	var closedAt, paidAt *time.Time
	var gotStock, payments int
	if err := m.db.QueryRow(t.Context(), `SELECT closed_outside_at, paid_at FROM carts WHERE id = $1`, cartID).Scan(&closedAt, &paidAt); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `SELECT stock FROM products WHERE install_id = $1 AND code = $2`, install, sampleCode).Scan(&gotStock); err != nil {
		t.Fatal(err)
	}
	if err := m.db.QueryRow(t.Context(), `SELECT count(*) FROM payments`).Scan(&payments); err != nil {
		t.Fatal(err)
	}
	if closedAt == nil || paidAt != nil || gotStock != 3 || payments != 0 {
		t.Errorf("closed=%v paid=%v stock=%d payments=%d", closedAt, paidAt, gotStock, payments)
	}
}

func TestPaidAfterClosedOutsideTakesStockOnce(t *testing.T) {
	m := newModule(t)
	install := uuid.New()
	stock := 5
	m.addProduct(t, install, sampleCode, "Pan", 4550, &stock, false)
	if _, err := m.store.Propose(t.Context(), sale.CustomerScreen, "pass", escanea.Order{
		InstallID: install, Lines: []escanea.Line{{Code: sampleCode, Qty: 2}},
	}); err != nil {
		t.Fatal(err)
	}
	cartID := m.core.Proposals()[0].Metadata["cart_id"]
	receiver, err := sale.Receiver(m.db, slog.New(slog.DiscardHandler), "escanea", saletest.Secret, sale.Handlers{
		escanea.PaymentClosedOutside: escanea.RecordClosedOutside,
		sale.PaymentPaid:             escanea.RecordPayment,
	})
	if err != nil {
		t.Fatal(err)
	}
	event := sale.Payment{InstallID: install, PaymentID: uuid.New(), PaidAt: time.Now().UTC(), Metadata: map[string]string{"cart_id": cartID}}
	if status := saletest.SendEvent(t, receiver, "evt_closed", escanea.PaymentClosedOutside, event); status != http.StatusNoContent {
		t.Fatalf("cerrado fuera: %d", status)
	}
	event.PaymentID = uuid.New()
	if status := saletest.SendEvent(t, receiver, "evt_paid", sale.PaymentPaid, event); status != http.StatusNoContent {
		t.Fatalf("pagado: %d", status)
	}

	var gotStock int
	if err := m.db.QueryRow(t.Context(), `SELECT stock FROM products WHERE install_id = $1 AND code = $2`, install, sampleCode).Scan(&gotStock); err != nil {
		t.Fatal(err)
	}
	if gotStock != 3 {
		t.Errorf("stock=%d, want 3", gotStock)
	}
}
