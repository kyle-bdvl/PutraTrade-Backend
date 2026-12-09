package store

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"putra-trade/internal/store/database"
)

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
