// Package llm is the provider-agnostic LLM client (SKILL 6.2). The agent
// manager depends only on Client; adapters (DeepSeek, Gemini) translate to
// each provider's tool-calling format over plain HTTP. Provider errors are
// mapped to sanitized errs kinds and never leak provider body text.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"putra-trade/internal/config"
	"putra-trade/internal/errs"
)

// Message is one conversation turn. ToolCalls is set on assistant turns that
// request tools; ToolCallID is set on tool turns answering a call.
type Message struct {
	Role       string
	Content    string
	ToolCalls  []ToolCall
	ToolCallID string
}

// ToolCall is one model-requested tool invocation. Arguments is raw JSON.
// ThoughtSignature is an optional provider-issued opaque token (e.g. Gemini)
// that must be echoed back alongside the tool call in subsequent turns.
type ToolCall struct {
	ID               string
	Name             string
	Arguments        json.RawMessage
	ThoughtSignature string
}

// ToolSpec describes one tool offered to the model.
type ToolSpec struct {
	Name        string
	Description string
	InputSchema json.RawMessage
}

// Request is one completion request.
type Request struct {
	SystemPrompt string
	Messages     []Message
	Tools        []ToolSpec
	MaxTokens    int
	Temperature  float64
}

// Usage is token accounting for one completion.
type Usage struct {
	InputTokens  int
	OutputTokens int
}

// Response is one completion result.
type Response struct {
	Text      string
	ToolCalls []ToolCall
	Usage     Usage
	Model     string
	Provider  string
}

// Client is the provider-agnostic completion interface.
type Client interface {
	Complete(ctx context.Context, req Request) (Response, error)
}

// Config carries optional adapter settings. A zero Config selects the
// documented defaults.
type Config struct {
	// BaseURL overrides the provider API base URL (APP_LLM_BASE_URL, tests).
	BaseURL string
}

// New selects the adapter by cfg.Provider: "deepseek" -> DeepSeek,
// "opencode" -> OpenCode gateway, "gemini" -> Gemini, anything else
// (including "noop") -> Noop.
func New(cfg config.LLMConfig) Client {
	opts := Config{BaseURL: cfg.BaseURL}
	switch strings.ToLower(strings.TrimSpace(cfg.Provider)) {
	case "deepseek":
		return NewDeepSeek(cfg, opts)
	case "opencode":
		return NewOpenCode(cfg, opts)
	case "gemini":
		return NewGemini(cfg, opts)
	default:
		return NewNoop(cfg)
	}
}

// Noop is the safe stub used when no provider is configured.
type Noop struct{ cfg config.LLMConfig }

// NewNoop returns the noop client.
func NewNoop(cfg config.LLMConfig) *Noop { return &Noop{cfg: cfg} }

// Complete always fails with an unavailable error.
func (n *Noop) Complete(ctx context.Context, req Request) (Response, error) {
	return Response{}, errs.Unavailable("llm not configured")
}

func (n *Noop) timeoutCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return llmTimeoutCtx(ctx, n.cfg.Timeout)
}

// llmTimeoutCtx derives a per-call timeout context when timeout > 0.
func llmTimeoutCtx(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout > 0 {
		return context.WithTimeout(ctx, timeout)
	}
	return ctx, func() {}
}

// doPostJSON sends payload as JSON to url with headers and unmarshals the
// JSON response into dst. Non-2xx, transport and parse failures are mapped
// to sanitized errs kinds; provider body text never reaches the error.
func doPostJSON(ctx context.Context, client *http.Client, url string, headers map[string]string, payload any, dst any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("%w: %w", errs.Internal("llm request encoding failed"), err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %w", errs.Internal("llm request creation failed"), err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w: %w", errs.Timeout("llm provider request timed out"), err)
		}
		return fmt.Errorf("%w: %w", errs.Unavailable("llm provider unavailable"), err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return errs.Unavailable("llm provider unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w: %w", errs.Timeout("llm provider request timed out"), err)
		}
		return fmt.Errorf("%w: %w", errs.Unavailable("llm provider unavailable"), err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("%w: %w", errs.Internal("llm provider returned an invalid response"), err)
	}
	return nil
}

func schemaOrDefault(schema json.RawMessage) json.RawMessage {
	if len(schema) == 0 {
		return json.RawMessage(`{"type":"object","additionalProperties":false}`)
	}
	return schema
}

func argsOrEmpty(args json.RawMessage) json.RawMessage {
	if len(args) == 0 {
		return json.RawMessage(`{}`)
	}
	return args
}

func providerModel(provider, model, fallback string) (string, string) {
	if model == "" {
		model = fallback
	}
	return provider, model
}
