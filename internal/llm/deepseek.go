package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"putra-trade/internal/config"
)

const (
	defaultDeepSeekBaseURL = "https://api.deepseek.com"
	defaultDeepSeekModel   = "deepseek-chat"
)

// DeepSeek is an OpenAI-compatible chat-completions adapter.
type DeepSeek struct {
	cfg        config.LLMConfig
	baseURL    string
	httpClient *http.Client
	model      string
}

// DeepSeekOption configures a DeepSeek adapter.
type DeepSeekOption func(*DeepSeek)

// WithDeepSeekBaseURL overrides the API base URL (tests).
func WithDeepSeekBaseURL(baseURL string) DeepSeekOption {
	return func(d *DeepSeek) {
		if strings.TrimSpace(baseURL) != "" {
			d.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
		}
	}
}

// WithDeepSeekHTTPClient overrides the HTTP client (tests).
func WithDeepSeekHTTPClient(client *http.Client) DeepSeekOption {
	return func(d *DeepSeek) {
		if client != nil {
			d.httpClient = client
		}
	}
}

// NewDeepSeek returns a DeepSeek adapter. Options are also usable via the
// generic WithBaseURL/WithHTTPClient aliases below.
func NewDeepSeek(cfg config.LLMConfig, opts ...DeepSeekOption) *DeepSeek {
	model := cfg.Model
	if model == "" {
		model = defaultDeepSeekModel
	}
	d := &DeepSeek{cfg: cfg, baseURL: defaultDeepSeekBaseURL, httpClient: http.DefaultClient, model: model}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

// WithBaseURL is an alias for WithDeepSeekBaseURL.
func WithBaseURL(baseURL string) DeepSeekOption { return WithDeepSeekBaseURL(baseURL) }

// WithHTTPClient is an alias for WithDeepSeekHTTPClient.
func WithHTTPClient(client *http.Client) DeepSeekOption { return WithDeepSeekHTTPClient(client) }

type deepSeekFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type deepSeekToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function deepSeekFunction `json:"function"`
}

type deepSeekMessage struct {
	Role       string             `json:"role"`
	Content    string             `json:"content,omitempty"`
	ToolCalls  []deepSeekToolCall `json:"tool_calls,omitempty"`
	ToolCallID string             `json:"tool_call_id,omitempty"`
	Name       string             `json:"name,omitempty"`
}

type deepSeekTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type deepSeekRequest struct {
	Model       string            `json:"model"`
	Messages    []deepSeekMessage `json:"messages"`
	Tools       []deepSeekTool    `json:"tools,omitempty"`
	ToolChoice  string            `json:"tool_choice,omitempty"`
	MaxTokens   int               `json:"max_tokens,omitempty"`
	Temperature float64           `json:"temperature,omitempty"`
}

type deepSeekResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message deepSeekMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// Complete runs one chat completion against {base}/chat/completions.
func (d *DeepSeek) Complete(ctx context.Context, req Request) (Response, error) {
	ctx, cancel := llmTimeoutCtx(ctx, d.cfg.Timeout)
	defer cancel()

	payload := deepSeekRequest{
		Model:     d.model,
		Messages:  translateDeepSeekMessages(req),
		MaxTokens: req.MaxTokens,
	}
	if req.Temperature != 0 {
		payload.Temperature = req.Temperature
	}
	if len(req.Tools) > 0 {
		payload.ToolChoice = "auto"
		for _, t := range req.Tools {
			var tool deepSeekTool
			tool.Type = "function"
			tool.Function.Name = t.Name
			tool.Function.Description = t.Description
			tool.Function.Parameters = schemaOrDefault(t.InputSchema)
			payload.Tools = append(payload.Tools, tool)
		}
	}

	headers := map[string]string{}
	if d.cfg.APIKey != "" {
		headers["Authorization"] = "Bearer " + d.cfg.APIKey
	}
	var out deepSeekResponse
	if err := doPostJSON(ctx, d.httpClient, d.baseURL+"/chat/completions", headers, payload, &out); err != nil {
		return Response{}, err
	}
	provider, model := providerModel("deepseek", out.Model, d.model)
	resp := Response{
		Provider: provider,
		Model:    model,
		Usage:    Usage{InputTokens: out.Usage.PromptTokens, OutputTokens: out.Usage.CompletionTokens},
	}
	if len(out.Choices) > 0 {
		m := out.Choices[0].Message
		resp.Text = m.Content
		for _, tc := range m.ToolCalls {
			resp.ToolCalls = append(resp.ToolCalls, ToolCall{
				ID:        tc.ID,
				Name:      tc.Function.Name,
				Arguments: toolArgs(tc.Function.Arguments),
			})
		}
	}
	if resp.ToolCalls == nil {
		resp.ToolCalls = []ToolCall{}
	}
	return resp, nil
}

func translateDeepSeekMessages(req Request) []deepSeekMessage {
	msgs := []deepSeekMessage{}
	if req.SystemPrompt != "" {
		msgs = append(msgs, deepSeekMessage{Role: "system", Content: req.SystemPrompt})
	}
	for _, m := range req.Messages {
		role := m.Role
		if role == "" {
			role = "user"
		}
		out := deepSeekMessage{Role: role, Content: m.Content}
		if role == "tool" {
			out.ToolCallID = m.ToolCallID
		}
		for _, tc := range m.ToolCalls {
			args := string(argsOrEmpty(tc.Arguments))
			out.ToolCalls = append(out.ToolCalls, deepSeekToolCall{
				ID:       tc.ID,
				Type:     "function",
				Function: deepSeekFunction{Name: tc.Name, Arguments: args},
			})
		}
		msgs = append(msgs, out)
	}
	return msgs
}

// toolArgs converts a provider arguments string into raw JSON, defaulting
// to an empty object for empty/invalid input.
func toolArgs(args string) json.RawMessage {
	if strings.TrimSpace(args) == "" {
		return json.RawMessage(`{}`)
	}
	if json.Valid([]byte(args)) {
		return json.RawMessage(args)
	}
	return json.RawMessage(`{}`)
}
