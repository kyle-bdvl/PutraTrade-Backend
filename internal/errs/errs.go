// Package errs provides the kind-classified error types used across the
// PutraTrade backend.
//
// Every error that crosses a layer boundary (store -> manager -> handler) is
// normalized into an *Error carrying a Kind. Handlers translate the Kind into
// an HTTP status; nothing downstream ever reads raw driver, gRPC or provider
// error strings.
package errs

import (
	"errors"
	"fmt"
	"net/http"
)

// Kind classifies an error for HTTP responses and logging.
type Kind string

const (
	KindInvalid      Kind = "invalid"
	KindNotFound     Kind = "not_found"
	KindConflict     Kind = "conflict"
	KindUnavailable  Kind = "unavailable"
	KindInternal     Kind = "internal"
	KindUnauthorized Kind = "unauthorized"
	KindForbidden    Kind = "forbidden"
	// KindTooManyRequests is returned when a per-user rate limit is exceeded.
	KindTooManyRequests Kind = "too_many_requests"
)

// StatusCode returns the HTTP status code associated with a Kind.
func (k Kind) StatusCode() int {
	switch k {
	case KindInvalid:
		return http.StatusBadRequest
	case KindNotFound:
		return http.StatusNotFound
	case KindConflict:
		return http.StatusConflict
	case KindUnauthorized:
		return http.StatusUnauthorized
	case KindForbidden:
		return http.StatusForbidden
	case KindTooManyRequests:
		return http.StatusTooManyRequests
	case KindUnavailable:
		return http.StatusServiceUnavailable
	case KindInternal:
		return http.StatusInternalServerError
	default:
		return http.StatusInternalServerError
	}
}

// String returns the machine-readable kind name.
func (k Kind) String() string {
	return string(k)
}

// Error is a classified error. Kind drives the HTTP mapping; Message is safe
// to return to API clients.
type Error struct {
	Kind    Kind
	Message string
}

// New returns a new classified Error with the given kind and message.
func New(kind Kind, message string) *Error {
	return &Error{Kind: kind, Message: message}
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// IsKind reports whether err is (or wraps) an error of the given kind.
func IsKind(err error, kind Kind) bool {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Kind == kind
	}
	return false
}

// KindOf returns the Kind of err when it is a classified error.
func KindOf(err error) (Kind, bool) {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Kind, true
	}
	return KindInternal, false
}

// Sentinels for the error kinds used across the backend.
var (
	ErrInvalid      = New(KindInvalid, "invalid request")
	ErrNotFound     = New(KindNotFound, "not found")
	ErrConflict     = New(KindConflict, "conflict")
	ErrUnavailable  = New(KindUnavailable, "unavailable")
	ErrInternal     = New(KindInternal, "internal")
	ErrUnauthorized = New(KindUnauthorized, "unauthorized")
	ErrForbidden    = New(KindForbidden, "forbidden")
	// ErrTooManyRequests is the sentinel for KindTooManyRequests.
	ErrTooManyRequests = New(KindTooManyRequests, "too many requests")
)

// Constructors returning errors of the common kinds.
func Invalid(format string, args ...any) error {
	return New(KindInvalid, fmt.Sprintf(format, args...))
}

func NotFound(format string, args ...any) error {
	return New(KindNotFound, fmt.Sprintf(format, args...))
}

func Conflict(format string, args ...any) error {
	return New(KindConflict, fmt.Sprintf(format, args...))
}

func Unavailable(format string, args ...any) error {
	return New(KindUnavailable, fmt.Sprintf(format, args...))
}

func Internal(format string, args ...any) error {
	return New(KindInternal, fmt.Sprintf(format, args...))
}

func Unauthorized(format string, args ...any) error {
	return New(KindUnauthorized, fmt.Sprintf(format, args...))
}

func Forbidden(format string, args ...any) error {
	return New(KindForbidden, fmt.Sprintf(format, args...))
}

// TooManyRequests returns a rate-limit error of KindTooManyRequests (HTTP 429).
func TooManyRequests(format string, args ...any) error {
	return New(KindTooManyRequests, fmt.Sprintf(format, args...))
}
