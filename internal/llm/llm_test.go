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

func TestGeminiFunctionCallParse(t *testing.T) {
	var got geminiRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/v1beta/models/gemini-2.0-flash:generateContent") {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("x-goog-api-key") != "gkey" {
			t.Errorf("api key header = %q", r.Header.Get("x-goog-api-key"))
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"checking"},{"functionCall":{"name":"get_news","args":{"ticker":"1155.KL"}}}]}}],"usageMetadata":{"promptTokenCount":7,"candidatesTokenCount":3}}`)
	}))
	defer srv.Close()

	c := NewGemini(config.LLMConfig{Provider: "gemini", APIKey: "gkey"}, Config{BaseURL: srv.URL})
	resp, err := c.Complete(context.Background(), Request{
		SystemPrompt: "sys",
		Messages: []Message{
			{Role: "user", Content: "hi"},
			{Role: "assistant", ToolCalls: []ToolCall{{ID: "c1", Name: "get_news", Arguments: json.RawMessage(`{"ticker":"1155.KL"}`)}}},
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
	if !json.Valid(resp.ToolCalls[0].Arguments) || resp.ToolCalls[0].ID == "" {
		t.Fatalf("args/id = %s %q", resp.ToolCalls[0].Arguments, resp.ToolCalls[0].ID)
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
	if _, ok := New(config.LLMConfig{Provider: "noop"}).(*Noop); !ok {
		t.Fatal("noop switch")
	}
	if _, ok := New(config.LLMConfig{Provider: "unknown"}).(*Noop); !ok {
		t.Fatal("unknown defaults to noop")
	}
}
