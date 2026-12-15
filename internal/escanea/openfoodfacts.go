package escanea

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	defaultOFFBaseURL   = "https://world.openfoodfacts.org"
	defaultOFFImageHost = "images.openfoodfacts.org"
	defaultOFFUserAgent = "sale-escanea/1.0 (https://github.com/crucerlabs/sale-escanea)"
	offLookupTimeout    = 3 * time.Second
	offImageTimeout     = 15 * time.Second
	offLookupMaxBytes   = 64 * 1024
	offImageMaxBytes    = 200 * 1024
)

var ErrNotFound = errors.New("Open Food Facts product not found")

type OpenFoodFacts struct {
	BaseURL         string
	ImageHost       string
	HTTP            *http.Client
	UserAgent       string
	testImageScheme string
}

type Suggestion struct {
	Name     string
	Brand    string
	Quantity string
	ImageURL string
}

func NewOpenFoodFacts(baseURL string) *OpenFoodFacts {
	if baseURL == "" {
		baseURL = defaultOFFBaseURL
	}
	return &OpenFoodFacts{
		BaseURL:   strings.TrimRight(baseURL, "/"),
		ImageHost: defaultOFFImageHost,
		HTTP:      &http.Client{Timeout: offImageTimeout},
		UserAgent: defaultOFFUserAgent,
	}
}

func (o *OpenFoodFacts) Lookup(ctx context.Context, code string) (Suggestion, error) {
	ctx, cancel := context.WithTimeout(ctx, offLookupTimeout)
	defer cancel()

	baseURL := o.BaseURL
	if baseURL == "" {
		baseURL = defaultOFFBaseURL
	}
	endpoint, err := url.Parse(strings.TrimRight(baseURL, "/") + "/api/v2/product/" + url.PathEscape(code) + ".json")
	if err != nil {
		return Suggestion{}, fmt.Errorf("construir solicitud de Open Food Facts: %w", err)
	}
	query := endpoint.Query()
	query.Set("fields", "code,product_name,product_name_es,brands,quantity,image_front_small_url")
	endpoint.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return Suggestion{}, fmt.Errorf("construir solicitud de Open Food Facts: %w", err)
	}
	userAgent := o.UserAgent
	if userAgent == "" {
		userAgent = defaultOFFUserAgent
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := o.httpClient().Do(req)
	if err != nil {
		return Suggestion{}, fmt.Errorf("consultar Open Food Facts: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Suggestion{}, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return Suggestion{}, fmt.Errorf("consultar Open Food Facts: HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, offLookupMaxBytes+1))
	if err != nil {
		return Suggestion{}, fmt.Errorf("leer respuesta de Open Food Facts: %w", err)
	}
	if len(body) > offLookupMaxBytes {
		return Suggestion{}, errors.New("respuesta de Open Food Facts demasiado grande")
	}
	var response struct {
		Status  int `json:"status"`
		Product struct {
			ProductNameES string `json:"product_name_es"`
			ProductName   string `json:"product_name"`
			Brands        string `json:"brands"`
			Quantity      string `json:"quantity"`
			ImageURL      string `json:"image_front_small_url"`
		} `json:"product"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return Suggestion{}, fmt.Errorf("leer respuesta de Open Food Facts: %w", err)
	}
	if response.Status != 1 {
		return Suggestion{}, ErrNotFound
	}

	name := strings.TrimSpace(response.Product.ProductNameES)
	if name == "" {
		name = strings.TrimSpace(response.Product.ProductName)
	}
	quantity := strings.TrimSpace(response.Product.Quantity)
	if name != "" && quantity != "" && utf8.RuneCountInString(name+" "+quantity) <= 40 {
		name += " " + quantity
	}
	name = trimProductName(name)
	brand := strings.TrimSpace(strings.Split(response.Product.Brands, ",")[0])

	return Suggestion{
		Name:     name,
		Brand:    brand,
		Quantity: quantity,
		ImageURL: strings.TrimSpace(response.Product.ImageURL),
	}, nil
}

func trimProductName(value string) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= 40 {
		return string(runes)
	}
	runes = runes[:40]
	for i := len(runes) - 1; i >= 20; i-- {
		if runes[i] == ' ' {
			return strings.TrimSpace(string(runes[:i]))
		}
	}
	return strings.TrimSpace(string(runes))
}

func (o *OpenFoodFacts) Image(ctx context.Context, rawURL string) ([]byte, string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil || !o.validImageURL(parsed) {
		return nil, "", errors.New("dirección de imagen de Open Food Facts no permitida")
	}

	ctx, cancel := context.WithTimeout(ctx, offImageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("construir solicitud de imagen: %w", err)
	}
	userAgent := o.UserAgent
	if userAgent == "" {
		userAgent = defaultOFFUserAgent
	}
	req.Header.Set("User-Agent", userAgent)
	client := *o.httpClient()
	previousCheckRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !o.validImageURL(req.URL) {
			return errors.New("redirección de imagen a otro host")
		}
		if previousCheckRedirect != nil {
			return previousCheckRedirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("demasiadas redirecciones de imagen")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("descargar imagen de Open Food Facts: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("descargar imagen de Open Food Facts: HTTP %d", resp.StatusCode)
	}

	contentType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || !allowedImageType(contentType) {
		return nil, "", errors.New("tipo de imagen de Open Food Facts no permitido")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, offImageMaxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("leer imagen de Open Food Facts: %w", err)
	}
	if len(body) > offImageMaxBytes {
		return nil, "", errors.New("imagen de Open Food Facts demasiado grande")
	}
	if detected := http.DetectContentType(body); detected != contentType {
		return nil, "", errors.New("el contenido no coincide con el tipo de imagen")
	}
	return body, contentType, nil
}

func (o *OpenFoodFacts) validImageURL(parsed *url.URL) bool {
	if parsed == nil || parsed.User != nil || parsed.Opaque != "" {
		return false
	}
	host := o.ImageHost
	if host == "" {
		host = defaultOFFImageHost
	}
	scheme := "https"
	if o.testImageScheme != "" {
		scheme = o.testImageScheme
	}
	if parsed.Scheme != scheme || !strings.EqualFold(parsed.Host, host) {
		return false
	}
	return o.testImageScheme != "" || parsed.Port() == ""
}

func allowedImageType(contentType string) bool {
	switch contentType {
	case "image/jpeg", "image/png", "image/webp":
		return true
	default:
		return false
	}
}

func (o *OpenFoodFacts) httpClient() *http.Client {
	if o.HTTP != nil {
		return o.HTTP
	}
	return &http.Client{Timeout: offImageTimeout}
}
