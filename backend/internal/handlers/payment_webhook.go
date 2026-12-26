package handlers

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	stderrors "errors"
	"github.com/sthits123/tomato/internal/constants"
	"github.com/sthits123/tomato/internal/dtos"
	apperrors "github.com/sthits123/tomato/internal/errors"
	"github.com/sthits123/tomato/internal/validation"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Server) paymentWebhook(w http.ResponseWriter, r *http.Request) {
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, constants.MaxOrderBodyBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_webhook_body")
		return
	}
	if !verifyPaymentSignature(rawBody, r.Header.Get("X-Signature"), s.paymentWebhookSecret, time.Now()) {
		writeError(w, http.StatusUnauthorized, "invalid_signature")
		return
	}
	requestWithBody := r.Clone(r.Context())
	requestWithBody.Body = io.NopCloser(bytes.NewReader(rawBody))
	var event dtos.PaymentWebhookRequest
	if issues := validation.DecodeAndValidateLimit(requestWithBody, &event, constants.MaxOrderBodyBytes); len(issues) != 0 {
		writeValidationError(w, http.StatusBadRequest, "invalid_payment_event", issues)
		return
	}
	if err := s.repository.ApplyPaymentSuccess(r.Context(), event.ID, event.Data.OrderID, event.Data.Amount); err != nil {
		switch {
		case stderrors.Is(err, apperrors.ErrOrderNotFound):
			writeError(w, http.StatusNotFound, "order_not_found")
		case stderrors.Is(err, apperrors.ErrPaymentAmountMismatch):
			writeError(w, http.StatusUnprocessableEntity, "payment_amount_mismatch")
		case stderrors.Is(err, apperrors.ErrDuplicatePaymentEvent):
			writeError(w, http.StatusConflict, "payment_event_replayed")
		default:
			s.internalError(w, "process payment webhook", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, statusResponse{Status: "accepted"})
}

func verifyPaymentSignature(rawBody []byte, header string, secret []byte, now time.Time) bool {
	var timestamp string
	var signature string
	for _, part := range strings.Split(header, ",") {
		key, value, found := strings.Cut(strings.TrimSpace(part), "=")
		if !found {
			continue
		}
		switch key {
		case "t":
			timestamp = value
		case "v1":
			signature = value
		}
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || signature == "" {
		return false
	}
	eventTime := time.Unix(seconds, 0)
	if delta := now.Sub(eventTime); delta > 5*time.Minute || delta < -5*time.Minute {
		return false
	}
	provided, err := hex.DecodeString(signature)
	if err != nil {
		return false
	}
	message := timestamp + "." + string(rawBody)
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(message))
	expected := mac.Sum(nil)
	return len(provided) == len(expected) && subtle.ConstantTimeCompare(provided, expected) == 1
}
