package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/agent/gateway"
	"putra-trade/internal/decision"
	"putra-trade/internal/errs"
	"putra-trade/internal/llm"
	"putra-trade/internal/news"
	"putra-trade/internal/prediction"
	"putra-trade/internal/store"
)

var _ agentStore = (*store.Store)(nil)

// isKind reports whether err is classified with the given kind.
func isKind(err error, kind errs.Kind) bool {
	classified, ok := errs.Classified(err)
	return ok && classified.Kind == kind
}

// --- in-memory fake store ---

type fakeStore struct {
	sessions     map[uuid.UUID]store.ChatSession
	messages     map[uuid.UUID][]store.ChatMessage
	explanations map[uuid.UUID]store.Explanation
	explainIns   []store.CreateExplanationInput
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		sessions:     map[uuid.UUID]store.ChatSession{},
		messages:     map[uuid.UUID][]store.ChatMessage{},
		explanations: map[uuid.UUID]store.Explanation{},
	}
}

func (f *fakeStore) CreateChatSession(_ context.Context, in store.CreateChatSessionInput) (store.ChatSession, error) {
	s := store.ChatSession{ID: uuid.New(), UserID: in.UserID, Title: in.Title, InstrumentID: in.InstrumentID, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	f.sessions[s.ID] = s
	return s, nil
}

func (f *fakeStore) ChatSession(_ context.Context, id uuid.UUID) (store.ChatSession, error) {
	s, ok := f.sessions[id]
	if !ok {
		return store.ChatSession{}, errs.NotFound("chat session not found")
	}
	return s, nil
}

func (f *fakeStore) ChatSessions(_ context.Context, userID uuid.UUID, limit int32) ([]store.ChatSession, error) {
	out := []store.ChatSession{}
	for _, s := range f.sessions {
		if s.UserID == userID {
			out = append(out, s)
		}
	}
	if int32(len(out)) > limit && limit > 0 {
		out = out[:limit]
	}
	return out, nil
}

func (f *fakeStore) DeleteChatSession(_ context.Context, id uuid.UUID) error {
	delete(f.sessions, id)
	delete(f.messages, id)
	return nil
}

func (f *fakeStore) CreateChatMessage(_ context.Context, in store.CreateChatMessageInput) (store.ChatMessage, error) {
	msg := store.ChatMessage{
		ID: uuid.New(), SessionID: in.SessionID, Seq: in.Seq, Role: in.Role, Content: in.Content,
		ToolCalls: in.ToolCalls, ToolCallID: in.ToolCallID, LLMProvider: in.LLMProvider, LLMModel: in.LLMModel,
		PromptVersion: in.PromptVersion, InputTokens: in.InputTokens, OutputTokens: in.OutputTokens, CreatedAt: time.Now(),
	}
	if msg.ToolCalls == nil {
		msg.ToolCalls = []store.ToolCallRecord{}
	}
	f.messages[in.SessionID] = append(f.messages[in.SessionID], msg)
	return msg, nil
}

func (f *fakeStore) ChatMessages(_ context.Context, sessionID uuid.UUID) ([]store.ChatMessage, error) {
	out := append([]store.ChatMessage(nil), f.messages[sessionID]...)
	return out, nil
}

func (f *fakeStore) NextMessageSeq(_ context.Context, sessionID uuid.UUID) (int32, error) {
	var max int32
	for _, m := range f.messages[sessionID] {
		if m.Seq > max {
			max = m.Seq
		}
	}
	return max + 1, nil
}

func (f *fakeStore) CreateExplanation(_ context.Context, in store.CreateExplanationInput) (store.Explanation, error) {
	f.explainIns = append(f.explainIns, in)
	e := store.Explanation{
		ID: uuid.New(), UserID: in.UserID, SessionID: in.SessionID, PredictionID: in.PredictionID, DecisionID: in.DecisionID,
		Body: in.Body, Evidence: in.Evidence, LLMProvider: in.LLMProvider, LLMModel: in.LLMModel, PromptVersion: in.PromptVersion, CreatedAt: time.Now(),
	}
	f.explanations[e.ID] = e
	return e, nil
}

func (f *fakeStore) Explanation(_ context.Context, id uuid.UUID) (store.Explanation, error) {
	e, ok := f.explanations[id]
	if !ok {
		return store.Explanation{}, errs.NotFound("explanation not found")
	}
	return e, nil
}

// --- fakes ---

type fakeLLM struct {
	responses []llm.Response
	err       error
	calls     []llm.Request
}

func (f *fakeLLM) Complete(_ context.Context, req llm.Request) (llm.Response, error) {
	f.calls = append(f.calls, req)
	if f.err != nil {
		return llm.Response{}, f.err
	}
	if len(f.responses) == 0 {
		return llm.Response{}, errors.New("no scripted response")
	}
	resp := f.responses[0]
	f.responses = f.responses[1:]
	return resp, nil
}

type fakeGateway struct {
	specs []gateway.Spec
	fn    func(ctx context.Context, call gateway.CallContext, name string, args json.RawMessage) (gateway.Result, error)
	calls []struct {
		Name string
		Args json.RawMessage
		Call gateway.CallContext
	}
}

func (g *fakeGateway) Specs() []gateway.Spec { return g.specs }

func (g *fakeGateway) Execute(ctx context.Context, call gateway.CallContext, name string, args json.RawMessage) (gateway.Result, error) {
	g.calls = append(g.calls, struct {
		Name string
		Args json.RawMessage
		Call gateway.CallContext
	}{Name: name, Args: args, Call: call})
	if g.fn != nil {
		return g.fn(ctx, call, name, args)
	}
	return gateway.Result{ToolName: name}, nil
}

type fakeAudit struct{ writes []store.ActionLogInput }

func (a *fakeAudit) Write(_ context.Context, in store.ActionLogInput) error {
	a.writes = append(a.writes, in)
	return nil
}

type fakePredictions struct {
	fn        func(ctx context.Context, id uuid.UUID) (prediction.Detail, error)
	lastID    uuid.UUID
	callCount int
}

func (f *fakePredictions) Prediction(ctx context.Context, id uuid.UUID) (prediction.Detail, error) {
	f.lastID = id
	f.callCount++
	if f.fn != nil {
		return f.fn(ctx, id)
	}
	return prediction.Detail{}, errs.NotFound("prediction not found")
}

type fakeDecisions struct {
	decisionFn    func(ctx context.Context, id uuid.UUID) (decision.Detail, error)
	forPredFn     func(ctx context.Context, predictionID uuid.UUID) (decision.Detail, error)
	lastForPredID uuid.UUID
}

func (f *fakeDecisions) Decision(ctx context.Context, id uuid.UUID) (decision.Detail, error) {
	if f.decisionFn != nil {
		return f.decisionFn(ctx, id)
	}
	return decision.Detail{}, errs.NotFound("decision not found")
}

func (f *fakeDecisions) ForPrediction(ctx context.Context, predictionID uuid.UUID) (decision.Detail, error) {
	f.lastForPredID = predictionID
	if f.forPredFn != nil {
		return f.forPredFn(ctx, predictionID)
	}
	return decision.Detail{}, errs.NotFound("decision not found for prediction")
}

type fakeNews struct {
	articles []store.NewsArticle
	err      error
	lastIn   news.SearchInput
}

func (f *fakeNews) Search(_ context.Context, in news.SearchInput) ([]store.NewsArticle, error) {
	f.lastIn = in
	if f.err != nil {
		return nil, f.err
	}
	return f.articles, nil
}

type fakeInstruments struct {
	byTicker map[string]store.Instrument
}

func (f *fakeInstruments) InstrumentByTicker(_ context.Context, ticker string) (store.Instrument, error) {
	if inst, ok := f.byTicker[ticker]; ok {
		return inst, nil
	}
	return store.Instrument{}, errs.NotFound("instrument not found")
}

func samplePredictionDetail(predID uuid.UUID) prediction.Detail {
	rawTop := "UP"
	shapClass := "UP"
	base := 0.33
	threshold := 0.5
	fv := 61.2
	modelID := uuid.New()
	return prediction.Detail{
		Prediction: store.Prediction{
			ID: predID, InstrumentID: uuid.New(), ModelID: modelID,
			AsOfDate: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), HorizonDays: 5,
			PredictedClass: "UP", RawTopClass: &rawTop,
			Probabilities:              map[string]float64{"UP": 0.65, "DOWN": 0.2, "STILL": 0.15},
			ConfidenceThresholdApplied: &threshold,
			Features:                   map[string]float64{"rsi_14": 61.2},
			ShapClass:                  &shapClass, ShapBaseValue: &base,
		},
		Ticker: "1155.KL",
		Model:  store.MLModel{ID: modelID, Name: "maybank_xgb", Version: "1.0.0", HorizonDays: 5},
		ModelFeatures: []store.ModelFeature{
			{FeatureKey: "rsi_14", DisplayName: "RSI (14)", Formula: "sma(close,14)"},
		},
		Shap: []store.ShapValue{
			{PredictionID: predID, ShapClass: "UP", FeatureKey: "rsi_14", ShapValue: 0.18, FeatureValue: &fv, Rank: 1},
		},
	}
}

