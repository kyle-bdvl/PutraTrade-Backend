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

// RuleEvaluation is one rule outcome stored in decisions.rules_evaluated as
// [{rule, passed, reason_code?, detail}]. ReasonCode is empty for passing
// rules and omitted from JSON when empty.
type RuleEvaluation struct {
	Rule       string  `json:"rule"`
	Passed     bool    `json:"passed"`
	ReasonCode *string `json:"reason_code,omitempty"`
	Detail     string  `json:"detail"`
}

// Decision is the app-facing decision record. RulesEvaluated is a typed
// slice; JSONB marshalling stays inside the store converters.
type Decision struct {
	ID             uuid.UUID
	PredictionID   uuid.UUID
	InstrumentID   uuid.UUID
	Action         string
	Status         string
	RulesVersion   string
	RulesEvaluated []RuleEvaluation
	ReasonCodes    []string
	Summary        string
	CreatedBy      string
	CreatedAt      time.Time
}

// ListDecisionsFilter narrows the decision history query. A nil InstrumentID,
// an empty Status and nil From/To impose no bound. Cursor is a keyset
// position on (created_at, id).
type ListDecisionsFilter struct {
	InstrumentID *uuid.UUID
	Status       string
	From         *time.Time
	To           *time.Time
	Cursor       *Cursor
	Limit        int32
}

// CreateDecisionInput is the input for the CreateDecision write mutation. It
// carries the decision fields and the audit row written in the same
// transaction (SKILL 4.2).
type CreateDecisionInput struct {
	PredictionID   uuid.UUID
	InstrumentID   uuid.UUID
	Action         string
	Status         string
	RulesVersion   string
	RulesEvaluated []RuleEvaluation
	ReasonCodes    []string
	Summary        string
	CreatedBy      string
	ActionLog      *ActionLogInput
}

// validDecisionStatuses is the decisions.status CHECK set.
var validDecisionStatuses = map[string]struct{}{
	"proposed": {}, "approved": {}, "executed": {}, "skipped": {}, "rejected": {},
}

// decisionRecord converts the sqlc model into the app-facing decision domain.
func decisionRecord(d database.Decision) Decision {
	reasonCodes := d.ReasonCodes
	if reasonCodes == nil {
		reasonCodes = []string{}
	}
	return Decision{
		ID:             d.ID,
		PredictionID:   d.PredictionID,
		InstrumentID:   d.InstrumentID,
		Action:         d.Action,
		Status:         d.Status,
		RulesVersion:   d.RulesVersion,
		RulesEvaluated: ruleEvaluations(d.RulesEvaluated),
		ReasonCodes:    reasonCodes,
		Summary:        d.Summary,
		CreatedBy:      d.CreatedBy,
		CreatedAt:      d.CreatedAt,
	}
}

// ruleEvaluations unmarshals the rules_evaluated JSONB array, defaulting to
// an empty slice.
func ruleEvaluations(raw json.RawMessage) []RuleEvaluation {
	out := []RuleEvaluation{}
	if len(raw) == 0 {
		return out
	}
	_ = json.Unmarshal(raw, &out)
	if out == nil {
		out = []RuleEvaluation{}
	}
	return out
}

// marshalRuleEvaluations marshals the typed rule outcomes for the JSONB
// column, defaulting to an empty array.
func marshalRuleEvaluations(evals []RuleEvaluation) json.RawMessage {
	if evals == nil {
		return json.RawMessage(`[]`)
	}
	raw, err := json.Marshal(evals)
	if err != nil {
		return json.RawMessage(`[]`)
	}
	return raw
}

// CreateDecision inserts a decision and its audit row in one transaction.
func (s *Store) CreateDecision(ctx context.Context, in CreateDecisionInput) (Decision, error) {
	var out database.Decision
	err := s.ExecTx(ctx, func(q *database.Queries) error {
		status := in.Status
		if status == "" {
			status = "proposed"
		}
		createdBy := in.CreatedBy
		if createdBy == "" {
			createdBy = "system"
		}
		reasonCodes := in.ReasonCodes
		if reasonCodes == nil {
			reasonCodes = []string{}
		}
		d, err := q.CreateDecision(ctx, database.CreateDecisionParams{
			PredictionID:   in.PredictionID,
			InstrumentID:   in.InstrumentID,
			Action:         in.Action,
			Status:         status,
			RulesVersion:   in.RulesVersion,
			RulesEvaluated: marshalRuleEvaluations(in.RulesEvaluated),
			ReasonCodes:    reasonCodes,
			Summary:        in.Summary,
			CreatedBy:      createdBy,
		})
		if err != nil {
			return err
		}
		if in.ActionLog != nil {
			log := *in.ActionLog
			if log.EntityID == nil {
				log.EntityID = &d.ID
			}
			if err := createActionLog(ctx, q, log); err != nil {
				return err
			}
		}
		out = d
		return nil
	})
	if err != nil {
		return Decision{}, err
	}
	return decisionRecord(out), nil
}

// Decision returns one decision by id. Store getters carry no "Get" prefix.
func (s *Store) Decision(ctx context.Context, id uuid.UUID) (Decision, error) {
	d, err := s.queries.GetDecision(ctx, id)
	if err != nil {
		return Decision{}, s.MapError(err)
	}
	return decisionRecord(d), nil
}

// Decisions returns a keyset-paginated decision history ordered by
// (created_at, id) descending, plus the next cursor when more rows exist.
func (s *Store) Decisions(ctx context.Context, f ListDecisionsFilter) ([]Decision, *string, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	params := database.ListDecisionsParams{
		Status:   f.Status,
		FromAt:   time.Time{},
		ToAt:     time.Time{},
		CursorAt: time.Time{},
		RowLimit: limit + 1,
	}
	if f.InstrumentID != nil {
		params.InstrumentID = *f.InstrumentID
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
	rows, err := s.queries.ListDecisions(ctx, params)
	if err != nil {
		return nil, nil, s.MapError(err)
	}
	var next *string
	if len(rows) > int(limit) {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		c := encodePredictionCursor(Cursor{At: last.CreatedAt, ID: last.ID})
		next = &c
	}
	out := make([]Decision, 0, len(rows))
	for _, r := range rows {
		out = append(out, decisionRecord(r))
	}
	return out, next, nil
}

// DecisionsByPrediction returns the decisions evaluated for one prediction,
// newest first (created_at DESC, id DESC).
func (s *Store) DecisionsByPrediction(ctx context.Context, predictionID uuid.UUID) ([]Decision, error) {
	rows, err := s.queries.ListDecisionsByPrediction(ctx, database.ListDecisionsByPredictionParams{
		PredictionID: predictionID,
		RowLimit:     20,
	})
	if err != nil {
		return nil, s.MapError(err)
	}
	out := make([]Decision, 0, len(rows))
	for _, r := range rows {
		out = append(out, decisionRecord(r))
	}
	return out, nil
}

// UpdateDecisionStatus changes a decision's status. Zero affected rows maps
// to ErrNotFound. It exists for the status lifecycle; the decision manager
// does not call it in v1 (decisions stay "proposed").
func (s *Store) UpdateDecisionStatus(ctx context.Context, id uuid.UUID, status string) error {
	if _, ok := validDecisionStatuses[status]; !ok {
		return errs.Invalid(fmt.Sprintf("invalid decision status %q", status))
	}
	n, err := s.queries.UpdateDecisionStatus(ctx, database.UpdateDecisionStatusParams{Status: status, ID: id})
	if err != nil {
		return s.MapError(err)
	}
	if n == 0 {
		return fmt.Errorf("decision not found: %w", ErrNotFound)
	}
	return nil
}
