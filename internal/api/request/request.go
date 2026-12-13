// Package request contains HTTP helpers shared by the presentation layer:
// JSON decoding, path/query parameter extraction and cursor helpers.
package request

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
)

// tickerPattern is the validated ticker format: '<ticker>.KL', e.g. '1155.KL'.
// The '^KLSE' style benchmark tickers are intentionally not accepted here; the
// benchmark is kind=index and never exposed by ticker routes.
var tickerPattern = regexp.MustCompile(`^[0-9A-Z]{1,8}\.KL$`)

// Decode decodes the JSON request body into dst.
func Decode(r *http.Request, dst any) error {
	if r.Body == nil {
		return errs.Invalid("request body is required")
	}
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		return fmt.Errorf("%w: %w", errs.Invalid("request body must be valid JSON"), err)
	}
	return nil
}

// ID extracts and parses a UUID path parameter.
func ID(r *http.Request, key string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(key))
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %w", errs.Invalid(fmt.Sprintf("%s must be a valid UUID", key)), err)
	}
	return id, nil
}

// Ticker extracts, normalizes and validates a ticker path parameter.
func Ticker(r *http.Request, key string) (string, error) {
	ticker := strings.ToUpper(strings.TrimSpace(r.PathValue(key)))
	if !tickerPattern.MatchString(ticker) {
		return "", errs.Invalid(fmt.Sprintf("%s must match ^[0-9A-Z]{1,8}\\.KL$", key))
	}
	return ticker, nil
}

// QueryString extracts a string query parameter.
func QueryString(r *http.Request, key string) string {
	return r.URL.Query().Get(key)
}

// QueryInt extracts an integer query parameter with a default value.
func QueryInt(r *http.Request, key string, defaultValue int) int {
	value := r.URL.Query().Get(key)
	if value == "" {
		return defaultValue
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return defaultValue
	}
	return parsed
}

// QueryDate extracts a date (YYYY-MM-DD) query parameter.
func QueryDate(r *http.Request, key string) (time.Time, error) {
	value := r.URL.Query().Get(key)
	if value == "" {
		return time.Time{}, errs.Invalid(fmt.Sprintf("%s is required", key))
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %w", errs.Invalid(fmt.Sprintf("%s must be a date formatted as YYYY-MM-DD", key)), err)
	}
	return parsed, nil
}

// Cursor is an opaque pagination cursor: a timestamp plus an entity id.
type Cursor struct {
	At time.Time
	ID uuid.UUID
}

// EncodeCursor encodes a cursor as an opaque base64 string of (timestamp, id).
func EncodeCursor(c Cursor) (string, error) {
	raw := []byte(c.At.UTC().Format(time.RFC3339Nano) + "|" + c.ID.String())
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// DecodeCursor decodes a cursor produced by EncodeCursor.
func DecodeCursor(encoded string) (Cursor, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return Cursor{}, fmt.Errorf("%w: %w", errs.Invalid("invalid cursor"), err)
	}
	parts := strings.SplitN(string(decoded), "|", 2)
	if len(parts) != 2 {
		return Cursor{}, errs.Invalid("invalid cursor")
	}
	id, err := uuid.Parse(parts[1])
	if err != nil {
		return Cursor{}, fmt.Errorf("%w: %w", errs.Invalid("invalid cursor"), err)
	}
	at, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return Cursor{}, fmt.Errorf("%w: %w", errs.Invalid("invalid cursor"), err)
	}
	return Cursor{At: at, ID: id}, nil
}
