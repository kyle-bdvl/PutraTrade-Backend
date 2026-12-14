// Package agent owns chat sessions and one-shot explanations: it runs the
// bounded LLM tool loop (SKILL 7.4) where the gateway is the only path to
// PutraTrade data, persists every message, and stores explanations with
// the exact evidence used.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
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

// tickerPattern matches tradable Bursa tickers, e.g. '1155.KL'.
var tickerPattern = regexp.MustCompile(`^[0-9A-Z]{1,8}\.KL$`)

// Error vars for the agent manager. Used only in this file; add detail by
// wrapping (see SKILL error-handling).
var (
	errInvalidUserID         = errs.Invalid("user_id must be a valid UUID")
	errInvalidSessionID      = errs.Invalid("session_id must be a valid UUID")
	errInvalidID             = errs.Invalid("id must be a valid UUID")
	errTitleTooLong          = errs.Invalid("title must not exceed 200 characters")
	errInvalidTicker         = errs.Invalid("ticker must match ^[0-9A-Z]{1,8}\\.KL$")
	errMessageRequired       = errs.Invalid("message content is required")
	errMessageTooLong        = errs.Invalid("message content is too long")
	errExplainTargetRequired = errs.Invalid("exactly one of prediction_id or decision_id is required")
	errExplainTargetInvalid  = errs.Invalid("prediction_id and decision_id must be valid UUIDs")
	errNotFound              = errs.NotFound("agent chat session not found")
	errExplanationNotFound   = errs.NotFound("agent explanation not found")
	errUnavailable           = errs.Unavailable("agent llm unavailable")
	errInternal              = errs.Internal("agent: internal error")
)

const (
	defaultMaxIterations       = 6
	defaultMaxUserMessageChars = 2000
	defaultHistoryLimit        = 20
	defaultSessionListLimit    = 20
	loopLimitFallbackText      = "I don't have a complete answer yet: I reached the maximum number of tool steps for this turn. Please try again, or ask a narrower question."
)

// agentStore is the consumer-side persistence interface, implemented by
// *store.Store.
type agentStore interface {
	CreateChatSession(ctx context.Context, in store.CreateChatSessionInput) (store.ChatSession, error)
	ChatSession(ctx context.Context, id uuid.UUID) (store.ChatSession, error)
	ChatSessions(ctx context.Context, userID uuid.UUID, limit int32) ([]store.ChatSession, error)
	DeleteChatSession(ctx context.Context, id uuid.UUID) error
	CreateChatMessage(ctx context.Context, in store.CreateChatMessageInput) (store.ChatMessage, error)
	ChatMessages(ctx context.Context, sessionID uuid.UUID) ([]store.ChatMessage, error)
	NextMessageSeq(ctx context.Context, sessionID uuid.UUID) (int32, error)
	CreateExplanation(ctx context.Context, in store.CreateExplanationInput) (store.Explanation, error)
	Explanation(ctx context.Context, id uuid.UUID) (store.Explanation, error)
}

// llmClient is the provider-agnostic LLM interface (internal/llm).
type llmClient interface {
	Complete(ctx context.Context, req llm.Request) (llm.Response, error)
}

// toolGateway is the read-only tool gateway surface the loop uses.
type toolGateway interface {
	Specs() []gateway.Spec
	Execute(ctx context.Context, call gateway.CallContext, name string, args json.RawMessage) (gateway.Result, error)
}

// auditWriter appends audit rows for events with no domain row.
type auditWriter interface {
	Write(ctx context.Context, in store.ActionLogInput) error
}

// predictionReader reads enriched predictions (manager Detail type).
type predictionReader interface {
	Prediction(ctx context.Context, id uuid.UUID) (prediction.Detail, error)
}

// decisionReader reads enriched decisions (manager Detail type).
type decisionReader interface {
	Decision(ctx context.Context, id uuid.UUID) (decision.Detail, error)
	ForPrediction(ctx context.Context, predictionID uuid.UUID) (decision.Detail, error)
}

// newsSearcher searches news context (never ML evidence).
type newsSearcher interface {
	Search(ctx context.Context, in news.SearchInput) ([]store.NewsArticle, error)
}

