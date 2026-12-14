package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"putra-trade/internal/config"
	"putra-trade/internal/errs"
)

func TestDeepSeekToolCallParse(t *testing.T) {
	var got deepSeekRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"deepseek-chat","choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_prediction","arguments":"{\"prediction_id\":\"abc\"}"}}]}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer srv.Close()

	c := NewDeepSeek(config.LLMConfig{Provider: "deepseek", APIKey: "test-key"}, Config{BaseURL: srv.URL})
	resp, err := c.Complete(context.Background(), Request{
		SystemPrompt: "sys",
		Messages:     []Message{{Role: "user", Content: "hi"}},
		Tools:        []ToolSpec{{Name: "get_prediction", Description: "d", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		MaxTokens:    100,
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "get_prediction" || resp.ToolCalls[0].ID != "call_1" {
		t.Fatalf("toolcalls = %+v", resp.ToolCalls)
	}
	if string(resp.ToolCalls[0].Arguments) != `{"prediction_id":"abc"}` {
		t.Fatalf("args = %s", resp.ToolCalls[0].Arguments)
	}
	if resp.Usage.InputTokens != 10 || resp.Usage.OutputTokens != 5 || resp.Model != "deepseek-chat" || resp.Provider != "deepseek" {
		t.Fatalf("resp = %+v", resp)
	}
	if len(got.Messages) != 2 || got.Messages[0].Role != "system" || got.ToolChoice != "auto" || len(got.Tools) != 1 {
		t.Fatalf("request = %+v", got)
	}
}

func TestOpenCodeToolCallParse(t *testing.T) {
	var got deepSeekRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("auth = %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("User-Agent") != "putratrade/1.0" {
			t.Errorf("user-agent = %q", r.Header.Get("User-Agent"))
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"model":"deepseek-v4.1-flash-free","choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_prediction","arguments":"{\"prediction_id\":\"abc\"}"}}]}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
	}))
	defer srv.Close()

	// No Model set: the OpenCode default (deepseek-v4.1-flash-free) applies.
	c := NewOpenCode(config.LLMConfig{Provider: "opencode", APIKey: "test-key"}, Config{BaseURL: srv.URL})
	resp, err := c.Complete(context.Background(), Request{
		SystemPrompt: "sys",
		Messages:     []Message{{Role: "user", Content: "hi"}},
		Tools:        []ToolSpec{{Name: "get_prediction", Description: "d", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		MaxTokens:    100,
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if got.Model != "deepseek-v4.1-flash-free" {
		t.Fatalf("request model = %q, want deepseek-v4.1-flash-free", got.Model)
	}
	if len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "get_prediction" {
		t.Fatalf("toolcalls = %+v", resp.ToolCalls)
	}
	if resp.Provider != "opencode" || resp.Model != "deepseek-v4.1-flash-free" {
		t.Fatalf("resp = %+v", resp)
	}
	if resp.Usage.InputTokens != 10 || resp.Usage.OutputTokens != 5 {
		t.Fatalf("usage = %+v", resp.Usage)
	}
}

func TestGeminiFunctionCallParse(t *testing.T) {
	var got geminiRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/v1beta/models/gemini-4-hydrogen:generateContent") {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("x-goog-api-key") != "gkey" {
			t.Errorf("api key header = %q", r.Header.Get("x-goog-api-key"))
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"checking"},{"functionCall":{"name":"get_news","args":{"ticker":"1155.KL"}},"thoughtSignature":"sig_abc"}]}}],"usageMetadata":{"promptTokenCount":7,"candidatesTokenCount":3}}`)
	}))
	defer srv.Close()

	c := NewGemini(config.LLMConfig{Provider: "gemini", APIKey: "gkey"}, Config{BaseURL: srv.URL})
	resp, err := c.Complete(context.Background(), Request{
		SystemPrompt: "sys",
		Messages: []Message{
			{Role: "user", Content: "hi"},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Name: "get_news", Arguments: json.RawMessage(`{"ticker":"1155.KL"}`), ThoughtSignature: "sig_prev"}}},
			{Role: "tool", ToolCallID: "c1", Content: `{"evidence":[]}`},
		},
		Tools: []ToolSpec{{Name: "get_news", Description: "d", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if resp.Text != "checking" || len(resp.ToolCalls) != 1 || resp.ToolCalls[0].Name != "get_news" {
		t.Fatalf("resp = %+v calls=%+v", resp, resp.ToolCalls)
	}
	if !json.Valid(resp.ToolCalls[0].Arguments) || resp.ToolCalls[0].ID == "" || resp.ToolCalls[0].ThoughtSignature != "sig_abc" {
		t.Fatalf("args/id/sig = %s %q %q", resp.ToolCalls[0].Arguments, resp.ToolCalls[0].ID, resp.ToolCalls[0].ThoughtSignature)
	}
	if len(got.Contents) < 2 || len(got.Contents[1].Parts) == 0 || got.Contents[1].Parts[0].ThoughtSignature != "sig_prev" {
		t.Fatalf("echoed thoughtSignature = %+v", got.Contents)
	}
	if resp.Usage.InputTokens != 7 || resp.Usage.OutputTokens != 3 {
		t.Fatalf("usage = %+v", resp.Usage)
	}
	if got.SystemInstruction == nil || len(got.Contents) != 3 || got.Contents[2].Role != "user" {
		t.Fatalf("request contents = %+v", got.Contents)
	}
	if len(got.Tools) != 1 || len(got.Tools[0].FunctionDeclarations) != 1 {
		t.Fatalf("tools = %+v", got.Tools)
	}
}

func TestErrorStatusSanitized(t *testing.T) {
	const sentinel = "SENTINEL_SECRET_PROVIDER_BODY"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, sentinel)
	}))
	defer srv.Close()

	for name, c := range map[string]Client{
		"deepseek": NewDeepSeek(config.LLMConfig{Provider: "deepseek"}, Config{BaseURL: srv.URL}),
		"opencode": NewOpenCode(config.LLMConfig{Provider: "opencode"}, Config{BaseURL: srv.URL}),
		"gemini":   NewGemini(config.LLMConfig{Provider: "gemini"}, Config{BaseURL: srv.URL}),
	} {
		_, err := c.Complete(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hi"}}})
		if err == nil {
			t.Fatalf("%s: expected error", name)
		}
		if strings.Contains(err.Error(), sentinel) {
			t.Fatalf("%s: error leaked provider body: %v", name, err)
		}
		if classified, ok := errs.Classified(err); !ok || classified.Kind != errs.KindUnavailable {
			t.Fatalf("%s: kind = %v want unavailable", name, err)
		}
	}
}

func TestNoopUnavailable(t *testing.T) {
	_, err := NewNoop(config.LLMConfig{}).Complete(context.Background(), Request{})
	if classified, ok := errs.Classified(err); !ok || classified.Kind != errs.KindUnavailable {
		t.Fatalf("kind = %v want unavailable", err)
	}
	if !strings.Contains(err.Error(), "llm not configured") {
		t.Fatalf("msg = %v", err)
	}
}

func TestNewSwitch(t *testing.T) {
	if _, ok := New(config.LLMConfig{Provider: "deepseek"}).(*DeepSeek); !ok {
		t.Fatal("deepseek switch")
	}
	if _, ok := New(config.LLMConfig{Provider: "gemini"}).(*Gemini); !ok {
		t.Fatal("gemini switch")
	}
	if _, ok := New(config.LLMConfig{Provider: "opencode"}).(*DeepSeek); !ok {
		t.Fatal("opencode switch")
	}
	if _, ok := New(config.LLMConfig{Provider: "OpenCode"}).(*DeepSeek); !ok {
		t.Fatal("opencode switch is case-insensitive")
	}
	if _, ok := New(config.LLMConfig{Provider: "noop"}).(*Noop); !ok {
		t.Fatal("noop switch")
	}
	if _, ok := New(config.LLMConfig{Provider: "unknown"}).(*Noop); !ok {
		t.Fatal("unknown defaults to noop")
	}
}

func TestGeminiStripsAdditionalPropertiesAndCoalescesToolResponses(t *testing.T) {
	cleaned := geminiSchema(json.RawMessage(`{"type":"object","properties":{"ticker":{"type":"string"}},"required":["ticker"],"additionalProperties":false}`))
	if strings.Contains(string(cleaned), "additionalProperties") {
		t.Fatalf("geminiSchema kept additionalProperties: %s", cleaned)
	}

	contents := translateGeminiMessages(Request{
		Messages: []Message{
			{Role: "user", Content: "check both"},
			{Role: "assistant", ToolCalls: []ToolCall{
				{ID: "c1", Name: "get_news", Arguments: json.RawMessage(`{"ticker":"1155.KL"}`)},
				{ID: "c2", Name: "get_instrument", Arguments: json.RawMessage(`{"ticker":"1155.KL"}`)},
			}},
			{Role: "tool", ToolCallID: "c1", Content: `{"articles":[]}`},
			{Role: "tool", ToolCallID: "c2", Content: `{"ticker":"1155.KL"}`},
		},
	})
	if len(contents) != 3 {
		t.Fatalf("contents len = %d, want 3 (user, model, coalesced tool responses): %+v", len(contents), contents)
	}
	if contents[2].Role != "user" || len(contents[2].Parts) != 2 {
		t.Fatalf("coalesced tool turn = %+v, want role=user with 2 functionResponse parts", contents[2])
	}
}
