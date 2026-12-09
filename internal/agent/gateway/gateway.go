// Package gateway is the AI agent tool gateway (SKILL 7): the only way the
// LLM touches PutraTrade data. Tools are read-only adapters over manager
// consumer interfaces; every execution is size-capped, recorded and audited,
// and tool-level failures come back as structured results, never raw errors.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// Evidence kinds. The kind is fixed per tool (structural P3 enforcement).
const (
	KindReference      = "reference"
	KindMLEvidence     = "ml_evidence"
	KindNewsContext    = "news_context"
	KindDecisionRecord = "decision_record"
	KindActionLog      = "action_log"
	KindGlossary       = "glossary"
	KindMarketData     = "market_data"
)

// Structured tool error kinds.
const (
	ErrKindNotFound    = "not_found"
	ErrKindInvalid     = "invalid"
	ErrKindUnavailable = "unavailable"
	ErrKindInternal    = "internal"
	ErrKindDenied      = "denied"
	ErrKindTimeout     = "timeout"
)

// Recorded statuses for agent_tool_calls rows.
const (
	StatusOK      = "ok"
	StatusError   = "error"
	StatusDenied  = "denied"
	StatusTimeout = "timeout"
)

const (
	defaultTimeout            = 10 * time.Second
	defaultMaxBytes           = 16384
	defaultMaxCallsPerSession = 50
	recordTimeout             = 5 * time.Second
)

// Tool is one read-only capability exposed to the LLM.
type Tool interface {
	Name() string
	Description() string
	InputSchema() json.RawMessage
	Execute(ctx context.Context, call CallContext, args json.RawMessage) (Result, error)
}

// CallContext identifies the caller and session for one tool execution.
type CallContext struct {
	UserID        uuid.UUID
	SessionID     uuid.UUID
	CorrelationID uuid.UUID
	// MessageID is the chat message that triggered the call, when known
	// (Phase 8 sets it; it is recorded verbatim).
	MessageID *uuid.UUID
}

// EvidenceRef cites one entity behind a tool result.
type EvidenceRef struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// Evidence is one typed evidence envelope returned by a tool.
type Evidence struct {
	Kind        string        `json:"kind"`
	Refs        []EvidenceRef `json:"refs"`
	AsOf        *time.Time    `json:"as_of,omitempty"`
	RetrievedAt time.Time     `json:"retrieved_at"`
	Data        any           `json:"data"`
}

// ToolError is the structured error form returned to the LLM. Message is
// always safe text; raw downstream error text never reaches it.
type ToolError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func (e *ToolError) Error() string {
	if e == nil {
		return ""
	}
	return e.Kind + ": " + e.Message
}

// Result is the structured outcome of one tool execution: either evidence
// envelopes or one structured error.
type Result struct {
	Evidence []Evidence
	Error    *ToolError
	// ToolName is the executed tool, set by the gateway. It is not part of
	// the marshaled result; MessageContent uses it for the data block.
	ToolName string `json:"-"`
}

// MarshalJSON produces {"evidence":[...]} on success or
// {"error":{"kind":...,"message":...}} on structured failure.
func (r Result) MarshalJSON() ([]byte, error) {
	if r.Error != nil {
		return json.Marshal(struct {
			Error *ToolError `json:"error"`
		}{Error: r.Error})
	}
	evidence := r.Evidence
	if evidence == nil {
		evidence = []Evidence{}
	}
	return json.Marshal(struct {
		Evidence []Evidence `json:"evidence"`
	}{Evidence: evidence})
}

// MessageContent wraps the marshaled result in a clearly delimited data
// block for the model (SKILL 7.6 prompt-injection hygiene). Instructions
// inside tool data must be ignored by the model (system prompt rule).
func (r Result) MessageContent() string {
	raw, err := json.Marshal(r)
	if err != nil {
		raw = []byte(`{"error":{"kind":"internal","message":"internal error"}}`)
	}
	tool := sanitizeToolName(r.ToolName)
	// Neutralize any closing delimiter inside untrusted payloads.
	safe := strings.ReplaceAll(string(raw), "</", "<\\/")
	return `<tool_data tool="` + tool + `">` + safe + `</tool_data>`
}

