package repositories

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sthits123/tomato/internal/constants"
	apperrors "github.com/sthits123/tomato/internal/errors"
)

type UserRole string

const (
	RoleCustomer   UserRole = constants.RoleCustomer
	RoleRestaurant UserRole = constants.RoleRestaurant
	RoleRider      UserRole = constants.RoleRider
	RoleAdmin      UserRole = constants.RoleAdmin
)

type OrderStatus string

const (
	OrderReady     OrderStatus = constants.OrderReady
	OrderAssigned  OrderStatus = constants.OrderAssigned
	OrderCompleted OrderStatus = constants.OrderCompleted
)

type GeoPoint struct {
	Latitude  float64
	Longitude float64
}

type Repository struct {
	pool          *pgxpool.Pool
	locationIndex RiderLocationIndex
}

type RiderLocationIndex interface {
	Update(ctx context.Context, riderID int64, latitude, longitude float64) error
	Nearby(ctx context.Context, latitude, longitude, radiusKM float64, limit int) ([]int64, error)
}

func NewRepository(pool *pgxpool.Pool, locationIndexes ...RiderLocationIndex) *Repository {
	repository := &Repository{pool: pool}
	if len(locationIndexes) > 0 {
		repository.locationIndex = locationIndexes[0]
	}
	return repository
}

func (s *Repository) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func (s *Repository) CreateUser(ctx context.Context, email, passwordHash string, role UserRole) (int64, error) {
	var userID int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO users (email, password_hash, role)
		VALUES ($1, $2, $3)
		RETURNING id`, email, passwordHash, role,
	).Scan(&userID)
	return userID, err
}

func (s *Repository) CreateRestaurant(ctx context.Context, id string, ownerUserID int64, location GeoPoint) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO restaurants (id, owner_user_id, latitude, longitude)
		VALUES ($1, $2, $3, $4)`, id, ownerUserID, location.Latitude, location.Longitude)
	return err
}

func (s *Repository) UserByEmail(ctx context.Context, email string) (id int64, passwordHash string, role UserRole, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT id, password_hash, role FROM users WHERE email = $1`, email,
	).Scan(&id, &passwordHash, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		err = apperrors.ErrUserNotFound
	}
	return
}

func (s *Repository) CreateOrder(
	ctx context.Context,
	customerID int64,
	pickup, delivery GeoPoint,
	loadUnits int,
) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO legacy_orders (
			customer_user_id, pickup_latitude, pickup_longitude, delivery_latitude, delivery_longitude, load_units
		) VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id`,
		customerID, pickup.Latitude, pickup.Longitude, delivery.Latitude, delivery.Longitude, loadUnits,
	).Scan(&id)
	return id, err
}

