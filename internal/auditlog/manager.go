// Package auditlog is the read-only audit-log manager (SKILL 5.7). Domain
// mutations write their audit rows inside store transactions; this manager
// also exposes Write for events that have no domain row of their own (the
// auditWriter pattern later phases' gateway/agent use).
package auditlog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

var (
	errEntityIDInvalid    = errs.Invalid("entity_id must be a valid UUID")
	errInvalidRange       = errs.Invalid("to must not be before from")
	errInvalidCursor      = errs.Invalid("invalid cursor")
	errInvalidLimit       = errs.Invalid("limit must not be negative")
	errInvalidID          = errs.Invalid("id must be a valid UUID")
	errEventTypeRequired  = errs.Invalid("event_type is required")
	errEntityTypeRequired = errs.Invalid("entity_type is required")
	errSummaryRequired    = errs.Invalid("summary is required")
	errActorTypeInvalid   = errs.Invalid("actor_type must be one of system, user, agent")
	errNotFound           = errs.NotFound("auditlog entry not found")
)

// isNotFound reports whether err is the store's not-found error or any other
// classified not-found error in the chain.
func isNotFound(err error) bool {
	if errors.Is(err, store.ErrNotFound) {
		return true
	}
	c, ok := errs.Classified(err)
	return ok && c.Kind == errs.KindNotFound
}

// auditlogStore is the consumer-side persistence interface used by the
// manager. It is implemented by *store.Store.
type auditlogStore interface {
	ActionLog(ctx context.Context, id uuid.UUID) (store.ActionLog, error)
	ActionLogs(ctx context.Context, f store.ListActionLogsFilter) ([]store.ActionLog, *string, error)
	WriteActionLog(ctx context.Context, in store.ActionLogInput) error
}

// Manager serves the append-only audit trail.
type Manager struct {
	store auditlogStore
}

// New returns a new auditlog manager backed by the given store.
func New(s auditlogStore) *Manager {
	return &Manager{store: s}
}

// ListInput narrows the audit history query. From/To are inclusive
// occurred_at bounds passed through unchanged.
type ListInput struct {
	EntityType string
	EntityID   *uuid.UUID
	EventType  string
	From       *time.Time
	To         *time.Time
	Cursor     *store.Cursor
	Limit      int
}

// List returns a keyset-paginated audit history.
func (m *Manager) List(ctx context.Context, in ListInput) ([]store.ActionLog, *string, error) {
	entityType := strings.TrimSpace(in.EntityType)
	eventType := strings.TrimSpace(in.EventType)
	if in.EntityID != nil && *in.EntityID == uuid.Nil {
		return nil, nil, fmt.Errorf("list audit logs: %w", errEntityIDInvalid)
	}
	if in.From != nil && in.To != nil && in.To.Before(*in.From) {
		return nil, nil, fmt.Errorf("list audit logs: %w", errInvalidRange)
	}
	if in.Cursor != nil && (in.Cursor.At.IsZero() || in.Cursor.ID == uuid.Nil) {
		return nil, nil, fmt.Errorf("list audit logs: %w", errInvalidCursor)
	}
	if in.Limit < 0 {
		return nil, nil, fmt.Errorf("list audit logs: %w", errInvalidLimit)
	}
	limit := in.Limit
	if limit > 100 {
		limit = 100
	}
	rows, next, err := m.store.ActionLogs(ctx, store.ListActionLogsFilter{
		EntityType: entityType,
		EntityID:   in.EntityID,
		EventType:  eventType,
		From:       in.From,
		To:         in.To,
		Cursor:     in.Cursor,
		Limit:      int32(limit),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list audit logs: %w", err)
	}
	return rows, next, nil
}

// Get returns one audit row by id.
func (m *Manager) Get(ctx context.Context, id uuid.UUID) (store.ActionLog, error) {
	if id == uuid.Nil {
		return store.ActionLog{}, fmt.Errorf("get audit log: %w", errInvalidID)
	}
	entry, err := m.store.ActionLog(ctx, id)
	if err != nil {
		if isNotFound(err) {
			return store.ActionLog{}, fmt.Errorf("get audit log %s: %w: %w", id, errNotFound, err)
		}
		return store.ActionLog{}, fmt.Errorf("get audit log %s: %w", id, err)
	}
	return entry, nil
}

// Write appends an audit row for an event with no domain row (auditWriter-
// compatible: later gateway/agent code calls this with a store.ActionLogInput).
// It trims fields, defaults an empty ActorType to "system" and validates the
// actor type against the action_logs CHECK constraint.
func (m *Manager) Write(ctx context.Context, in store.ActionLogInput) error {
	in.EventType = strings.TrimSpace(in.EventType)
	in.EntityType = strings.TrimSpace(in.EntityType)
	in.Summary = strings.TrimSpace(in.Summary)
	in.ActorType = strings.TrimSpace(in.ActorType)
	if in.EventType == "" {
		return fmt.Errorf("write audit log: %w", errEventTypeRequired)
	}
	if in.EntityType == "" {
		return fmt.Errorf("write audit log: %w", errEntityTypeRequired)
	}
	if in.Summary == "" {
		return fmt.Errorf("write audit log: %w", errSummaryRequired)
	}
	if in.ActorType == "" {
		in.ActorType = "system"
	}
	switch in.ActorType {
	case "system", "user", "agent":
	default:
		return fmt.Errorf("write audit log: %w", errActorTypeInvalid)
	}
	if err := m.store.WriteActionLog(ctx, in); err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}
	return nil
}
