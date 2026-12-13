package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/api/response"
	"putra-trade/internal/errs"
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
// request with correlation ID, method, path, status and latency. Failed
// requests (status >= 400) are logged once here, at the boundary, with the
// original error recorded by response.Error: warn below 500, error from 500.
func Logging(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(&ww, r)
			if ww.status >= 400 {
				level := slog.LevelWarn
				if ww.status >= 500 {
					level = slog.LevelError
				}
				attrs := []any{
					"correlation_id", CorrelationIDFrom(r.Context()),
					"method", r.Method,
					"path", r.URL.Path,
					"status", ww.status,
					"latency", time.Since(start).String(),
				}
				if ww.err != nil {
					attrs = append(attrs, "error", ww.err)
					if e, ok := errs.Classified(ww.err); ok {
						attrs = append(attrs, "error_code", e.Code)
						if s := e.Source(); s != "" {
							attrs = append(attrs, "error_source", s)
						}
					}
				}
				if rc := chi.RouteContext(r.Context()); rc != nil {
					if pattern := rc.RoutePattern(); pattern != "" {
						attrs = append(attrs, "route", pattern)
					}
				}
				logger.Log(r.Context(), level, "http.request.failed", attrs...)
				return
			}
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

// statusRecorder captures the response status and the error handed to it by
// response.Error, so the logging middleware can log the failure once.
// Any other middleware that wraps the writer inside Logging must forward
// RecordError to this recorder.
type statusRecorder struct {
	http.ResponseWriter
	status int
	err    error
}

func (s *statusRecorder) WriteHeader(status int) {
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

// RecordError stores the original error for the boundary log line.
func (s *statusRecorder) RecordError(err error) {
	s.err = err
}

// Recovery returns chi-compatible middleware that recovers from panics and
// answers with a sanitized 500 response.
func Recovery() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					// The panic value stays in the wrapped cause (logs
					// only); the client sees the generic classified
					// message via response.Error.
					response.Error(w, fmt.Errorf("%w: panic %v", errs.Internal("internal server error"), rec))
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}
