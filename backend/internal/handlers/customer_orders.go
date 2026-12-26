package handlers

import (
	"crypto/sha256"
	"encoding/json"
	stderrors "errors"
	"math"
	"net/http"
	"strings"

	"github.com/sthits123/tomato/internal/constants"
	"github.com/sthits123/tomato/internal/dtos"
	apperrors "github.com/sthits123/tomato/internal/errors"
	"github.com/sthits123/tomato/internal/repositories"
	"github.com/sthits123/tomato/internal/validation"
)

type orderRequestForHash struct {
	RestaurantID     string                          `json:"restaurant_id"`
	Items            []dtos.CustomerOrderItemRequest `json:"items"`
	DeliveryLocation *dtos.GeoPointRequest           `json:"delivery_location,omitempty"`
}

func (s *Server) createFoodOrder(w http.ResponseWriter, r *http.Request) {
	idempotencyKey := r.Header.Get("Idempotency-Key")
	if len(idempotencyKey) == 0 || len(idempotencyKey) > 255 || strings.TrimSpace(idempotencyKey) == "" {
		writeError(w, http.StatusBadRequest, "invalid_idempotency_key")
		return
	}

	var req dtos.CustomerOrderRequest
	if issues := validation.DecodeAndValidateLimit(r, &req, constants.MaxOrderBodyBytes); len(issues) != 0 {
		writeValidationError(w, http.StatusBadRequest, "invalid_order", issues)
		return
	}

	req.RestaurantID = strings.TrimSpace(req.RestaurantID)
	for i := range req.Items {
		req.Items[i].Name = strings.TrimSpace(req.Items[i].Name)
	}
	if issues := validation.ValidateStruct(req); len(issues) != 0 {
		writeValidationError(w, http.StatusBadRequest, "invalid_order", issues)
		return
	}
	var deliveryLocation *repositories.GeoPoint
	if req.DeliveryLocation != nil {
		if issues := validation.ValidateStruct(req.DeliveryLocation); len(issues) != 0 {
			writeValidationError(w, http.StatusBadRequest, "invalid_order", issues)
			return
		}
		point, present := toGeoPoint(req.DeliveryLocation)
		if !present {
			writeError(w, http.StatusBadRequest, "invalid_order")
			return
		}
		deliveryLocation = &point
	}

	var total int64
	repositoryItems := make([]repositories.CustomerOrderItem, len(req.Items))
	for i, item := range req.Items {
		itemTotal := item.Price * int64(item.Quantity)
		if total > math.MaxInt64-itemTotal {
			writeError(w, http.StatusBadRequest, "invalid_order")
			return
		}
		total += itemTotal
		repositoryItems[i] = repositories.CustomerOrderItem{
			Name: item.Name, Quantity: item.Quantity, Price: item.Price,
		}
	}

	hashPayload, err := json.Marshal(orderRequestForHash{
		RestaurantID:     req.RestaurantID,
		Items:            req.Items,
		DeliveryLocation: req.DeliveryLocation,
	})
	if err != nil {
		s.internalError(w, "hash order request", err)
		return
	}
	requestHash := sha256.Sum256(hashPayload)
	current := principalFromContext(r.Context())
	order, err := s.repository.CreateCustomerOrder(
		r.Context(), current.UserID, req.RestaurantID, idempotencyKey, requestHash[:], repositoryItems, total, deliveryLocation,
	)
	if stderrors.Is(err, apperrors.ErrRestaurantNotFound) {
		writeError(w, http.StatusBadRequest, "invalid_restaurant")
		return
	}
	if stderrors.Is(err, apperrors.ErrIdempotencyConflict) {
		writeError(w, http.StatusUnprocessableEntity, "idempotency_key_reused")
		return
	}
	if err != nil {
		s.internalError(w, "create customer order", err)
		return
	}
	writeJSON(w, http.StatusCreated, dtos.OrderResponse{
		ID: order.ID, Status: order.Status, Total: order.Total,
	})
}

func (s *Server) getCustomerOrder(w http.ResponseWriter, r *http.Request) {
	orderID, ok := pathID(w, r, "orderID")
	if !ok {
		return
	}
	current := principalFromContext(r.Context())
	order, err := s.repository.GetCustomerOrder(r.Context(), orderID, current.UserID, current.Role)
	if stderrors.Is(err, apperrors.ErrOrderNotFound) {
		writeError(w, http.StatusNotFound, "order_not_found")
		return
	}
	if err != nil {
		s.internalError(w, "read customer order", err)
		return
	}
	writeJSON(w, http.StatusOK, dtos.OrderResponse{ID: order.ID, Status: order.Status, Total: order.Total})
}

func (s *Server) updateCustomerOrderStatus(w http.ResponseWriter, r *http.Request) {
	orderID, ok := pathID(w, r, "orderID")
	if !ok {
		return
	}
	var req dtos.UpdateOrderStatusRequest
	if issues := validation.DecodeAndValidate(r, &req); len(issues) != 0 {
		writeValidationError(w, http.StatusBadRequest, "invalid_order_status", issues)
		return
	}
	current := principalFromContext(r.Context())
	order, err := s.repository.TransitionCustomerOrder(
		r.Context(), orderID, current.UserID, current.Role, req.Status,
	)
	if stderrors.Is(err, apperrors.ErrOrderNotFound) {
		writeError(w, http.StatusNotFound, "order_not_found")
		return
	}
	if stderrors.Is(err, apperrors.ErrOrderTransitionForbidden) {
		writeError(w, http.StatusForbidden, "order_transition_forbidden")
		return
	}
	if stderrors.Is(err, apperrors.ErrOrderNotPaid) {
		writeError(w, http.StatusConflict, "payment_required")
		return
	}
	if stderrors.Is(err, apperrors.ErrInvalidOrderTransition) {
		writeError(w, http.StatusConflict, "invalid_order_transition")
		return
	}
	if err != nil {
		s.internalError(w, "update customer order status", err)
		return
	}
	if req.Status == constants.CustomerOrderReady {
		if _, dispatchErr := s.repository.CreateNextRiderOffer(r.Context(), orderID, s.assignmentRadiusKM); dispatchErr != nil &&
			!stderrors.Is(dispatchErr, apperrors.ErrNoAvailableRider) && !stderrors.Is(dispatchErr, apperrors.ErrOfferUnavailable) {
			s.internalError(w, "dispatch ready order", dispatchErr)
			return
		}
	}
	writeJSON(w, http.StatusOK, dtos.OrderResponse{ID: order.ID, Status: order.Status, Total: order.Total})
}
