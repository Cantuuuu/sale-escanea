package escanea

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/kit/sale"
)

func PurgeExpiredPayerRefs(ctx context.Context, db *pgxpool.Pool) error {
	if _, err := db.Exec(ctx, `
		UPDATE payments SET payer_ref = ''
		WHERE payer_ref <> '' AND paid_at < now() - interval '90 days'`); err != nil {
		return fmt.Errorf("limpiar referencias vencidas: %w", err)
	}
	if _, err := db.Exec(ctx, `
		DELETE FROM forgotten_payers
		WHERE forgotten_at < now() - interval '24 hours'`); err != nil {
		return fmt.Errorf("limpiar referencias olvidadas vencidas: %w", err)
	}
	return nil
}

func RecordPayment(ctx context.Context, tx pgx.Tx, paid sale.Payment) error {
	cartID, err := markCartPaid(ctx, tx, paid)
	if err != nil {
		return err
	}
	var cartIDValue any
	if cartID != uuid.Nil {
		cartIDValue = cartID
	}
	var pointID any
	var pointName any
	if paid.Point != nil {
		pointID, pointName = paid.Point.ID, paid.Point.Name
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO payments (payment_id, install_id, amount_cents, concept, cart_id, point_id, point_name, payer_ref, paid_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7,
			CASE WHEN EXISTS (
				SELECT 1 FROM forgotten_payers
				WHERE install_id = $2 AND payer_ref = $8
					AND forgotten_at > now() - interval '24 hours'
			) THEN '' ELSE $8 END, $9)
		ON CONFLICT (payment_id) DO NOTHING`,
		paid.PaymentID, paid.InstallID, paid.AmountCents, paid.Concept, cartIDValue, pointID, pointName, paid.PayerRef, paid.PaidAt); err != nil {
		return fmt.Errorf("guardar pago: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE payments SET payer_ref = ''
		WHERE install_id = $1 AND payer_ref <> '' AND paid_at < now() - interval '90 days'`,
		paid.InstallID); err != nil {
		return fmt.Errorf("limpiar referencias vencidas: %w", err)
	}
	return nil
}

// PaymentClosedOutside is the event of a charge the business closed as "paid outside SALE".
// It lives here until kit/sale ships its own constant.
const PaymentClosedOutside = "payment.closed_outside"

// RecordClosedOutside marks the cart as closed outside SALE. It is never a payment, so it does not
// count in the totals, but the products did leave the store, so it takes stock. An already paid or
// closed cart is left alone.
func RecordClosedOutside(ctx context.Context, tx pgx.Tx, closed sale.Payment) error {
	cartID, err := uuid.Parse(closed.Metadata["cart_id"])
	if err != nil || cartID == uuid.Nil {
		return nil
	}
	tag, err := tx.Exec(ctx, `
		UPDATE carts SET closed_outside_at = $3
		WHERE id = $1 AND install_id = $2 AND paid_at IS NULL AND closed_outside_at IS NULL`,
		cartID, closed.InstallID, closed.PaidAt)
	if err != nil {
		return fmt.Errorf("mark cart closed outside SALE: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	return takeStock(ctx, tx, cartID, closed.InstallID)
}

func takeStock(ctx context.Context, tx pgx.Tx, cartID, installID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		UPDATE products p SET stock = p.stock - l.qty
		FROM cart_lines l
		WHERE l.cart_id = $1 AND l.install_id = $2
			AND p.install_id = $2 AND p.code = l.code AND p.stock IS NOT NULL`,
		cartID, installID); err != nil {
		return fmt.Errorf("descontar existencias: %w", err)
	}
	return nil
}

func ForgetPayer(ctx context.Context, tx pgx.Tx, paid sale.Payment) error {
	if paid.PayerRef == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE payments SET payer_ref = ''
		WHERE install_id = $1 AND payer_ref = $2`, paid.InstallID, paid.PayerRef); err != nil {
		return fmt.Errorf("olvidar referencia de cliente: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO forgotten_payers (install_id, payer_ref)
		VALUES ($1, $2)
		ON CONFLICT (install_id, payer_ref)
		DO UPDATE SET forgotten_at = now()`, paid.InstallID, paid.PayerRef); err != nil {
		return fmt.Errorf("guardar olvido de cliente: %w", err)
	}
	return nil
}

func markCartPaid(ctx context.Context, tx pgx.Tx, paid sale.Payment) (uuid.UUID, error) {
	cartID, err := uuid.Parse(paid.Metadata["cart_id"])
	if err != nil || cartID == uuid.Nil {
		return uuid.Nil, nil
	}
	var matchedCartID uuid.UUID
	err = tx.QueryRow(ctx, `
		SELECT id FROM carts WHERE id = $1 AND install_id = $2 FOR UPDATE`,
		cartID, paid.InstallID).Scan(&matchedCartID)
	if err == pgx.ErrNoRows {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("buscar carrito del pago: %w", err)
	}
	var pointID any
	var pointName any
	if paid.Point != nil {
		pointID, pointName = paid.Point.ID, paid.Point.Name
	}
	var stockTaken bool
	err = tx.QueryRow(ctx, `
		UPDATE carts
		SET payment_id = $3, paid_at = $4, point_id = $5, point_name = $6
		WHERE id = $1 AND install_id = $2 AND payment_id IS NULL AND paid_at IS NULL
		RETURNING closed_outside_at IS NOT NULL`,
		cartID, paid.InstallID, paid.PaymentID, paid.PaidAt, pointID, pointName).Scan(&stockTaken)
	if errors.Is(err, pgx.ErrNoRows) {
		return matchedCartID, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("marcar carrito pagado: %w", err)
	}
	// A cart closed outside SALE already took its stock.
	if !stockTaken {
		if err := takeStock(ctx, tx, cartID, paid.InstallID); err != nil {
			return uuid.Nil, err
		}
	}
	return matchedCartID, nil
}