func (s *Repository) RiderAccountExists(ctx context.Context, userID int64) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND role = 'rider')`, userID,
	).Scan(&exists)
	return exists, err
}

func (s *Repository) CreateRider(
	ctx context.Context,
	name string,
	capacityUnits int,
	location GeoPoint,
	userID *int64,
) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO riders (name, capacity_units, latitude, longitude, user_id)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id`,
		name, capacityUnits, location.Latitude, location.Longitude, userID,
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	if s.locationIndex != nil {
		if err := s.locationIndex.Update(ctx, id, location.Latitude, location.Longitude); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (s *Repository) UpdateRiderLocation(
	ctx context.Context,
	riderID, userID int64,
	role UserRole,
	location GeoPoint,
) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE riders
		SET latitude = $1, longitude = $2, location_updated_at = NOW()
		WHERE id = $3 AND active = TRUE
			AND (user_id = $4 OR $5 = 'admin')`,
		location.Latitude, location.Longitude, riderID, userID, role,
	)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	if s.locationIndex != nil {
		if err := s.locationIndex.Update(ctx, riderID, location.Latitude, location.Longitude); err != nil {
			return false, err
		}
	}
	return true, nil
}

type Assignment struct {
	RiderID          int64
	RiderLocation    GeoPoint
	DeliveryLocation GeoPoint
}

func (s *Repository) AssignOrder(ctx context.Context, orderID int64, radiusKM float64) (Assignment, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Assignment{}, err
	}
	defer tx.Rollback(ctx)

	var order struct {
		pickupLat, pickupLon, deliveryLat, deliveryLon float64
		loadUnit                                       int
		status                                         OrderStatus
	}
	err = tx.QueryRow(ctx, `
		SELECT pickup_latitude, pickup_longitude, delivery_latitude, delivery_longitude, load_units, status
		FROM legacy_orders WHERE id = $1 FOR UPDATE`, orderID,
	).Scan(&order.pickupLat, &order.pickupLon, &order.deliveryLat, &order.deliveryLon, &order.loadUnit, &order.status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Assignment{}, apperrors.ErrOrderNotFound
	}
	if err != nil {
		return Assignment{}, err
	}
	if order.status != OrderReady {
		return Assignment{}, apperrors.ErrOrderNotReady
	}

	latDelta := radiusKM / 111.0
	cosLatitude := math.Abs(math.Cos(order.pickupLat * math.Pi / 180))
	lonDelta := 180.0
	if cosLatitude > 0.01 {
		lonDelta = math.Min(180, radiusKM/(111.0*cosLatitude))
	}
	var result Assignment
	err = tx.QueryRow(ctx, `
		SELECT r.id, r.latitude, r.longitude
		FROM riders r
		WHERE r.active = TRUE
			AND r.used_capacity_units + $3 <= r.capacity_units
			AND r.location_updated_at >= NOW() - INTERVAL '2 minutes'
			AND r.latitude BETWEEN $1 - $4 AND $1 + $4
			AND r.longitude BETWEEN $2 - $5 AND $2 + $5
			AND 2 * 6371 * asin(sqrt(LEAST(1.0,
				power(sin(radians(r.latitude - $1) / 2), 2) +
				cos(radians($1)) * cos(radians(r.latitude)) *
				power(sin(radians(r.longitude - $2) / 2), 2)
			))) <= $6
		ORDER BY 2 * 6371 * asin(sqrt(LEAST(1.0,
			power(sin(radians(r.latitude - $1) / 2), 2) +
			cos(radians($1)) * cos(radians(r.latitude)) *
			power(sin(radians(r.longitude - $2) / 2), 2)
		))), r.id
		LIMIT 1
		FOR UPDATE OF r SKIP LOCKED`,
		order.pickupLat, order.pickupLon, order.loadUnit, latDelta, lonDelta, radiusKM,
	).Scan(&result.RiderID, &result.RiderLocation.Latitude, &result.RiderLocation.Longitude)
	if errors.Is(err, pgx.ErrNoRows) {
		return Assignment{}, apperrors.ErrNoAvailableRider
	}
	if err != nil {
		return Assignment{}, err
	}

	if _, err = tx.Exec(ctx, `
		UPDATE riders SET used_capacity_units = used_capacity_units + $1 WHERE id = $2`,
		order.loadUnit, result.RiderID); err != nil {
		return Assignment{}, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO assignments (order_id, rider_id) VALUES ($1, $2)`, orderID, result.RiderID); err != nil {
		return Assignment{}, err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE legacy_orders SET status = 'assigned', updated_at = NOW() WHERE id = $1`, orderID); err != nil {
		return Assignment{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Assignment{}, err
	}
	result.DeliveryLocation = GeoPoint{Latitude: order.deliveryLat, Longitude: order.deliveryLon}
	return result, nil
}

func (s *Repository) CompleteOrder(ctx context.Context, orderID, userID int64, role UserRole) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var riderID int64
	var loadUnit int
	err = tx.QueryRow(ctx, `
		SELECT a.rider_id, o.load_units
		FROM legacy_orders o
		JOIN assignments a ON a.order_id = o.id
		JOIN riders r ON r.id = a.rider_id
		WHERE o.id = $1 AND o.status = 'assigned' AND a.status = 'assigned'
			AND (r.user_id = $2 OR $3 = 'admin')
		FOR UPDATE OF o, a`, orderID, userID, role,
	).Scan(&riderID, &loadUnit)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperrors.ErrOrderNotAssigned
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE riders SET used_capacity_units = used_capacity_units - $1 WHERE id = $2`,
		loadUnit, riderID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE assignments SET status = 'completed', completed_at = NOW()
		WHERE order_id = $1`, orderID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE legacy_orders SET status = 'completed', updated_at = NOW() WHERE id = $1`, orderID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type Tracking struct {
	OrderID           int64
	Status            OrderStatus
	RiderID           *int64
	RiderLatitude     *float64
	RiderLongitude    *float64
	LocationUpdatedAt *time.Time
	DeliveryLatitude  float64
	DeliveryLongitude float64
}

func (s *Repository) Tracking(ctx context.Context, orderID int64, userID int64, role UserRole) (Tracking, error) {
	var result Tracking
	err := s.pool.QueryRow(ctx, `
		SELECT o.id, o.status, a.rider_id, r.latitude, r.longitude, r.location_updated_at,
			o.delivery_latitude, o.delivery_longitude
		FROM legacy_orders o
		LEFT JOIN assignments a ON a.order_id = o.id
		LEFT JOIN riders r ON r.id = a.rider_id
		WHERE o.id = $1 AND (o.customer_user_id = $3 OR $2 != 'customer')`, orderID, role, userID,
	).Scan(
		&result.OrderID, &result.Status, &result.RiderID, &result.RiderLatitude,
		&result.RiderLongitude, &result.LocationUpdatedAt,
		&result.DeliveryLatitude, &result.DeliveryLongitude,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tracking{}, apperrors.ErrOrderNotFound
	}
	return result, err
}
