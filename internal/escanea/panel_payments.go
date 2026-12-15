package escanea

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"modulo/kit/sale"
)

type panelQueryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type paymentTotal struct {
	Count       int64 `json:"count"`
	AmountCents int64 `json:"amount_cents"`
}

type escaneaPaymentTotal struct {
	Count       int64        `json:"count"`
	AmountCents int64        `json:"amount_cents"`
	Customer    paymentTotal `json:"customer"`
	Team        paymentTotal `json:"team"`
}

type paymentPointTotal struct {
	PointID      *uuid.UUID `json:"point_id"`
	PointName    string     `json:"point_name"`
	AllCount     int64      `json:"all_count"`
	EscaneaCount int64      `json:"escanea_count"`
	AllCents     int64      `json:"all_cents"`
	EscaneaCents int64      `json:"escanea_cents"`
}

type payerTotals struct {
	Identified       int64 `json:"identified"`
	Returning        int64 `json:"returning"`
	ReturningPercent int   `json:"returning_percent"`
}

type panelPaymentStats struct {
	Days         int                 `json:"days"`
	Since        *time.Time          `json:"since"`
	All          paymentTotal        `json:"all"`
	Escanea      escaneaPaymentTotal `json:"escanea"`
	SharePercent int                 `json:"share_percent"`
	Points       []paymentPointTotal `json:"points"`
	Payers       payerTotals         `json:"payers"`
}

type exitLine struct {
	Name string `json:"name"`
	Qty  int    `json:"qty"`
}

type exitRecord struct {
	ID     uuid.UUID  `json:"-"`
	Folio  string     `json:"folio"`
	Paid   bool       `json:"paid"`
	PaidAt *time.Time `json:"paid_at"`
	// ClosedOutsideAt is set when the business closed the cart as paid outside SALE: not a payment,
	// but the business says it collected, so the customer may leave.
	ClosedOutsideAt *time.Time `json:"closed_outside_at"`
	TotalCents      int64      `json:"total_cents"`
	Screen          string     `json:"screen"`
	Lines           []exitLine `json:"lines"`
	ExitedAt        *time.Time `json:"exited_at"`
}

