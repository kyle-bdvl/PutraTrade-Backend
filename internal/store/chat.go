package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"putra-trade/internal/errs"
	"putra-trade/internal/store/database"
)

// ChatSession is the app-facing chat session record.
type ChatSession struct {
	ID           uuid.UUID
	UserID       uuid.UUID
	Title        string
	InstrumentID *uuid.UUID
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ToolCallRecord is one assistant-requested tool call stored in a chat
// message's tool_calls JSONB.
type ToolCallRecord struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Arguments        json.RawMessage `json:"arguments"`
	ThoughtSignature string          `json:"thought_signature,omitempty"`
}

// ChatMessage is the app-facing chat message record. ToolCalls is a typed
// slice; JSONB marshalling stays inside the store converters.
type ChatMessage struct {
	ID            uuid.UUID
	SessionID     uuid.UUID
	Seq           int32
	Role          string
	Content       string
	ToolCalls     []ToolCallRecord
	ToolCallID    *string
	LLMProvider   *string
	LLMModel      *string
	PromptVersion *string
	InputTokens   *int32
	OutputTokens  *int32
	CreatedAt     time.Time
}

// CreateChatSessionInput is the input for CreateChatSession.
type CreateChatSessionInput struct {
	UserID       uuid.UUID
	Title        string
	InstrumentID *uuid.UUID
}

// CreateChatMessageInput is the input for CreateChatMessage. Seq is
// computed by the store inside the insert transaction (see CreateChatMessage).
type CreateChatMessageInput struct {
	SessionID     uuid.UUID
	Seq           int32
	Role          string
	Content       string
	ToolCalls     []ToolCallRecord
	ToolCallID    *string
	LLMProvider   *string
	LLMModel      *string
	PromptVersion *string
	InputTokens   *int32
	OutputTokens  *int32
}

var validChatRoles = map[string]struct{}{"user": {}, "assistant": {}, "tool": {}}

func chatSessionRecord(s database.ChatSession) ChatSession {
	return ChatSession{
		ID:           s.ID,
		UserID:       s.UserID,
		Title:        s.Title,
		InstrumentID: uuidPointer(s.InstrumentID),
		CreatedAt:    s.CreatedAt,
		UpdatedAt:    s.UpdatedAt,
	}
}

func chatMessageRecord(m database.ChatMessage) ChatMessage {
	return ChatMessage{
		ID:            m.ID,
		SessionID:     m.SessionID,
		Seq:           m.Seq,
		Role:          m.Role,
		Content:       m.Content,
		ToolCalls:     toolCallRecords(m.ToolCalls),
		ToolCallID:    m.ToolCallID,
		LLMProvider:   m.LlmProvider,
		LLMModel:      m.LlmModel,
		PromptVersion: m.PromptVersion,
		InputTokens:   int4Pointer(m.InputTokens),
		OutputTokens:  int4Pointer(m.OutputTokens),
		CreatedAt:     m.CreatedAt,
	}
}

func toolCallRecords(raw []byte) []ToolCallRecord {
	out := []ToolCallRecord{}
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = []ToolCallRecord{}
	}
	for i := range out {
		if len(out[i].Arguments) == 0 {
			out[i].Arguments = json.RawMessage(`{}`)
		}
	}
	return out
}

func marshalToolCallRecords(calls []ToolCallRecord) []byte {
	if len(calls) == 0 {
		return nil
	}
	raw, err := json.Marshal(calls)
	if err != nil {
		return nil
	}
	return raw
}

func int4Pointer(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	n := v.Int32
	return &n
}

func newInt4(p *int32) pgtype.Int4 {
	if p == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: *p, Valid: true}
}

