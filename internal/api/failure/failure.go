// Package failure maps classified backend errors to HTTP responses.
package failure

import (
	"net/http"

	"putra-trade/internal/api/response"
	"putra-trade/internal/errs"
)

// Status maps an error to an HTTP status code using the error kind.
func Status(err error) int {
	kind, ok := errs.KindOf(err)
	if !ok {
		return http.StatusInternalServerError
	}
	return kind.StatusCode()
}

// ErrorCode returns the machine-readable error code for an error.
func ErrorCode(err error) string {
	kind, ok := errs.KindOf(err)
	if !ok {
		return string(errs.KindInternal)
	}
	return string(kind)
}

// ErrorMessage returns the safe message for an error.
func ErrorMessage(err error) string {
	kind, ok := errs.KindOf(err)
	if !ok {
		return string(errs.KindInternal)
	}
	if kind != errs.KindInternal {
		return kind.String()
	}
	return err.Error()
}

// Respond writes the error envelope for the given error.
func Respond(w http.ResponseWriter, err error) {
	kind, ok := errs.KindOf(err)
	if !ok {
		kind = errs.KindInternal
	}

	response.Error(w, kind.StatusCode(), string(kind), ErrorMessage(err))
}
