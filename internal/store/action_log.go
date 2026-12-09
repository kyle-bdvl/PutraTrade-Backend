package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"putra-trade/internal/store/database"
)

// ActionLog is the app-facing append-only audit record. Snapshot JSONB is
// exposed as typed maps; marshalling stays inside the store converters.
type ActionLog struct {
	ID             uuid.UUID
	CorrelationID  uuid.UUID
	OccurredAt     time.Time
	ActorType      string
	ActorID        *uuid.UUID
	EventType      string
	EntityType     string
	EntityID       *uuid.UUID
	Summary        string
	InputSnapshot  map[string]any
	OutputSnapshot map[string]any
}

// ListActionLogsFilter narrows the action-log history query. Empty strings,
// a nil EntityID and nil From/To impose no bound. Cursor is a keyset
// position on (occurred_at, id).
type ListActionLogsFilter struct {
	EntityType string
	EntityID   *uuid.UUID
	EventType  string
	From       *time.Time
	To         *time.Time
	Cursor     *Cursor
	Limit      int32
}

// actionLogRecord converts the sqlc model into the app-facing audit domain.
func actionLogRecord(a database.ActionLog) ActionLog {
	return ActionLog{
		ID:             a.ID,
		CorrelationID:  a.CorrelationID,
		OccurredAt:     a.OccurredAt,
		ActorType:      a.ActorType,
		ActorID:        uuidPointer(a.ActorID),
		EventType:      a.EventType,
		EntityType:     a.EntityType,
		EntityID:       uuidPointer(a.EntityID),
		Summary:        a.Summary,
		InputSnapshot:  objectMap(a.InputSnapshot),
		OutputSnapshot: objectMap(a.OutputSnapshot),
	}
}

// ActionLog returns one audit row by id. Store getters carry no "Get" prefix.
func (s *Store) ActionLog(ctx context.Context, id uuid.UUID) (ActionLog, error) {
	row, err := s.queries.GetActionLog(ctx, id)
	if err != nil {
		return ActionLog{}, s.MapError(err)
	}
	return actionLogRecord(row), nil
}

// ActionLogs returns a keyset-paginated audit history ordered by
// (occurred_at, id) descending, plus the next cursor when more rows exist.
func (s *Store) ActionLogs(ctx context.Context, f ListActionLogsFilter) ([]ActionLog, *string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	params := database.ListActionLogsParams{
		EntityType: f.EntityType,
		EventType:  f.EventType,
		FromAt:     time.Time{},
		ToAt:       time.Time{},
		CursorAt:   time.Time{},
		RowLimit:   limit + 1,
	}
	if f.EntityID != nil {
		params.EntityID = *f.EntityID
	}
	if f.From != nil {
		params.FromAt = *f.From
	}
	if f.To != nil {
		params.ToAt = *f.To
	}
	if f.Cursor != nil {
		params.CursorAt = f.Cursor.At
		params.CursorID = f.Cursor.ID
	}
	rows, err := s.queries.ListActionLogs(ctx, params)
	if err != nil {
		return nil, nil, s.MapError(err)
	}
	var next *string
	if len(rows) > int(limit) {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		c := encodePredictionCursor(Cursor{At: last.OccurredAt, ID: last.ID})
		next = &c
	}
	out := make([]ActionLog, 0, len(rows))
	for _, r := range rows {
		out = append(out, actionLogRecord(r))
	}
	return out, next, nil
}

// ActionLogInput is the data-layer input for an append-only action_logs row.
// Audit rows are written inside the same transaction as the domain mutation
// they describe.
type ActionLogInput struct {
	CorrelationID  uuid.UUID
	ActorType      string
	ActorID        *uuid.UUID
	EventType      string
	EntityType     string
	EntityID       *uuid.UUID
	Summary        string
	InputSnapshot  map[string]any
	OutputSnapshot map[string]any
}

// createActionLog inserts an action log row using the given query set. It keeps
// the audit write inside the caller's transaction.
func createActionLog(ctx context.Context, q *database.Queries, in ActionLogInput) error {
	if in.CorrelationID == uuid.Nil {
		in.CorrelationID = uuid.New()
	}
	if in.ActorType == "" {
		in.ActorType = "system"
	}

	_, err := q.CreateActionLog(ctx, database.CreateActionLogParams{
		CorrelationID:  in.CorrelationID,
		ActorType:      in.ActorType,
		ActorID:        uuidValue(in.ActorID),
		EventType:      in.EventType,
		EntityType:     in.EntityType,
		EntityID:       uuidValue(in.EntityID),
		Summary:        in.Summary,
		InputSnapshot:  marshalObject(in.InputSnapshot),
		OutputSnapshot: marshalObject(in.OutputSnapshot),
	})
	return err
}

// WriteActionLog appends an audit row for an event that has no domain row of
// its own, such as a failed prediction. Domain mutations write their audit row
// inside the same transaction instead.
func (s *Store) WriteActionLog(ctx context.Context, in ActionLogInput) error {
	if err := createActionLog(ctx, s.queries, in); err != nil {
		return s.MapError(err)
	}
	return nil
}

// marshalObject marshals a JSONB snapshot, defaulting to an empty object.
func marshalObject(value map[string]any) json.RawMessage {
	if value == nil {
		return json.RawMessage(`{}`)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return raw
}

// objectMap unmarshals a JSONB object into a generic map, defaulting to empty.
func objectMap(raw json.RawMessage) map[string]any {
	out := map[string]any{}
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

// stringMap unmarshals a JSONB object into a string map, defaulting to empty.
func stringMap(raw json.RawMessage) map[string]string {
	out := map[string]string{}
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	return out
}

// marshalStringMap marshals a string map for a JSONB column.
func marshalStringMap(value map[string]string) json.RawMessage {
	if value == nil {
		return json.RawMessage(`{}`)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return raw
}

// uuidValue converts a nullable UUID pointer into a pgtype.UUID.
func uuidValue(id *uuid.UUID) pgtype.UUID {
	if id == nil {
		return pgtype.UUID{}
	}
	return pgtype.UUID{Bytes: *id, Valid: true}
}
