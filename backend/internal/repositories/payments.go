package repositories

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	apperrors "github.com/sthits123/tomato/internal/errors"
)

func (s *Repository) ApplyPaymentSuccess(ctx context.Context, eventID string, orderID, amount int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var orderTotal int64
	err = tx.QueryRow(ctx, `SELECT total FROM orders WHERE id = $1 FOR UPDATE`, orderID).Scan(&orderTotal)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperrors.ErrOrderNotFound
	}
	if err != nil {
		return err
	}
	if orderTotal != amount {
		return apperrors.ErrPaymentAmountMismatch
	}

	result, err := tx.Exec(ctx, `
		INSERT INTO payment_events (event_id, order_id, amount)
		VALUES ($1, $2, $3)
		ON CONFLICT (event_id) DO NOTHING`, eventID, orderID, amount)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return apperrors.ErrDuplicatePaymentEvent
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET paid = TRUE WHERE id = $1`, orderID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