func (s *Service) panelStats(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	days := 7
	if values, ok := r.URL.Query()["days"]; ok {
		if len(values) != 1 || (values[0] != "7" && values[0] != "30") {
			sale.ReplyError(w, http.StatusBadRequest, "Elige 7 o 30 días.")
			return
		}
		if values[0] == "30" {
			days = 30
		}
	}

	stats := panelPaymentStats{Days: days, Points: make([]paymentPointTotal, 0)}
	var since pgtype.Timestamptz
	err := s.db.QueryRow(r.Context(), `
		WITH recent AS (
			SELECT p.amount_cents, p.cart_id, p.payer_ref, c.screen
			FROM payments p
			LEFT JOIN carts c ON c.id = p.cart_id AND c.install_id = p.install_id
			WHERE p.install_id = $1 AND p.paid_at >= now() - make_interval(days => $2)
		),
		totals AS (
			SELECT count(*)::bigint AS all_count,
				coalesce(sum(amount_cents), 0) AS all_cents,
				count(*) FILTER (WHERE cart_id IS NOT NULL)::bigint AS escanea_count,
				coalesce(sum(amount_cents) FILTER (WHERE cart_id IS NOT NULL), 0) AS escanea_cents,
				count(*) FILTER (WHERE screen = 'customer')::bigint AS customer_count,
				coalesce(sum(amount_cents) FILTER (WHERE screen = 'customer'), 0) AS customer_cents,
				count(*) FILTER (WHERE screen = 'team')::bigint AS team_count,
				coalesce(sum(amount_cents) FILTER (WHERE screen = 'team'), 0) AS team_cents
			FROM recent
		),
		payer_groups AS (
			SELECT payer_ref, count(*) AS payments
			FROM recent
			WHERE payer_ref <> ''
			GROUP BY payer_ref
		),
		payers AS (
			SELECT count(*)::bigint AS identified,
				count(*) FILTER (WHERE payments >= 2)::bigint AS returning
			FROM payer_groups
		)
		SELECT t.all_count, t.all_cents::bigint,
			t.escanea_count, t.escanea_cents::bigint,
			t.customer_count, t.customer_cents::bigint,
			t.team_count, t.team_cents::bigint,
			greatest(0, least(100, coalesce(round(100 * t.escanea_cents / nullif(t.all_cents, 0)), 0)::integer)),
			p.identified, p.returning,
			greatest(0, least(100, coalesce(round(100 * p.returning::numeric / nullif(p.identified, 0)), 0)::integer)),
			(SELECT min(paid_at) FROM payments WHERE install_id = $1)
		FROM totals t CROSS JOIN payers p`,
		merchant.InstallID, days).Scan(
		&stats.All.Count, &stats.All.AmountCents,
		&stats.Escanea.Count, &stats.Escanea.AmountCents,
		&stats.Escanea.Customer.Count, &stats.Escanea.Customer.AmountCents,
		&stats.Escanea.Team.Count, &stats.Escanea.Team.AmountCents,
		&stats.SharePercent, &stats.Payers.Identified, &stats.Payers.Returning,
		&stats.Payers.ReturningPercent, &since)
	if err != nil {
		s.fail(w, "leer resumen de pagos", err)
		return
	}
	if since.Valid {
		stats.Since = &since.Time
	}

	rows, err := s.db.Query(r.Context(), `
		WITH recent AS (
			SELECT payment_id, amount_cents, cart_id, point_id
			FROM payments
			WHERE install_id = $1 AND paid_at >= now() - make_interval(days => $2)
		),
		latest_names AS (
			SELECT DISTINCT ON (point_id) point_id, point_name
			FROM payments
			WHERE install_id = $1 AND point_id IS NOT NULL
			ORDER BY point_id, paid_at DESC, payment_id DESC
		)
		SELECT recent.point_id,
			CASE WHEN recent.point_id IS NULL THEN 'Sin QR'
				ELSE coalesce(nullif(latest_names.point_name, ''), 'Sin QR') END,
			count(*)::bigint,
			count(*) FILTER (WHERE recent.cart_id IS NOT NULL)::bigint,
			coalesce(sum(recent.amount_cents), 0)::bigint,
			coalesce(sum(recent.amount_cents) FILTER (WHERE recent.cart_id IS NOT NULL), 0)::bigint
		FROM recent
		LEFT JOIN latest_names ON latest_names.point_id = recent.point_id
		GROUP BY recent.point_id, latest_names.point_name
		ORDER BY sum(recent.amount_cents) DESC, recent.point_id NULLS LAST
		LIMIT 20`, merchant.InstallID, days)
	if err != nil {
		s.fail(w, "leer cobros por QR", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var pointID pgtype.UUID
		var point paymentPointTotal
		if err := rows.Scan(&pointID, &point.PointName, &point.AllCount, &point.EscaneaCount, &point.AllCents, &point.EscaneaCents); err != nil {
			s.fail(w, "leer cobros por QR", err)
			return
		}
		if pointID.Valid {
			id := uuid.UUID(pointID.Bytes)
			point.PointID = &id
		}
		stats.Points = append(stats.Points, point)
	}
	if err := rows.Err(); err != nil {
		s.fail(w, "leer cobros por QR", err)
		return
	}
	sale.Reply(w, http.StatusOK, stats)
}

func normalizeFolio(value string) (string, bool) {
	folio := strings.ToUpper(strings.TrimSpace(value))
	if len(folio) != 4 {
		return "", false
	}
	for _, char := range folio {
		if !strings.ContainsRune(folioAlphabet, char) {
			return "", false
		}
	}
	return folio, true
}

func (s *Service) panelExit(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	folio, ok := normalizeFolio(r.PathValue("folio"))
	if !ok {
		sale.ReplyError(w, http.StatusBadRequest, "El folio debe tener cuatro caracteres válidos.")
		return
	}
	record, err := loadExitRecord(r.Context(), s.db, merchant.InstallID, folio, false)
	if errors.Is(err, pgx.ErrNoRows) {
		sale.ReplyError(w, http.StatusNotFound, "No encontramos ese folio en las últimas 24 horas.")
		return
	}
	if err != nil {
		s.fail(w, "buscar folio de salida", err)
		return
	}
	sale.Reply(w, http.StatusOK, record)
}

func (s *Service) markPanelExit(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	folio, ok := normalizeFolio(r.PathValue("folio"))
	if !ok {
		sale.ReplyError(w, http.StatusBadRequest, "El folio debe tener cuatro caracteres válidos.")
		return
	}
	status := http.StatusOK
	message := ""
	var record exitRecord
	err := pgx.BeginFunc(r.Context(), s.db, func(tx pgx.Tx) error {
		var err error
		record, err = loadExitRecord(r.Context(), tx, merchant.InstallID, folio, true)
		if errors.Is(err, pgx.ErrNoRows) {
			status = http.StatusNotFound
			return nil
		}
		if err != nil {
			return err
		}
		if !record.Paid && record.ClosedOutsideAt == nil {
			status = http.StatusConflict
			message = "Este folio no tiene pago confirmado."
			return nil
		}
		if record.ExitedAt != nil {
			status = http.StatusConflict
			message, err = exitedMessage(*record.ExitedAt)
			return err
		}
		var exitedAt time.Time
		err = tx.QueryRow(r.Context(), `
			UPDATE carts SET exited_at = now()
			WHERE id = $1 AND install_id = $2 AND exited_at IS NULL
				AND (paid_at IS NOT NULL OR closed_outside_at IS NOT NULL)
			RETURNING exited_at`, record.ID, merchant.InstallID).Scan(&exitedAt)
		if err != nil {
			return fmt.Errorf("marcar salida: %w", err)
		}
		record.ExitedAt = &exitedAt
		return nil
	})
	if err != nil {
		s.fail(w, "marcar salida", err)
		return
	}
	if status == http.StatusNotFound {
		sale.ReplyError(w, status, "No encontramos ese folio en las últimas 24 horas.")
		return
	}
	if status == http.StatusConflict {
		sale.ReplyError(w, status, message)
		return
	}
	sale.Reply(w, http.StatusOK, record)
}

func loadExitRecord(ctx context.Context, db panelQueryer, installID uuid.UUID, folio string, lock bool) (exitRecord, error) {
	query := `
		SELECT id, folio, screen, total_cents, paid_at, closed_outside_at, exited_at
		FROM carts
		WHERE install_id = $1 AND folio = $2
			AND created_at >= now() - interval '24 hours' AND created_at <= now()
		ORDER BY created_at DESC, id DESC LIMIT 1`
	if lock {
		query += " FOR UPDATE"
	}
	var record exitRecord
	var paidAt, closedOutsideAt, exitedAt pgtype.Timestamptz
	err := db.QueryRow(ctx, query, installID, folio).Scan(
		&record.ID, &record.Folio, &record.Screen, &record.TotalCents, &paidAt, &closedOutsideAt, &exitedAt)
	if err != nil {
		return exitRecord{}, err
	}
	if paidAt.Valid {
		record.Paid = true
		value := paidAt.Time
		record.PaidAt = &value
	}
	if closedOutsideAt.Valid {
		value := closedOutsideAt.Time
		record.ClosedOutsideAt = &value
	}
	if exitedAt.Valid {
		value := exitedAt.Time
		record.ExitedAt = &value
	}
	record.Lines = make([]exitLine, 0)
	rows, err := db.Query(ctx, `
		SELECT name, qty FROM cart_lines
		WHERE cart_id = $1 AND install_id = $2 ORDER BY code`, record.ID, installID)
	if err != nil {
		return exitRecord{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var line exitLine
		if err := rows.Scan(&line.Name, &line.Qty); err != nil {
			return exitRecord{}, err
		}
		record.Lines = append(record.Lines, line)
	}
	if err := rows.Err(); err != nil {
		return exitRecord{}, err
	}
	return record, nil
}

func exitedMessage(at time.Time) (string, error) {
	location, err := time.LoadLocation("America/Mexico_City")
	if err != nil {
		return "", fmt.Errorf("cargar hora de salida: %w", err)
	}
	return fmt.Sprintf("Este folio ya salió a las %s", at.In(location).Format("15:04")), nil
}
