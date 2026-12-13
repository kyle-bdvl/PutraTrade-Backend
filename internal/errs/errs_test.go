package errs

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestClassifiedFindsFirstErrorInChain(t *testing.T) {
	cause := errors.New("raw driver failure")
	managerErr := NotFound("prediction not found")
	err := fmt.Errorf("get prediction %s: %w: %w", "abc", managerErr, cause)

	got, ok := Classified(err)
	if !ok {
		t.Fatal("Classified returned ok=false for a classified chain")
	}
	if got != managerErr {
		t.Fatalf("Classified = %v, want the first (manager) *Error", got)
	}
	if got.Kind != KindNotFound || got.Code != "NOT_FOUND" || got.Message != "prediction not found" {
		t.Fatalf("Classified = %+v, want KindNotFound/NOT_FOUND/prediction not found", got)
	}
	if !errors.Is(err, cause) {
		t.Fatal("raw cause must remain reachable via errors.Is")
	}
}

func TestClassifiedRejectsUnclassifiedAndBrokenErrors(t *testing.T) {
	if _, ok := Classified(errors.New("boom")); ok {
		t.Fatal("unclassified error must not be Classified")
	}
	if _, ok := Classified(nil); ok {
		t.Fatal("nil must not be Classified")
	}
	broken := &Error{Kind: Kind(99), Code: "BROKEN", Message: "x"}
	if _, ok := Classified(broken); ok {
		t.Fatal("out-of-range Kind must not be Classified")
	}
	noCode := &Error{Kind: KindNotFound, Message: "x"}
	if _, ok := Classified(noCode); ok {
		t.Fatal("empty Code must not be Classified")
	}
}

func TestConstructorCodesAndStatuses(t *testing.T) {
	cases := []struct {
		err    *Error
		kind   Kind
		code   string
		status int
	}{
		{Internal("m"), KindInternal, "INTERNAL_ERROR", http.StatusInternalServerError},
		{Invalid("m"), KindInvalid, "INVALID_REQUEST", http.StatusBadRequest},
		{Unauthorized("m"), KindUnauthorized, "UNAUTHORIZED", http.StatusUnauthorized},
		{Forbidden("m"), KindForbidden, "FORBIDDEN", http.StatusForbidden},
		{NotFound("m"), KindNotFound, "NOT_FOUND", http.StatusNotFound},
		{Conflict("m"), KindConflict, "CONFLICT", http.StatusConflict},
		{RateLimited("m"), KindRateLimited, "RATE_LIMITED", http.StatusTooManyRequests},
		{Upstream("m"), KindUpstream, "UPSTREAM_ERROR", http.StatusBadGateway},
		{Unavailable("m"), KindUnavailable, "UNAVAILABLE", http.StatusServiceUnavailable},
		{Timeout("m"), KindTimeout, "TIMEOUT", http.StatusGatewayTimeout},
	}
	for _, tc := range cases {
		if tc.err.Kind != tc.kind || tc.err.Code != tc.code {
			t.Errorf("%s: got kind=%v code=%q, want %v/%q", tc.code, tc.err.Kind, tc.err.Code, tc.kind, tc.code)
		}
		if got := tc.err.Kind.StatusCode(); got != tc.status {
			t.Errorf("%s: status = %d, want %d", tc.code, got, tc.status)
		}
	}
}

func TestSourceCapturesConstructorCallSite(t *testing.T) {
	err := Invalid("bad input")
	if got := err.Source(); !strings.Contains(got, "internal/errs/errs_test.go:") {
		t.Fatalf("Source() = %q, want a source containing %q", got, "internal/errs/errs_test.go:")
	}
	literal := &Error{Kind: KindInvalid, Code: "INVALID_REQUEST", Message: "bad input"}
	if got := literal.Source(); got != "" {
		t.Fatalf("struct-literal Source() = %q, want \"\"", got)
	}
	var nilErr *Error
	if got := nilErr.Source(); got != "" {
		t.Fatalf("nil Source() = %q, want \"\"", got)
	}
}
