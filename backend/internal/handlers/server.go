package handlers

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sthits123/tomato/internal/config"
	"github.com/sthits123/tomato/internal/constants"
	"github.com/sthits123/tomato/internal/dtos"
	apperrors "github.com/sthits123/tomato/internal/errors"
	"github.com/sthits123/tomato/internal/middleware"
	"github.com/sthits123/tomato/internal/repositories"
	"github.com/sthits123/tomato/internal/validation"
)

type Server struct {
	repository           *repositories.Repository
	assignmentRadiusKM   float64
	jwtSecret            []byte
	paymentWebhookSecret []byte
	logger               *slog.Logger
}

func NewHandler(repository *repositories.Repository, settings config.Config, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		repository:           repository,
		assignmentRadiusKM:   settings.AssignmentRadiusKM,
		jwtSecret:            []byte(settings.JWTSecret),
		paymentWebhookSecret: []byte(settings.PaymentWebhookSecret),
		logger:               logger,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /readyz", s.ready)
	mux.HandleFunc("GET /docs", s.openAPIDocs)
	mux.HandleFunc("POST /v1/auth/register", s.register)
	mux.HandleFunc("POST /v1/auth/login", s.login)
	mux.Handle("POST /v1/riders", s.withRoles(s.createRider, repositories.RoleAdmin))
	mux.Handle("PATCH /v1/riders/{riderID}/location", s.withRoles(s.updateRiderLocation, repositories.RoleRider, repositories.RoleAdmin))
	mux.Handle("POST /v1/orders", s.withRoles(s.createFoodOrder, repositories.RoleCustomer, repositories.RoleAdmin))
	mux.Handle("POST /v1/orders/{orderID}/assign", s.withRoles(s.assignOrder, repositories.RoleRestaurant, repositories.RoleAdmin))
	mux.Handle("POST /v1/orders/{orderID}/complete", s.withRoles(s.completeOrder, repositories.RoleRider, repositories.RoleAdmin))
	mux.Handle("GET /v1/orders/{orderID}/tracking", s.withRoles(s.getTracking, repositories.RoleCustomer, repositories.RoleRestaurant, repositories.RoleRider, repositories.RoleAdmin))
	mux.Handle("GET /v1/orders/{orderID}/tracking/events", s.withRoles(s.streamTracking, repositories.RoleCustomer, repositories.RoleRestaurant, repositories.RoleRider, repositories.RoleAdmin))
	mux.Handle("POST /api/orders", middleware.RequireRoles(s.jwtSecret, string(repositories.RoleCustomer))(http.HandlerFunc(s.createFoodOrder)))
	mux.Handle("POST /api/orders/{orderID}/status", s.withRoles(s.updateCustomerOrderStatus, repositories.RoleCustomer, repositories.RoleRestaurant, repositories.RoleRider))
	mux.Handle("GET /api/orders/{orderID}", s.withRoles(s.getCustomerOrder, repositories.RoleCustomer, repositories.RoleRestaurant))
	mux.Handle("POST /api/riders/{riderID}/location", s.withRoles(s.updateRiderLocation, repositories.RoleRider))
	mux.Handle("GET /api/riders/{riderID}/offers", s.withRoles(s.getRiderOffers, repositories.RoleRider))
	mux.Handle("POST /api/riders/{riderID}/offers/{offerID}/accept", s.withRoles(s.acceptRiderOffer, repositories.RoleRider))
	mux.Handle("GET /api/orders/{orderID}/track", s.withRoles(s.streamCustomerOrderTracking, repositories.RoleCustomer, repositories.RoleRestaurant, repositories.RoleRider))
	mux.HandleFunc("POST /api/payments/webhook", s.paymentWebhook)
	if settings.EnableEvalActors {
		mux.Handle("POST /api/eval/actors", http.HandlerFunc(s.createEvalActors))
	}
	return s.recover(mux)
}

type geoPoint struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

func toGeoPoint(request *dtos.GeoPointRequest) (repositories.GeoPoint, bool) {
	if request == nil || request.Latitude == nil || request.Longitude == nil {
		return repositories.GeoPoint{}, false
	}
	return repositories.GeoPoint{Latitude: *request.Latitude, Longitude: *request.Longitude}, true
}

type trackingResponse struct {
	OrderID           int64                    `json:"order_id"`
	Status            repositories.OrderStatus `json:"status"`
	RiderID           *int64                   `json:"rider_id,omitempty"`
	RiderLocation     *geoPoint                `json:"rider_location,omitempty"`
	LocationUpdatedAt *time.Time               `json:"location_updated_at,omitempty"`
	ETAMinutes        *int                     `json:"eta_minutes,omitempty"`
}

