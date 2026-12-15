package escanea

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/kit/sale"
	"modulo/kit/saletest"
	"modulo/migrations"
)

const testOFFCode = "7501000111206"

type offRouteTestModule struct {
	db     *pgxpool.Pool
	core   *saletest.Core
	routes *http.ServeMux
}

func newOFFRouteTestModule(t *testing.T, off *OpenFoodFacts) *offRouteTestModule {
	t.Helper()
	db, core := saletest.DB(t, migrations.FS), saletest.NewCore(t)
	store := New(db, core.Client(t, "escanea"), sale.Origins{
		Customer: "https://sale.example",
		Team:     "https://cobros.example",
		Merchant: "https://negocio.example",
	}, off, slog.New(slog.DiscardHandler))
	routes := http.NewServeMux()
	store.Routes(routes)
	return &offRouteTestModule{db: db, core: core, routes: routes}
}

func (m *offRouteTestModule) request(method, path, body, pass string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if pass != "" {
		r.Header.Set("Authorization", "Bearer "+pass)
	}
	m.routes.ServeHTTP(w, r)
	return w
}

func (m *offRouteTestModule) signIn(installID uuid.UUID) {
	m.core.SignIn(&sale.Merchant{InstallID: installID})
}

func TestOpenFoodFactsLookupRequiresMerchantAndHidesImageURL(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": 1,
			"product": map[string]string{
				"product_name_es":       "Pan de molde blanco de harina de trigo",
				"brands":                "Bimbo, otra marca",
				"image_front_small_url": "https://images.openfoodfacts.org/products/front.jpg",
			},
		})
	}))
	defer api.Close()
	m := newOFFRouteTestModule(t, NewOpenFoodFacts(api.URL))

	if w := m.request(http.MethodGet, "/panel/lookup/"+testOFFCode, "", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("lookup sin pase: %d %s", w.Code, w.Body)
	}
	m.signIn(uuid.New())
	w := m.request(http.MethodGet, "/panel/lookup/"+testOFFCode, "", "merchant-pass")
	var response struct {
		Name     string `json:"name"`
		Brand    string `json:"brand"`
		HasPhoto bool   `json:"has_photo"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil {
		t.Fatalf("lookup: %d %s", w.Code, w.Body)
	}
	if response.Name != "Pan de molde blanco de harina de trigo" || response.Brand != "Bimbo" || !response.HasPhoto {
		t.Fatalf("respuesta inesperada: %+v", response)
	}
	if strings.Contains(w.Body.String(), "images.openfoodfacts.org") {
		t.Fatal("lookup expuso la URL externa de imagen")
	}
}

func TestOpenFoodFactsLookupErrors(t *testing.T) {
	t.Run("no encontrado", func(t *testing.T) {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 0})
		}))
		defer api.Close()
		m := newOFFRouteTestModule(t, NewOpenFoodFacts(api.URL))
		m.signIn(uuid.New())
		w := m.request(http.MethodGet, "/panel/lookup/"+testOFFCode, "", "merchant-pass")
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "Open Food Facts no conoce este código. Escribe el nombre.") {
			t.Fatalf("lookup desconocido: %d %s", w.Code, w.Body)
		}
	})

	t.Run("error externo", func(t *testing.T) {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "down", http.StatusBadGateway)
		}))
		defer api.Close()
		m := newOFFRouteTestModule(t, NewOpenFoodFacts(api.URL))
		m.signIn(uuid.New())
		w := m.request(http.MethodGet, "/panel/lookup/"+testOFFCode, "", "merchant-pass")
		if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "No pudimos consultar Open Food Facts. Escribe el nombre.") {
			t.Fatalf("lookup fallido: %d %s", w.Code, w.Body)
		}
	})

	t.Run("código inválido", func(t *testing.T) {
		m := newOFFRouteTestModule(t, NewOpenFoodFacts(""))
		m.signIn(uuid.New())
		w := m.request(http.MethodGet, "/panel/lookup/7501000111205", "", "merchant-pass")
		if w.Code != http.StatusBadRequest {
			t.Fatalf("código inválido: %d %s", w.Code, w.Body)
		}
	})
}

func TestSavePhotoServeRemoveAndScopeByInstall(t *testing.T) {
	photo := testPNG(t)
	imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(photo)
	}))
	defer imageServer.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": 1,
			"product": map[string]string{
				"product_name_es":       "Pan de molde blanco de harina de trigo",
				"image_front_small_url": imageServer.URL + "/front.png",
			},
		})
	}))
	defer api.Close()
	off := NewOpenFoodFacts(api.URL)
	off.ImageHost = strings.TrimPrefix(imageServer.URL, "http://")
	off.testImageScheme = "http"
	m := newOFFRouteTestModule(t, off)
	install := uuid.New()
	m.signIn(install)
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO products (install_id, code, name, price_cents)
		VALUES ($1, $2, $3, $4)`, install, testOFFCode, "Pan", 4550); err != nil {
		t.Fatal(err)
	}

	body := `{"name":"Pan guardado","price_cents":4550,"stock":null,"restricted":false,"photo":"openfoodfacts"}`
	w := m.request(http.MethodPut, "/panel/products/"+testOFFCode, body, "merchant-pass")
	if w.Code != http.StatusNoContent {
		t.Fatalf("guardar foto: %d %s", w.Code, w.Body)
	}
	var stored []byte
	var storedType, source string
	var updatedAt time.Time
	if err := m.db.QueryRow(t.Context(), `
		SELECT photo, photo_type, photo_source, photo_updated_at
		FROM products WHERE install_id = $1 AND code = $2`, install, testOFFCode).
		Scan(&stored, &storedType, &source, &updatedAt); err != nil {
		t.Fatal(err)
	}
	if string(stored) != string(photo) || storedType != "image/png" ||
		source != "https://world.openfoodfacts.org/product/"+testOFFCode || updatedAt.IsZero() {
		t.Fatalf("foto almacenada: bytes=%d type=%q source=%q updated=%v", len(stored), storedType, source, updatedAt)
	}

	w = m.request(http.MethodPut, "/panel/products/"+testOFFCode,
		`{"name":"Pan actualizado","price_cents":4999,"stock":null,"restricted":false}`,
		"merchant-pass")
	if w.Code != http.StatusNoContent {
		t.Fatalf("guardar sin cambiar foto: %d %s", w.Code, w.Body)
	}
	var preserved []byte
	var preservedType, preservedSource string
	var preservedAt time.Time
	if err := m.db.QueryRow(t.Context(), `
		SELECT photo, photo_type, photo_source, photo_updated_at
		FROM products WHERE install_id = $1 AND code = $2`, install, testOFFCode).
		Scan(&preserved, &preservedType, &preservedSource, &preservedAt); err != nil {
		t.Fatal(err)
	}
	if string(preserved) != string(photo) || preservedType != storedType ||
		preservedSource != source || !preservedAt.Equal(updatedAt) {
		t.Fatal("guardar el producto sin photo reemplazó la foto existente")
	}

	photoPath := fmt.Sprintf("/photos/%s?install_id=%s&v=%d", testOFFCode, install, updatedAt.Unix())
	w = m.request(http.MethodGet, photoPath, "", "")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" ||
		w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		w.Header().Get("Cache-Control") != "public, max-age=86400, immutable" ||
		w.Header().Get("Content-Security-Policy") != "default-src 'none'" ||
		string(w.Body.Bytes()) != string(photo) {
		t.Fatalf("GET foto: %d headers=%v body=%d", w.Code, w.Header(), w.Body.Len())
	}
	otherInstallPath := fmt.Sprintf("/photos/%s?install_id=%s", testOFFCode, uuid.New())
	if w = m.request(http.MethodGet, otherInstallPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("foto desde otra instalación: %d %s", w.Code, w.Body)
	}

	w = m.request(http.MethodPut, "/panel/products/"+testOFFCode,
		`{"name":"Pan guardado","price_cents":4550,"stock":null,"restricted":false,"photo":"remove"}`,
		"merchant-pass")
	if w.Code != http.StatusNoContent {
		t.Fatalf("quitar foto: %d %s", w.Code, w.Body)
	}
	var photoIsNull, typeIsNull, sourceIsNull, dateIsNull bool
	if err := m.db.QueryRow(t.Context(), `
		SELECT photo IS NULL, photo_type IS NULL, photo_source IS NULL, photo_updated_at IS NULL
		FROM products WHERE install_id = $1 AND code = $2`, install, testOFFCode).
		Scan(&photoIsNull, &typeIsNull, &sourceIsNull, &dateIsNull); err != nil {
		t.Fatal(err)
	}
	if !photoIsNull || !typeIsNull || !sourceIsNull || !dateIsNull {
		t.Fatal("quitar foto no limpió todos sus campos")
	}
	if w = m.request(http.MethodGet, photoPath, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("foto quitada: %d %s", w.Code, w.Body)
	}
}

