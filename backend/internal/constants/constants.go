package constants

import "time"

const (
	RoleCustomer   = "customer"
	RoleRestaurant = "restaurant"
	RoleRider      = "rider"
	RoleAdmin      = "admin"

	OrderReady     = "ready"
	OrderAssigned  = "assigned"
	OrderCompleted = "completed"

	CustomerOrderPlaced    = "PLACED"
	CustomerOrderAccepted  = "ACCEPTED"
	CustomerOrderReady     = "READY"
	CustomerOrderPickedUp  = "PICKED_UP"
	CustomerOrderDelivered = "DELIVERED"
	CustomerOrderCancelled = "CANCELLED"

	JWTIssuer         = "tomato-api"
	BcryptMaxBytes    = 72
	MaxOrderBodyBytes = 64 * 1024
	MaxJSONBodyBytes  = 1 << 20
	EarthRadiusKM     = 6371.0
	AverageSpeedKPH   = 20.0
	DefaultServerPort = "8080"
	DefaultRedisURL   = "redis://localhost:6379/0"
	DefaultAssignKM   = 10.0
	ActiveRiderStatus = "active"
)

const (
	TokenLifetime    = 15 * time.Minute
	TrackingInterval = 2 * time.Second
)
