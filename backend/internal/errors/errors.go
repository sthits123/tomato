package errors

import "errors"

var (
	ErrOrderNotFound            = errors.New("order not found")
	ErrOrderNotReady            = errors.New("order not ready")
	ErrNoAvailableRider         = errors.New("no available rider")
	ErrOrderNotAssigned         = errors.New("order not assigned")
	ErrUserNotFound             = errors.New("user not found")
	ErrRestaurantNotFound       = errors.New("restaurant not found")
	ErrIdempotencyConflict      = errors.New("idempotency key reused with different request")
	ErrOrderTransitionForbidden = errors.New("order transition forbidden")
	ErrInvalidOrderTransition   = errors.New("invalid order transition")
	ErrOrderNotPaid             = errors.New("order payment has not succeeded")
	ErrOfferNotFound            = errors.New("rider offer not found")
	ErrOfferExpired             = errors.New("rider offer expired")
	ErrOfferUnavailable         = errors.New("rider offer is unavailable")
	ErrPaymentAmountMismatch    = errors.New("payment amount does not match order total")
	ErrDuplicatePaymentEvent    = errors.New("payment event was already processed")
	ErrLocationIndexUnavailable = errors.New("rider location index is unavailable")
)