func TestProductPhotoConstraintRejectsIncompleteOrUnsupportedMetadata(t *testing.T) {
	m := newOFFRouteTestModule(t, nil)
	photo := testPNG(t)
	for name, photoType := range map[string]any{
		"falta tipo":       nil,
		"tipo no admitido": "image/gif",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := m.db.Exec(t.Context(), `
				INSERT INTO products (install_id, code, name, price_cents, photo, photo_type, photo_source, photo_updated_at)
				VALUES ($1, $2, 'Pan', 4550, $3, $4, 'fuente', $5)`,
				uuid.New(), testOFFCode, photo, photoType, time.Now())
			if err == nil {
				t.Fatal("la base aceptó metadatos incompletos o un tipo no admitido")
			}
		})
	}
}

func TestPhotoFailureLeavesProductUnchanged(t *testing.T) {
	t.Run("lookup", func(t *testing.T) {
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 0})
		}))
		defer api.Close()
		m := newOFFRouteTestModule(t, NewOpenFoodFacts(api.URL))
		install := uuid.New()
		m.signIn(install)
		_, err := m.db.Exec(t.Context(), `
			INSERT INTO products (install_id, code, name, price_cents)
			VALUES ($1, $2, 'Original', 1234)`, install, testOFFCode)
		if err != nil {
			t.Fatal(err)
		}
		w := m.request(http.MethodPut, "/panel/products/"+testOFFCode,
			`{"name":"Changed","price_cents":9999,"photo":"openfoodfacts"}`, "merchant-pass")
		if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "No pudimos traer la foto. Guarda sin foto o intenta otra vez.") {
			t.Fatalf("PUT fallido: %d %s", w.Code, w.Body)
		}
		assertOriginalProduct(t, m, install)
	})

	t.Run("descarga", func(t *testing.T) {
		imageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("<html>no es una foto</html>"))
		}))
		defer imageServer.Close()
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":  1,
				"product": map[string]string{"image_front_small_url": imageServer.URL + "/photo.jpg"},
			})
		}))
		defer api.Close()
		off := NewOpenFoodFacts(api.URL)
		off.ImageHost = strings.TrimPrefix(imageServer.URL, "http://")
		off.testImageScheme = "http"
		m := newOFFRouteTestModule(t, off)
		install := uuid.New()
		m.signIn(install)
		if _, err := m.db.Exec(t.Context(), `
			INSERT INTO products (install_id, code, name, price_cents)
			VALUES ($1, $2, 'Original', 1234)`, install, testOFFCode); err != nil {
			t.Fatal(err)
		}
		w := m.request(http.MethodPut, "/panel/products/"+testOFFCode,
			`{"name":"Changed","price_cents":9999,"photo":"openfoodfacts"}`, "merchant-pass")
		if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "No pudimos traer la foto. Guarda sin foto o intenta otra vez.") {
			t.Fatalf("PUT fallido: %d %s", w.Code, w.Body)
		}
		assertOriginalProduct(t, m, install)
	})
}

