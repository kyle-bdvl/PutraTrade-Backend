package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/store/database"
)

// Explanation is the app-facing explanation record (P1: explanation is its
// own record). Evidence is the exact evidence JSON used for the explanation.
type Explanation struct {
	ID            uuid.UUID
	UserID        uuid.UUID
	SessionID     *uuid.UUID
	PredictionID  *uuid.UUID
	DecisionID    *uuid.UUID
	Body          string
	Evidence      json.RawMessage
	LLMProvider   string
	LLMModel      string
	PromptVersion string
	CreatedAt     time.Time
}

// CreateExplanationInput is the input for the CreateExplanation write
// mutation. It carries the ActionLog written in the same transaction.
type CreateExplanationInput struct {
	UserID        uuid.UUID
	SessionID     *uuid.UUID
	PredictionID  *uuid.UUID
	DecisionID    *uuid.UUID
	Body          string
	Evidence      json.RawMessage
	LLMProvider   string
	LLMModel      string
	PromptVersion string
	ActionLog     *ActionLogInput
}

func explanationRecord(e database.Explanation) Explanation {
	return Explanation{
		ID:            e.ID,
		UserID:        e.UserID,
		SessionID:     uuidPointer(e.SessionID),
		PredictionID:  uuidPointer(e.PredictionID),
		DecisionID:    uuidPointer(e.DecisionID),
		Body:          e.Body,
		Evidence:      e.Evidence,
		LLMProvider:   e.LlmProvider,
		LLMModel:      e.LlmModel,
		PromptVersion: e.PromptVersion,
		CreatedAt:     e.CreatedAt,
	}
}

// CreateExplanation inserts an explanation and its audit row in one
// transaction (SKILL 4.2).
func (s *Store) CreateExplanation(ctx context.Context, in CreateExplanationInput) (Explanation, error) {
	var out database.Explanation
	err := s.ExecTx(ctx, func(q *database.Queries) error {
		e, err := q.CreateExplanation(ctx, database.CreateExplanationParams{
			UserID:        in.UserID,
			SessionID:     uuidValue(in.SessionID),
			PredictionID:  uuidValue(in.PredictionID),
			DecisionID:    uuidValue(in.DecisionID),
			Body:          in.Body,
			Evidence:      in.Evidence,
			LlmProvider:   in.LLMProvider,
			LlmModel:      in.LLMModel,
			PromptVersion: in.PromptVersion,
		})
		if err != nil {
			return err
		}
		if in.ActionLog != nil {
			log := *in.ActionLog
			if log.EntityID == nil {
				log.EntityID = &e.ID
			}
			if err := createActionLog(ctx, q, log); err != nil {
				return err
			}
		}
		out = e
		return nil
	})
	if err != nil {
		return Explanation{}, s.MapError(err)
	}
	return explanationRecord(out), nil
}

// Explanation returns one explanation by id. Store getters carry no "Get"
// prefix.
func (s *Store) Explanation(ctx context.Context, id uuid.UUID) (Explanation, error) {
	row, err := s.queries.GetExplanation(ctx, id)
	if err != nil {
		return Explanation{}, s.MapError(err)
	}
	return explanationRecord(row), nil
}

// Explanations returns a user's explanations ordered by created_at DESC.
func (s *Store) Explanations(ctx context.Context, userID uuid.UUID, limit int32) ([]Explanation, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.queries.ListExplanations(ctx, database.ListExplanationsParams{
		UserID:   userID,
		RowLimit: limit,
	})
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]Explanation, 0, len(rows))
	for _, r := range rows {
		out = append(out, explanationRecord(r))
	}
	return out, nil
}