func sanitizeToolName(name string) string {
	var b strings.Builder
	for _, c := range name {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteRune(c)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

// Spec describes one tool for the model. Phase 8's LLM adapter maps Spec to
// its provider tool-spec type; the gateway stays provider-agnostic.
type Spec struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

// toolCallRecorder is the one sanctioned persistence touch: recording the
// tool call itself, implemented by store.Store (SKILL 10 step 5).
type toolCallRecorder interface {
	CreateToolCall(ctx context.Context, in store.CreateToolCallInput) (store.ToolCall, error)
}

// auditWriter appends the agent.tool_called audit event, implemented by the
// auditlog manager (or the store).
type auditWriter interface {
	Write(ctx context.Context, in store.ActionLogInput) error
}

// Option configures a Gateway.
type Option func(*Gateway)

// WithTimeout sets the per-tool execution timeout. Non-positive values are
// ignored (the 10s default stands).
func WithTimeout(timeout time.Duration) Option {
	return func(g *Gateway) {
		if timeout > 0 {
			g.timeout = timeout
		}
	}
}

// WithMaxBytes sets the size cap for marshaled tool results.
func WithMaxBytes(maxBytes int) Option {
	return func(g *Gateway) {
		if maxBytes > 0 {
			g.maxBytes = maxBytes
		}
	}
}

// WithMaxCallsPerSession sets the per-session tool-call cap (SKILL 7.6).
// The counter is in-memory and resets on restart (v1).
func WithMaxCallsPerSession(max int) Option {
	return func(g *Gateway) {
		if max > 0 {
			g.maxCallsPerSession = max
		}
	}
}

// Gateway executes registered read-only tools through the SKILL 7.2
// pipeline: lookup, session cap, per-tool timeout, structured errors,
// size cap, recording and audit.
type Gateway struct {
	tools              map[string]Tool
	recorder           toolCallRecorder
	audit              auditWriter
	timeout            time.Duration
	maxBytes           int
	maxCallsPerSession int

	mu            sync.Mutex
	sessionCounts map[uuid.UUID]int
}

// New builds a Gateway over the given tools. Duplicate or empty tool names
// are an error. The recorder and audit writer may be nil (recording and
// auditing are then skipped).
func New(tools []Tool, recorder toolCallRecorder, audit auditWriter, opts ...Option) (*Gateway, error) {
	g := &Gateway{
		tools:              make(map[string]Tool, len(tools)),
		recorder:           recorder,
		audit:              audit,
		timeout:            defaultTimeout,
		maxBytes:           defaultMaxBytes,
		maxCallsPerSession: defaultMaxCallsPerSession,
		sessionCounts:      map[uuid.UUID]int{},
	}
	for _, tool := range tools {
		if tool == nil {
			return nil, fmt.Errorf("gateway: nil tool")
		}
		name := strings.TrimSpace(tool.Name())
		if name == "" {
			return nil, fmt.Errorf("gateway: tool with empty name")
		}
		if _, dup := g.tools[name]; dup {
			return nil, fmt.Errorf("gateway: duplicate tool %q", name)
		}
		g.tools[name] = tool
	}
	for _, opt := range opts {
		opt(g)
	}
	return g, nil
}

// Specs returns the tool specs sorted by name.
func (g *Gateway) Specs() []Spec {
	names := g.ToolNames()
	specs := make([]Spec, 0, len(names))
	for _, name := range names {
		tool := g.tools[name]
		schema := tool.InputSchema()
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","additionalProperties":false}`)
		}
		specs = append(specs, Spec{Name: name, Description: tool.Description(), InputSchema: schema})
	}
	return specs
}

// ToolNames returns the registered tool names sorted.
func (g *Gateway) ToolNames() []string {
	names := make([]string, 0, len(g.tools))
	for name := range g.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Execute runs one tool call. Tool-level failures return a structured
// Result and a nil Go error (SKILL 7.2 step 8); the Go error is always nil
// so callers never special-case it.
func (g *Gateway) Execute(ctx context.Context, call CallContext, toolName string, args json.RawMessage) (Result, error) {
	start := time.Now()
	toolName = strings.TrimSpace(toolName)
	argsCopy := append(json.RawMessage(nil), args...)

	// Per-session cap (SKILL 7.6), checked before lookup so a capped
	// session cannot probe further. Counters reset on restart (v1).
	if call.SessionID != uuid.Nil && !g.tryConsumeSession(call.SessionID) {
		res := Result{ToolName: toolName, Error: &ToolError{Kind: ErrKindDenied, Message: "session tool call cap exceeded"}}
		g.finish(ctx, call, toolName, argsCopy, res, StatusDenied, "session_cap_exceeded", start)
		return res, nil
	}

	tool, ok := g.tools[toolName]
	if !ok {
		res := Result{ToolName: toolName, Error: &ToolError{Kind: ErrKindDenied, Message: "unknown tool"}}
		g.finish(ctx, call, toolName, argsCopy, res, StatusDenied, "unknown_tool", start)
		return res, nil
	}

	toolCtx, cancel := context.WithTimeout(ctx, g.timeout)
	res, err := tool.Execute(toolCtx, call, argsCopy)
	timedOut := toolCtx.Err() != nil && errors.Is(toolCtx.Err(), context.DeadlineExceeded)
	cancel()
	res.ToolName = toolName

	status := StatusOK
	recordKind := ""
	switch {
	case err != nil && (timedOut || errors.Is(err, context.DeadlineExceeded)):
		res = Result{ToolName: toolName, Error: &ToolError{Kind: ErrKindTimeout, Message: "tool timed out"}}
		status, recordKind = StatusTimeout, ErrKindTimeout
	case err != nil:
		kind, msg := mapToolError(err)
		res = Result{ToolName: toolName, Error: &ToolError{Kind: kind, Message: msg}}
		status, recordKind = statusForKind(kind), kind
	case res.Error != nil:
		status, recordKind = statusForKind(res.Error.Kind), res.Error.Kind
	}

	for i := range res.Evidence {
		if res.Evidence[i].RetrievedAt.IsZero() {
			res.Evidence[i].RetrievedAt = time.Now()
		}
		if res.Evidence[i].Refs == nil {
			res.Evidence[i].Refs = []EvidenceRef{}
		}
	}
	res = capResult(res, g.maxBytes)
	g.finish(ctx, call, toolName, argsCopy, res, status, recordKind, start)
	return res, nil
}

// tryConsumeSession atomically counts one call against a session's cap.
// It returns false once the cap is reached.
func (g *Gateway) tryConsumeSession(sessionID uuid.UUID) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.sessionCounts[sessionID] >= g.maxCallsPerSession {
		return false
	}
	g.sessionCounts[sessionID]++
	return true
}

func statusForKind(kind string) string {
	switch kind {
	case ErrKindDenied:
		return StatusDenied
	case ErrKindTimeout:
		return StatusTimeout
	default:
		return StatusError
	}
}

// mapToolError converts a tool/manager error into a structured tool error.
// Messages are safe by construction: classified invalid messages come from
// our own validation, and every other kind uses a fixed generic message so
// raw downstream text can never leak to the model.
func mapToolError(err error) (kind, message string) {
	switch {
	case errs.IsKind(err, errs.KindInvalid):
		var classified *errs.Error
		if errors.As(err, &classified) && classified.Message != "" {
			return ErrKindInvalid, classified.Message
		}
		return ErrKindInvalid, "invalid arguments"
	case errs.IsKind(err, errs.KindNotFound):
		return ErrKindNotFound, "not found"
	case errs.IsKind(err, errs.KindUnavailable):
		return ErrKindUnavailable, "unavailable"
	case errs.IsKind(err, errs.KindForbidden), errs.IsKind(err, errs.KindUnauthorized):
		return ErrKindDenied, "denied"
	case errs.IsKind(err, errs.KindConflict):
		return ErrKindInvalid, "invalid arguments"
	default:
		return ErrKindInternal, "internal error"
	}
}

// capResult enforces the marshaled size cap without cutting JSON mid-value:
// oversized evidence payloads are replaced with a truncated marker that
// keeps each envelope's kind and refs. If the markers alone still exceed
// the cap, trailing envelopes are dropped and their refs merged into the
// first envelope.
func capResult(res Result, maxBytes int) Result {
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return Result{ToolName: res.ToolName, Error: &ToolError{Kind: ErrKindInternal, Message: "internal error"}}
	}
	if len(raw) <= maxBytes || res.Error != nil {
		return res
	}
	capped := Result{ToolName: res.ToolName, Evidence: make([]Evidence, len(res.Evidence))}
	for i, ev := range res.Evidence {
		refs := ev.Refs
		if refs == nil {
			refs = []EvidenceRef{}
		}
		capped.Evidence[i] = Evidence{
			Kind:        ev.Kind,
			Refs:        refs,
			AsOf:        ev.AsOf,
			RetrievedAt: ev.RetrievedAt,
			Data:        map[string]any{"truncated": true, "refs": refs},
		}
	}
	for len(capped.Evidence) > 1 && marshaledLen(capped) > maxBytes {
		last := capped.Evidence[len(capped.Evidence)-1]
		capped.Evidence = capped.Evidence[:len(capped.Evidence)-1]
		capped.Evidence[0].Refs = mergeRefs(capped.Evidence[0].Refs, last.Refs)
		capped.Evidence[0].Data = map[string]any{"truncated": true, "refs": capped.Evidence[0].Refs}
	}
	// Refs alone can still exceed a very small cap; shrink the ref list of
	// the single remaining envelope until it fits (or is empty).
	for len(capped.Evidence) == 1 && marshaledLen(capped) > maxBytes && len(capped.Evidence[0].Refs) > 0 {
		capped.Evidence[0].Refs = capped.Evidence[0].Refs[:len(capped.Evidence[0].Refs)-1]
		capped.Evidence[0].Data = map[string]any{"truncated": true, "refs": capped.Evidence[0].Refs}
	}
	if len(capped.Evidence) == 0 {
		capped.Evidence = []Evidence{{
			Kind:        KindReference,
			Refs:        []EvidenceRef{},
			RetrievedAt: time.Now(),
			Data:        map[string]any{"truncated": true, "refs": []EvidenceRef{}},
		}}
	}
	return capped
}

