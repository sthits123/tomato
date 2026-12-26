package repositories

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/sthits123/tomato/internal/constants"
	apperrors "github.com/sthits123/tomato/internal/errors"
)

type CustomerOrderItem struct {
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
	Price    int64  `json:"price"`
}

type CustomerOrder struct {
	ID     int64
	Status string
	Total  int64
}

type CustomerOrderTracking struct {
	OrderID           int64
	Status            string
	RiderID           *int64
	RiderLatitude     *float64
	RiderLongitude    *float64
	LocationUpdatedAt *time.Time
	DeliveryLatitude  float64
	DeliveryLongitude float64
}

func geoLatitude(point *GeoPoint) *float64 {
	if point == nil {
		return nil
	}
	return &point.Latitude
}

func geoLongitude(point *GeoPoint) *float64 {
	if point == nil {
		return nil
	}
	return &point.Longitude
}

func (s *Repository) GetCustomerOrder(ctx context.Context, orderID, userID int64, role UserRole) (CustomerOrder, error) {
	var order CustomerOrder
	err := s.pool.QueryRow(ctx, `
		SELECT o.id, o.status, o.total
		FROM orders o
		JOIN restaurants restaurant ON restaurant.id = o.restaurant_id
		WHERE o.id = $1 AND (
			($3 = 'customer' AND o.customer_id = $2) OR
			($3 = 'restaurant' AND restaurant.owner_user_id = $2) OR
			$3 = 'admin'
		)`, orderID, userID, role,
	).Scan(&order.ID, &order.Status, &order.Total)
	if errors.Is(err, pgx.ErrNoRows) {
		return CustomerOrder{}, apperrors.ErrOrderNotFound
	}
	return order, err
}

func (s *Repository) TrackCustomerOrder(ctx context.Context, orderID, userID int64, role UserRole) (CustomerOrderTracking, error) {
	var tracking CustomerOrderTracking
	err := s.pool.QueryRow(ctx, `
		SELECT o.id, o.status, o.rider_id, rider.latitude, rider.longitude,
			rider.location_updated_at,
			COALESCE(o.delivery_latitude, restaurant.latitude),
			COALESCE(o.delivery_longitude, restaurant.longitude)
		FROM orders o
		JOIN restaurants restaurant ON restaurant.id = o.restaurant_id
		LEFT JOIN riders rider ON rider.id = o.rider_id
		WHERE o.id = $1 AND (
			($3 = 'customer' AND o.customer_id = $2) OR
			($3 = 'restaurant' AND restaurant.owner_user_id = $2) OR
			($3 = 'rider' AND rider.user_id = $2) OR
			$3 = 'admin'
		)`, orderID, userID, role,
	).Scan(&tracking.OrderID, &tracking.Status, &tracking.RiderID,
		&tracking.RiderLatitude, &tracking.RiderLongitude, &tracking.LocationUpdatedAt,
		&tracking.DeliveryLatitude, &tracking.DeliveryLongitude)
	if errors.Is(err, pgx.ErrNoRows) {
		return CustomerOrderTracking{}, apperrors.ErrOrderNotFound
	}
	return tracking, err
}

func (s *Repository) TransitionCustomerOrder(ctx context.Context, orderID, userID int64, role UserRole, nextStatus string) (CustomerOrder, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CustomerOrder{}, err
	}
	defer tx.Rollback(ctx)

	var order CustomerOrder
	var customerID, restaurantOwnerID int64
	var paid bool
	var assignedRiderID, assignedRiderUserID *int64
	var loadUnits int
	err = tx.QueryRow(ctx, `
		SELECT o.id, o.status, o.total, o.customer_id, restaurant.owner_user_id, o.paid,
			o.rider_id, rider.user_id,
			COALESCE((SELECT SUM((item.entry->>'quantity')::INTEGER)
				FROM jsonb_array_elements(o.items) AS item(entry)), 1)::INTEGER
		FROM orders o
		JOIN restaurants restaurant ON restaurant.id = o.restaurant_id
		LEFT JOIN riders rider ON rider.id = o.rider_id
		WHERE o.id = $1
		FOR UPDATE OF o`, orderID,
	).Scan(&order.ID, &order.Status, &order.Total, &customerID, &restaurantOwnerID,
		&paid, &assignedRiderID, &assignedRiderUserID, &loadUnits)
	if errors.Is(err, pgx.ErrNoRows) {
		return CustomerOrder{}, apperrors.ErrOrderNotFound
	}
	if err != nil {
		return CustomerOrder{}, err
	}

	if nextStatus == constants.CustomerOrderAccepted && !paid {
		return CustomerOrder{}, apperrors.ErrOrderNotPaid
	}
	if !canRequestCustomerOrderTransition(nextStatus, role, userID, customerID, restaurantOwnerID, assignedRiderUserID) {
		return CustomerOrder{}, apperrors.ErrOrderTransitionForbidden
	}
	if !validCustomerOrderTransition(order.Status, nextStatus) {
		return CustomerOrder{}, apperrors.ErrInvalidOrderTransition
	}

	if nextStatus == constants.CustomerOrderDelivered && assignedRiderID != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE riders SET used_capacity_units = GREATEST(0, used_capacity_units - $1) WHERE id = $2`,
			loadUnits, *assignedRiderID); err != nil {
			return CustomerOrder{}, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status = $1 WHERE id = $2`, nextStatus, orderID); err != nil {
		return CustomerOrder{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CustomerOrder{}, err
	}
	order.Status = nextStatus
	return order, nil
}

