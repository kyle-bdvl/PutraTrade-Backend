package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"putra-trade/internal/api/response"
	"putra-trade/internal/errs"
)

func TestLoggingFailureIncludesRouteErrorCodeAndSource(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	root := chi.NewRouter()
	root.Use(CorrelationID())
	root.Use(Logging(logger))
	root.Use(Recovery())

	sub := chi.NewRouter()
	sub.Get("/instruments/{ticker}", func(w http.ResponseWriter, r *http.Request) {
		response.Error(w, fmt.Errorf("parse ticker path parameter: %w", errs.Invalid("ticker must match ^[0-9A-Z]{1,8}\\.KL$")))
	})
	root.Mount("/api/v1", sub)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/instruments/0097.KS", nil)
	rec := httptest.NewRecorder()
	root.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body)
	}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("response body not JSON: %v (%s)", err, rec.Body)
	}
	if env.Error.Code != "INVALID_REQUEST" {
		t.Fatalf("response error code = %q, want INVALID_REQUEST (body %s)", env.Error.Code, rec.Body)
	}

	logLine := strings.TrimSpace(buf.String())
	if logLine == "" {
		t.Fatal("expected a log line, got none")
	}
	if strings.Contains(logLine, "\n") {
		t.Fatalf("expected a single log line, got:\n%s", logLine)
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(logLine), &entry); err != nil {
		t.Fatalf("log line not JSON: %v (%s)", err, logLine)
	}

	if got, want := entry["correlation_id"], rec.Header().Get(headerCorrelationID); got != want {
		t.Fatalf("correlation_id = %v, want %q (response %s header)", got, want, headerCorrelationID)
	}
	if entry["correlation_id"] == "00000000-0000-0000-0000-000000000000" {
		t.Fatalf("correlation_id is all-zeroes: %v", entry["correlation_id"])
	}
	if route, _ := entry["route"].(string); !strings.Contains(route, "/instruments/{ticker}") {
		t.Fatalf("route = %q, want it to contain %q (log entry: %s)", route, "/instruments/{ticker}", logLine)
	}
	if got := entry["error_code"]; got != "INVALID_REQUEST" {
		t.Fatalf("error_code = %v, want INVALID_REQUEST (log entry: %s)", got, logLine)
	}
	if src, _ := entry["error_source"].(string); !strings.Contains(src, "internal/api/middleware_test.go:") {
		t.Fatalf("error_source = %q, want it to contain %q (log entry: %s)", src, "internal/api/middleware_test.go:", logLine)
	}
	errStr, _ := entry["error"].(string)
	if !strings.Contains(errStr, "parse ticker path parameter") {
		t.Fatalf("error = %q, want it to contain %q", errStr, "parse ticker path parameter")
	}
	if !strings.Contains(errStr, `ticker must match ^[0-9A-Z]{1,8}\.KL$`) {
		t.Fatalf("error = %q, want it to contain the ticker message", errStr)
	}
	if got := entry["level"]; got != "WARN" {
		t.Fatalf("level = %v, want WARN (log entry: %s)", got, logLine)
	}
}
