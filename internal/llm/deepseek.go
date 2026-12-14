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

	defaultOpenCodeBaseURL = "https://opencode.ai/inference/openai/v1"
	defaultOpenCodeModel   = "deepseek-v4.1-flash-free"
)

// DeepSeek is an OpenAI-compatible chat-completions adapter. It serves both
// the native DeepSeek API and OpenCode's gateway (see OpenCode below).
type DeepSeek struct {
	cfg        config.LLMConfig
	baseURL    string
	httpClient *http.Client
	model      string
	provider   string
}

// OpenCode is the DeepSeek adapter bound to OpenCode's OpenAI-compatible
// gateway defaults.
type OpenCode = DeepSeek

func newOpenAICompatible(cfg config.LLMConfig, opts Config, provider, defaultBaseURL, defaultModel string) *DeepSeek {
	model := cfg.Model
	if model == "" {
		model = defaultModel
	}
	d := &DeepSeek{cfg: cfg, baseURL: defaultBaseURL, httpClient: http.DefaultClient, model: model, provider: provider}
	if base := strings.TrimSpace(opts.BaseURL); base != "" {
		d.baseURL = strings.TrimRight(base, "/")
	}
	return d
}

// NewDeepSeek returns a DeepSeek adapter. A zero opts keeps the default API
// base URL.
func NewDeepSeek(cfg config.LLMConfig, opts Config) *DeepSeek {
	return newOpenAICompatible(cfg, opts, "deepseek", defaultDeepSeekBaseURL, defaultDeepSeekModel)
}

// NewOpenCode returns an adapter for OpenCode's gateway. Its default model
// is the free DeepSeek V4.1 Flash Free; note the gateway only serves free
// models to the OpenCode client itself — server-side callers need balance
// (paid models) or an OpenCode Go subscription (APP_LLM_BASE_URL
// https://opencode.ai/inference/go/openai/v1).
func NewOpenCode(cfg config.LLMConfig, opts Config) *OpenCode {
	return newOpenAICompatible(cfg, opts, "opencode", defaultOpenCodeBaseURL, defaultOpenCodeModel)
}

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
	if d.provider == "opencode" {
		// Identify as our own client rather than a generic HTTP library;
		// the gateway rejects some generic user agents outright.
		headers["User-Agent"] = "putratrade/1.0"
	}
	var out deepSeekResponse
	if err := doPostJSON(ctx, d.httpClient, d.baseURL+"/chat/completions", headers, payload, &out); err != nil {
		return Response{}, err
	}
	provider, model := providerModel(d.provider, out.Model, d.model)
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
