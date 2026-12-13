// Package errs provides the classified error type used across the
// PutraTrade backend.
//
// Errors are classified where their meaning is known (store, adapter or
// manager), wrapped with %w as they bubble up, and only logged once at the
// boundary that ends the operation (HTTP middleware, worker loop or main).
// Clients see only Code and Message; Cause is for logs only.
package errs

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
)

type Kind int

const (
	KindInternal     Kind = iota // 500
	KindInvalid                  // 400
	KindUnauthorized             // 401
	KindForbidden                // 403
	KindNotFound                 // 404
	KindConflict                 // 409
	KindRateLimited              // 429
	KindUpstream                 // 502
	KindUnavailable              // 503
	KindTimeout                  // 504
)

// StatusCode returns the HTTP status associated with a Kind.
func (k Kind) StatusCode() int {
	switch k {
	case KindInvalid:
		return http.StatusBadRequest
	case KindUnauthorized:
		return http.StatusUnauthorized
	case KindForbidden:
		return http.StatusForbidden
	case KindNotFound:
		return http.StatusNotFound
	case KindConflict:
		return http.StatusConflict
	case KindRateLimited:
		return http.StatusTooManyRequests
	case KindUpstream:
		return http.StatusBadGateway
	case KindUnavailable:
		return http.StatusServiceUnavailable
	case KindTimeout:
		return http.StatusGatewayTimeout
	default: // KindInternal and unknown kinds
		return http.StatusInternalServerError
	}
}

type Error struct {
	Kind    Kind   // picks the HTTP status
	Code    string // public, stable, used by clients and metrics
	Message string // safe to show the client
	Cause   error  // technical detail, logs only

	source string // creation site ("path:line"), logs only
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Cause == nil {
		return e.Message
	}
	return fmt.Sprintf("%s: %v", e.Message, e.Cause)
}

func (e *Error) Unwrap() error { return e.Cause }

// Source returns the creation site ("path:line") of the error, for logs
// only. It is "" for errors not created via a constructor (e.g. struct
// literals) and for a nil receiver.
func (e *Error) Source() string {
	if e == nil {
		return ""
	}
	return e.source
}

func newError(k Kind, code, msg string) *Error {
	e := &Error{Kind: k, Code: code, Message: msg}
	// Skip 2: 0 = newError, 1 = the public constructor (Invalid, NotFound,
	// ...), 2 = the constructor's call site, i.e. where the error was created.
	if _, file, line, ok := runtime.Caller(2); ok {
		p := filepath.ToSlash(file)
		if i := strings.Index(p, "/internal/"); i >= 0 {
			p = p[i+1:]
		} else {
			p = filepath.Base(file)
		}
		e.source = fmt.Sprintf("%s:%d", p, line)
	}
	return e
}

func Internal(msg string) *Error     { return newError(KindInternal, "INTERNAL_ERROR", msg) }
func Invalid(msg string) *Error      { return newError(KindInvalid, "INVALID_REQUEST", msg) }
func Unauthorized(msg string) *Error { return newError(KindUnauthorized, "UNAUTHORIZED", msg) }
func Forbidden(msg string) *Error    { return newError(KindForbidden, "FORBIDDEN", msg) }
func NotFound(msg string) *Error     { return newError(KindNotFound, "NOT_FOUND", msg) }
func Conflict(msg string) *Error     { return newError(KindConflict, "CONFLICT", msg) }
func RateLimited(msg string) *Error  { return newError(KindRateLimited, "RATE_LIMITED", msg) }
func Upstream(msg string) *Error     { return newError(KindUpstream, "UPSTREAM_ERROR", msg) }
func Unavailable(msg string) *Error  { return newError(KindUnavailable, "UNAVAILABLE", msg) }
func Timeout(msg string) *Error      { return newError(KindTimeout, "TIMEOUT", msg) }

// Classified finds the first *Error in the chain.
func Classified(err error) (*Error, bool) {
	e, ok := errors.AsType[*Error](err)
	if !ok || e == nil || e.Kind < KindInternal || e.Kind > KindTimeout || e.Code == "" {
		return nil, false
	}
	return e, true
}
