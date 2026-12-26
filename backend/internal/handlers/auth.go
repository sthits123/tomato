package handlers

import (
	"context"
	stderrors "errors"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/sthits123/tomato/internal/constants"
	"github.com/sthits123/tomato/internal/dtos"
	apperrors "github.com/sthits123/tomato/internal/errors"
	"github.com/sthits123/tomato/internal/middleware"
	"github.com/sthits123/tomato/internal/repositories"
	"github.com/sthits123/tomato/internal/validation"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Role = repositories.UserRole

type principal struct {
	UserID int64
	Role   Role
}

type tokenClaims struct {
	Role Role `json:"role"`
	jwt.RegisteredClaims
}

type tokenResponse struct {
	AccessToken string       `json:"access_token"`
	TokenType   string       `json:"token_type"`
	ExpiresIn   int          `json:"expires_in"`
	User        tokenUserDTO `json:"user"`
}

type tokenUserDTO struct {
	UserID int64  `json:"user_id"`
	Email  string `json:"email"`
	Roles  []Role `json:"roles"`
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var req dtos.RegisterRequest
	if issues := validation.DecodeAndValidate(r, &req); len(issues) != 0 {
		writeValidationError(w, http.StatusBadRequest, "invalid_credentials", issues)
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if issues := validation.ValidateStruct(req); len(issues) != 0 {
		writeValidationError(w, http.StatusBadRequest, "invalid_credentials", issues)
		return
	}
	email := req.Email
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		s.internalError(w, "hash password", err)
		return
	}
	userID, err := s.repository.CreateUser(r.Context(), email, string(hash), Role(req.Role))
	if err != nil {
		var pgErr *pgconn.PgError
		if stderrors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeError(w, http.StatusConflict, "email_already_registered")
			return
		}
		s.internalError(w, "register user", err)
		return
	}
	s.writeToken(w, http.StatusCreated, userID, email, Role(req.Role))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req dtos.LoginRequest
	if issues := validation.DecodeAndValidate(r, &req); len(issues) != 0 {
		writeValidationError(w, http.StatusUnauthorized, "invalid_email_or_password", issues)
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if issues := validation.ValidateStruct(req); len(issues) != 0 {
		writeValidationError(w, http.StatusUnauthorized, "invalid_email_or_password", issues)
		return
	}
	email := req.Email
	userID, passwordHash, roleName, err := s.repository.UserByEmail(r.Context(), email)
	if stderrors.Is(err, apperrors.ErrUserNotFound) {
		writeError(w, http.StatusUnauthorized, "invalid_email_or_password")
		return
	}
	if err != nil {
		s.internalError(w, "find login account", err)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(req.Password)) != nil {
		writeError(w, http.StatusUnauthorized, "invalid_email_or_password")
		return
	}
	s.writeToken(w, http.StatusOK, userID, email, roleName)
}

func (s *Server) writeToken(w http.ResponseWriter, status int, userID int64, email string, role Role) {
	encoded, expiresIn, err := s.createAccessToken(userID, role)
	if err != nil {
		s.internalError(w, "sign access token", err)
		return
	}
	writeJSON(w, status, tokenResponse{
		AccessToken: encoded,
		TokenType:   "Bearer",
		ExpiresIn:   expiresIn,
		User:        tokenUserDTO{UserID: userID, Email: email, Roles: []Role{role}},
	})
}

func (s *Server) createAccessToken(userID int64, role Role) (string, int, error) {
	now := time.Now()
	expiresAt := now.Add(constants.TokenLifetime)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, tokenClaims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    constants.JWTIssuer,
			Subject:   strconv.FormatInt(userID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	})
	encoded, err := token.SignedString(s.jwtSecret)
	if err != nil {
		return "", 0, err
	}
	return encoded, int(constants.TokenLifetime.Seconds()), nil
}

func (s *Server) withRoles(next http.HandlerFunc, allowed ...Role) http.Handler {
	roles := make([]string, len(allowed)+1)
	roles[0] = string(repositories.RoleAdmin)
	for i, role := range allowed {
		roles[i+1] = string(role)
	}
	return middleware.RequireRoles(s.jwtSecret, roles...)(next)
}

func principalFromContext(ctx context.Context) principal {
	current := middleware.FromContext(ctx)
	return principal{UserID: current.UserID, Role: Role(current.Role)}
}
