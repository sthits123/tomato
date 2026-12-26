package repositories

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	apperrors "github.com/sthits123/tomato/internal/errors"
)

const (
	riderOfferLifetime = 30 * time.Second
	riderOfflineAfter  = 60 * time.Second
)

type RiderOffer struct {
	OfferID int64 `json:"offer_id"`
	OrderID int64 `json:"order_id"`
}

func (s *Repository) CreateNextRiderOffer(ctx context.Context, orderID int64, radiusKM float64) (RiderOffer, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return RiderOffer{}, err
	}
	defer tx.Rollback(ctx)

	var orderStatus string
	var paid bool
	var assignedRiderID *int64
	var restaurantLatitude, restaurantLongitude float64
	var loadUnits int
	err = tx.QueryRow(ctx, `
		SELECT o.status, o.paid, o.rider_id, restaurant.latitude, restaurant.longitude,
			COALESCE((SELECT SUM((item.entry->>'quantity')::INTEGER)
				FROM jsonb_array_elements(o.items) AS item(entry)), 1)::INTEGER
		FROM orders o
		JOIN restaurants restaurant ON restaurant.id = o.restaurant_id
		WHERE o.id = $1
		FOR UPDATE OF o`, orderID,
	).Scan(&orderStatus, &paid, &assignedRiderID, &restaurantLatitude, &restaurantLongitude, &loadUnits)
	if errors.Is(err, pgx.ErrNoRows) {
		return RiderOffer{}, apperrors.ErrOrderNotFound
	}
	if err != nil {
		return RiderOffer{}, err
	}
	if orderStatus != "READY" {
		return RiderOffer{}, apperrors.ErrOrderNotReady
	}
	if !paid {
		return RiderOffer{}, apperrors.ErrOrderNotPaid
	}
	if assignedRiderID != nil {
		return RiderOffer{}, apperrors.ErrOfferUnavailable
	}

	if _, err := tx.Exec(ctx, `
		UPDATE rider_offers SET status = 'EXPIRED'
		WHERE order_id = $1 AND status = 'PENDING' AND expires_at <= NOW()`, orderID); err != nil {
		return RiderOffer{}, err
	}
	var activeOffer bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM rider_offers WHERE order_id = $1 AND status = 'PENDING'
		)`, orderID).Scan(&activeOffer); err != nil {
		return RiderOffer{}, err
	}
	if activeOffer {
		return RiderOffer{}, apperrors.ErrOfferUnavailable
	}
	if s.locationIndex == nil {
		return RiderOffer{}, apperrors.ErrLocationIndexUnavailable
	}
	nearbyRiderIDs, err := s.locationIndex.Nearby(ctx, restaurantLatitude, restaurantLongitude, radiusKM, 1000)
	if err != nil {
		return RiderOffer{}, err
	}
	if len(nearbyRiderIDs) == 0 {
		return RiderOffer{}, apperrors.ErrNoAvailableRider
	}

	var result RiderOffer
	var candidateRiderID int64
	err = tx.QueryRow(ctx, `
		SELECT rider.id
		FROM riders rider
		WHERE rider.active = TRUE
			AND rider.user_id IS NOT NULL
			AND rider.location_updated_at >= NOW() - ($6 * INTERVAL '1 second')
			AND rider.used_capacity_units + $3 <= rider.capacity_units
			AND rider.id = ANY($7::BIGINT[])
			AND 2 * 6371 * asin(sqrt(LEAST(1.0,
				power(sin(radians(rider.latitude - $1) / 2), 2) +
				cos(radians($1)) * cos(radians(rider.latitude)) *
				power(sin(radians(rider.longitude - $2) / 2), 2)
			))) <= $4
			AND NOT EXISTS (
				SELECT 1 FROM rider_offers previous
				WHERE previous.order_id = $5 AND previous.rider_id = rider.id
			)
		ORDER BY array_position($7::BIGINT[], rider.id), rider.id
		LIMIT 1
		FOR UPDATE OF rider SKIP LOCKED`,
		restaurantLatitude, restaurantLongitude, loadUnits, radiusKM, orderID,
		int64(riderOfflineAfter/time.Second), nearbyRiderIDs,
	).Scan(&candidateRiderID)
	if errors.Is(err, pgx.ErrNoRows) {
		return RiderOffer{}, apperrors.ErrNoAvailableRider
	}
	if err != nil {
		return RiderOffer{}, err
	}
	result.OrderID = orderID
	err = tx.QueryRow(ctx, `
		INSERT INTO rider_offers (order_id, rider_id, expires_at)
		VALUES ($1, $2, NOW() + ($3 * INTERVAL '1 second'))
		RETURNING id`, orderID, candidateRiderID, int64(riderOfferLifetime/time.Second),
	).Scan(&result.OfferID)
	if err != nil {
		return RiderOffer{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return RiderOffer{}, err
	}
	return result, nil
}

func (s *Repository) AcceptRiderOffer(ctx context.Context, offerID, riderID, userID int64) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var orderID int64
	var offerStatus, orderStatus string
	var expiresAt time.Time
	var riderUserID *int64
	var loadUnits int
	err = tx.QueryRow(ctx, `
		SELECT offer.order_id, offer.status, offer.expires_at, rider.user_id, order_row.status,
			COALESCE((SELECT SUM((item.entry->>'quantity')::INTEGER)
				FROM jsonb_array_elements(order_row.items) AS item(entry)), 1)::INTEGER
		FROM rider_offers offer
		JOIN orders order_row ON order_row.id = offer.order_id
		JOIN riders rider ON rider.id = offer.rider_id
		WHERE offer.id = $1 AND rider.id = $2
		FOR UPDATE OF offer, order_row, rider`, offerID, riderID,
	).Scan(&orderID, &offerStatus, &expiresAt, &riderUserID, &orderStatus, &loadUnits)
	if errors.Is(err, pgx.ErrNoRows) || riderUserID == nil || *riderUserID != userID {
		return 0, apperrors.ErrOfferNotFound
	}
	if err != nil {
		return 0, err
	}
	if offerStatus != "PENDING" || !expiresAt.After(time.Now()) || orderStatus != "READY" {
		if offerStatus == "PENDING" {
			if _, err := tx.Exec(ctx, `UPDATE rider_offers SET status = 'EXPIRED' WHERE id = $1`, offerID); err != nil {
				return 0, err
			}
			if err := tx.Commit(ctx); err != nil {
				return 0, err
			}
		}
		return 0, apperrors.ErrOfferExpired
	}

	result, err := tx.Exec(ctx, `
		UPDATE riders
		SET used_capacity_units = used_capacity_units + $1
		WHERE id = $2 AND active = TRUE
			AND location_updated_at >= NOW() - INTERVAL '60 seconds'
			AND used_capacity_units + $1 <= capacity_units`, loadUnits, riderID)
	if err != nil {
		return 0, err
	}
	if result.RowsAffected() != 1 {
		return 0, apperrors.ErrNoAvailableRider
	}
	result, err = tx.Exec(ctx, `
		UPDATE orders SET rider_id = $1
		WHERE id = $2 AND status = 'READY' AND rider_id IS NULL`, riderID, orderID)
	if err != nil {
		return 0, err
	}
	if result.RowsAffected() != 1 {
		return 0, apperrors.ErrOfferUnavailable
	}
	if _, err := tx.Exec(ctx, `
		UPDATE rider_offers SET status = 'ACCEPTED', accepted_at = NOW() WHERE id = $1`, offerID); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return orderID, nil
}

func (s *Repository) RiderOffers(ctx context.Context, riderID, userID int64) ([]RiderOffer, error) {
	var linked bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM riders WHERE id = $1 AND user_id = $2 AND active = TRUE)`, riderID, userID,
	).Scan(&linked); err != nil {
		return nil, err
	}
	if !linked {
		return nil, apperrors.ErrOfferNotFound
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE rider_offers SET status = 'EXPIRED'
		WHERE status = 'PENDING' AND expires_at <= NOW()`); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, order_id FROM rider_offers
		WHERE rider_id = $1 AND status = 'PENDING' AND expires_at > NOW()
		ORDER BY created_at, id`, riderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]RiderOffer, 0)
	for rows.Next() {
		var offer RiderOffer
		if err := rows.Scan(&offer.OfferID, &offer.OrderID); err != nil {
			return nil, err
		}
		result = append(result, offer)
	}
	return result, rows.Err()
}

func (s *Repository) DispatchExpiredOffers(ctx context.Context, radiusKM float64) error {
	if _, err := s.pool.Exec(ctx, `
		UPDATE rider_offers SET status = 'EXPIRED'
		WHERE status = 'PENDING' AND expires_at <= NOW()`); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT order_row.id
		FROM orders order_row
		WHERE order_row.status = 'READY' AND order_row.paid = TRUE AND order_row.rider_id IS NULL
			AND NOT EXISTS (
				SELECT 1 FROM rider_offers offer
				WHERE offer.order_id = order_row.id AND offer.status = 'PENDING'
			)
		ORDER BY order_row.created_at`)
	if err != nil {
		return err
	}
	var orderIDs []int64
	for rows.Next() {
		var orderID int64
		if err := rows.Scan(&orderID); err != nil {
			rows.Close()
			return err
		}
		orderIDs = append(orderIDs, orderID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, orderID := range orderIDs {
		if _, err := s.CreateNextRiderOffer(ctx, orderID, radiusKM); err != nil && !errors.Is(err, apperrors.ErrNoAvailableRider) && !errors.Is(err, apperrors.ErrOfferUnavailable) {
			return err
		}
	}
	return nil
}
