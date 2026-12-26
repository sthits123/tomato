package handlers

import (
	stderrors "errors"
	"net/http"
	"time"

	"github.com/sthits123/tomato/internal/constants"
	apperrors "github.com/sthits123/tomato/internal/errors"
	"github.com/sthits123/tomato/internal/repositories"
)

type riderOffersResponse struct {
	Offers []repositories.RiderOffer `json:"offers"`
}

type offerAcceptedResponse struct {
	OrderID int64  `json:"order_id"`
	Status  string `json:"status"`
}

type customerTrackingResponse struct {
	OrderID           int64      `json:"order_id"`
	Status            string     `json:"status"`
	RiderID           *int64     `json:"rider_id,omitempty"`
	RiderLocation     *geoPoint  `json:"rider_location,omitempty"`
	LocationUpdatedAt *time.Time `json:"location_updated_at,omitempty"`
	ETAMinutes        *int       `json:"eta_minutes,omitempty"`
}

func (s *Server) getRiderOffers(w http.ResponseWriter, r *http.Request) {
	riderID, ok := pathID(w, r, "riderID")
	if !ok {
		return
	}
	current := principalFromContext(r.Context())
	offers, err := s.repository.RiderOffers(r.Context(), riderID, current.UserID)
	if stderrors.Is(err, apperrors.ErrOfferNotFound) {
		writeError(w, http.StatusForbidden, "rider_not_found")
		return
	}
	if err != nil {
		s.internalError(w, "list rider offers", err)
		return
	}
	writeJSON(w, http.StatusOK, riderOffersResponse{Offers: offers})
}

func (s *Server) acceptRiderOffer(w http.ResponseWriter, r *http.Request) {
	riderID, ok := pathID(w, r, "riderID")
	if !ok {
		return
	}
	offerID, ok := pathID(w, r, "offerID")
	if !ok {
		return
	}
	current := principalFromContext(r.Context())
	orderID, err := s.repository.AcceptRiderOffer(r.Context(), offerID, riderID, current.UserID)
	if stderrors.Is(err, apperrors.ErrOfferExpired) {
		if dispatchErr := s.repository.DispatchExpiredOffers(r.Context(), s.assignmentRadiusKM); dispatchErr != nil {
			s.internalError(w, "dispatch after expired offer", dispatchErr)
			return
		}
		writeError(w, http.StatusGone, "offer_expired")
		return
	}
	if stderrors.Is(err, apperrors.ErrOfferNotFound) {
		writeError(w, http.StatusNotFound, "offer_not_found")
		return
	}
	if stderrors.Is(err, apperrors.ErrNoAvailableRider) || stderrors.Is(err, apperrors.ErrOfferUnavailable) {
		writeError(w, http.StatusConflict, "offer_unavailable")
		return
	}
	if err != nil {
		s.internalError(w, "accept rider offer", err)
		return
	}
	writeJSON(w, http.StatusOK, offerAcceptedResponse{OrderID: orderID, Status: "READY"})
}

func (s *Server) streamCustomerOrderTracking(w http.ResponseWriter, r *http.Request) {
	orderID, ok := pathID(w, r, "orderID")
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming_unavailable")
		return
	}
	current := principalFromContext(r.Context())
	tracking, err := s.customerOrderTracking(r, orderID, current)
	if stderrors.Is(err, apperrors.ErrOrderNotFound) {
		writeError(w, http.StatusNotFound, "order_not_found")
		return
	}
	if err != nil {
		s.internalError(w, "read customer order tracking", err)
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
			tracking, err = s.customerOrderTracking(r, orderID, current)
			if err != nil {
				s.logger.Error("poll customer order tracking", "order_id", orderID, "error", err)
				return
			}
			if err := writeSSE(w, tracking); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) customerOrderTracking(r *http.Request, orderID int64, current principal) (customerTrackingResponse, error) {
	data, err := s.repository.TrackCustomerOrder(r.Context(), orderID, current.UserID, current.Role)
	if err != nil {
		return customerTrackingResponse{}, err
	}
	result := customerTrackingResponse{
		OrderID: data.OrderID, Status: data.Status, RiderID: data.RiderID,
		LocationUpdatedAt: data.LocationUpdatedAt,
	}
	if data.RiderLatitude != nil && data.RiderLongitude != nil {
		result.RiderLocation = &geoPoint{Latitude: *data.RiderLatitude, Longitude: *data.RiderLongitude}
		eta := etaMinutes(*data.RiderLatitude, *data.RiderLongitude, data.DeliveryLatitude, data.DeliveryLongitude)
		result.ETAMinutes = &eta
	}
	return result, nil
}