// CreateChatSession creates a chat session for a user.
func (s *Store) CreateChatSession(ctx context.Context, in CreateChatSessionInput) (ChatSession, error) {
	if in.UserID == uuid.Nil {
		return ChatSession{}, errs.Invalid("user_id must be a valid UUID")
	}
	row, err := s.queries.CreateChatSession(ctx, database.CreateChatSessionParams{
		UserID:       in.UserID,
		Title:        in.Title,
		InstrumentID: uuidValue(in.InstrumentID),
	})
	if err != nil {
		return ChatSession{}, s.MapError(err)
	}
	return chatSessionRecord(row), nil
}

// ChatSession returns one session by id. Store getters carry no "Get" prefix.
func (s *Store) ChatSession(ctx context.Context, id uuid.UUID) (ChatSession, error) {
	row, err := s.queries.GetChatSession(ctx, id)
	if err != nil {
		return ChatSession{}, s.MapError(err)
	}
	return chatSessionRecord(row), nil
}

// ChatSessions returns a user's sessions ordered by updated_at DESC.
func (s *Store) ChatSessions(ctx context.Context, userID uuid.UUID, limit int32) ([]ChatSession, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.queries.ListChatSessions(ctx, database.ListChatSessionsParams{
		UserID:   userID,
		RowLimit: limit,
	})
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]ChatSession, 0, len(rows))
	for _, r := range rows {
		out = append(out, chatSessionRecord(r))
	}
	return out, nil
}

// DeleteChatSession deletes a session (messages cascade).
func (s *Store) DeleteChatSession(ctx context.Context, id uuid.UUID) error {
	if err := s.queries.DeleteChatSession(ctx, id); err != nil {
		return s.MapError(err)
	}
	return nil
}

// CreateChatMessage inserts a message. Seq is computed inside one
// transaction under a per-session advisory lock, so concurrent appends
// cannot collide on UNIQUE(session_id, seq); in.Seq is ignored (kept for
// caller compatibility).
func (s *Store) CreateChatMessage(ctx context.Context, in CreateChatMessageInput) (ChatMessage, error) {
	if in.SessionID == uuid.Nil {
		return ChatMessage{}, errs.Invalid("session_id must be a valid UUID")
	}
	if _, ok := validChatRoles[in.Role]; !ok {
		return ChatMessage{}, errs.Invalid(fmt.Sprintf("invalid chat message role %q", in.Role))
	}
	var out database.ChatMessage
	err := s.ExecTx(ctx, func(q *database.Queries) error {
		if err := q.LockChatSession(ctx, in.SessionID.String()); err != nil {
			return err
		}
		seq, err := q.NextMessageSeq(ctx, in.SessionID)
		if err != nil {
			return err
		}
		row, err := q.CreateChatMessage(ctx, database.CreateChatMessageParams{
			SessionID:     in.SessionID,
			Seq:           seq,
			Role:          in.Role,
			Content:       in.Content,
			ToolCalls:     marshalToolCallRecords(in.ToolCalls),
			ToolCallID:    in.ToolCallID,
			LlmProvider:   in.LLMProvider,
			LlmModel:      in.LLMModel,
			PromptVersion: in.PromptVersion,
			InputTokens:   newInt4(in.InputTokens),
			OutputTokens:  newInt4(in.OutputTokens),
		})
		if err != nil {
			return err
		}
		out = row
		return nil
	})
	if err != nil {
		return ChatMessage{}, err
	}
	return chatMessageRecord(out), nil
}

// ChatMessages returns a session's messages ordered by seq ASC.
func (s *Store) ChatMessages(ctx context.Context, sessionID uuid.UUID) ([]ChatMessage, error) {
	rows, err := s.queries.ListChatMessages(ctx, sessionID)
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]ChatMessage, 0, len(rows))
	for _, r := range rows {
		out = append(out, chatMessageRecord(r))
	}
	return out, nil
}

// NextMessageSeq returns the next seq for a session (max+1, or 1 when empty).
func (s *Store) NextMessageSeq(ctx context.Context, sessionID uuid.UUID) (int32, error) {
	n, err := s.queries.NextMessageSeq(ctx, sessionID)
	if err != nil {
		return 0, s.MapError(err)
	}
	return n, nil
}
