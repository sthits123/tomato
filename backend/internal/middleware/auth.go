package middleware

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"github.com/sthits123/tomato/internal/constants"
)

type Principal struct {
	UserID int64
	Role   string
}

type principalContextKey struct{}

type tokenClaims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

// RequireRoles lets a request through only if the user has an allowed role.
func RequireRoles(secret []byte, allowed ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 1. Who is this?
			user, err := authenticate(r, secret)
			if err != nil {
				writeAuthError(w, http.StatusUnauthorized, "invalid_access_token")
				return
			}

			// 2. Are they allowed?
			if !slices.Contains(allowed, user.Role) {
				writeAuthError(w, http.StatusForbidden, "insufficient_role")
				return
			}

			// 3. Pass the user to the handler.
			ctx := context.WithValue(r.Context(), principalContextKey{}, user)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// authenticate reads and verifies the token.
func authenticate(r *http.Request, secret []byte) (Principal, error) {
	raw, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !found {
		return Principal{}, errors.New("missing bearer token")
	}

	var claims tokenClaims
	_, err := jwt.ParseWithClaims(raw, &claims,
		func(*jwt.Token) (any, error) { return secret, nil },
		jwt.WithValidMethods([]string{"HS256"}),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return Principal{}, err
	}
	if !validRole(claims.Role) {
		return Principal{}, errors.New("invalid role")
	}

	userID, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil || userID <= 0 {
		return Principal{}, errors.New("invalid user id")
	}

	return Principal{UserID: userID, Role: claims.Role}, nil
}

func FromContext(ctx context.Context) Principal {
	principal, _ := ctx.Value(principalContextKey{}).(Principal)
	return principal
}

func validRole(role string) bool {
	switch role {
	case constants.RoleCustomer, constants.RoleRestaurant, constants.RoleRider, constants.RoleAdmin:
		return true
	default:
		return false
	}
}

func writeAuthError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"` + strings.ReplaceAll(code, "_", " ") + `"}}` + "\n"))
}
