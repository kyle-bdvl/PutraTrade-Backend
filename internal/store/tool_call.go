package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store/database"
)

// EvidenceRef is one cited entity behind a tool result. Type is a short
// entity kind (prediction, model, decision, news_article, action_log,
// instrument, glossary_term) and ID is its string identifier.
type EvidenceRef struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// ToolCall is the app-facing record of one gateway tool execution.
type ToolCall struct {
	ID           uuid.UUID
	SessionID    uuid.UUID
	MessageID    *uuid.UUID
	ToolName     string
	Arguments    json.RawMessage
	Status       string
	ErrorKind    *string
	Result       json.RawMessage
	EvidenceRefs []EvidenceRef
	DurationMs   int32
	CreatedAt    time.Time
}

// CreateToolCallInput is the input for recording one gateway tool execution.
// Result and Arguments stay raw JSON so the store never re-interprets the
// size-capped gateway payload.
type CreateToolCallInput struct {
	SessionID    uuid.UUID
	MessageID    *uuid.UUID
	ToolName     string
	Arguments    json.RawMessage
	Status       string
	ErrorKind    *string
	Result       json.RawMessage
	EvidenceRefs []EvidenceRef
	DurationMs   int32
}

var validToolCallStatuses = map[string]struct{}{
	"ok": {}, "error": {}, "denied": {}, "timeout": {},
}

// toolCallRecord converts the sqlc model into the app-facing domain.
func toolCallRecord(c database.AgentToolCall) ToolCall {
	var result json.RawMessage
	if len(c.Result) > 0 {
		result = json.RawMessage(append([]byte(nil), c.Result...))
	}
	return ToolCall{
		ID:           c.ID,
		SessionID:    c.SessionID,
		MessageID:    uuidPointer(c.MessageID),
		ToolName:     c.ToolName,
		Arguments:    c.Arguments,
		Status:       c.Status,
		ErrorKind:    c.ErrorKind,
		Result:       result,
		EvidenceRefs: evidenceRefs(c.EvidenceRefs),
		DurationMs:   c.DurationMs,
		CreatedAt:    c.CreatedAt,
	}
}

func evidenceRefs(raw json.RawMessage) []EvidenceRef {
	out := []EvidenceRef{}
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = []EvidenceRef{}
	}
	return out
}

func marshalEvidenceRefs(refs []EvidenceRef) json.RawMessage {
	if refs == nil {
		refs = []EvidenceRef{}
	}
	b, err := json.Marshal(refs)
	if err != nil {
		return json.RawMessage(`[]`)
	}
	return b
}

// CreateToolCall records one gateway tool execution.
func (s *Store) CreateToolCall(ctx context.Context, in CreateToolCallInput) (ToolCall, error) {
	if in.SessionID == uuid.Nil {
		return ToolCall{}, errs.Invalid("session_id must be a valid UUID")
	}
	if in.ToolName == "" {
		return ToolCall{}, errs.Invalid("tool_name is required")
	}
	if _, ok := validToolCallStatuses[in.Status]; !ok {
		return ToolCall{}, errs.Invalid(fmt.Sprintf("invalid tool call status %q", in.Status))
	}
	args := in.Arguments
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	row, err := s.queries.CreateToolCall(ctx, database.CreateToolCallParams{
		SessionID:    in.SessionID,
		MessageID:    uuidValue(in.MessageID),
		ToolName:     in.ToolName,
		Arguments:    args,
		Status:       in.Status,
		ErrorKind:    in.ErrorKind,
		Result:       []byte(in.Result),
		EvidenceRefs: marshalEvidenceRefs(in.EvidenceRefs),
		DurationMs:   in.DurationMs,
	})
	if err != nil {
		return ToolCall{}, s.MapError(err)
	}
	return toolCallRecord(row), nil
}

// ToolCallsBySession returns a session's recorded tool executions, newest
// first.
func (s *Store) ToolCallsBySession(ctx context.Context, sessionID uuid.UUID, limit int32) ([]ToolCall, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.queries.ListToolCallsBySession(ctx, database.ListToolCallsBySessionParams{
		SessionID: sessionID,
		RowLimit:  limit,
	})
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]ToolCall, 0, len(rows))
	for _, r := range rows {
		out = append(out, toolCallRecord(r))
	}
	return out, nil
}
