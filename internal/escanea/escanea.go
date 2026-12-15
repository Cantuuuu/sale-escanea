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
	off     *OpenFoodFacts
	log     *slog.Logger
}

func New(db *pgxpool.Pool, client *sale.Client, origins sale.Origins, off *OpenFoodFacts, log *slog.Logger) *Service {
	return &Service{db: db, sale: client, origins: origins, off: off, log: log}
}

type Line struct {
	Code string `json:"code"`
	Qty  int    `json:"qty"`
}

type Order struct {
	InstallID       uuid.UUID `json:"install_id"`
	CartID          uuid.UUID `json:"cart_id"`
	Lines           []Line    `json:"lines"`
	DiscountPercent int       `json:"discount_percent"`
}

type cartLine struct {
	Code         string
	Name         string
	UnitCents    int64
	Qty          int
	Restricted   bool
	PhotoVersion int64
}

type preparedOrder struct {
	Lines           []cartLine
	Unknown         []string
	SubtotalCents   int64
	DiscountPercent int
	TotalCents      int64
	ItemCount       int
}

type product struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	PriceCents   int64  `json:"price_cents"`
	Stock        *int   `json:"stock"`
	Restricted   bool   `json:"restricted"`
	PhotoVersion int64  `json:"photo_version"`
	PhotoSource  string `json:"photo_source,omitempty"`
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
	prepared, err := s.prepareOrder(ctx, screen, order)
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
		AmountCents:  prepared.TotalCents,
		Concept:      proposalConcept(folio, prepared.ItemCount, order.DiscountPercent),
		Metadata:     map[string]string{"cart_id": cartID.String()},
	})
	if err != nil {
		return "", err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO carts (id, install_id, folio, screen, subtotal_cents, discount_percent, total_cents)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			cartID, order.InstallID, folio, screen, prepared.SubtotalCents, prepared.DiscountPercent, prepared.TotalCents)
		if err != nil {
			return fmt.Errorf("guardar carrito: %w", err)
		}
		for _, line := range prepared.Lines {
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

func (s *Service) prepareOrder(ctx context.Context, screen sale.Screen, order Order) (preparedOrder, error) {
	if screen != sale.CustomerScreen && screen != sale.TeamScreen {
		return preparedOrder{}, errors.New("pantalla de propuesta no válida")
	}
	if order.InstallID == uuid.Nil {
		return preparedOrder{}, invalid("No pudimos identificar esta tienda.")
	}
	if screen == sale.CustomerScreen && order.DiscountPercent != 0 {
		return preparedOrder{}, invalid("Los descuentos solo los da la caja.")
	}

	prepared, err := s.prepareLines(ctx, order.InstallID, order.Lines)
	if err != nil {
		return preparedOrder{}, err
	}
	if len(prepared.Unknown) > 0 {
		return preparedOrder{}, invalid(fmt.Sprintf("No encontramos el código %s. Pásalo en caja.", prepared.Unknown[0]))
	}
	if screen == sale.TeamScreen && order.DiscountPercent != 0 {
		if order.DiscountPercent < 1 || order.DiscountPercent > 50 {
			return preparedOrder{}, invalid("Ese descuento no está disponible.")
		}
		discounts, err := s.readTeamDiscounts(ctx, order.InstallID)
		if err != nil {
			return preparedOrder{}, err
		}
		available := false
		for _, discount := range discounts {
			if discount == order.DiscountPercent {
				available = true
				break
			}
		}
		if !available {
			return preparedOrder{}, invalid("Ese descuento no está disponible.")
		}
	}
	for _, line := range prepared.Lines {
		if screen == sale.CustomerScreen && line.Restricted {
			return preparedOrder{}, invalid(fmt.Sprintf("%s se paga en caja.", line.Name))
		}
	}
	prepared.DiscountPercent = order.DiscountPercent
	discount := discountFor(prepared.SubtotalCents, order.DiscountPercent)
	if discount >= prepared.SubtotalCents {
		discount = prepared.SubtotalCents - 1
	}
	prepared.TotalCents = prepared.SubtotalCents - discount
	return prepared, nil
}

func (s *Service) prepareLines(ctx context.Context, installID uuid.UUID, rawLines []Line) (preparedOrder, error) {
	if installID == uuid.Nil {
		return preparedOrder{}, invalid("No pudimos identificar esta tienda.")
	}
	if len(rawLines) < 1 || len(rawLines) > 50 {
		return preparedOrder{}, invalid("Agrega de 1 a 50 productos.")
	}

	quantities := make(map[string]int, len(rawLines))
	codes := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		code, err := NormalizeCode(line.Code)
		if err != nil {
			return preparedOrder{}, invalid("El código de barras no es válido.")
		}
		if line.Qty < 1 || line.Qty > 99 {
			return preparedOrder{}, invalid("La cantidad debe ser de 1 a 99.")
		}
		if _, exists := quantities[code]; !exists {
			codes = append(codes, code)
		}
		quantities[code] += line.Qty
		if quantities[code] > 99 {
			return preparedOrder{}, invalid("La cantidad de cada producto no puede pasar de 99.")
		}
	}

	products, err := s.findProducts(ctx, installID, codes)
	if err != nil {
		return preparedOrder{}, err
	}
	prepared := preparedOrder{
		Lines:   make([]cartLine, 0, len(codes)),
		Unknown: make([]string, 0),
	}
	for _, code := range codes {
		p, ok := products[code]
		if !ok {
			prepared.Unknown = append(prepared.Unknown, code)
			continue
		}
		qty := quantities[code]
		if p.PriceCents > math.MaxInt64/int64(qty) {
			return preparedOrder{}, invalid("El total de este pedido es demasiado alto.")
		}
		lineTotal := p.PriceCents * int64(qty)
		if prepared.SubtotalCents > math.MaxInt64-lineTotal {
			return preparedOrder{}, invalid("El total de este pedido es demasiado alto.")
		}
		prepared.SubtotalCents += lineTotal
		prepared.ItemCount += qty
		prepared.Lines = append(prepared.Lines, cartLine{
			Code: code, Name: p.Name, UnitCents: p.PriceCents, Qty: qty, Restricted: p.Restricted, PhotoVersion: p.PhotoVersion,
		})
	}
	return prepared, nil
}

