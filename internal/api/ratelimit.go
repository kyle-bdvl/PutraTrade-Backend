package api

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/api/failure"
	"putra-trade/internal/api/putratrade"
	"putra-trade/internal/errs"
)

// Default strict per-user limits (SKILL 8.2, 12). These mirror the defaults
// in internal/config.RateLimitConfig; NewRateLimiter falls back to them for
// non-positive arguments.
const (
	DefaultPredictionRatePerMin = 10
	DefaultPredictionBurst      = 5
	DefaultAgentRatePerMin      = 30
	DefaultAgentBurst           = 10
)

// burstSweepThreshold is the bucket-map size above which a request sweeps
// buckets idle for longer than bucketIdleTTL.
const (
	burstSweepThreshold = 1024
	bucketIdleTTL       = 10 * time.Minute
)

// tokenBucket holds the refilling allowance for one key.
type tokenBucket struct {
	tokens float64
	last   time.Time
}

// RateLimiter is an in-memory per-key token-bucket limiter. State is held in
// process memory only: limits reset on restart and are not shared between
// instances (v1, single-instance deployment).
type RateLimiter struct {
	mu         sync.Mutex
	buckets    map[string]*tokenBucket
	ratePerMin float64
	burst      float64
	now        func() time.Time
}

// NewRateLimiter returns a limiter admitting ratePerMin requests per minute
// (refilled continuously) with an initial burst allowance. Non-positive
// arguments fall back to 1 request/minute and a burst of 1.
func NewRateLimiter(ratePerMin, burst int) *RateLimiter {
	if ratePerMin <= 0 {
		ratePerMin = 1
	}
	if burst <= 0 {
		burst = 1
	}
	return &RateLimiter{
		buckets:    make(map[string]*tokenBucket),
		ratePerMin: float64(ratePerMin),
		burst:      float64(burst),
		now:        time.Now,
	}
}

// Middleware returns chi-compatible middleware that answers 429 (error
// envelope code "too_many_requests", plus a Retry-After header) once the
// caller's bucket is empty. The key is the authenticated user ID stored in
// the context by the JWT auth middleware when present, otherwise the client
// IP from RemoteAddr. Apply it inside the auth group so the user is known.
func (l *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed, retryAfter := l.allow(rateLimitKey(r))
		if !allowed {
			if retryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retryAfter.Seconds()))))
			}
			failure.Respond(w, fmt.Errorf("%w: %s", errs.ErrTooManyRequests, "rate limit exceeded"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// allow consumes one token for key, refilling by elapsed time first. On
// refusal it returns the wait until the next token is available.
func (l *RateLimiter) allow(key string) (bool, time.Duration) {
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.buckets) > burstSweepThreshold {
		l.sweepLocked(now)
	}

	b, ok := l.buckets[key]
	if !ok {
		l.buckets[key] = &tokenBucket{tokens: l.burst - 1, last: now}
		return true, 0
	}

	if elapsed := now.Sub(b.last); elapsed > 0 {
		b.tokens = math.Min(l.burst, b.tokens+elapsed.Minutes()*l.ratePerMin)
		b.last = now
	}
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	retry := time.Duration((1 - b.tokens) / l.ratePerMin * float64(time.Minute))
	return false, retry
}

// sweepLocked deletes buckets idle for longer than bucketIdleTTL. The caller
// must hold l.mu.
func (l *RateLimiter) sweepLocked(now time.Time) {
	for key, b := range l.buckets {
		if now.Sub(b.last) > bucketIdleTTL {
			delete(l.buckets, key)
		}
	}
}

// rateLimitKey derives the bucket key: the authenticated user ID when the
// auth middleware has stored one, else the client IP host.
func rateLimitKey(r *http.Request) string {
	if userID := putratrade.UserFrom(r.Context()); userID != uuid.Nil {
		return "user:" + userID.String()
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if host == "" {
		host = "unknown"
	}
	return "ip:" + host
}