func newTestManager(fs *fakeStore, fl *fakeLLM, gw *fakeGateway, audit *fakeAudit) *Manager {
	return New(fs, fl, gw, audit, &fakePredictions{}, &fakeDecisions{}, &fakeNews{}, &fakeInstruments{}, Config{})
}

func TestSendMessageMultiStep(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	fs := newFakeStore()
	llmFake := &fakeLLM{responses: []llm.Response{
		{Text: "checking", Provider: "fake", Model: "m1", Usage: llm.Usage{InputTokens: 3, OutputTokens: 2},
			ToolCalls: []llm.ToolCall{{ID: "call_1", Name: "get_prediction", Arguments: json.RawMessage(`{"prediction_id":"x"}`)}}},
		{Text: "final answer", Provider: "fake", Model: "m1", Usage: llm.Usage{InputTokens: 11, OutputTokens: 7}},
	}}
	predRefID := uuid.New().String()
	gw := &fakeGateway{
		specs: []gateway.Spec{{Name: "get_prediction", Description: "d", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		fn: func(_ context.Context, _ gateway.CallContext, name string, _ json.RawMessage) (gateway.Result, error) {
			return gateway.Result{ToolName: name, Evidence: []gateway.Evidence{
				{Kind: "ml_evidence", Refs: []gateway.EvidenceRef{{Type: "prediction", ID: predRefID}}},
				{Kind: "ml_evidence", Refs: []gateway.EvidenceRef{{Type: "prediction", ID: predRefID}}}, // dup
				{Kind: "reference", Refs: []gateway.EvidenceRef{{Type: "instrument", ID: "inst-1"}}},
			}}, nil
		},
	}
	audit := &fakeAudit{}
	m := newTestManager(fs, llmFake, gw, audit)
	session, err := m.CreateSession(ctx, userID, CreateSessionInput{Title: "hi"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	res, err := m.SendMessage(ctx, session.ID, userID, "why UP?")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if res.Message.Content != "final answer" || res.Message.Role != "assistant" {
		t.Fatalf("final = %+v", res.Message)
	}
	if res.Message.PromptVersion == nil || *res.Message.PromptVersion != PromptVersion {
		t.Fatalf("prompt version = %v", res.Message.PromptVersion)
	}
	if res.Message.InputTokens == nil || *res.Message.InputTokens != 11 || res.Message.OutputTokens == nil || *res.Message.OutputTokens != 7 {
		t.Fatalf("usage = %v/%v", res.Message.InputTokens, res.Message.OutputTokens)
	}
	if len(res.Evidence) != 2 {
		t.Fatalf("evidence summaries = %+v want deduped 2", res.Evidence)
	}
	if len(res.ToolCalls) != 1 || res.ToolCalls[0].Name != "get_prediction" || res.ToolCalls[0].Status != "ok" {
		t.Fatalf("tool summaries = %+v", res.ToolCalls)
	}
	if len(gw.calls) != 1 || gw.calls[0].Name != "get_prediction" || gw.calls[0].Call.UserID != userID || gw.calls[0].Call.SessionID != session.ID {
		t.Fatalf("gateway calls = %+v", gw.calls)
	}
	// Specs converted into the second LLM request.
	if len(llmFake.calls) != 2 || len(llmFake.calls[1].Tools) != 1 || llmFake.calls[1].Tools[0].Name != "get_prediction" {
		t.Fatalf("llm calls = %+v", llmFake.calls)
	}
	msgs := fs.messages[session.ID]
	if len(msgs) != 4 {
		t.Fatalf("persisted msgs = %d %+v", len(msgs), msgs)
	}
	wantRoles := []string{"user", "assistant", "tool", "assistant"}
	for i, want := range wantRoles {
		if msgs[i].Role != want || msgs[i].Seq != int32(i+1) {
			t.Fatalf("msg[%d] = role %q seq %d, want %q seq %d", i, msgs[i].Role, msgs[i].Seq, want, i+1)
		}
	}
	if len(msgs[1].ToolCalls) != 1 || msgs[1].ToolCalls[0].ID != "call_1" {
		t.Fatalf("intermediate toolcalls = %+v", msgs[1].ToolCalls)
	}
	if msgs[2].ToolCallID == nil || *msgs[2].ToolCallID != "call_1" || !strings.Contains(msgs[2].Content, "<tool_data") {
		t.Fatalf("tool msg = %+v", msgs[2])
	}
}

func TestSendMessageLoopLimitFallbackAndAudit(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	fs := newFakeStore()
	llmFake := &fakeLLM{}
	// Always asks for a tool.
	for i := 0; i < 5; i++ {
		llmFake.responses = append(llmFake.responses, llm.Response{
			Provider: "fake", Model: "m1",
			ToolCalls: []llm.ToolCall{{ID: "c1", Name: "get_news", Arguments: json.RawMessage(`{}`)}},
		})
	}
	gw := &fakeGateway{fn: func(_ context.Context, _ gateway.CallContext, name string, _ json.RawMessage) (gateway.Result, error) {
		return gateway.Result{ToolName: name}, nil
	}}
	audit := &fakeAudit{}
	m := New(fs, llmFake, gw, audit, &fakePredictions{}, &fakeDecisions{}, &fakeNews{}, &fakeInstruments{}, Config{MaxIterations: 2})
	session, _ := m.CreateSession(ctx, userID, CreateSessionInput{})

	res, err := m.SendMessage(ctx, session.ID, userID, "news?")
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if !strings.Contains(res.Message.Content, "maximum number of tool steps") {
		t.Fatalf("fallback = %q", res.Message.Content)
	}
	found := false
	for _, w := range audit.writes {
		if w.EventType == "agent.loop_limit" && w.EntityType == "chat_session" {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit writes = %+v", audit.writes)
	}
	if len(llmFake.calls) != 2 {
		t.Fatalf("llm calls = %d want 2 (max iterations)", len(llmFake.calls))
	}
	msgs := fs.messages[session.ID]
	// user, assistant, tool, assistant, tool, final fallback
	if len(msgs) != 6 || msgs[5].Role != "assistant" {
		t.Fatalf("msgs = %+v", msgs)
	}
}

func TestSendMessageLLMErrorUnavailable(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	fs := newFakeStore()
	llmFake := &fakeLLM{err: errors.New("boom SENTINEL")}
	m := newTestManager(fs, llmFake, &fakeGateway{}, &fakeAudit{})
	session, _ := m.CreateSession(ctx, userID, CreateSessionInput{})

	_, err := m.SendMessage(ctx, session.ID, userID, "hi")
	if !isKind(err, errs.KindUnavailable) {
		t.Fatalf("err = %v want unavailable", err)
	}
	if strings.Contains(err.Error(), "SENTINEL") {
		t.Fatalf("leaked error text: %v", err)
	}
	msgs := fs.messages[session.ID]
	if len(msgs) != 1 || msgs[0].Role != "user" {
		t.Fatalf("msgs = %+v want only user persisted", msgs)
	}
}

func TestOwnershipNotFound(t *testing.T) {
	ctx := context.Background()
	owner := uuid.New()
	other := uuid.New()
	fs := newFakeStore()
	m := newTestManager(fs, &fakeLLM{}, &fakeGateway{}, &fakeAudit{})
	session, err := m.CreateSession(ctx, owner, CreateSessionInput{})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := m.Session(ctx, other, session.ID); !isKind(err, errs.KindNotFound) {
		t.Fatalf("Session other = %v", err)
	}
	if err := m.DeleteSession(ctx, other, session.ID); !isKind(err, errs.KindNotFound) {
		t.Fatalf("Delete other = %v", err)
	}
	if _, err := m.Messages(ctx, other, session.ID); !isKind(err, errs.KindNotFound) {
		t.Fatalf("Messages other = %v", err)
	}
	if _, err := m.SendMessage(ctx, session.ID, other, "hi"); !isKind(err, errs.KindNotFound) {
		t.Fatalf("Send other = %v", err)
	}
	// Owner still works.
	if _, err := m.Session(ctx, owner, session.ID); err != nil {
		t.Fatalf("owner Session: %v", err)
	}
	if err := m.DeleteSession(ctx, owner, session.ID); err != nil {
		t.Fatalf("owner Delete: %v", err)
	}
}

func TestSendMessageTextValidation(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	fs := newFakeStore()
	m := New(fs, &fakeLLM{}, &fakeGateway{}, &fakeAudit{}, &fakePredictions{}, &fakeDecisions{}, &fakeNews{}, &fakeInstruments{}, Config{MaxUserMessageChars: 5})
	session, _ := m.CreateSession(ctx, userID, CreateSessionInput{})

	if _, err := m.SendMessage(ctx, session.ID, userID, "   "); !isKind(err, errs.KindInvalid) {
		t.Fatalf("empty = %v want invalid", err)
	}
	if _, err := m.SendMessage(ctx, session.ID, userID, "123456"); !isKind(err, errs.KindInvalid) {
		t.Fatalf("too long = %v want invalid", err)
	}
	if len(fs.messages[session.ID]) != 0 {
		t.Fatalf("invalid sends persisted messages: %+v", fs.messages[session.ID])
	}
}

func TestCreateSessionTickerResolution(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	fs := newFakeStore()
	instID := uuid.New()
	instr := &fakeInstruments{byTicker: map[string]store.Instrument{
		"1155.KL": {ID: instID, Ticker: "1155.KL"},
	}}
	m := New(fs, &fakeLLM{}, &fakeGateway{}, &fakeAudit{}, &fakePredictions{}, &fakeDecisions{}, &fakeNews{}, instr, Config{})

	ticker := "1155.KL"
	s, err := m.CreateSession(ctx, userID, CreateSessionInput{Ticker: &ticker})
	if err != nil {
		t.Fatalf("CreateSession ticker: %v", err)
	}
	if s.InstrumentID == nil || *s.InstrumentID != instID {
		t.Fatalf("instrument = %v", s.InstrumentID)
	}
	bad := "not-a-ticker"
	if _, err := m.CreateSession(ctx, userID, CreateSessionInput{Ticker: &bad}); !isKind(err, errs.KindInvalid) {
		t.Fatalf("bad ticker = %v want invalid", err)
	}
	missing := "9999.KL"
	if _, err := m.CreateSession(ctx, userID, CreateSessionInput{Ticker: &missing}); !isKind(err, errs.KindNotFound) {
		t.Fatalf("missing ticker = %v want notfound", err)
	}
}

func TestExplainHappyPathStoresEvidence(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	predID := uuid.New()
	fs := newFakeStore()
	detail := samplePredictionDetail(predID)
	preds := &fakePredictions{fn: func(_ context.Context, id uuid.UUID) (prediction.Detail, error) {
		if id != predID {
			return prediction.Detail{}, errs.NotFound("prediction not found")
		}
		return detail, nil
	}}
	articleID := uuid.New()
	newsFake := &fakeNews{articles: []store.NewsArticle{{
		ID: articleID, Title: "Maybank news", URL: "https://example.com/a", Source: "src",
		PublishedAt: time.Date(2026, 11, 19, 9, 0, 0, 0, time.UTC),
	}}}
	llmFake := &fakeLLM{responses: []llm.Response{{Text: "explanation body", Provider: "fake", Model: "m1"}}}
	m := New(fs, llmFake, &fakeGateway{}, &fakeAudit{}, preds, &fakeDecisions{}, newsFake, &fakeInstruments{}, Config{})

	e, err := m.Explain(ctx, userID, ExplainInput{PredictionID: &predID})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if e.Body != "explanation body" || e.PredictionID == nil || *e.PredictionID != predID {
		t.Fatalf("explanation = %+v", e)
	}
	evStr := string(e.Evidence)
	if !strings.Contains(evStr, "ml_evidence") || !strings.Contains(evStr, "news_context") || !strings.Contains(evStr, predID.String()) {
		t.Fatalf("evidence = %s", evStr)
	}
	if len(fs.explainIns) != 1 || fs.explainIns[0].ActionLog == nil {
		t.Fatalf("explain inputs = %+v want audit in tx input", fs.explainIns)
	}
	if newsFake.lastIn.Ticker != "1155.KL" || newsFake.lastIn.Limit != 5 {
		t.Fatalf("news input = %+v", newsFake.lastIn)
	}
}

func TestExplainDecisionPathXref(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	predID := uuid.New()
	decID := uuid.New()
	fs := newFakeStore()
	detail := samplePredictionDetail(predID)
	preds := &fakePredictions{fn: func(_ context.Context, id uuid.UUID) (prediction.Detail, error) {
		return detail, nil
	}}
	decs := &fakeDecisions{decisionFn: func(_ context.Context, id uuid.UUID) (decision.Detail, error) {
		return decision.Detail{Decision: store.Decision{
			ID: decID, PredictionID: predID, Action: "OPEN", Status: "proposed", Summary: "s",
		}, Ticker: "1155.KL"}, nil
	}}
	llmFake := &fakeLLM{responses: []llm.Response{{Text: "body", Provider: "fake", Model: "m1"}}}
	m := New(fs, llmFake, &fakeGateway{}, &fakeAudit{}, preds, decs, &fakeNews{}, &fakeInstruments{}, Config{})

	e, err := m.Explain(ctx, userID, ExplainInput{DecisionID: &decID})
	if err != nil {
		t.Fatalf("Explain: %v", err)
	}
	if preds.lastID != predID {
		t.Fatalf("prediction reader called with %s want xref %s", preds.lastID, predID)
	}
	if e.DecisionID == nil || *e.DecisionID != decID {
		t.Fatalf("decision id stored = %v", e.DecisionID)
	}
	if !strings.Contains(string(e.Evidence), "decision_record") {
		t.Fatalf("evidence = %s", e.Evidence)
	}
}

func TestExplainXORValidation(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	m := newTestManager(newFakeStore(), &fakeLLM{}, &fakeGateway{}, &fakeAudit{})
	a, b := uuid.New(), uuid.New()
	if _, err := m.Explain(ctx, userID, ExplainInput{}); !isKind(err, errs.KindInvalid) {
		t.Fatalf("neither = %v want invalid", err)
	}
	if _, err := m.Explain(ctx, userID, ExplainInput{PredictionID: &a, DecisionID: &b}); !isKind(err, errs.KindInvalid) {
		t.Fatalf("both = %v want invalid", err)
	}
}

func TestExplainNewsFailureTolerated(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	predID := uuid.New()
	fs := newFakeStore()
	preds := &fakePredictions{fn: func(_ context.Context, _ uuid.UUID) (prediction.Detail, error) {
		return samplePredictionDetail(predID), nil
	}}
	newsFake := &fakeNews{err: errs.Unavailable("news down")}
	llmFake := &fakeLLM{responses: []llm.Response{{Text: "body", Provider: "fake", Model: "m1"}}}
	m := New(fs, llmFake, &fakeGateway{}, &fakeAudit{}, preds, &fakeDecisions{}, newsFake, &fakeInstruments{}, Config{})

	e, err := m.Explain(ctx, userID, ExplainInput{PredictionID: &predID})
	if err != nil {
		t.Fatalf("Explain with news down: %v", err)
	}
	if strings.Contains(string(e.Evidence), "news_context") {
		t.Fatalf("evidence should omit news: %s", e.Evidence)
	}
}

func TestExplainLLMErrorNoCreate(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	predID := uuid.New()
	fs := newFakeStore()
	preds := &fakePredictions{fn: func(_ context.Context, _ uuid.UUID) (prediction.Detail, error) {
		return samplePredictionDetail(predID), nil
	}}
	llmFake := &fakeLLM{err: errs.Unavailable("llm down")}
	m := New(fs, llmFake, &fakeGateway{}, &fakeAudit{}, preds, &fakeDecisions{}, &fakeNews{}, &fakeInstruments{}, Config{})

	_, err := m.Explain(ctx, userID, ExplainInput{PredictionID: &predID})
	if !isKind(err, errs.KindUnavailable) {
		t.Fatalf("err = %v want unavailable", err)
	}
	if len(fs.explanations) != 0 {
		t.Fatalf("explanation row created on llm error: %+v", fs.explanations)
	}
}
