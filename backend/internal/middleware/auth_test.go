package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestRequireRoles(t *testing.T) {
	secret := []byte("test-secret")
	tests := []struct {
		name       string
		role       string
		expiresAt  *jwt.NumericDate
		method     jwt.SigningMethod
		wantStatus int
	}{
		{
			name: "customer with expiry",
			role: "customer", expiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
			method: jwt.SigningMethodHS256, wantStatus: http.StatusNoContent,
		},
		{
			name: "wrong role",
			role: "restaurant", expiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
			method: jwt.SigningMethodHS256, wantStatus: http.StatusForbidden,
		},
		{
			name: "expiry required",
			role: "customer", method: jwt.SigningMethodHS256, wantStatus: http.StatusUnauthorized,
		},
		{
			name: "HS256 only",
			role: "customer", expiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
			method: jwt.SigningMethodHS512, wantStatus: http.StatusUnauthorized,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			claims := tokenClaims{
				Role: test.role,
				RegisteredClaims: jwt.RegisteredClaims{
					Subject:   "23",
					ExpiresAt: test.expiresAt,
				},
			}
			token := jwt.NewWithClaims(test.method, claims)
			signed, err := token.SignedString(secret)
			if err != nil {
				t.Fatal(err)
			}

			handler := RequireRoles(secret, "customer")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				principal := FromContext(r.Context())
				if principal.UserID != 23 || principal.Role != "customer" {
					t.Errorf("unexpected principal: %+v", principal)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			request := httptest.NewRequest(http.MethodPost, "/api/orders", nil)
			request.Header.Set("Authorization", "Bearer "+signed)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, test.wantStatus)
			}
			if test.wantStatus != http.StatusNoContent {
				var body struct {
					Error struct {
						Code    string `json:"code"`
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
					t.Fatalf("invalid error response: %v", err)
				}
				if body.Error.Code == "" || body.Error.Message == "" {
					t.Fatalf("error response missing code or message: %s", response.Body.String())
				}
			}
		})
	}
}
