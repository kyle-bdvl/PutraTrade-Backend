package putratrade

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"putra-trade/internal/agent"
	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

type mockAgentManager struct {
	createSessionFn func(ctx context.Context, userID uuid.UUID, in agent.CreateSessionInput) (store.ChatSession, error)
	listFn          func(ctx context.Context, userID uuid.UUID, limit int) ([]store.ChatSession, error)
	sessionFn       func(ctx context.Context, userID, sessionID uuid.UUID) (store.ChatSession, error)
	deleteFn        func(ctx context.Context, userID, sessionID uuid.UUID) error
	messagesFn      func(ctx context.Context, userID, sessionID uuid.UUID) ([]store.ChatMessage, error)
	sendFn          func(ctx context.Context, sessionID, userID uuid.UUID, text string) (agent.SendResult, error)
	explainFn       func(ctx context.Context, userID uuid.UUID, in agent.ExplainInput) (store.Explanation, error)
	explanationFn   func(ctx context.Context, userID, id uuid.UUID) (store.Explanation, error)

	lastUserID    uuid.UUID
	lastSessionID uuid.UUID
	lastText      string
	lastExplain   agent.ExplainInput
}

func (m *mockAgentManager) CreateSession(ctx context.Context, userID uuid.UUID, in agent.CreateSessionInput) (store.ChatSession, error) {
	m.lastUserID = userID
	if m.createSessionFn != nil {
		return m.createSessionFn(ctx, userID, in)
	}
	return sampleAgentSession(userID), nil
}

func (m *mockAgentManager) ListSessions(ctx context.Context, userID uuid.UUID, limit int) ([]store.ChatSession, error) {
	m.lastUserID = userID
	if m.listFn != nil {
		return m.listFn(ctx, userID, limit)
	}
	return []store.ChatSession{sampleAgentSession(userID)}, nil
}

func (m *mockAgentManager) Session(ctx context.Context, userID, sessionID uuid.UUID) (store.ChatSession, error) {
	m.lastUserID, m.lastSessionID = userID, sessionID
	if m.sessionFn != nil {
		return m.sessionFn(ctx, userID, sessionID)
	}
	return sampleAgentSession(userID), nil
}

func (m *mockAgentManager) DeleteSession(ctx context.Context, userID, sessionID uuid.UUID) error {
	m.lastUserID, m.lastSessionID = userID, sessionID
	if m.deleteFn != nil {
		return m.deleteFn(ctx, userID, sessionID)
	}
	return nil
}

func (m *mockAgentManager) Messages(ctx context.Context, userID, sessionID uuid.UUID) ([]store.ChatMessage, error) {
	m.lastUserID, m.lastSessionID = userID, sessionID
	if m.messagesFn != nil {
		return m.messagesFn(ctx, userID, sessionID)
	}
	return []store.ChatMessage{sampleAgentMessage(sessionID)}, nil
}

func (m *mockAgentManager) SendMessage(ctx context.Context, sessionID, userID uuid.UUID, text string) (agent.SendResult, error) {
	m.lastSessionID, m.lastUserID, m.lastText = sessionID, userID, text
	if m.sendFn != nil {
		return m.sendFn(ctx, sessionID, userID, text)
	}
	return sampleSendResult(sessionID), nil
}

func (m *mockAgentManager) Explain(ctx context.Context, userID uuid.UUID, in agent.ExplainInput) (store.Explanation, error) {
	m.lastUserID = userID
	m.lastExplain = in
	if m.explainFn != nil {
		return m.explainFn(ctx, userID, in)
	}
	return sampleExplanation(userID), nil
}

func (m *mockAgentManager) Explanation(ctx context.Context, userID, id uuid.UUID) (store.Explanation, error) {
	m.lastUserID, m.lastSessionID = userID, id
	if m.explanationFn != nil {
		return m.explanationFn(ctx, userID, id)
	}
	return sampleExplanation(userID), nil
}

var testAgentUser = uuid.New()

func sampleAgentSession(userID uuid.UUID) store.ChatSession {
	return store.ChatSession{
		ID: uuid.New(), UserID: userID, Title: "t",
		CreatedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
	}
}

func sampleAgentMessage(sessionID uuid.UUID) store.ChatMessage {
	return store.ChatMessage{
		ID: uuid.New(), SessionID: sessionID, Seq: 1, Role: "user", Content: "hi",
		ToolCalls: []store.ToolCallRecord{}, CreatedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
	}
}

func sampleSendResult(sessionID uuid.UUID) agent.SendResult {
	asOf := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	return agent.SendResult{
		Message: store.ChatMessage{
			ID: uuid.New(), SessionID: sessionID, Seq: 2, Role: "assistant", Content: "answer",
			ToolCalls: []store.ToolCallRecord{}, CreatedAt: time.Date(2026, 11, 20, 12, 1, 0, 0, time.UTC),
		},
		Evidence:  []agent.EvidenceSummary{{Kind: "ml_evidence", Type: "prediction", ID: "pred-1", AsOf: &asOf}},
		ToolCalls: []agent.ToolCallSummary{{Name: "get_prediction", Status: "ok"}},
	}
}

