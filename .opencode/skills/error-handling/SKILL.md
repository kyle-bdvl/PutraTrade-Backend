---
name: go-error-handling
description: How to create, wrap, classify, bubble and log errors in layered Go services, using an internal/errs package and a per-package error var block in every manager.go. Use this whenever writing or reviewing Go code that returns or handles errors, including new managers, stores, adapters, handlers, workers or middleware, even if the user does not mention error handling.
---

# Go error handling and bubbling

## Rules

1. **Handle or return, never both.** Stores, adapters, managers and handlers never log an error they pass on. Logging it at each layer gives several lines for one failure.
2. **Log once, at the boundary** that ends the operation: HTTP middleware, RPC/tool dispatcher, worker loop, or `main`.
3. **Wrap with `%w`** to add context. `%v` breaks the chain and loses the classification.
4. **Classify where the meaning is known**, usually the store, adapter or manager.
5. **Clients see only `Code` and `Message`.** Raw causes go to logs.
6. **Every `manager.go` declares its own error vars** (below).

## Flow

```
driver / network failure
  -> store or adapter: map to an errs error, keep the raw cause
  -> manager: return its own error var, or wrap and pass up
  -> handler: response.Error(w, err), then return
  -> middleware: log once with status and cause
```

## The errs package

`internal/errs/errs.go`. `errors.AsType` needs Go 1.26+; on older versions use `errors.As`.

```go
package errs

import (
	"errors"
	"fmt"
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

type Error struct {
	Kind    Kind   // picks the HTTP status
	Code    string // public, stable, used by clients and metrics
	Message string // safe to show the client
	Cause   error  // technical detail, logs only
}

func (e *Error) Error() string {
	if e.Cause == nil {
		return e.Message
	}
	return fmt.Sprintf("%s: %v", e.Message, e.Cause)
}

func (e *Error) Unwrap() error { return e.Cause }

func newError(k Kind, code, msg string) *Error {
	return &Error{Kind: k, Code: code, Message: msg}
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
	if !ok || e.Kind < KindInternal || e.Kind > KindTimeout || e.Code == "" {
		return nil, false
	}
	return e, true
}
```

## manager.go error vars

Each `manager.go` has one `var` block at the top holding the errors for its use cases. Changing a message or kind then means editing one line.

```go
package order

var (
	errInvalid  = errs.Invalid("invalid data type for order")
	errNotFound = errs.NotFound("order not found")
)

func (m *Manager) Order(ctx context.Context, id string) (Order, error) {
	if id == "" {
		return Order{}, errInvalid
	}
	o, err := m.store.Order(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		// Our error comes first, so its message wins; the cause is kept.
		return Order{}, fmt.Errorf("get order %s: %w: %w", id, errNotFound, err)
	}
	if err != nil {
		return Order{}, fmt.Errorf("get order %s: %w", id, err)
	}
	return o, nil
}
```

- Keep the vars **unexported** and use them **only inside that `manager.go`**. Do not reference them from other files, including tests.
- Each package has its own block. Do not import or share another manager's errors.
- Name the package or resource in the message. Declare only the errors the file uses.
- Do not create inline errors (`errors.New`, `errs.Invalid(...)`) inside manager functions.
- Never modify a var at runtime; it is shared by all requests. Add detail by wrapping.
- Callers and tests check `errs.Classified(err)` and compare `Kind`.

Go scopes unexported names to the package, not the file, so the compiler will not enforce "only in manager.go". Run this check, which prints any violation:

```sh
find . -name manager.go | while read -r m; do
  grep -oE '^[[:space:]]+err[A-Z][A-Za-z0-9]*[[:space:]]*=' "$m" | awk '{print $1}' |
  while read -r v; do
    grep -nwH "$v" "$(dirname "$m")"/*.go | grep -v "^$m:"
  done
done
```

## Store and adapter

Map raw failures at the infrastructure edge. Wrap both the classified error and the raw one.

```go
var (
	ErrNotFound = errs.NotFound("record not found")
	ErrConflict = errs.Conflict("the request conflicts with the current state")
)

func mapError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && (pg.Code == "23505" || pg.Code == "23503") {
		return fmt.Errorf("constraint %s: %w: %w", pg.ConstraintName, ErrConflict, err)
	}
	return err // unmapped errors become 500 at the boundary
}
```

Adapters do the same for upstream calls: `context.DeadlineExceeded` to `errs.Timeout`, other failures to `errs.Upstream` or `errs.Unavailable`.

## Boundary

The handler passes the error on and returns:

```go
o, err := h.manager.Order(r.Context(), id)
if err != nil {
	response.Error(w, err)
	return
}
```

`response.Error` turns the error into a safe reply and hands the original to the middleware:

```go
func Error(w http.ResponseWriter, err error) {
	if rec, ok := w.(interface{ RecordError(error) }); ok {
		rec.RecordError(err)
	}
	status, body := failure.Details(err)
	JSON(w, status, body)
}
```

`failure.Details` calls `errs.Classified`, maps `Kind` to the status shown above, and returns `Code` and `Message`. Unclassified errors return 500 `INTERNAL_ERROR` with a generic message.

The middleware wraps the writer and logs:

```go
type recorder struct {
	http.ResponseWriter
	status int
	err    error
}

func (r *recorder) WriteHeader(s int)     { r.status = s; r.ResponseWriter.WriteHeader(s) }
func (r *recorder) RecordError(err error) { r.err = err }

func Wrap(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if rec.status < 400 {
			return
		}
		level := slog.LevelWarn
		if rec.status >= 500 {
			level = slog.LevelError
		}
		logger.Log(r.Context(), level, "http.request.failed", "status", rec.status, "error", rec.err)
	})
}
```

If another middleware wraps the writer after this one, it must forward `RecordError`. Never put secrets or personal data in wrap messages, and redact causes that may carry them.

## Checklist for new code

- [ ] `manager.go` has its own error var block, used only there
- [ ] Context added with `%w`
- [ ] No logging below the boundary
- [ ] Raw causes are preserved and never sent to clients
- [ ] Tests assert on `Kind`