func canRequestCustomerOrderTransition(next string, role UserRole, userID, customerID, restaurantOwnerID int64, riderUserID *int64) bool {
	switch role {
	case RoleAdmin:
		return true
	case RoleCustomer:
		return userID == customerID && next == constants.CustomerOrderCancelled
	case RoleRestaurant:
		return userID == restaurantOwnerID && (next == constants.CustomerOrderAccepted || next == constants.CustomerOrderReady || next == constants.CustomerOrderCancelled)
	case RoleRider:
		return riderUserID != nil && *riderUserID == userID &&
			(next == constants.CustomerOrderPickedUp || next == constants.CustomerOrderDelivered)
	default:
		return false
	}
}

func validCustomerOrderTransition(current, next string) bool {
	switch next {
	case constants.CustomerOrderAccepted:
		return current == constants.CustomerOrderPlaced
	case constants.CustomerOrderReady:
		return current == constants.CustomerOrderAccepted
	case constants.CustomerOrderPickedUp:
		return current == constants.CustomerOrderReady
	case constants.CustomerOrderDelivered:
		return current == constants.CustomerOrderPickedUp
	case constants.CustomerOrderCancelled:
		return current == constants.CustomerOrderPlaced || current == constants.CustomerOrderAccepted
	default:
		return false
	}
}

func (s *Repository) CreateCustomerOrder(
	ctx context.Context,
	customerID int64,
	restaurantID string,
	idempotencyKey string,
	requestHash []byte,
	items []CustomerOrderItem,
	total int64,
	deliveryLocation *GeoPoint,
) (CustomerOrder, error) {
	encodedItems, err := json.Marshal(items)
	if err != nil {
		return CustomerOrder{}, err
	}

	var result CustomerOrder
	err = s.pool.QueryRow(ctx, `
		INSERT INTO orders (
			customer_id, restaurant_id, idempotency_key, request_hash, items, total,
			delivery_latitude, delivery_longitude
		)
		SELECT $1, restaurant.id, $3, $4, $5::jsonb, $6, $7, $8
		FROM restaurants AS restaurant
		JOIN users AS owner ON owner.id = restaurant.owner_user_id AND owner.role = 'restaurant'
		WHERE restaurant.id = $2
		ON CONFLICT (customer_id, idempotency_key) DO NOTHING
		RETURNING id, status, total`,
		customerID, restaurantID, idempotencyKey, requestHash, string(encodedItems), total,
		geoLatitude(deliveryLocation), geoLongitude(deliveryLocation),
	).Scan(&result.ID, &result.Status, &result.Total)
	if err == nil {
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return CustomerOrder{}, err
	}

	var existingRequestHash []byte
	err = s.pool.QueryRow(ctx, `
		SELECT id, status, total, request_hash
		FROM orders
		WHERE customer_id = $1 AND idempotency_key = $2`,
		customerID, idempotencyKey,
	).Scan(&result.ID, &result.Status, &result.Total, &existingRequestHash)
	if err == nil {
		if !bytes.Equal(existingRequestHash, requestHash) {
			return CustomerOrder{}, apperrors.ErrIdempotencyConflict
		}
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return CustomerOrder{}, err
	}

	var restaurantExists bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM restaurants AS restaurant
			JOIN users AS owner ON owner.id = restaurant.owner_user_id AND owner.role = 'restaurant'
			WHERE restaurant.id = $1
		)`, restaurantID,
	).Scan(&restaurantExists); err != nil {
		return CustomerOrder{}, err
	}
	if !restaurantExists {
		return CustomerOrder{}, apperrors.ErrRestaurantNotFound
	}
	return CustomerOrder{}, errors.New("order insert returned no row without an idempotency conflict")
}