func marshaledLen(r Result) int {
	raw, err := json.Marshal(r)
	if err != nil {
		return 1 << 30
	}
	return len(raw)
}

func mergeRefs(a, b []EvidenceRef) []EvidenceRef {
	seen := map[EvidenceRef]struct{}{}
	out := make([]EvidenceRef, 0, len(a)+len(b))
	for _, ref := range append(append([]EvidenceRef{}, a...), b...) {
		if _, dup := seen[ref]; dup {
			continue
		}
		seen[ref] = struct{}{}
		out = append(out, ref)
	}
	return out
}

// collectRefs flattens and de-duplicates evidence refs in order.
func collectRefs(evidence []Evidence) []EvidenceRef {
	out := []EvidenceRef{}
	seen := map[EvidenceRef]struct{}{}
	for _, ev := range evidence {
		for _, ref := range ev.Refs {
			if _, dup := seen[ref]; dup {
				continue
			}
			seen[ref] = struct{}{}
			out = append(out, ref)
		}
	}
	return out
}

// finish records the tool call and emits the audit event. Both are
// best-effort: their failure never changes the structured result.
func (g *Gateway) finish(ctx context.Context, call CallContext, toolName string, args json.RawMessage, res Result, status, errorKind string, start time.Time) {
	durationMs := int32(time.Since(start).Milliseconds())
	refs := collectRefs(res.Evidence)
	resultRaw, err := json.Marshal(res)
	if err != nil {
		resultRaw = json.RawMessage(`{"error":{"kind":"internal","message":"internal error"}}`)
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}

	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()

	var recordedID *uuid.UUID
	if g.recorder != nil {
		var errKindPtr *string
		if errorKind != "" {
			errKindPtr = &errorKind
		}
		storeRefs := make([]store.EvidenceRef, 0, len(refs))
		for _, ref := range refs {
			storeRefs = append(storeRefs, store.EvidenceRef{Type: ref.Type, ID: ref.ID})
		}
		recorded, rerr := g.recorder.CreateToolCall(recCtx, store.CreateToolCallInput{
			SessionID:    call.SessionID,
			MessageID:    call.MessageID,
			ToolName:     toolName,
			Arguments:    args,
			Status:       status,
			ErrorKind:    errKindPtr,
			Result:       resultRaw,
			EvidenceRefs: storeRefs,
			DurationMs:   durationMs,
		})
		if rerr == nil && recorded.ID != uuid.Nil {
			id := recorded.ID
			recordedID = &id
		}
	}

	if g.audit != nil {
		var actorID *uuid.UUID
		if call.UserID != uuid.Nil {
			actorID = &call.UserID
		}
		var errKindAny any
		if errorKind != "" {
			errKindAny = errorKind
		}
		storeRefs := make([]store.EvidenceRef, 0, len(refs))
		for _, ref := range refs {
			storeRefs = append(storeRefs, store.EvidenceRef{Type: ref.Type, ID: ref.ID})
		}
		_ = g.audit.Write(recCtx, store.ActionLogInput{
			CorrelationID: call.CorrelationID,
			ActorType:     "agent",
			ActorID:       actorID,
			EventType:     "agent.tool_called",
			EntityType:    "agent_tool_call",
			EntityID:      recordedID,
			Summary:       fmt.Sprintf("tool %s finished with status %s", toolName, status),
			InputSnapshot: map[string]any{
				"tool":       toolName,
				"session_id": call.SessionID.String(),
				"arguments":  args,
			},
			OutputSnapshot: map[string]any{
				"status":        status,
				"error_kind":    errKindAny,
				"evidence_refs": storeRefs,
				"duration_ms":   durationMs,
			},
		})
	}
}