// instrumentReader resolves tickers to instruments.
type instrumentReader interface {
	InstrumentByTicker(ctx context.Context, ticker string) (store.Instrument, error)
}

// Config carries the optional agent manager settings. A zero Config selects
// the documented defaults.
type Config struct {
	// MaxIterations bounds the LLM tool loop (default defaultMaxIterations).
	// Non-positive values keep the default.
	MaxIterations int
	// MaxUserMessageChars bounds the user message length in runes (default
	// defaultMaxUserMessageChars). Non-positive values keep the default.
	MaxUserMessageChars int
}

// Manager runs chat sessions and explanations.
type Manager struct {
	store               agentStore
	llm                 llmClient
	gateway             toolGateway
	audit               auditWriter
	predictions         predictionReader
	decisions           decisionReader
	news                newsSearcher
	instruments         instrumentReader
	maxIterations       int
	maxUserMessageChars int
	historyLimit        int
}

// New returns an agent manager. Collaborators may be nil where a flow does
// not need them (e.g. gateway/audit in tests); nil prediction/decision
// readers make Explain fail with an internal error. Zero Config fields keep
// the defaults.
func New(s agentStore, llmClient llmClient, gw toolGateway, audit auditWriter, preds predictionReader, decs decisionReader, newsSrch newsSearcher, instr instrumentReader, cfg Config) *Manager {
	m := &Manager{
		store:               s,
		llm:                 llmClient,
		gateway:             gw,
		audit:               audit,
		predictions:         preds,
		decisions:           decs,
		news:                newsSrch,
		instruments:         instr,
		maxIterations:       defaultMaxIterations,
		maxUserMessageChars: defaultMaxUserMessageChars,
		historyLimit:        defaultHistoryLimit,
	}
	if cfg.MaxIterations > 0 {
		m.maxIterations = cfg.MaxIterations
	}
	if cfg.MaxUserMessageChars > 0 {
		m.maxUserMessageChars = cfg.MaxUserMessageChars
	}
	return m
}

var _ agentStore = (*store.Store)(nil)

// --- Sessions ---

// CreateSessionInput creates a session, optionally scoped to a ticker.
type CreateSessionInput struct {
	Title  string
	Ticker *string
}

// CreateSession creates a chat session for the user. A non-empty ticker
// must be a valid Bursa ticker and resolve to a stored instrument.
func (m *Manager) CreateSession(ctx context.Context, userID uuid.UUID, in CreateSessionInput) (store.ChatSession, error) {
	if userID == uuid.Nil {
		return store.ChatSession{}, fmt.Errorf("create session: %w", errInvalidUserID)
	}
	title := strings.TrimSpace(in.Title)
	if len([]rune(title)) > 200 {
		return store.ChatSession{}, fmt.Errorf("create session: %w", errTitleTooLong)
	}
	var instrumentID *uuid.UUID
	if in.Ticker != nil && strings.TrimSpace(*in.Ticker) != "" {
		ticker := strings.ToUpper(strings.TrimSpace(*in.Ticker))
		if !tickerPattern.MatchString(ticker) {
			return store.ChatSession{}, fmt.Errorf("create session: %w", errInvalidTicker)
		}
		if m.instruments == nil {
			return store.ChatSession{}, fmt.Errorf("create session: instrument resolver is not configured: %w", errInternal)
		}
		inst, err := m.instruments.InstrumentByTicker(ctx, ticker)
		if err != nil {
			return store.ChatSession{}, fmt.Errorf("create session: resolve ticker %s: %w", ticker, err)
		}
		instrumentID = &inst.ID
	}
	sess, err := m.store.CreateChatSession(ctx, store.CreateChatSessionInput{
		UserID:       userID,
		Title:        title,
		InstrumentID: instrumentID,
	})
	if err != nil {
		return store.ChatSession{}, fmt.Errorf("create session: %w", err)
	}
	return sess, nil
}

// ListSessions returns the user's sessions, most recently updated first.
func (m *Manager) ListSessions(ctx context.Context, userID uuid.UUID, limit int) ([]store.ChatSession, error) {
	if userID == uuid.Nil {
		return nil, fmt.Errorf("list sessions: %w", errInvalidUserID)
	}
	if limit <= 0 {
		limit = defaultSessionListLimit
	}
	sessions, err := m.store.ChatSessions(ctx, userID, int32(limit))
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	return sessions, nil
}

