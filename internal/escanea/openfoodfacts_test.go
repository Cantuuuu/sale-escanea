package escanea

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testUserAgent = "sale-escanea/1.0 (https://github.com/crucerlabs/sale-escanea)"

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.NRGBA{R: 20, G: 40, B: 60, A: 255})
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestOpenFoodFactsLookupMapsFieldsAndLimitsName(t *testing.T) {
	const productName = "Pan de molde blanco de harina de trigo"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/product/7501000111206.json" {
			t.Errorf("ruta inesperada: %s", r.URL.Path)
		}
		if r.URL.Query().Get("fields") != "code,product_name,product_name_es,brands,quantity,image_front_small_url" {
			t.Errorf("fields inesperados: %s", r.URL.Query().Get("fields"))
		}
		if r.Header.Get("User-Agent") != testUserAgent {
			t.Errorf("User-Agent inesperado: %q", r.Header.Get("User-Agent"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": 1,
			"product": map[string]string{
				"product_name_es":       " " + productName + " ",
				"product_name":          "Fallback",
				"brands":                "Bimbo, otra marca",
				"quantity":              "620g",
				"image_front_small_url": "https://images.openfoodfacts.org/images/products/7501000111206/front.200.jpg",
			},
		})
	}))
	defer server.Close()

	off := &OpenFoodFacts{BaseURL: server.URL, HTTP: server.Client(), UserAgent: testUserAgent}
	got, err := off.Lookup(context.Background(), "7501000111206")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != productName || got.Brand != "Bimbo" || got.Quantity != "620g" || !strings.HasPrefix(got.ImageURL, "https://images.openfoodfacts.org/") {
		t.Fatalf("sugerencia inesperada: %+v", got)
	}
	if len([]rune(got.Name)) > 40 {
		t.Fatalf("nombre excede 40 runas: %q", got.Name)
	}
}

func TestOpenFoodFactsLookupAddsQuantityAndCutsAtSpace(t *testing.T) {
	longName := strings.Repeat("a", 21) + " " + strings.Repeat("b", 25)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := "Pan"
		quantity := "620g"
		if strings.HasSuffix(r.URL.Path, "/long.json") {
			name, quantity = longName, ""
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": 1,
			"product": map[string]string{
				"product_name": name,
				"quantity":     quantity,
				"brands":       "  Marca Uno , Marca Dos",
			},
		})
	}))
	defer server.Close()

	off := &OpenFoodFacts{BaseURL: server.URL, HTTP: server.Client(), UserAgent: testUserAgent}
	got, err := off.Lookup(context.Background(), "short")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Pan 620g" || got.Brand != "Marca Uno" {
		t.Fatalf("sugerencia inesperada: %+v", got)
	}
	got, err = off.Lookup(context.Background(), "long")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != strings.Repeat("a", 21) {
		t.Fatalf("nombre no se cortó en el último espacio: %q", got.Name)
	}
}

func TestOpenFoodFactsLookupDoesNotUseQuantityAsName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": 1,
			"product": map[string]string{
				"quantity": "620g",
			},
		})
	}))
	defer server.Close()

	off := &OpenFoodFacts{BaseURL: server.URL, HTTP: server.Client(), UserAgent: testUserAgent}
	got, err := off.Lookup(context.Background(), "quantity-only")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "" || got.Quantity != "620g" {
		t.Fatalf("sugerencia inesperada: %+v", got)
	}
}

func TestTrimProductNameCutsAtSpaceAfterRuneTwenty(t *testing.T) {
	name := strings.Repeat("a", 20) + " " + strings.Repeat("b", 30)
	if got, want := trimProductName(name), strings.Repeat("a", 20); got != want {
		t.Fatalf("nombre cortado = %q, quería %q", got, want)
	}
}

func TestOpenFoodFactsLookupUsesSpanishNameAndNotFoundStatuses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/product/spanish.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": 1,
				"product": map[string]string{
					"product_name_es": " Nombre español ",
					"product_name":    "English name",
				},
			})
		case "/api/v2/product/missing.json":
			w.WriteHeader(http.StatusNotFound)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"status": 0})
		}
	}))
	defer server.Close()
	off := &OpenFoodFacts{BaseURL: server.URL, HTTP: server.Client(), UserAgent: testUserAgent}

	got, err := off.Lookup(context.Background(), "spanish")
	if err != nil || got.Name != "Nombre español" {
		t.Fatalf("nombre español: %+v, %v", got, err)
	}
	for _, code := range []string{"missing", "unknown"} {
		if _, err := off.Lookup(context.Background(), code); !errors.Is(err, ErrNotFound) {
			t.Errorf("Lookup(%q) err = %v, quería ErrNotFound", code, err)
		}
	}
}