func TestCatalogAndQuoteJSONExposeVersionButNeverPhotoBytes(t *testing.T) {
	m := newOFFRouteTestModule(t, NewOpenFoodFacts(""))
	install := uuid.New()
	m.core.SignInTeam(&sale.Team{InstallID: install})
	m.signIn(install)
	secretPhoto := []byte("private-photo-content")
	source := "https://world.openfoodfacts.org/product/" + testOFFCode
	if _, err := m.db.Exec(t.Context(), `
		INSERT INTO products (install_id, code, name, price_cents, photo, photo_type, photo_source, photo_updated_at)
		VALUES ($1, $2, 'Pan', 4550, $3, 'image/png', $4, $5)`,
		install, testOFFCode, secretPhoto, source, time.Unix(12345, 0)); err != nil {
		t.Fatal(err)
	}

	productPath := fmt.Sprintf("/products/%s?install_id=%s", testOFFCode, install)
	w := m.request(http.MethodGet, productPath, "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"photo_version":12345`) ||
		strings.Contains(w.Body.String(), "photo_source") || containsPhoto(w.Body.String(), secretPhoto) {
		t.Fatalf("producto público expuso datos: %d %s", w.Code, w.Body)
	}

	quoteBody := fmt.Sprintf(`{"install_id":%q,"lines":[{"code":%q,"qty":1}]}`, install, testOFFCode)
	w = m.request(http.MethodPost, "/team/quote", quoteBody, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"photo_version":12345`) ||
		strings.Contains(w.Body.String(), "photo_source") || containsPhoto(w.Body.String(), secretPhoto) {
		t.Fatalf("cotización expuso datos: %d %s", w.Code, w.Body)
	}

	w = m.request(http.MethodGet, "/panel/products", "", "merchant-pass")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), source) || containsPhoto(w.Body.String(), secretPhoto) {
		t.Fatalf("catálogo merchant incorrecto: %d %s", w.Code, w.Body)
	}
}

func assertOriginalProduct(t *testing.T, m *offRouteTestModule, install uuid.UUID) {
	t.Helper()
	var name string
	var price int64
	var photo []byte
	if err := m.db.QueryRow(t.Context(), `
		SELECT name, price_cents, photo FROM products WHERE install_id = $1 AND code = $2`,
		install, testOFFCode).Scan(&name, &price, &photo); err != nil {
		t.Fatal(err)
	}
	if name != "Original" || price != 1234 || photo != nil {
		t.Fatalf("el producto cambió pese al error: %q %d foto=%d", name, price, len(photo))
	}
}

func containsPhoto(body string, photo []byte) bool {
	return strings.Contains(body, string(photo)) || strings.Contains(body, base64.StdEncoding.EncodeToString(photo))
}
