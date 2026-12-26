package handlers

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/sthits123/tomato/internal/dtos"
	"github.com/sthits123/tomato/internal/repositories"
	"github.com/sthits123/tomato/internal/validation"
	"golang.org/x/crypto/bcrypt"
)

func (s *Server) createEvalActors(w http.ResponseWriter, r *http.Request) {
	var request dtos.EvalActorsRequest
	if issues := validation.DecodeAndValidate(r, &request); len(issues) != 0 {
		writeValidationError(w, http.StatusBadRequest, "invalid_eval_actors", issues)
		return
	}
	location := repositories.GeoPoint{Latitude: *request.Near.Latitude, Longitude: *request.Near.Longitude}
	result := dtos.EvalActorsResponse{
		Riders:      make([]dtos.EvalRiderActor, 0, request.Riders),
		Restaurants: make([]dtos.EvalRestaurantActor, 0, request.Restaurants),
		Customers:   make([]dtos.EvalCustomerActor, 0, request.Customers),
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("evaluation-account-unused"), bcrypt.DefaultCost)
	if err != nil {
		s.internalError(w, "prepare evaluation actors", err)
		return
	}
	stamp := time.Now().UnixNano()

	for index := 0; index < request.Customers; index++ {
		userID, token, err := s.createEvalUser(r.Context(), stamp, "customer", index, passwordHash)
		if err != nil {
			s.internalError(w, "create evaluation customer", err)
			return
		}
		result.Customers = append(result.Customers, dtos.EvalCustomerActor{ID: userID, Token: token})
	}
	for index := 0; index < request.Restaurants; index++ {
		userID, token, err := s.createEvalUser(r.Context(), stamp, "restaurant", index, passwordHash)
		if err != nil {
			s.internalError(w, "create evaluation restaurant owner", err)
			return
		}
		restaurantID := fmt.Sprintf("eval-restaurant-%d-%d", stamp, index)
		if err := s.repository.CreateRestaurant(r.Context(), restaurantID, userID, location); err != nil {
			s.internalError(w, "create evaluation restaurant", err)
			return
		}
		result.Restaurants = append(result.Restaurants, dtos.EvalRestaurantActor{ID: restaurantID, Token: token})
	}
	for index := 0; index < request.Riders; index++ {
		userID, token, err := s.createEvalUser(r.Context(), stamp, "rider", index, passwordHash)
		if err != nil {
			s.internalError(w, "create evaluation rider account", err)
			return
		}
		riderID, err := s.repository.CreateRider(
			r.Context(), fmt.Sprintf("Evaluation rider %d", index+1), request.RiderCapacity, location, &userID,
		)
		if err != nil {
			s.internalError(w, "create evaluation rider", err)
			return
		}
		result.Riders = append(result.Riders, dtos.EvalRiderActor{ID: riderID, Token: token, Capacity: request.RiderCapacity})
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) createEvalUser(ctx context.Context, stamp int64, role string, index int, passwordHash []byte) (int64, string, error) {
	email := fmt.Sprintf("eval-%s-%d-%d@tomato.invalid", role, stamp, index)
	userID, err := s.repository.CreateUser(ctx, email, string(passwordHash), repositories.UserRole(role))
	if err != nil {
		return 0, "", err
	}
	token, _, err := s.createAccessToken(userID, repositories.UserRole(role))
	return userID, token, err
}
