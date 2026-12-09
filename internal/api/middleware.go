package api

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/api/response"
)

// contextKey is the context key type used for request-scoped values such as
// the correlation ID.
type contextKey string

const (
	// contextCorrelationIDKey holds the correlation ID in the request context.
	contextCorrelationIDKey contextKey = "correlation_id"
	// headerCorrelationID is the response header the correlation ID is echoed
	// back on, so clients can correlate their logs with ours.
	headerCorrelationID = "X-Correlation-ID"
)

// CorrelationID returns chi-compatible middleware that generates a
// correlation ID per request and stores it in the context.
func CorrelationID() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			correlationID := uuid.NewString()
			ctx := context.WithValue(r.Context(), contextCorrelationIDKey, uuid.MustParse(correlationID))
			w.Header().Set(headerCorrelationID, correlationID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// CorrelationIDFrom returns the correlation ID stored in the context.
func CorrelationIDFrom(ctx context.Context) uuid.UUID {
	if id, ok := ctx.Value(contextCorrelationIDKey).(uuid.UUID); ok {
		return id
	}
	return uuid.Nil
}

// Logging returns chi-compatible middleware that structured-logs each
// request with correlation ID, method, path, status and latency.
func Logging(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(&ww, r)
			logger.InfoContext(
				r.Context(),
				"http_request",
				"correlation_id", CorrelationIDFrom(r.Context()),
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.status,
				"latency", time.Since(start).String(),
			)
		})
	}
}

// statusRecorder captures the response status for logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

// Recovery returns chi-compatible middleware that recovers from panics and
// answers with a sanitized 500 response.
func Recovery() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					response.Error(w, http.StatusInternalServerError, "internal", "internal server error")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}
