package escanea

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/big"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/kit/sale"
)

const folioAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

var ErrInvalidCode = errors.New("el código de barras no es válido")

type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

type Service struct {
	db      *pgxpool.Pool
	sale    *sale.Client
	origins sale.Origins
	log     *slog.Logger
}

func New(db *pgxpool.Pool, client *sale.Client, origins sale.Origins, log *slog.Logger) *Service {
	return &Service{db: db, sale: client, origins: origins, log: log}
}

type Line struct {
	Code string `json:"code"`
	Qty  int    `json:"qty"`
}

type Order struct {
	InstallID uuid.UUID `json:"install_id"`
	CartID    uuid.UUID `json:"cart_id"`
	Lines     []Line    `json:"lines"`
}

type cartLine struct {
	Code      string
	Name      string
	UnitCents int64
	Qty       int
}

type product struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	PriceCents int64  `json:"price_cents"`
	Stock      *int   `json:"stock"`
	Restricted bool   `json:"restricted"`
}

func NormalizeCode(value string) (string, error) {
	code := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, value)
	switch len(code) {
	case 8, 12, 13, 14:
	default:
		return "", ErrInvalidCode
	}
	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return "", ErrInvalidCode
		}
	}
	if len(code) == 12 {
		code = "0" + code
	}
	if !hasGS1CheckDigit(code) {
		return "", ErrInvalidCode
	}
	if len(code) == 14 && code[0] == '0' {
		code = code[1:]
	}
	return code, nil
}

func hasGS1CheckDigit(code string) bool {
	sum := 0
	weight := 3
	for i := len(code) - 2; i >= 0; i-- {
		sum += int(code[i]-'0') * weight
		if weight == 3 {
			weight = 1
		} else {
			weight = 3
		}
	}
	return (10-sum%10)%10 == int(code[len(code)-1]-'0')
}

func (s *Service) Propose(ctx context.Context, screen sale.Screen, pass string, order Order) (string, error) {
	lines, subtotal, itemCount, err := s.prepareOrder(ctx, screen, order)
	if err != nil {
		return "", err
	}

	if order.CartID == uuid.Nil {
		order.CartID = uuid.New()
	}
	var cartExists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM carts WHERE id = $1)`, order.CartID).Scan(&cartExists); err != nil {
		return "", fmt.Errorf("revisar carrito existente: %w", err)
	}
	if cartExists {
		return "", invalid("Este carrito ya se envió. Vuelve a intentarlo.")
	}

	folio, err := nextFolio(ctx, s.db, order.InstallID)
	if err != nil {
		return "", err
	}
	cartID := order.CartID
	proposalID, err := s.sale.ProposeFrom(ctx, screen, sale.Proposal{
		SessionToken: pass,
		InstallID:    order.InstallID,
		AmountCents:  subtotal,
		Concept:      fmt.Sprintf("Escanea %s · %d art.", folio, itemCount),
		Metadata:     map[string]string{"cart_id": cartID.String()},
	})
	if err != nil {
		return "", err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO carts (id, install_id, folio, screen, subtotal_cents, total_cents)
			VALUES ($1, $2, $3, $4, $5, $5)`, cartID, order.InstallID, folio, screen, subtotal)
		if err != nil {
			return fmt.Errorf("guardar carrito: %w", err)
		}
		for _, line := range lines {
			if _, err := tx.Exec(ctx, `
				INSERT INTO cart_lines (cart_id, install_id, code, name, unit_cents, qty)
				VALUES ($1, $2, $3, $4, $5, $6)`, cartID, order.InstallID, line.Code, line.Name, line.UnitCents, line.Qty); err != nil {
				return fmt.Errorf("guardar productos del carrito: %w", err)
			}
		}
		return nil
	})
	return proposalID, err
}

