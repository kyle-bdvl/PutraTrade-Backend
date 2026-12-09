// Package auditlog is the read-only audit-log manager (SKILL 5.7). Domain
// mutations write their audit rows inside store transactions; this manager
// also exposes Write for events that have no domain row of their own (the
// auditWriter pattern later phases' gateway/agent use).
package auditlog

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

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
		return nil, nil, errs.Invalid("entity_id must be a valid UUID")
	}
	if in.From != nil && in.To != nil && in.To.Before(*in.From) {
		return nil, nil, errs.Invalid("to must not be before from")
	}
	if in.Cursor != nil && (in.Cursor.At.IsZero() || in.Cursor.ID == uuid.Nil) {
		return nil, nil, errs.Invalid("invalid cursor")
	}
	if in.Limit < 0 {
		return nil, nil, errs.Invalid("limit must not be negative")
	}
	limit := in.Limit
	if limit > 100 {
		limit = 100
	}
	return m.store.ActionLogs(ctx, store.ListActionLogsFilter{
		EntityType: entityType,
		EntityID:   in.EntityID,
		EventType:  eventType,
		From:       in.From,
		To:         in.To,
		Cursor:     in.Cursor,
		Limit:      int32(limit),
	})
}

// Get returns one audit row by id.
func (m *Manager) Get(ctx context.Context, id uuid.UUID) (store.ActionLog, error) {
	if id == uuid.Nil {
		return store.ActionLog{}, errs.Invalid("id must be a valid UUID")
	}
	return m.store.ActionLog(ctx, id)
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
		return errs.Invalid("event_type is required")
	}
	if in.EntityType == "" {
		return errs.Invalid("entity_type is required")
	}
	if in.Summary == "" {
		return errs.Invalid("summary is required")
	}
	if in.ActorType == "" {
		in.ActorType = "system"
	}
	switch in.ActorType {
	case "system", "user", "agent":
	default:
		return errs.Invalid("actor_type must be one of system, user, agent")
	}
	return m.store.WriteActionLog(ctx, in)
}