func sampleExplanation(userID uuid.UUID) store.Explanation {
	predID := uuid.New()
	return store.Explanation{
		ID: uuid.New(), UserID: userID, PredictionID: &predID, Body: "body",
		Evidence: json.RawMessage(`[{"kind":"ml_evidence"}]`), LLMProvider: "fake", LLMModel: "m1",
		PromptVersion: "v1", CreatedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
	}
}

func agentRouter(m agentManager) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(WithUser(req.Context(), testAgentUser)))
		})
	})
	RegisterAgentRoutes(r, m, nil)
	return r
}

type agentEnvelope struct {
	Data json.RawMessage `json:"data"`
}

func decodeAgentData(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode envelope: %v body=%s", err, rec.Body.String())
	}
	return env.Data
}

func TestAgentSendMessageHappyAndDisclaimer(t *testing.T) {
	mock := &mockAgentManager{}
	rec := httptest.NewRecorder()
	sessionID := uuid.New()
	req := httptest.NewRequest(http.MethodPost, "/agent/sessions/"+sessionID.String()+"/messages", strings.NewReader(`{"content":"why UP?"}`))
	agentRouter(mock).ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d want 201 body=%s", rec.Code, rec.Body.String())
	}
	data := decodeAgentData(t, rec)
	if data["disclaimer"] == nil || !strings.Contains(data["disclaimer"].(string), "not financial advice") {
		t.Fatalf("disclaimer missing: %v", data)
	}
	msg, _ := data["message"].(map[string]any)
	if msg["content"] != "answer" {
		t.Fatalf("message = %v", msg)
	}
	if mock.lastUserID != testAgentUser || mock.lastSessionID != sessionID || mock.lastText != "why UP?" {
		t.Fatalf("manager args user=%s session=%s text=%q", mock.lastUserID, mock.lastSessionID, mock.lastText)
	}
}

func TestAgentExplanationHappyAndDisclaimer(t *testing.T) {
	mock := &mockAgentManager{}
	rec := httptest.NewRecorder()
	predID := uuid.New()
	body := `{"prediction_id":"` + predID.String() + `"}`
	req := httptest.NewRequest(http.MethodPost, "/agent/explanations", strings.NewReader(body))
	agentRouter(mock).ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d want 201 body=%s", rec.Code, rec.Body.String())
	}
	data := decodeAgentData(t, rec)
	if data["disclaimer"] == nil {
		t.Fatalf("disclaimer missing: %v", data)
	}
	if mock.lastExplain.PredictionID == nil || *mock.lastExplain.PredictionID != predID {
		t.Fatalf("explain input = %+v", mock.lastExplain)
	}
}

func TestAgentExplainXORErrorMaps400(t *testing.T) {
	mock := &mockAgentManager{explainFn: func(_ context.Context, _ uuid.UUID, _ agent.ExplainInput) (store.Explanation, error) {
		return store.Explanation{}, errs.Invalid("exactly one of prediction_id or decision_id is required")
	}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/agent/explanations", strings.NewReader(`{}`))
	agentRouter(mock).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d want 400 body=%s", rec.Code, rec.Body.String())
	}
}

func TestAgentOwnershipNotFoundMaps404(t *testing.T) {
	mock := &mockAgentManager{sessionFn: func(_ context.Context, _, _ uuid.UUID) (store.ChatSession, error) {
		return store.ChatSession{}, errs.NotFound("chat session not found")
	}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/agent/sessions/"+uuid.NewString(), nil)
	agentRouter(mock).ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d want 404 body=%s", rec.Code, rec.Body.String())
	}
}

func TestAgentSessionsCRUDSmoke(t *testing.T) {
	mock := &mockAgentManager{}
	router := agentRouter(mock)
	sessionID := uuid.New()

	// Create.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/agent/sessions", strings.NewReader(`{"title":"x","ticker":"1155.KL"}`))
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d body=%s", rec.Code, rec.Body.String())
	}

	// List.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/agent/sessions", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Get.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/agent/sessions/"+sessionID.String(), nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Messages.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/agent/sessions/"+sessionID.String()+"/messages", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("messages status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Delete.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/agent/sessions/"+sessionID.String(), nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d body=%s", rec.Code, rec.Body.String())
	}
	data := decodeAgentData(t, rec)
	if data["deleted"] != true {
		t.Fatalf("delete data = %v", data)
	}

	// Strict decoder rejects unknown fields.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/agent/sessions", strings.NewReader(`{"title":"x","bogus":1}`))
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d want 400 body=%s", rec.Code, rec.Body.String())
	}
}