// Session returns one owned session. Another user's session is reported as
// not found (ownership is never revealed).
func (m *Manager) Session(ctx context.Context, userID, sessionID uuid.UUID) (store.ChatSession, error) {
	return m.ownedSession(ctx, userID, sessionID)
}

// DeleteSession deletes an owned session.
func (m *Manager) DeleteSession(ctx context.Context, userID, sessionID uuid.UUID) error {
	if _, err := m.ownedSession(ctx, userID, sessionID); err != nil {
		return err
	}
	if err := m.store.DeleteChatSession(ctx, sessionID); err != nil {
		return fmt.Errorf("delete chat session %s: %w", sessionID, err)
	}
	return nil
}

// Messages returns an owned session's messages in seq order.
func (m *Manager) Messages(ctx context.Context, userID, sessionID uuid.UUID) ([]store.ChatMessage, error) {
	if _, err := m.ownedSession(ctx, userID, sessionID); err != nil {
		return nil, err
	}
	msgs, err := m.store.ChatMessages(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list chat messages for session %s: %w", sessionID, err)
	}
	return msgs, nil
}

func (m *Manager) ownedSession(ctx context.Context, userID, sessionID uuid.UUID) (store.ChatSession, error) {
	if userID == uuid.Nil {
		return store.ChatSession{}, fmt.Errorf("get chat session: %w", errInvalidUserID)
	}
	if sessionID == uuid.Nil {
		return store.ChatSession{}, fmt.Errorf("get chat session: %w", errInvalidSessionID)
	}
	s, err := m.store.ChatSession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.ChatSession{}, fmt.Errorf("get chat session %s: %w: %w", sessionID, errNotFound, err)
		}
		return store.ChatSession{}, fmt.Errorf("get chat session %s: %w", sessionID, err)
	}
	if s.UserID != userID {
		return store.ChatSession{}, errNotFound
	}
	return s, nil
}

// --- SendMessage ---

// EvidenceSummary cites one evidence ref behind an answer.
type EvidenceSummary struct {
	Kind string
	Type string
	ID   string
	AsOf *time.Time
}

// ToolCallSummary is one executed tool call in a turn.
type ToolCallSummary struct {
	Name   string
	Status string
}

// SendResult is the outcome of one user turn.
type SendResult struct {
	Message   store.ChatMessage
	Evidence  []EvidenceSummary
	ToolCalls []ToolCallSummary
}

