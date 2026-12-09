package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/api/putratrade"
)

// fakeAuthMiddleware emulates AuthMiddleware's context storage: it reads the
// user ID from the X-Test-User header and stores it via putratrade.WithUser.
// Requests without the header stay anonymous (limiter falls back to IP).
func fakeAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if raw := r.Header.Get("X-Test-User"); raw != "" {
			if id, err := uuid.Parse(raw); err == nil {
				r = r.WithContext(putratrade.WithUser(r.Context(), id))
			}
		}
		next.ServeHTTP(w, r)
	})
}

func okHandler(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// newLimitedRouter mounts /limited behind fake-auth + limiter and /open
// without the limiter, mirroring the production auth-group ordering.
func newLimitedRouter(l *RateLimiter) *chi.Mux {
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(fakeAuthMiddleware)
		r.Use(l.Middleware)
		r.Post("/limited", okHandler)
	})
	r.Post("/open", okHandler)
	return r
}

func doLimited(t *testing.T, r http.Handler, path, userID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, nil)
	if userID != "" {
		req.Header.Set("X-Test-User", userID)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestRateLimiterAllowsBurstThen429(t *testing.T) {
	l := NewRateLimiter(10, 3) // 10/min, burst 3
	r := newLimitedRouter(l)
	user := uuid.NewString()

	for i := 1; i <= 3; i++ {
		rec := doLimited(t, r, "/limited", user)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: status = %d, want 200", i, rec.Code)
		}
	}

	rec := doLimited(t, r, "/limited", user)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("over-burst request: status = %d, want 429; body = %s", rec.Code, rec.Body)
	}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("429 body not JSON: %v (%s)", err, rec.Body)
	}
	if env.Error.Code != "too_many_requests" {
		t.Fatalf("429 error code = %q, want too_many_requests (body %s)", env.Error.Code, rec.Body)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 response missing Retry-After header")
	}
}

func TestRateLimiterRefillsOverTime(t *testing.T) {
	l := NewRateLimiter(60, 1) // 1 token/second, burst 1
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	r := newLimitedRouter(l)
	user := uuid.NewString()

	if rec := doLimited(t, r, "/limited", user); rec.Code != http.StatusOK {
		t.Fatalf("first request: status = %d, want 200", rec.Code)
	}
	if rec := doLimited(t, r, "/limited", user); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("immediate second request: status = %d, want 429", rec.Code)
	}

	now = now.Add(time.Second) // one token refilled
	if rec := doLimited(t, r, "/limited", user); rec.Code != http.StatusOK {
		t.Fatalf("after 1s refill: status = %d, want 200", rec.Code)
	}
	// Bucket empty again; a long wait refills only up to the burst cap (1).
	now = now.Add(time.Hour)
	if rec := doLimited(t, r, "/limited", user); rec.Code != http.StatusOK {
		t.Fatalf("after long refill: status = %d, want 200", rec.Code)
	}
	if rec := doLimited(t, r, "/limited", user); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("burst cap exceeded after refill: status = %d, want 429 (refill capped at burst)", rec.Code)
	}
}

func TestRateLimiterPerUserIsolation(t *testing.T) {
	l := NewRateLimiter(10, 1)
	r := newLimitedRouter(l)
	userA, userB := uuid.NewString(), uuid.NewString()

	if rec := doLimited(t, r, "/limited", userA); rec.Code != http.StatusOK {
		t.Fatalf("user A first: status = %d, want 200", rec.Code)
	}
	if rec := doLimited(t, r, "/limited", userA); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("user A second: status = %d, want 429", rec.Code)
	}
	// A different user has an independent bucket.
	if rec := doLimited(t, r, "/limited", userB); rec.Code != http.StatusOK {
		t.Fatalf("user B first: status = %d, want 200 (per-user isolation)", rec.Code)
	}
	// Anonymous requests fall back to the client-IP bucket (httptest IP).
	if rec := doLimited(t, r, "/limited", ""); rec.Code != http.StatusOK {
		t.Fatalf("anonymous first: status = %d, want 200", rec.Code)
	}
	if rec := doLimited(t, r, "/limited", ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("anonymous second: status = %d, want 429 (shared IP bucket)", rec.Code)
	}
}

func TestRateLimiterLeavesUnlimitedRoutesUnaffected(t *testing.T) {
	l := NewRateLimiter(10, 1)
	r := newLimitedRouter(l)
	user := uuid.NewString()

	// Exhaust the limited bucket.
	_ = doLimited(t, r, "/limited", user)
	if rec := doLimited(t, r, "/limited", user); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("limited route: status = %d, want 429", rec.Code)
	}
	// The non-limited route stays available for the same user.
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "/open", strings.NewReader(""))
		req.Header.Set("X-Test-User", user)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("open request %d: status = %d, want 200", i+1, rec.Code)
		}
	}
}

func TestRateLimiterSweepRemovesIdleBuckets(t *testing.T) {
	l := NewRateLimiter(10, 1)
	base := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	now := base
	l.now = func() time.Time { return now }

	stale := "user:stale"
	if ok, _ := l.allow(stale); !ok {
		t.Fatal("stale bucket first allow refused")
	}
	// Push the map past the sweep threshold with fresh buckets.
	now = base.Add(11 * time.Minute)
	for i := 0; i < burstSweepThreshold+1; i++ {
		l.allow("user:fresh-" + uuid.NewString())
	}
	l.mu.Lock()
	_, present := l.buckets[stale]
	l.mu.Unlock()
	if present {
		t.Fatal("idle bucket older than 10min was not swept")
	}
}
