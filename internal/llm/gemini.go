package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"putra-trade/internal/config"
)

const (
	defaultGeminiBaseURL = "https://generativelanguage.googleapis.com"
	defaultGeminiModel   = "gemini-2.0-flash"
)

// Gemini is a generateContent adapter.
type Gemini struct {
	cfg        config.LLMConfig
	baseURL    string
	httpClient *http.Client
	model      string
}

// GeminiOption configures a Gemini adapter.
type GeminiOption func(*Gemini)

// WithGeminiBaseURL overrides the API base URL (tests).
func WithGeminiBaseURL(baseURL string) GeminiOption {
	return func(g *Gemini) {
		if strings.TrimSpace(baseURL) != "" {
			g.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
		}
	}
}

// WithGeminiHTTPClient overrides the HTTP client (tests).
func WithGeminiHTTPClient(client *http.Client) GeminiOption {
	return func(g *Gemini) {
		if client != nil {
			g.httpClient = client
		}
	}
}

// NewGemini returns a Gemini adapter.
func NewGemini(cfg config.LLMConfig, opts ...GeminiOption) *Gemini {
	model := cfg.Model
	if model == "" {
		model = defaultGeminiModel
	}
	g := &Gemini{cfg: cfg, baseURL: defaultGeminiBaseURL, httpClient: http.DefaultClient, model: model}
	for _, opt := range opts {
		opt(g)
	}
	return g
}

type geminiPart struct {
	Text             string              `json:"text,omitempty"`
	FunctionCall     *geminiFunctionCall `json:"functionCall,omitempty"`
	FunctionResponse *geminiFuncResponse `json:"functionResponse,omitempty"`
}

type geminiFunctionCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
	ID   string          `json:"id,omitempty"`
}

type geminiFuncResponse struct {
	Name     string          `json:"name"`
	ID       string          `json:"id,omitempty"`
	Response json.RawMessage `json:"response"`
}

type geminiContent struct {
	Role  string       `json:"role"`
	Parts []geminiPart `json:"parts"`
}

type geminiToolDecl struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type geminiGenerationConfig struct {
	MaxOutputTokens int     `json:"maxOutputTokens,omitempty"`
	Temperature     float64 `json:"temperature,omitempty"`
}

type geminiRequest struct {
	SystemInstruction *geminiContent          `json:"systemInstruction,omitempty"`
	Contents          []geminiContent         `json:"contents"`
	Tools             []geminiTools           `json:"tools,omitempty"`
	GenerationConfig  *geminiGenerationConfig `json:"generationConfig,omitempty"`
}

type geminiTools struct {
	FunctionDeclarations []geminiToolDecl `json:"functionDeclarations"`
}

type geminiResponse struct {
	ModelVersion string `json:"modelVersion"`
	Candidates   []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
}