// SendMessage persists the user message, runs the bounded tool loop and
// persists the final assistant message.
func (m *Manager) SendMessage(ctx context.Context, sessionID, userID uuid.UUID, text string) (SendResult, error) {
	sess, err := m.ownedSession(ctx, userID, sessionID)
	if err != nil {
		return SendResult{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return SendResult{}, fmt.Errorf("send message: %w", errMessageRequired)
	}
	if len([]rune(text)) > m.maxUserMessageChars {
		return SendResult{}, fmt.Errorf("send message: message content must not exceed %d characters: %w", m.maxUserMessageChars, errMessageTooLong)
	}
	if m.llm == nil {
		return SendResult{}, fmt.Errorf("send message: llm not configured: %w", errUnavailable)
	}

	if _, err := m.persistMessage(ctx, store.CreateChatMessageInput{
		SessionID: sessionID, Role: "user", Content: text,
	}); err != nil {
		return SendResult{}, err
	}

	historyRows, err := m.store.ChatMessages(ctx, sessionID)
	if err != nil {
		return SendResult{}, fmt.Errorf("send message: list history for session %s: %w", sessionID, err)
	}
	if len(historyRows) > m.historyLimit {
		historyRows = historyRows[len(historyRows)-m.historyLimit:]
	}
	history := make([]llm.Message, 0, len(historyRows))
	for _, row := range historyRows {
		history = append(history, toLLMMessage(row))
	}

	tools := m.toolSpecs()
	evidence := []EvidenceSummary{}
	seenEvidence := map[[3]string]struct{}{}
	toolSummaries := []ToolCallSummary{}

	var lastResp llm.Response
	finalText := ""
	finished := false

	systemPrompt := m.sessionSystemPrompt(ctx, sess)

loop:
	for i := 0; i < m.maxIterations; i++ {
		resp, err := m.llm.Complete(ctx, llm.Request{
			SystemPrompt: systemPrompt,
			Messages:     history,
			Tools:        tools,
			MaxTokens:    2048,
			Temperature:  0.2,
		})
		if err != nil {
			return SendResult{}, mapLLMError(err)
		}
		lastResp = resp
		if len(resp.ToolCalls) == 0 {
			finalText = resp.Text
			finished = true
			break loop
		}

		assistantRow := toAssistantRow(resp)
		if _, err := m.persistMessage(ctx, store.CreateChatMessageInput{
			SessionID:     sessionID,
			Role:          "assistant",
			Content:       resp.Text,
			ToolCalls:     assistantRow,
			LLMProvider:   stringPtrOrNil(resp.Provider),
			LLMModel:      stringPtrOrNil(resp.Model),
			PromptVersion: stringPtr(PromptVersion),
			InputTokens:   int32Ptr(resp.Usage.InputTokens),
			OutputTokens:  int32Ptr(resp.Usage.OutputTokens),
		}); err != nil {
			return SendResult{}, err
		}
		history = append(history, llm.Message{Role: "assistant", Content: resp.Text, ToolCalls: append([]llm.ToolCall(nil), resp.ToolCalls...)})

		for _, call := range resp.ToolCalls {
			res, execErr := m.executeTool(ctx, userID, sessionID, call)
			status := "ok"
			if execErr != nil || res.Error != nil {
				status = "error"
			}
			toolSummaries = append(toolSummaries, ToolCallSummary{Name: call.Name, Status: status})
			for _, ev := range res.Evidence {
				for _, ref := range ev.Refs {
					triple := [3]string{ev.Kind, ref.Type, ref.ID}
					if _, dup := seenEvidence[triple]; dup {
						continue
					}
					seenEvidence[triple] = struct{}{}
					evidence = append(evidence, EvidenceSummary{Kind: ev.Kind, Type: ref.Type, ID: ref.ID, AsOf: ev.AsOf})
				}
			}
			content := res.MessageContent()
			if _, err := m.persistMessage(ctx, store.CreateChatMessageInput{
				SessionID: sessionID, Role: "tool", Content: content, ToolCallID: stringPtr(call.ID),
			}); err != nil {
				return SendResult{}, err
			}
			history = append(history, llm.Message{Role: "tool", ToolCallID: call.ID, Content: content})
		}
	}

	if !finished {
		finalText = loopLimitFallbackText
		m.writeLoopLimitAudit(ctx, userID, sessionID)
	}

	finalMsg, err := m.persistMessage(ctx, store.CreateChatMessageInput{
		SessionID:     sessionID,
		Role:          "assistant",
		Content:       finalText,
		LLMProvider:   stringPtrOrNil(lastResp.Provider),
		LLMModel:      stringPtrOrNil(lastResp.Model),
		PromptVersion: stringPtr(PromptVersion),
		InputTokens:   int32Ptr(lastResp.Usage.InputTokens),
		OutputTokens:  int32Ptr(lastResp.Usage.OutputTokens),
	})
	if err != nil {
		return SendResult{}, err
	}
	if evidence == nil {
		evidence = []EvidenceSummary{}
	}
	if toolSummaries == nil {
		toolSummaries = []ToolCallSummary{}
	}
	return SendResult{Message: finalMsg, Evidence: evidence, ToolCalls: toolSummaries}, nil
}

// ExplainInput selects exactly one prediction or decision to explain.
type ExplainInput struct {
	PredictionID *uuid.UUID
	DecisionID   *uuid.UUID
}

// Explain runs the one-shot explanation flow: pre-fetch evidence, complete
// once, and persist the explanation with the exact evidence JSON (+ audit
// in the same store transaction).
func (m *Manager) Explain(ctx context.Context, userID uuid.UUID, in ExplainInput) (store.Explanation, error) {
	if userID == uuid.Nil {
		return store.Explanation{}, fmt.Errorf("explain: %w", errInvalidUserID)
	}
	hasPred := in.PredictionID != nil && *in.PredictionID != uuid.Nil
	hasDec := in.DecisionID != nil && *in.DecisionID != uuid.Nil
	if hasPred == hasDec {
		return store.Explanation{}, fmt.Errorf("explain: %w", errExplainTargetRequired)
	}
	if (in.PredictionID != nil && *in.PredictionID == uuid.Nil) || (in.DecisionID != nil && *in.DecisionID == uuid.Nil) {
		return store.Explanation{}, fmt.Errorf("explain: %w", errExplainTargetInvalid)
	}
	if m.llm == nil {
		return store.Explanation{}, fmt.Errorf("explain: llm not configured: %w", errUnavailable)
	}
	if m.predictions == nil {
		return store.Explanation{}, fmt.Errorf("explain: prediction reader is not configured: %w", errInternal)
	}

	var predictionID uuid.UUID
	var decisionID *uuid.UUID
	var decDetail *decision.Detail

	if hasDec {
		if m.decisions == nil {
			return store.Explanation{}, fmt.Errorf("explain: decision reader is not configured: %w", errInternal)
		}
		d, err := m.decisions.Decision(ctx, *in.DecisionID)
		if err != nil {
			return store.Explanation{}, fmt.Errorf("explain: get decision %s: %w", *in.DecisionID, err)
		}
		decDetail = &d
		predictionID = d.Decision.PredictionID
		decisionID = &d.Decision.ID
	} else {
		predictionID = *in.PredictionID
		if m.decisions != nil {
			// Best-effort: attach the latest decision for this prediction
			// when one exists; a missing decision is not an error.
			if d, err := m.decisions.ForPrediction(ctx, predictionID); err == nil {
				decDetail = &d
				decisionID = &d.Decision.ID
			}
		}
	}

	detail, err := m.predictions.Prediction(ctx, predictionID)
	if err != nil {
		return store.Explanation{}, fmt.Errorf("explain: get prediction %s: %w", predictionID, err)
	}
	pred := detail.Prediction
	if pred.ID != uuid.Nil {
		predictionID = pred.ID
	}

	articles := m.fetchNewsBestEffort(ctx, detail)

	evidence := buildExplainEvidence(detail, decDetail, articles)
	evidenceJSON, err := json.Marshal(evidence)
	if err != nil {
		return store.Explanation{}, fmt.Errorf("explain: failed to encode evidence: %w: %w", errInternal, err)
	}

	wrapped := gateway.Result{Evidence: evidence}.MessageContent()
	resp, err := m.llm.Complete(ctx, llm.Request{
		SystemPrompt: SystemPrompt,
		Messages:     []llm.Message{{Role: "user", Content: wrapped}},
		Temperature:  0.2,
		MaxTokens:    2048,
	})
	if err != nil {
		return store.Explanation{}, mapLLMError(err)
	}

	provider := resp.Provider
	if provider == "" {
		provider = "unknown"
	}
	model := resp.Model
	if model == "" {
		model = "unknown"
	}
	predictionPtr := predictionID

	actorID := userID
	explanation, err := m.store.CreateExplanation(ctx, store.CreateExplanationInput{
		UserID:        userID,
		PredictionID:  &predictionPtr,
		DecisionID:    decisionID,
		Body:          resp.Text,
		Evidence:      evidenceJSON,
		LLMProvider:   provider,
		LLMModel:      model,
		PromptVersion: PromptVersion,
		ActionLog: &store.ActionLogInput{
			ActorType:  "agent",
			ActorID:    &actorID,
			EventType:  "agent.explanation_created",
			EntityType: "explanation",
			Summary:    fmt.Sprintf("created explanation for prediction %s", predictionID),
			InputSnapshot: map[string]any{
				"prediction_id": predictionID.String(),
				"decision_id":   uuidStringOrEmpty(decisionID),
			},
			OutputSnapshot: map[string]any{
				"llm_provider":   provider,
				"llm_model":      model,
				"prompt_version": PromptVersion,
				"evidence_kinds": evidenceKinds(evidence),
			},
		},
	})
	if err != nil {
		return store.Explanation{}, fmt.Errorf("explain: create explanation: %w", err)
	}
	return explanation, nil
}

// Explanation returns one owned explanation. Another user's explanation is
// reported as not found.
func (m *Manager) Explanation(ctx context.Context, userID, id uuid.UUID) (store.Explanation, error) {
	if userID == uuid.Nil {
		return store.Explanation{}, fmt.Errorf("get explanation: %w", errInvalidUserID)
	}
	if id == uuid.Nil {
		return store.Explanation{}, fmt.Errorf("get explanation: %w", errInvalidID)
	}
	e, err := m.store.Explanation(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Explanation{}, fmt.Errorf("get explanation %s: %w: %w", id, errExplanationNotFound, err)
		}
		return store.Explanation{}, fmt.Errorf("get explanation %s: %w", id, err)
	}
	if e.UserID != userID {
		return store.Explanation{}, errExplanationNotFound
	}
	return e, nil
}

