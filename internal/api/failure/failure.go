// Package failure maps classified backend errors to safe HTTP responses.
//
// Only Code and Message reach the client; raw causes stay in logs. Errors
// with no classified *Error in their chain become a generic 500.
package failure

import (
	"net/http"

	"putra-trade/internal/errs"
)

// Detail is the client-visible error body: a stable code and a safe message.
type Detail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Details maps err to an HTTP status and a safe response body via
// errs.Classified. Unclassified errors (and classified errors without a
// message) return 500 INTERNAL_ERROR with a generic message, so raw causes
// are never leaked to clients.
func Details(err error) (int, Detail) {
	if e, ok := errs.Classified(err); ok {
		msg := e.Message
		if msg == "" {
			msg = "internal server error"
		}
		return e.Kind.StatusCode(), Detail{Code: e.Code, Message: msg}
	}
	return http.StatusInternalServerError, Detail{
		Code:    "INTERNAL_ERROR",
		Message: "internal server error",
	}
}
