package putratrade

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/agent"
	"putra-trade/internal/api/request"
	"putra-trade/internal/api/response"
	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// disclaimer is the static educational disclaimer included in agent
// payloads (SKILL 12).
const disclaimer = "Educational information only — not financial advice. PutraTrade predictions are model outputs, not guarantees, and nothing here is a recommendation to buy or sell."

// agentManager is the unexported consumer-side interface for the agent
// manager.
type agentManager interface {
	CreateSession(ctx context.Context, userID uuid.UUID, in agent.CreateSessionInput) (store.ChatSession, error)
	ListSessions(ctx context.Context, userID uuid.UUID, limit int) ([]store.ChatSession, error)
	Session(ctx context.Context, userID, sessionID uuid.UUID) (store.ChatSession, error)
	DeleteSession(ctx context.Context, userID, sessionID uuid.UUID) error
	Messages(ctx context.Context, userID, sessionID uuid.UUID) ([]store.ChatMessage, error)
	SendMessage(ctx context.Context, sessionID, userID uuid.UUID, text string) (agent.SendResult, error)
	Explain(ctx context.Context, userID uuid.UUID, in agent.ExplainInput) (store.Explanation, error)
	Explanation(ctx context.Context, userID, id uuid.UUID) (store.Explanation, error)
}

// agentHandler serves the Phase 8 agent endpoints.
type agentHandler struct {
	agent agentManager
}

func newAgentHandler(m agentManager) agentHandler { return agentHandler{agent: m} }

// RegisterAgentRoutes mounts the agent routes on r. A nil manager registers
// nothing, so the routes stay absent when the agent is unwired. A non-nil
// rateLimit wraps every /agent/* route (strict per-user limit, SKILL 8.2).
func RegisterAgentRoutes(r chi.Router, m agentManager, rateLimit func(http.Handler) http.Handler) {
	if m == nil {
		return
	}
	h := newAgentHandler(m)
	routes := r
	if rateLimit != nil {
		routes = r.With(rateLimit)
	}
	routes.Post("/agent/sessions", h.CreateSession)
	routes.Get("/agent/sessions", h.ListSessions)
	routes.Get("/agent/sessions/{id}", h.GetSession)
	routes.Delete("/agent/sessions/{id}", h.DeleteSession)
	routes.Get("/agent/sessions/{id}/messages", h.ListMessages)
	routes.Post("/agent/sessions/{id}/messages", h.SendMessage)
	routes.Post("/agent/explanations", h.CreateExplanation)
	routes.Get("/agent/explanations/{id}", h.GetExplanation)
}

// --- request DTOs ---

type createSessionRequest struct {
	Title  string  `json:"title"`
	Ticker *string `json:"ticker"`
}

type createMessageRequest struct {
	Content string `json:"content"`
}

type createExplanationRequest struct {
	PredictionID *uuid.UUID `json:"prediction_id"`
	DecisionID   *uuid.UUID `json:"decision_id"`
}

// decodeAgentJSON strictly decodes a request body, rejecting unknown fields.
func decodeAgentJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errs.Invalid("request body is required")
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %w", errs.Invalid("request body must be valid JSON"), err)
	}
	// Reject trailing tokens after the first JSON value.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err != nil {
			return fmt.Errorf("%w: %w", errs.Invalid("request body must be a single JSON object"), err)
		}
		return errs.Invalid("request body must be a single JSON object")
	}
	return nil
}

// --- response DTOs ---