func (s *Service) readTeamDiscounts(ctx context.Context, installID uuid.UUID) ([]int, error) {
	var stored []int32
	err := s.db.QueryRow(ctx, `SELECT team_discounts FROM settings WHERE install_id = $1`, installID).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return []int{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("leer descuentos de caja: %w", err)
	}
	discounts := make([]int, len(stored))
	for i, value := range stored {
		discounts[i] = int(value)
	}
	return discounts, nil
}

func validateTeamDiscounts(discounts []int) error {
	if len(discounts) > 4 {
		return invalid("Guarda hasta 4 descuentos.")
	}
	for i, discount := range discounts {
		if discount < 1 || discount > 50 {
			return invalid("Cada descuento debe ser de 1 a 50%.")
		}
		if i > 0 && discounts[i-1] >= discount {
			return invalid("Los descuentos deben ir en orden ascendente y no repetirse.")
		}
	}
	return nil
}

func discountFor(subtotal int64, percent int) int64 {
	percentCents := int64(percent)
	return subtotal/100*percentCents + (subtotal%100*percentCents+50)/100
}

func proposalConcept(folio string, itemCount, discountPercent int) string {
	concept := fmt.Sprintf("Escanea %s · %d art.", folio, itemCount)
	if discountPercent > 0 {
		concept += fmt.Sprintf(" · -%d%%", discountPercent)
	}
	return concept
}

func (s *Service) findProducts(ctx context.Context, installID uuid.UUID, codes []string) (map[string]product, error) {
	rows, err := s.db.Query(ctx, `
		SELECT code, name, price_cents, stock, restricted,
			CASE WHEN photo IS NULL THEN 0 ELSE COALESCE(FLOOR(EXTRACT(EPOCH FROM photo_updated_at))::bigint, 0) END
		FROM products WHERE install_id = $1 AND code = ANY($2)`, installID, codes)
	if err != nil {
		return nil, fmt.Errorf("buscar productos: %w", err)
	}
	defer rows.Close()

	found := make(map[string]product, len(codes))
	for rows.Next() {
		var p product
		var stock pgtype.Int4
		if err := rows.Scan(&p.Code, &p.Name, &p.PriceCents, &stock, &p.Restricted, &p.PhotoVersion); err != nil {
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
