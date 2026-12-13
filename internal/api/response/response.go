// Package response contains the shared HTTP response envelopes.
package response

import (
	"encoding/json"
	"net/http"
	"strconv"

	"putra-trade/internal/api/failure"
)

// Envelope is the standard success response body: {code, message, data}.
// Code mirrors the HTTP status (e.g. "200" for reads, "201" for creates);
// 2xx means success, there is no error detail on this envelope.
type Envelope struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

// ErrorEnvelope is the standard error response body: {error:{code,message}}.
type ErrorEnvelope struct {
	Error ErrorDetail `json:"error"`
}

// ErrorDetail describes the error in the error envelope.
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// JSON writes a JSON response envelope with the given status and data.
func JSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Envelope{
		Code:    strconv.Itoa(status),
		Message: "ok",
		Data:    data,
	})
}

// Error turns err into a safe reply (Code and Message only) and hands the
// original error to the logging middleware, which logs it once at the
// boundary. Handlers call Error and then return; they never log themselves.
func Error(w http.ResponseWriter, err error) {
	if rec, ok := w.(interface{ RecordError(error) }); ok {
		rec.RecordError(err)
	}
	status, detail := failure.Details(err)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ErrorEnvelope{
		Error: ErrorDetail{
			Code:    detail.Code,
			Message: detail.Message,
		},
	})
}
