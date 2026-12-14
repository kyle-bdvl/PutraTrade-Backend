package putratrade

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
)

// capturingAuthManager records the token ValidateToken received and accepts
// only "good-token".
type capturingAuthManager struct {
	fakeAuthManager
	got string
	uid uuid.UUID
}

func (c *capturingAuthManager) ValidateToken(_ context.Context, token string) (uuid.UUID, error) {
	c.got = token
	if token != "good-token" {
		return uuid.Nil, errs.Unauthorized("invalid token")
	}
	return c.uid, nil
}

func TestAuthMiddlewareAcceptsPastedHeaderVariants(t *testing.T) {
	uid := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	headers := []string{
		"Bearer good-token",
		"Bearer Bearer good-token",
		"bearer good-token",
		"good-token",
		"  Bearer   good-token  ",
	}
	for _, header := range headers {
		stub := &capturingAuthManager{uid: uid}
		var gotUser uuid.UUID
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotUser = UserFrom(r.Context())
			w.WriteHeader(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		req.Header.Set("Authorization", header)
		rec := httptest.NewRecorder()

		AuthMiddleware(stub)(next).ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("header %q: status = %d, want 200", header, rec.Code)
		}
		if stub.got != "good-token" {
			t.Errorf("header %q: ValidateToken got %q, want good-token", header, stub.got)
		}
		if gotUser != uid {
			t.Errorf("header %q: context user = %v, want %v", header, gotUser, uid)
		}
	}
}

func TestAuthMiddlewareRejectsMissingToken(t *testing.T) {
	stub := &capturingAuthManager{uid: uuid.New()}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	rec := httptest.NewRecorder()
	AuthMiddleware(stub)(next).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