func (s *Service) prepareOrder(ctx context.Context, screen sale.Screen, order Order) ([]cartLine, int64, int, error) {
	if screen != sale.CustomerScreen && screen != sale.TeamScreen {
		return nil, 0, 0, errors.New("pantalla de propuesta no válida")
	}
	if order.InstallID == uuid.Nil {
		return nil, 0, 0, invalid("No pudimos identificar esta tienda.")
	}
	if len(order.Lines) < 1 || len(order.Lines) > 50 {
		return nil, 0, 0, invalid("Agrega de 1 a 50 productos.")
	}

	quantities := make(map[string]int, len(order.Lines))
	codes := make([]string, 0, len(order.Lines))
	for _, line := range order.Lines {
		code, err := NormalizeCode(line.Code)
		if err != nil {
			return nil, 0, 0, invalid("El código de barras no es válido.")
		}
		if line.Qty < 1 || line.Qty > 99 {
			return nil, 0, 0, invalid("La cantidad debe ser de 1 a 99.")
		}
		if _, exists := quantities[code]; !exists {
			codes = append(codes, code)
		}
		quantities[code] += line.Qty
		if quantities[code] > 99 {
			return nil, 0, 0, invalid("La cantidad de cada producto no puede pasar de 99.")
		}
	}

	products, err := s.findProducts(ctx, order.InstallID, codes)
	if err != nil {
		return nil, 0, 0, err
	}
	lines := make([]cartLine, 0, len(codes))
	var subtotal int64
	itemCount := 0
	for _, code := range codes {
		p, ok := products[code]
		if !ok {
			return nil, 0, 0, invalid(fmt.Sprintf("No encontramos el código %s. Pásalo en caja.", code))
		}
		if screen == sale.CustomerScreen && p.Restricted {
			return nil, 0, 0, invalid(fmt.Sprintf("%s se paga en caja.", p.Name))
		}
		qty := quantities[code]
		if p.PriceCents > math.MaxInt64/int64(qty) {
			return nil, 0, 0, invalid("El total de este pedido es demasiado alto.")
		}
		lineTotal := p.PriceCents * int64(qty)
		if subtotal > math.MaxInt64-lineTotal {
			return nil, 0, 0, invalid("El total de este pedido es demasiado alto.")
		}
		subtotal += lineTotal
		itemCount += qty
		lines = append(lines, cartLine{Code: code, Name: p.Name, UnitCents: p.PriceCents, Qty: qty})
	}
	return lines, subtotal, itemCount, nil
}

func (s *Service) findProducts(ctx context.Context, installID uuid.UUID, codes []string) (map[string]product, error) {
	rows, err := s.db.Query(ctx, `
		SELECT code, name, price_cents, stock, restricted
		FROM products WHERE install_id = $1 AND code = ANY($2)`, installID, codes)
	if err != nil {
		return nil, fmt.Errorf("buscar productos: %w", err)
	}
	defer rows.Close()

	found := make(map[string]product, len(codes))
	for rows.Next() {
		var p product
		var stock pgtype.Int4
		if err := rows.Scan(&p.Code, &p.Name, &p.PriceCents, &stock, &p.Restricted); err != nil {
			return nil, fmt.Errorf("leer productos: %w", err)
		}
		if stock.Valid {
			value := int(stock.Int32)
			p.Stock = &value
		}
		found[p.Code] = p
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("leer productos: %w", err)
	}
	return found, nil
}

func nextFolio(ctx context.Context, db *pgxpool.Pool, installID uuid.UUID) (string, error) {
	for range 10 {
		folio, err := newFolio()
		if err != nil {
			return "", fmt.Errorf("generar folio: %w", err)
		}
		var exists bool
		if err := db.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM carts
				WHERE install_id = $1 AND folio = $2
					AND created_at > clock_timestamp() - interval '24 hours'
			)`, installID, folio).Scan(&exists); err != nil {
			return "", fmt.Errorf("revisar folio: %w", err)
		}
		if !exists {
			return folio, nil
		}
	}
	return "", errors.New("no se pudo generar un folio único")
}

func newFolio() (string, error) {
	var folio strings.Builder
	folio.Grow(4)
	for range 4 {
		value, err := rand.Int(rand.Reader, big.NewInt(int64(len(folioAlphabet))))
		if err != nil {
			return "", err
		}
		folio.WriteByte(folioAlphabet[value.Int64()])
	}
	return folio.String(), nil
}

func invalid(message string) error {
	return &ValidationError{Message: message}
}

func MarkPaid(ctx context.Context, tx pgx.Tx, paid sale.Payment) error {
	cartID, err := uuid.Parse(paid.Metadata["cart_id"])
	if err != nil || cartID == uuid.Nil {
		return nil
	}
	var pointID any
	var pointName any
	if paid.Point != nil {
		pointID, pointName = paid.Point.ID, paid.Point.Name
	}
	tag, err := tx.Exec(ctx, `
		UPDATE carts
		SET payment_id = $3, paid_at = $4, point_id = $5, point_name = $6
		WHERE id = $1 AND install_id = $2 AND payment_id IS NULL AND paid_at IS NULL`,
		cartID, paid.InstallID, paid.PaymentID, paid.PaidAt, pointID, pointName)
	if err != nil {
		return fmt.Errorf("marcar carrito pagado: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE products p SET stock = p.stock - l.qty
		FROM cart_lines l
		WHERE l.cart_id = $1 AND l.install_id = $2
			AND p.install_id = $2 AND p.code = l.code AND p.stock IS NOT NULL`,
		cartID, paid.InstallID); err != nil {
		return fmt.Errorf("descontar existencias: %w", err)
	}
	return nil
}