// --- helpers ---

type instrumentByIDReader interface {
	Instrument(ctx context.Context, id uuid.UUID) (store.Instrument, error)
}

func (m *Manager) sessionSystemPrompt(ctx context.Context, sess store.ChatSession) string {
	var b strings.Builder
	b.WriteString(SystemPrompt)
	b.WriteString("\nSession context:\n")
	fmt.Fprintf(&b, "- Current date: %s.\n", time.Now().Format("2006-01-02"))
	if sess.InstrumentID != nil && *sess.InstrumentID != uuid.Nil {
		if reader, ok := m.store.(instrumentByIDReader); ok {
			if inst, err := reader.Instrument(ctx, *sess.InstrumentID); err == nil && inst.Ticker != "" {
				fmt.Fprintf(&b, "- This session is scoped to %s (%s). When the user refers to \"the stock\" or \"this stock\" without specifying a ticker, use ticker %s.\n", inst.Name, inst.Ticker, inst.Ticker)
			}
		}
	}
	return b.String()
}

func (m *Manager) persistMessage(ctx context.Context, in store.CreateChatMessageInput) (store.ChatMessage, error) {
	seq, err := m.store.NextMessageSeq(ctx, in.SessionID)
	if err != nil {
		return store.ChatMessage{}, fmt.Errorf("persist chat message: next seq for session %s: %w", in.SessionID, err)
	}
	in.Seq = seq
	msg, err := m.store.CreateChatMessage(ctx, in)
	if err != nil {
		return store.ChatMessage{}, fmt.Errorf("persist chat message for session %s: %w", in.SessionID, err)
	}
	return msg, nil
}