type chatSessionResponse struct {
	ID           uuid.UUID  `json:"id"`
	UserID       uuid.UUID  `json:"user_id"`
	Title        string     `json:"title"`
	InstrumentID *uuid.UUID `json:"instrument_id"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type chatSessionListResponse struct {
	Items      []chatSessionResponse `json:"items"`
	Disclaimer string                `json:"disclaimer"`
}

type chatMessageResponse struct {
	ID        uuid.UUID `json:"id"`
	Role      string    `json:"role"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

type chatMessageListResponse struct {
	Items      []chatMessageResponse `json:"items"`
	Disclaimer string                `json:"disclaimer"`
}

type evidenceSummaryResponse struct {
	Kind string     `json:"kind"`
	Type string     `json:"type"`
	ID   string     `json:"id"`
	AsOf *time.Time `json:"as_of"`
}

type agentToolCallResponse struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

// agentMessageResponse is the POST .../messages DTO (SKILL 8.3).
type agentMessageResponse struct {
	Message    chatMessageResponse       `json:"message"`
	Evidence   []evidenceSummaryResponse `json:"evidence"`
	ToolCalls  []agentToolCallResponse   `json:"tool_calls"`
	Disclaimer string                    `json:"disclaimer"`
}

type explanationResponse struct {
	ID            uuid.UUID       `json:"id"`
	PredictionID  *uuid.UUID      `json:"prediction_id"`
	DecisionID    *uuid.UUID      `json:"decision_id"`
	Body          string          `json:"body"`
	Evidence      json.RawMessage `json:"evidence"`
	LLMProvider   string          `json:"llm_provider"`
	LLMModel      string          `json:"llm_model"`
	PromptVersion string          `json:"prompt_version"`
	CreatedAt     time.Time       `json:"created_at"`
	Disclaimer    string          `json:"disclaimer"`
}

type deletedSessionResponse struct {
	ID         uuid.UUID `json:"id"`
	Deleted    bool      `json:"deleted"`
	Disclaimer string    `json:"disclaimer"`
}

// --- handlers ---

// CreateSession handles POST /api/v1/agent/sessions.
func (h agentHandler) CreateSession(w http.ResponseWriter, r *http.Request) {
	var body createSessionRequest
	if err := decodeAgentJSON(r, &body); err != nil {
		response.Error(w, err)
		return
	}
	session, err := h.agent.CreateSession(r.Context(), UserFrom(r.Context()), agent.CreateSessionInput{
		Title:  body.Title,
		Ticker: body.Ticker,
	})
	if err != nil {
		response.Error(w, err)
		return
	}
	response.JSON(w, http.StatusCreated, newChatSessionResponse(session))
}

// ListSessions handles GET /api/v1/agent/sessions.
func (h agentHandler) ListSessions(w http.ResponseWriter, r *http.Request) {
	limit := request.QueryInt(r, "limit", 20)
	sessions, err := h.agent.ListSessions(r.Context(), UserFrom(r.Context()), limit)
	if err != nil {
		response.Error(w, err)
		return
	}
	items := make([]chatSessionResponse, 0, len(sessions))
	for _, s := range sessions {
		items = append(items, newChatSessionResponse(s))
	}
	response.JSON(w, http.StatusOK, chatSessionListResponse{Items: items, Disclaimer: disclaimer})
}

// GetSession handles GET /api/v1/agent/sessions/{id}.
func (h agentHandler) GetSession(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		response.Error(w, err)
		return
	}
	session, err := h.agent.Session(r.Context(), UserFrom(r.Context()), id)
	if err != nil {
		response.Error(w, err)
		return
	}
	response.JSON(w, http.StatusOK, newChatSessionResponse(session))
}

// DeleteSession handles DELETE /api/v1/agent/sessions/{id}.
func (h agentHandler) DeleteSession(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		response.Error(w, err)
		return
	}
	if err := h.agent.DeleteSession(r.Context(), UserFrom(r.Context()), id); err != nil {
		response.Error(w, err)
		return
	}
	response.JSON(w, http.StatusOK, deletedSessionResponse{ID: id, Deleted: true, Disclaimer: disclaimer})
}

// ListMessages handles GET /api/v1/agent/sessions/{id}/messages.
func (h agentHandler) ListMessages(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		response.Error(w, err)
		return
	}
	msgs, err := h.agent.Messages(r.Context(), UserFrom(r.Context()), id)
	if err != nil {
		response.Error(w, err)
		return
	}
	items := make([]chatMessageResponse, 0, len(msgs))
	for _, m := range msgs {
		items = append(items, newChatMessageResponse(m))
	}
	response.JSON(w, http.StatusOK, chatMessageListResponse{Items: items, Disclaimer: disclaimer})
}

