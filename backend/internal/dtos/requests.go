package dtos

import "encoding/json"

type GeoPointRequest struct {
	Latitude  *float64 `json:"latitude" validate:"required,gte=-90,lte=90"`
	Longitude *float64 `json:"longitude" validate:"required,gte=-180,lte=180"`
}

type CreateOrderRequest struct {
	Pickup    *GeoPointRequest `json:"pickup" validate:"required"`
	Delivery  *GeoPointRequest `json:"delivery" validate:"required"`
	LoadUnits int              `json:"load_units" validate:"gt=0"`
}

type CreateRiderRequest struct {
	Name          string           `json:"name" validate:"required,max=200"`
	CapacityUnits int              `json:"capacity_units" validate:"gt=0"`
	Location      *GeoPointRequest `json:"location" validate:"required"`
	UserID        *int64           `json:"user_id,omitempty" validate:"omitempty,gt=0"`
}

type RegisterRequest struct {
	Email    string `json:"email" validate:"required,email,max=254"`
	Password string `json:"password" validate:"required,min=8,bcrypt_password"`
	Role     string `json:"role" validate:"required,oneof=customer restaurant rider"`
}

type LoginRequest struct {
	Email    string `json:"email" validate:"required,email,max=254"`
	Password string `json:"password" validate:"required,min=8,bcrypt_password"`
}

type CustomerOrderItemRequest struct {
	Name     string `json:"name" validate:"required"`
	Quantity int    `json:"quantity" validate:"gte=1,lte=100"`
	Price    int64  `json:"price" validate:"gte=1,lte=10000000"`
}

type CustomerOrderRequest struct {
	RestaurantID     string                     `json:"restaurant_id" validate:"required,max=255"`
	Items            []CustomerOrderItemRequest `json:"items" validate:"required,min=1,max=50,dive"`
	DeliveryLocation *GeoPointRequest           `json:"delivery_location,omitempty"`
	Total            json.RawMessage            `json:"total,omitempty"`
	Status           json.RawMessage            `json:"status,omitempty"`
}

type UpdateOrderStatusRequest struct {
	Status string `json:"status" validate:"required,oneof=ACCEPTED READY PICKED_UP DELIVERED CANCELLED"`
}

type PaymentWebhookRequest struct {
	ID   string             `json:"id" validate:"required,max=255"`
	Type string             `json:"type" validate:"required,eq=payment.succeeded"`
	Data PaymentWebhookData `json:"data" validate:"required"`
}

type PaymentWebhookData struct {
	OrderID int64 `json:"order_id" validate:"required,gt=0"`
	Amount  int64 `json:"amount" validate:"gte=0"`
}

type EvalActorsRequest struct {
	Riders        int                 `json:"riders" validate:"gte=0,lte=500"`
	Restaurants   int                 `json:"restaurants" validate:"gte=0,lte=500"`
	Customers     int                 `json:"customers" validate:"gte=0,lte=500"`
	Near          EvalLocationRequest `json:"near" validate:"required"`
	RiderCapacity int                 `json:"rider_capacity" validate:"gt=0,lte=100"`
}

type EvalLocationRequest struct {
	Latitude  *float64 `json:"lat" validate:"required,gte=-90,lte=90"`
	Longitude *float64 `json:"lng" validate:"required,gte=-180,lte=180"`
}