func (m *Manager) toolSpecs() []llm.ToolSpec {
	if m.gateway == nil {
		return nil
	}
	specs := m.gateway.Specs()
	out := make([]llm.ToolSpec, 0, len(specs))
	for _, s := range specs {
		out = append(out, llm.ToolSpec{Name: s.Name, Description: s.Description, InputSchema: s.InputSchema})
	}
	return out
}

func (m *Manager) executeTool(ctx context.Context, userID, sessionID uuid.UUID, call llm.ToolCall) (gateway.Result, error) {
	if m.gateway == nil {
		return gateway.Result{
			ToolName: call.Name,
			Error:    &gateway.ToolError{Kind: gateway.ErrKindInternal, Message: "internal error"},
		}, nil
	}
	res, err := m.gateway.Execute(ctx, gateway.CallContext{
		UserID:    userID,
		SessionID: sessionID,
	}, call.Name, call.Arguments)
	if err != nil {
		return gateway.Result{
			ToolName: call.Name,
			Error:    &gateway.ToolError{Kind: gateway.ErrKindInternal, Message: "internal error"},
		}, err
	}
	if res.ToolName == "" {
		res.ToolName = call.Name
	}
	return res, nil
}

func (m *Manager) writeLoopLimitAudit(ctx context.Context, userID, sessionID uuid.UUID) {
	if m.audit == nil {
		return
	}
	actorID := userID
	sessionIDCopy := sessionID
	_ = m.audit.Write(ctx, store.ActionLogInput{
		ActorType:  "agent",
		ActorID:    &actorID,
		EventType:  "agent.loop_limit",
		EntityType: "chat_session",
		EntityID:   &sessionIDCopy,
		Summary:    "agent reached the maximum tool iterations for a turn",
		OutputSnapshot: map[string]any{
			"max_iterations": m.maxIterations,
		},
	})
}