// SendMessage handles POST /api/v1/agent/sessions/{id}/messages.
func (h agentHandler) SendMessage(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		response.Error(w, err)
		return
	}
	var body createMessageRequest
	if err := decodeAgentJSON(r, &body); err != nil {
		response.Error(w, err)
		return
	}
	result, err := h.agent.SendMessage(r.Context(), id, UserFrom(r.Context()), body.Content)
	if err != nil {
		response.Error(w, err)
		return
	}
	response.JSON(w, http.StatusCreated, newAgentMessageResponse(result))
}

// CreateExplanation handles POST /api/v1/agent/explanations.
func (h agentHandler) CreateExplanation(w http.ResponseWriter, r *http.Request) {
	var body createExplanationRequest
	if err := decodeAgentJSON(r, &body); err != nil {
		response.Error(w, err)
		return
	}
	e, err := h.agent.Explain(r.Context(), UserFrom(r.Context()), agent.ExplainInput{
		PredictionID: body.PredictionID,
		DecisionID:   body.DecisionID,
	})
	if err != nil {
		response.Error(w, err)
		return
	}
	response.JSON(w, http.StatusCreated, newExplanationResponse(e))
}

// GetExplanation handles GET /api/v1/agent/explanations/{id}.
func (h agentHandler) GetExplanation(w http.ResponseWriter, r *http.Request) {
	id, err := request.ID(r, "id")
	if err != nil {
		response.Error(w, err)
		return
	}
	e, err := h.agent.Explanation(r.Context(), UserFrom(r.Context()), id)
	if err != nil {
		response.Error(w, err)
		return
	}
	response.JSON(w, http.StatusOK, newExplanationResponse(e))
}

// --- converters ---

func newChatSessionResponse(s store.ChatSession) chatSessionResponse {
	return chatSessionResponse{
		ID:           s.ID,
		UserID:       s.UserID,
		Title:        s.Title,
		InstrumentID: s.InstrumentID,
		CreatedAt:    s.CreatedAt,
		UpdatedAt:    s.UpdatedAt,
	}
}

func newChatMessageResponse(m store.ChatMessage) chatMessageResponse {
	return chatMessageResponse{
		ID:        m.ID,
		Role:      m.Role,
		Content:   m.Content,
		CreatedAt: m.CreatedAt,
	}
}

func newAgentMessageResponse(result agent.SendResult) agentMessageResponse {
	evidence := make([]evidenceSummaryResponse, 0, len(result.Evidence))
	for _, e := range result.Evidence {
		evidence = append(evidence, evidenceSummaryResponse{Kind: e.Kind, Type: e.Type, ID: e.ID, AsOf: e.AsOf})
	}
	toolCalls := make([]agentToolCallResponse, 0, len(result.ToolCalls))
	for _, tc := range result.ToolCalls {
		toolCalls = append(toolCalls, agentToolCallResponse{Name: tc.Name, Status: tc.Status})
	}
	return agentMessageResponse{
		Message:    newChatMessageResponse(result.Message),
		Evidence:   evidence,
		ToolCalls:  toolCalls,
		Disclaimer: disclaimer,
	}
}

func newExplanationResponse(e store.Explanation) explanationResponse {
	evidence := e.Evidence
	if len(evidence) == 0 {
		evidence = json.RawMessage(`[]`)
	}
	return explanationResponse{
		ID:            e.ID,
		PredictionID:  e.PredictionID,
		DecisionID:    e.DecisionID,
		Body:          e.Body,
		Evidence:      evidence,
		LLMProvider:   e.LLMProvider,
		LLMModel:      e.LLMModel,
		PromptVersion: e.PromptVersion,
		CreatedAt:     e.CreatedAt,
		Disclaimer:    disclaimer,
	}
}