/*
	type orderCreatedResponse struct {
		OrderID int64                    `json:"order_id"`
		Status  repositories.OrderStatus `json:"status"`
	}
*/
type riderCreatedResponse struct {
	RiderID int64  `json:"rider_id"`
	Status  string `json:"status"`
}

type orderAssignedResponse struct {
	OrderID    int64                    `json:"order_id"`
	RiderID    int64                    `json:"rider_id"`
	Status     repositories.OrderStatus `json:"status"`
	ETAMinutes int                      `json:"eta_minutes"`
}

type statusResponse struct {
	Status string `json:"status"`
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, statusResponse{Status: "ok"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if err := s.repository.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database_unavailable")
		return
	}
	writeJSON(w, http.StatusOK, statusResponse{Status: "ready"})
}

func (s *Server) createRider(w http.ResponseWriter, r *http.Request) {
	var req dtos.CreateRiderRequest
	if issues := validation.DecodeAndValidate(r, &req); len(issues) != 0 {
		writeValidationError(w, http.StatusBadRequest, "invalid_rider", issues)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if issues := validation.ValidateStruct(req); len(issues) != 0 {
		writeValidationError(w, http.StatusBadRequest, "invalid_rider", issues)
		return
	}
	location, locationPresent := toGeoPoint(req.Location)
	if !locationPresent {
		writeError(w, http.StatusBadRequest, "invalid_rider")
		return
	}
	if req.UserID != nil {
		var isRider bool
		var err error
		isRider, err = s.repository.RiderAccountExists(r.Context(), *req.UserID)
		if err != nil {
			s.internalError(w, "validate rider account", err)
			return
		}
		if !isRider {
			writeError(w, http.StatusBadRequest, "invalid_rider_account")
			return
		}
	}
	id, err := s.repository.CreateRider(
		r.Context(), req.Name, req.CapacityUnits, location, req.UserID,
	)
	if err != nil {
		s.internalError(w, "create rider", err)
		return
	}
	writeJSON(w, http.StatusCreated, riderCreatedResponse{RiderID: id, Status: constants.ActiveRiderStatus})
}

func (s *Server) updateRiderLocation(w http.ResponseWriter, r *http.Request) {
	riderID, ok := pathID(w, r, "riderID")
	if !ok {
		return
	}
	var location dtos.GeoPointRequest
	if issues := validation.DecodeAndValidate(r, &location); len(issues) != 0 {
		writeValidationError(w, http.StatusBadRequest, "invalid_location", issues)
		return
	}
	point, locationPresent := toGeoPoint(&location)
	if !locationPresent {
		writeError(w, http.StatusBadRequest, "invalid_location")
		return
	}
	current := principalFromContext(r.Context())
	updated, err := s.repository.UpdateRiderLocation(
		r.Context(), riderID, current.UserID, repositories.UserRole(current.Role), point,
	)
	if err != nil {
		s.internalError(w, "update rider location", err)
		return
	}
	if !updated {
		writeError(w, http.StatusNotFound, "rider_not_found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) assignOrder(w http.ResponseWriter, r *http.Request) {
	orderID, ok := pathID(w, r, "orderID")
	if !ok {
		return
	}
	assignment, err := s.repository.AssignOrder(r.Context(), orderID, s.assignmentRadiusKM)
	if stderrors.Is(err, apperrors.ErrOrderNotFound) {
		writeError(w, http.StatusNotFound, "order_not_found")
		return
	}
	if stderrors.Is(err, apperrors.ErrOrderNotReady) {
		writeError(w, http.StatusConflict, "order_not_ready")
		return
	}
	if stderrors.Is(err, apperrors.ErrNoAvailableRider) {
		writeError(w, http.StatusConflict, "no_available_rider")
		return
	}
	if err != nil {
		s.internalError(w, "assign order", err)
		return
	}

	eta := etaMinutes(
		assignment.RiderLocation.Latitude, assignment.RiderLocation.Longitude,
		assignment.DeliveryLocation.Latitude, assignment.DeliveryLocation.Longitude,
	)
	writeJSON(w, http.StatusOK, orderAssignedResponse{
		OrderID: orderID, RiderID: assignment.RiderID, Status: repositories.OrderAssigned, ETAMinutes: eta,
	})
}

func (s *Server) completeOrder(w http.ResponseWriter, r *http.Request) {
	orderID, ok := pathID(w, r, "orderID")
	if !ok {
		return
	}
	current := principalFromContext(r.Context())
	err := s.repository.CompleteOrder(r.Context(), orderID, current.UserID, repositories.UserRole(current.Role))
	if stderrors.Is(err, apperrors.ErrOrderNotAssigned) {
		writeError(w, http.StatusConflict, "order_not_assigned")
		return
	}
	if err != nil {
		s.internalError(w, "complete order", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getTracking(w http.ResponseWriter, r *http.Request) {
	orderID, ok := pathID(w, r, "orderID")
	if !ok {
		return
	}
	tracking, err := s.tracking(r.Context(), orderID, principalFromContext(r.Context()))
	if stderrors.Is(err, apperrors.ErrOrderNotFound) {
		writeError(w, http.StatusNotFound, "order_not_found")
		return
	}
	if err != nil {
		s.internalError(w, "read tracking", err)
		return
	}
	writeJSON(w, http.StatusOK, tracking)
}

func (s *Server) streamTracking(w http.ResponseWriter, r *http.Request) {
	orderID, ok := pathID(w, r, "orderID")
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming_unavailable")
		return
	}
	tracking, err := s.tracking(r.Context(), orderID, principalFromContext(r.Context()))
	if stderrors.Is(err, apperrors.ErrOrderNotFound) {
		writeError(w, http.StatusNotFound, "order_not_found")
		return
	}
	if err != nil {
		s.internalError(w, "read tracking", err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	if err := writeSSE(w, tracking); err != nil {
		return
	}
	flusher.Flush()

	ticker := time.NewTicker(constants.TrackingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			tracking, err = s.tracking(r.Context(), orderID, principalFromContext(r.Context()))
			if err != nil {
				s.logger.Error("poll tracking stream", "order_id", orderID, "error", err)
				return
			}
			if err := writeSSE(w, tracking); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) tracking(ctx context.Context, orderID int64, current principal) (trackingResponse, error) {
	data, err := s.repository.Tracking(ctx, orderID, current.UserID, current.Role)
	if err != nil {
		return trackingResponse{}, err
	}
	result := trackingResponse{OrderID: data.OrderID, Status: data.Status}
	result.RiderID = data.RiderID
	result.LocationUpdatedAt = data.LocationUpdatedAt
	if data.RiderLatitude != nil && data.RiderLongitude != nil {
		location := geoPoint{Latitude: *data.RiderLatitude, Longitude: *data.RiderLongitude}
		result.RiderLocation = &location
	}
	if result.Status == repositories.OrderAssigned && result.RiderLocation != nil {
		eta := etaMinutes(result.RiderLocation.Latitude, result.RiderLocation.Longitude, data.DeliveryLatitude, data.DeliveryLongitude)
		result.ETAMinutes = &eta
	}
	return result, nil
}

func (s *Server) recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("panic serving request", "error", recovered)
				writeError(w, http.StatusInternalServerError, "internal_error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) internalError(w http.ResponseWriter, operation string, err error) {
	s.logger.Error(operation, "error", err)
	writeError(w, http.StatusInternalServerError, "internal_error")
}

func pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || len(validation.ValidateVar(id, "gt=0")) != 0 {
		writeError(w, http.StatusBadRequest, "invalid_id")
		return 0, false
	}
	return id, true
}

func etaMinutes(fromLat, fromLon, toLat, toLon float64) int {
	lat1, lat2 := fromLat*math.Pi/180, toLat*math.Pi/180
	dLat := (toLat - fromLat) * math.Pi / 180
	dLon := (toLon - fromLon) * math.Pi / 180
	a := math.Pow(math.Sin(dLat/2), 2) +
		math.Cos(lat1)*math.Cos(lat2)*math.Pow(math.Sin(dLon/2), 2)
	distance := 2 * constants.EarthRadiusKM * math.Asin(math.Sqrt(math.Min(1, a)))
	minutes := int(math.Ceil(distance / constants.AverageSpeedKPH * 60))
	if minutes < 1 {
		return 1
	}
	return minutes
}

func writeSSE[T any](w http.ResponseWriter, event T) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: tracking\ndata: %s\n\n", data)
	return err
}

func writeJSON[T any](w http.ResponseWriter, status int, value T) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, dtos.ErrorResponse{
		Error: dtos.APIError{Code: code, Message: strings.ReplaceAll(code, "_", " ")},
	})
}

func writeValidationError(w http.ResponseWriter, status int, code string, issues []validation.ErrorResponse) {
	details := make([]dtos.ValidationIssue, len(issues))
	for index, issue := range issues {
		details[index] = dtos.ValidationIssue{Field: issue.Field, Tag: issue.Tag, Value: issue.Value}
	}
	writeJSON(w, status, dtos.ErrorResponse{
		Error: dtos.APIError{
			Code: code, Message: strings.ReplaceAll(code, "_", " "), Details: details,
		},
	})
}