func (m *Manager) fetchNewsBestEffort(ctx context.Context, detail prediction.Detail) []store.NewsArticle {
	if m.news == nil || strings.TrimSpace(detail.Ticker) == "" {
		return nil
	}
	asOf := detail.Prediction.AsOfDate
	if asOf.IsZero() {
		return nil
	}
	from := asOf.AddDate(0, 0, -7)
	y, mo, d := asOf.Date()
	to := time.Date(y, mo, d, 23, 59, 59, 999999999, asOf.Location())
	articles, err := m.news.Search(ctx, news.SearchInput{
		Ticker: detail.Ticker,
		From:   from,
		To:     to,
		Limit:  5,
	})
	if err != nil {
		return nil
	}
	return articles
}

func buildExplainEvidence(detail prediction.Detail, decDetail *decision.Detail, articles []store.NewsArticle) []gateway.Evidence {
	now := time.Now()
	pred := detail.Prediction
	asOf := pred.AsOfDate
	var asOfPtr *time.Time
	if !asOf.IsZero() {
		t := asOf
		asOfPtr = &t
	}

	horizon := pred.HorizonDays
	if horizon == 0 {
		horizon = detail.Model.HorizonDays
	}
	probabilities := pred.Probabilities
	if probabilities == nil {
		probabilities = map[string]float64{}
	}
	rawTop := any(nil)
	if pred.RawTopClass != nil {
		rawTop = *pred.RawTopClass
	}
	threshold := any(nil)
	if pred.ConfidenceThresholdApplied != nil {
		threshold = *pred.ConfidenceThresholdApplied
	}

	refs := []gateway.EvidenceRef{{Type: "prediction", ID: pred.ID.String()}}
	if detail.Model.ID != uuid.Nil {
		refs = append(refs, gateway.EvidenceRef{Type: "model", ID: detail.Model.ID.String()})
	}

	evidence := []gateway.Evidence{{
		Kind:        gateway.KindMLEvidence,
		Refs:        refs,
		AsOf:        asOfPtr,
		RetrievedAt: now,
		Data: map[string]any{
			"ticker":                       detail.Ticker,
			"predicted_class":              pred.PredictedClass,
			"probabilities":                probabilities,
			"raw_top_class":                rawTop,
			"horizon_days":                 horizon,
			"confidence_threshold_applied": threshold,
			"model":                        map[string]any{"name": detail.Model.Name, "version": detail.Model.Version},
			"features_keys":                featureKeys(detail),
		},
	}}

	// SHAP envelope.
	displayNames := map[string]string{}
	formulas := map[string]string{}
	for _, f := range detail.ModelFeatures {
		displayNames[f.FeatureKey] = f.DisplayName
		formulas[f.FeatureKey] = f.Formula
	}
	shapClass := pred.PredictedClass
	if pred.ShapClass != nil && *pred.ShapClass != "" {
		shapClass = *pred.ShapClass
	}
	baseValue := any(nil)
	if pred.ShapBaseValue != nil {
		baseValue = *pred.ShapBaseValue
	}
	contributions := make([]map[string]any, 0, len(detail.Shap))
	for _, sv := range detail.Shap {
		name := displayNames[sv.FeatureKey]
		if name == "" {
			name = sv.FeatureKey
		}
		featureValue := any(nil)
		if sv.FeatureValue != nil {
			featureValue = *sv.FeatureValue
		}
		contributions = append(contributions, map[string]any{
			"feature":       sv.FeatureKey,
			"display_name":  name,
			"formula":       formulas[sv.FeatureKey],
			"shap_value":    sv.ShapValue,
			"feature_value": featureValue,
			"rank":          sv.Rank,
		})
	}
	evidence = append(evidence, gateway.Evidence{
		Kind:        gateway.KindMLEvidence,
		Refs:        []gateway.EvidenceRef{{Type: "prediction", ID: pred.ID.String()}},
		AsOf:        asOfPtr,
		RetrievedAt: now,
		Data: map[string]any{
			"shap_class":    shapClass,
			"base_value":    baseValue,
			"contributions": contributions,
		},
	})

	if decDetail != nil {
		d := decDetail.Decision
		evidence = append(evidence, gateway.Evidence{
			Kind:        gateway.KindDecisionRecord,
			Refs:        []gateway.EvidenceRef{{Type: "decision", ID: d.ID.String()}, {Type: "prediction", ID: d.PredictionID.String()}},
			AsOf:        asOfPtr,
			RetrievedAt: now,
			Data: map[string]any{
				"ticker":          decDetail.Ticker,
				"action":          d.Action,
				"status":          d.Status,
				"summary":         d.Summary,
				"reason_codes":    d.ReasonCodes,
				"rules_version":   d.RulesVersion,
				"rules_evaluated": d.RulesEvaluated,
			},
		})
	}

	if len(articles) > 0 {
		newsRefs := make([]gateway.EvidenceRef, 0, len(articles))
		articleMaps := make([]map[string]any, 0, len(articles))
		for _, a := range articles {
			newsRefs = append(newsRefs, gateway.EvidenceRef{Type: "news_article", ID: a.ID.String()})
			summary := ""
			if a.Summary != nil {
				summary = *a.Summary
			}
			articleMaps = append(articleMaps, map[string]any{
				"id":           a.ID.String(),
				"title":        a.Title,
				"summary":      summary,
				"url":          a.URL,
				"published_at": a.PublishedAt,
				"source":       a.Source,
			})
		}
		evidence = append(evidence, gateway.Evidence{
			Kind:        gateway.KindNewsContext,
			Refs:        newsRefs,
			AsOf:        asOfPtr,
			RetrievedAt: now,
			Data:        map[string]any{"articles": articleMaps},
		})
	}

	return evidence
}