func TestOpenFoodFactsLookupTimesOutAndLimitsBody(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(250 * time.Millisecond):
				_, _ = io.WriteString(w, `{"status":1}`)
			case <-r.Context().Done():
			}
		}))
		defer server.Close()
		off := &OpenFoodFacts{BaseURL: server.URL, HTTP: server.Client(), UserAgent: testUserAgent}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		start := time.Now()
		if _, err := off.Lookup(ctx, "slow"); err == nil {
			t.Fatal("Lookup no respetó el timeout")
		}
		if time.Since(start) > 200*time.Millisecond {
			t.Fatal("Lookup tardó demasiado en cancelar")
		}
	})

	t.Run("64 KB", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"status":1,"padding":"`+strings.Repeat("x", 64*1024)+`"}`)
		}))
		defer server.Close()
		off := &OpenFoodFacts{BaseURL: server.URL, HTTP: server.Client(), UserAgent: testUserAgent}
		if _, err := off.Lookup(context.Background(), "large"); err == nil {
			t.Fatal("Lookup aceptó más de 64 KB")
		}
	})
}

func TestOpenFoodFactsImageValidatesURLAndContent(t *testing.T) {
	pngBytes := testPNG(t)

	t.Run("acepta PNG", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("User-Agent") != defaultOFFUserAgent {
				t.Errorf("User-Agent inesperado: %q", r.Header.Get("User-Agent"))
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		}))
		defer server.Close()
		off := testImageClient(server)
		got, contentType, err := off.Image(context.Background(), server.URL+"/photo.png")
		if err != nil || contentType != "image/png" || string(got) != string(pngBytes) {
			t.Fatalf("Image = %d bytes, %q, %v", len(got), contentType, err)
		}
	})

	for name, rawURL := range map[string]string{
		"otro host": "https://example.com/photo.jpg",
		"http":      "http://images.openfoodfacts.org/photo.jpg",
		"puerto":    "https://images.openfoodfacts.org:443/photo.jpg",
		"user info": "https://user:pass@images.openfoodfacts.org/photo.jpg",
	} {
		t.Run(name, func(t *testing.T) {
			off := &OpenFoodFacts{ImageHost: "images.openfoodfacts.org", HTTP: &http.Client{Timeout: time.Second}}
			if _, _, err := off.Image(context.Background(), rawURL); err == nil {
				t.Fatalf("Image aceptó %q", rawURL)
			}
		})
	}

	t.Run("timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(250 * time.Millisecond):
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(pngBytes)
			case <-r.Context().Done():
			}
		}))
		defer server.Close()
		off := testImageClient(server)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		start := time.Now()
		if _, _, err := off.Image(ctx, server.URL+"/photo.png"); err == nil {
			t.Fatal("Image no respetó el timeout")
		}
		if time.Since(start) > 200*time.Millisecond {
			t.Fatal("Image tardó demasiado en cancelar")
		}
	})

	t.Run("redirect a otro host", func(t *testing.T) {
		targetCalled := false
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			targetCalled = true
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		}))
		defer target.Close()
		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/photo.png", http.StatusFound)
		}))
		defer source.Close()
		off := testImageClient(source)
		if _, _, err := off.Image(context.Background(), source.URL+"/photo.png"); err == nil {
			t.Fatal("Image siguió un redirect a otro host")
		}
		if targetCalled {
			t.Fatal("Image hizo la solicitud al host del redirect")
		}
	})

	for name, response := range map[string]struct {
		contentType string
		body        []byte
	}{
		"tipo incorrecto":     {"text/plain", pngBytes},
		"html declarado jpeg": {"image/jpeg", []byte("<html>no es una foto</html>")},
		"más de 200 KB":       {"image/png", append(append([]byte(nil), pngBytes...), make([]byte, 200*1024+1-len(pngBytes))...)},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", response.contentType)
				_, _ = w.Write(response.body)
			}))
			defer server.Close()
			off := testImageClient(server)
			if _, _, err := off.Image(context.Background(), server.URL+"/photo"); err == nil {
				t.Fatalf("Image aceptó la respuesta %q", name)
			}
		})
	}
}

func TestOpenFoodFactsImageAcceptsJPEGAndWebP(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, img, nil); err != nil {
		t.Fatal(err)
	}
	for name, response := range map[string]struct {
		contentType string
		body        []byte
	}{
		"JPEG": {"image/jpeg", jpegData.Bytes()},
		"WebP": {"image/webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 ")},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", response.contentType)
				_, _ = w.Write(response.body)
			}))
			defer server.Close()
			off := testImageClient(server)
			got, contentType, err := off.Image(context.Background(), server.URL+"/photo")
			if err != nil || contentType != response.contentType || !bytes.Equal(got, response.body) {
				t.Fatalf("Image = %d bytes, %q, %v", len(got), contentType, err)
			}
		})
	}
}

func testImageClient(server *httptest.Server) *OpenFoodFacts {
	return &OpenFoodFacts{
		ImageHost:       strings.TrimPrefix(server.URL, "http://"),
		HTTP:            server.Client(),
		testImageScheme: "http",
	}
}
