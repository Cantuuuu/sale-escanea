package sale_test

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"modulo/kit/sale"
	"modulo/kit/saletest"
)

func TestSoloSeEnsenaLoQueLaPersonaPuedeCorregir(t *testing.T) {
	var status int
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sale.Reply(w, status, map[string]any{"error": map[string]string{"code": "x", "message": "texto"}})
	}))
	defer core.Close()
	client, err := sale.NewClient(core.URL, "ejemplo", saletest.Secret)
	if err != nil {
		t.Fatal(err)
	}
	for code, isForPeople := range map[int]bool{400: true, 409: true, 429: true, 401: false, 403: false, 500: false} {
		status = code
		_, err := client.Propose(t.Context(), sale.Proposal{AmountCents: 1})
		var rejected *sale.RejectedError
		if err == nil || errors.As(err, &rejected) != isForPeople {
			t.Errorf("%d: %v", code, err)
		}
	}
}

func TestElEjemploDelContratoTraeElQR(t *testing.T) {
	body, err := os.ReadFile("../contract/examples/payment.paid.json")
	if err != nil {
		t.Fatal(err)
	}
	var event struct{ Data sale.Payment }
	if err := json.Unmarshal(body, &event); err != nil {
		t.Fatal(err)
	}
	if event.Data.Point == nil || event.Data.Point.Name != "Mesa 4" || event.Data.Point.ID == uuid.Nil {
		t.Errorf("QR: %+v", event.Data.Point)
	}
}

func TestLaPropuestaDiceDeQuePantallaViene(t *testing.T) {
	var sent sale.Proposal
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &sent)
		sale.Reply(w, http.StatusCreated, map[string]string{"proposal_id": uuid.NewString()})
	}))
	defer core.Close()
	client, err := sale.NewClient(core.URL, "ejemplo", saletest.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.ProposeFrom(t.Context(), sale.TeamScreen, sale.Proposal{AmountCents: 1}); err != nil || sent.Screen != sale.TeamScreen {
		t.Errorf("propuso %+v: %v", sent, err)
	}
}

func TestElPaseDeOtraPantallaNoEsUnaSesionVencida(t *testing.T) {
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sale.Reply(w, http.StatusConflict, map[string]any{"error": map[string]string{"code": "wrong_screen", "message": "texto"}})
	}))
	defer core.Close()
	client, err := sale.NewClient(core.URL, "ejemplo", saletest.Secret)
	if err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	log := slog.New(slog.NewTextHandler(&logged, nil))

	_, err = client.ProposeFrom(t.Context(), sale.CustomerScreen, sale.Proposal{AmountCents: 1})
	var rejected *sale.RejectedError
	if !errors.Is(err, sale.ErrWrongScreen) || errors.As(err, &rejected) {
		t.Errorf("propuesta: %v", err)
	}
	w := httptest.NewRecorder()
	sale.ReplyProposal(w, log, "", err)
	checkLoud(t, "propuesta", w, &logged)

	w = httptest.NewRecorder()
	client.AsMerchant(log, func(http.ResponseWriter, *http.Request, sale.Merchant) {
		t.Error("abrió la configuración con el pase de otra pantalla")
	}).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/settings/percents", nil))
	checkLoud(t, "configuración", w, &logged)
}

// checkLoud espera que quien hace el módulo lo vea en sus logs y que a la persona no se le diga que su sesión venció.
func checkLoud(t *testing.T, name string, w *httptest.ResponseRecorder, logged *strings.Builder) {
	t.Helper()
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "venció") || !strings.Contains(logged.String(), "otra pantalla") {
		t.Errorf("%s: %d %s, log %q", name, w.Code, w.Body, logged)
	}
	logged.Reset()
}