func featureKeys(detail prediction.Detail) []string {
	if len(detail.ModelFeatures) > 0 {
		keys := make([]string, 0, len(detail.ModelFeatures))
		for _, f := range detail.ModelFeatures {
			keys = append(keys, f.FeatureKey)
		}
		sort.Strings(keys)
		return keys
	}
	keys := make([]string, 0, len(detail.Prediction.Features))
	for k := range detail.Prediction.Features {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func toLLMMessage(row store.ChatMessage) llm.Message {
	msg := llm.Message{Role: row.Role, Content: row.Content}
	if row.ToolCallID != nil {
		msg.ToolCallID = *row.ToolCallID
	}
	for _, tc := range row.ToolCalls {
		msg.ToolCalls = append(msg.ToolCalls, llm.ToolCall{
			ID:               tc.ID,
			Name:             tc.Name,
			Arguments:        tc.Arguments,
			ThoughtSignature: tc.ThoughtSignature,
		})
	}
	return msg
}

func toAssistantRow(resp llm.Response) []store.ToolCallRecord {
	out := make([]store.ToolCallRecord, 0, len(resp.ToolCalls))
	for _, tc := range resp.ToolCalls {
		out = append(out, store.ToolCallRecord{
			ID:               tc.ID,
			Name:             tc.Name,
			Arguments:        tc.Arguments,
			ThoughtSignature: tc.ThoughtSignature,
		})
	}
	return out
}

// mapLLMError sanitizes LLM failures: only an already-classified
// unavailable error passes through; everything else becomes the generic
// unavailable var so raw provider text never reaches clients or logs via
// this error's string.
func mapLLMError(err error) error {
	if classified, ok := errs.Classified(err); ok && classified.Kind == errs.KindUnavailable {
		return err
	}
	return errUnavailable
}

func stringPtr(s string) *string { v := s; return &v }

func stringPtrOrNil(s string) *string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return &s
}

func int32Ptr(n int) *int32 {
	v := int32(n)
	return &v
}

func uuidStringOrEmpty(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func evidenceKinds(evidence []gateway.Evidence) []string {
	kinds := make([]string, 0, len(evidence))
	for _, e := range evidence {
		kinds = append(kinds, e.Kind)
	}
	return kinds
}