// Complete runs one generateContent call.
func (g *Gemini) Complete(ctx context.Context, req Request) (Response, error) {
	ctx, cancel := llmTimeoutCtx(ctx, g.cfg.Timeout)
	defer cancel()

	payload := geminiRequest{Contents: translateGeminiMessages(req)}
	if req.SystemPrompt != "" {
		payload.SystemInstruction = &geminiContent{Role: "user", Parts: []geminiPart{{Text: req.SystemPrompt}}}
	}
	if len(req.Tools) > 0 {
		decls := make([]geminiToolDecl, 0, len(req.Tools))
		for _, t := range req.Tools {
			decls = append(decls, geminiToolDecl{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  schemaOrDefault(t.InputSchema),
			})
		}
		payload.Tools = []geminiTools{{FunctionDeclarations: decls}}
	}
	if req.MaxTokens > 0 || req.Temperature != 0 {
		payload.GenerationConfig = &geminiGenerationConfig{MaxOutputTokens: req.MaxTokens, Temperature: req.Temperature}
	}

	headers := map[string]string{}
	if g.cfg.APIKey != "" {
		headers["x-goog-api-key"] = g.cfg.APIKey
	}
	url := fmt.Sprintf("%s/v1beta/models/%s:generateContent", g.baseURL, g.model)
	var out geminiResponse
	if err := doPostJSON(ctx, g.httpClient, url, headers, payload, &out); err != nil {
		return Response{}, err
	}
	// The configured model is authoritative for persistence; the provider
	// may echo only a version suffix in modelVersion.
	_, model := providerModel("gemini", g.model, g.model)
	provider := "gemini"
	resp := Response{
		Provider: provider,
		Model:    model,
		Usage: Usage{
			InputTokens:  out.UsageMetadata.PromptTokenCount,
			OutputTokens: out.UsageMetadata.CandidatesTokenCount,
		},
		ToolCalls: []ToolCall{},
	}
	if len(out.Candidates) > 0 {
		callIdx := 0
		for _, part := range out.Candidates[0].Content.Parts {
			if part.Text != "" {
				resp.Text += part.Text
			}
			if part.FunctionCall != nil {
				fc := part.FunctionCall
				id := fc.ID
				if id == "" {
					id = fmt.Sprintf("%s_%d", fc.Name, callIdx)
				}
				callIdx++
				resp.ToolCalls = append(resp.ToolCalls, ToolCall{
					ID:        id,
					Name:      fc.Name,
					Arguments: argsOrEmpty(fc.Args),
				})
			}
		}
	}
	return resp, nil
}

func translateGeminiMessages(req Request) []geminiContent {
	// Map tool-call IDs back to tool names for functionResponse parts.
	names := map[string]string{}
	for _, m := range req.Messages {
		for _, tc := range m.ToolCalls {
			if tc.ID != "" {
				names[tc.ID] = tc.Name
			}
		}
	}
	contents := []geminiContent{}
	for _, m := range req.Messages {
		switch m.Role {
		case "tool":
			name := names[m.ToolCallID]
			content := geminiContent{
				Role: "user",
				Parts: []geminiPart{{
					FunctionResponse: &geminiFuncResponse{
						Name:     name,
						ID:       m.ToolCallID,
						Response: geminiToolResult(m.Content),
					},
				}},
			}
			contents = append(contents, content)
		case "assistant":
			c := geminiContent{Role: "model"}
			if m.Content != "" {
				c.Parts = append(c.Parts, geminiPart{Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				raw := argsOrEmpty(tc.Arguments)
				var args any
				if err := json.Unmarshal(raw, &args); err != nil {
					args = map[string]any{}
				}
				argBytes, _ := json.Marshal(args)
				c.Parts = append(c.Parts, geminiPart{
					FunctionCall: &geminiFunctionCall{Name: tc.Name, Args: argBytes, ID: tc.ID},
				})
			}
			if len(c.Parts) == 0 {
				c.Parts = []geminiPart{{Text: ""}}
			}
			contents = append(contents, c)
		default: // user and anything else
			contents = append(contents, geminiContent{
				Role:  "user",
				Parts: []geminiPart{{Text: m.Content}},
			})
		}
	}
	return contents
}

// geminiToolResult wraps a tool message's content as the functionResponse
// response object: parsed JSON when parseable (unwrapping a <tool_data>
// block first), otherwise {content: "..."}.
func geminiToolResult(content string) json.RawMessage {
	inner := content
	if i := strings.Index(inner, ">"); strings.HasPrefix(inner, "<tool_data") && i >= 0 {
		rest := inner[i+1:]
		if j := strings.LastIndex(rest, "</tool_data>"); j >= 0 {
			inner = rest[:j]
		}
	}
	var v any
	if err := json.Unmarshal([]byte(strings.TrimSpace(inner)), &v); err == nil {
		if raw, err := json.Marshal(v); err == nil {
			// functionResponse.response must be a JSON object.
			var obj map[string]any
			if err := json.Unmarshal(raw, &obj); err == nil {
				return raw
			}
			wrapped, _ := json.Marshal(map[string]any{"result": v})
			return wrapped
		}
	}
	raw, _ := json.Marshal(map[string]any{"content": content})
	return raw
}
