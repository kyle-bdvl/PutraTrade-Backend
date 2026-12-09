package putratrade

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/api/failure"
	"putra-trade/internal/api/request"
	"putra-trade/internal/api/response"
	"putra-trade/internal/decision"
	"putra-trade/internal/store"
)

// decisionManager is the unexported consumer-side interface for the decision
// manager.
type decisionManager interface {
	Evaluate(ctx context.Context, predictionID uuid.UUID, actorID *uuid.UUID) (decision.Detail, error)
	Decision(ctx context.Context, id uuid.UUID) (decision.Detail, error)
	Decisions(ctx context.Context, in decision.ListInput) ([]decision.Detail, *string, error)
}

// decisionHandler serves the Phase 5 decision endpoints.
type decisionHandler struct {
	decisions decisionManager
}

func newDecisionHandler(m decisionManager) decisionHandler {
	return decisionHandler{decisions: m}
}

// RegisterDecisionRoutes mounts the decision routes on r. A nil manager
// registers nothing, so the routes stay absent when decisions are unwired.
func RegisterDecisionRoutes(r chi.Router, m decisionManager) {
	if m == nil {
		return
	}
	h := newDecisionHandler(m)
	r.Post("/predictions/{id}/decisions", h.Evaluate)
	r.Get("/decisions", h.List)
	r.Get("/decisions/{id}", h.Get)
}

// ruleEvaluationResponse is one stored rule outcome DTO.
type ruleEvaluationResponse struct {
	Rule       string  `json:"rule"`
	Passed     bool    `json:"passed"`
	ReasonCode *string `json:"reason_code,omitempty"`
	Detail     string  `json:"detail"`
}

// decisionResponse is the unexported decision DTO (SKILL 8.3).
type decisionResponse struct {
	ID             uuid.UUID                `json:"id"`
	PredictionID   uuid.UUID                `json:"prediction_id"`
	Ticker         string                   `json:"ticker"`
	Action         string                   `json:"action"`
	Status         string                   `json:"status"`
	Summary        string                   `json:"summary"`
	ReasonCodes    []string                 `json:"reason_codes"`
	RulesVersion   string                   `json:"rules_version"`
	RulesEvaluated []ruleEvaluationResponse `json:"rules_evaluated"`
	CreatedAt      time.Time                `json:"created_at"`
}

// decisionListResponse is the unexported decision list DTO.
type decisionListResponse struct {
	Items      []decisionResponse `json:"items"`
	NextCursor *string            `json:"next_cursor"`
}

// Evaluate handles POST /api/v1/predictions/{id}/decisions. It creates a
// proposed decision; the actor is the authenticated user, never body input.
func (h decisionHandler) Evaluate(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	var actorID *uuid.UUID
	if userID := UserFrom(r.Context()); userID != uuid.Nil {
		actorID = &userID
	}

	detail, err := h.decisions.Evaluate(r.Context(), id, actorID)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusCreated, newDecisionResponse(detail))
}

// List handles GET /api/v1/decisions?ticker&from&to&limit&cursor.
func (h decisionHandler) List(w http.ResponseWriter, r *http.Request) {
	from, err := optionalQueryDate(r, "from")
	if err != nil {
		failure.Respond(w, err)
		return
	}
	to, err := optionalQueryDate(r, "to")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	var cursor *store.Cursor
	if encoded := r.URL.Query().Get("cursor"); encoded != "" {
		decoded, err := request.DecodeCursor(encoded)
		if err != nil {
			failure.Respond(w, err)
			return
		}
		cursor = &store.Cursor{At: decoded.At, ID: decoded.ID}
	}

	items, next, err := h.decisions.Decisions(r.Context(), decision.ListInput{
		Ticker: strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("ticker"))),
		From:   from,
		To:     to,
		Cursor: cursor,
		Limit:  request.QueryInt(r, "limit", 20),
	})
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, decisionListResponse{Items: toDecisionResponses(items), NextCursor: next})
}

// Get handles GET /api/v1/decisions/{id}.
func (h decisionHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		failure.Respond(w, err)
		return
	}

	detail, err := h.decisions.Decision(r.Context(), id)
	if err != nil {
		failure.Respond(w, err)
		return
	}

	response.JSON(w, http.StatusOK, newDecisionResponse(detail))
}

// newDecisionResponse converts an enriched decision into its DTO,
// normalizing nil slices to empty ones.
func newDecisionResponse(d decision.Detail) decisionResponse {
	dec := d.Decision

	reasonCodes := dec.ReasonCodes
	if reasonCodes == nil {
		reasonCodes = []string{}
	}

	evals := make([]ruleEvaluationResponse, 0, len(dec.RulesEvaluated))
	for _, e := range dec.RulesEvaluated {
		evals = append(evals, ruleEvaluationResponse{
			Rule:       e.Rule,
			Passed:     e.Passed,
			ReasonCode: e.ReasonCode,
			Detail:     e.Detail,
		})
	}

	return decisionResponse{
		ID:             dec.ID,
		PredictionID:   dec.PredictionID,
		Ticker:         d.Ticker,
		Action:         dec.Action,
		Status:         dec.Status,
		Summary:        dec.Summary,
		ReasonCodes:    reasonCodes,
		RulesVersion:   dec.RulesVersion,
		RulesEvaluated: evals,
		CreatedAt:      dec.CreatedAt,
	}
}

// toDecisionResponses normalizes nil slices into empty slices.
func toDecisionResponses(items []decision.Detail) []decisionResponse {
	out := make([]decisionResponse, 0, len(items))
	for _, d := range items {
		out = append(out, newDecisionResponse(d))
	}
	return out
}
