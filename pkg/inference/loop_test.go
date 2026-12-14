package inference

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type scriptedClient struct {
	responses []*ChatCompletionResponse
	requests  []ChatCompletionRequest
}

func (c *scriptedClient) ChatCompletion(_ context.Context, req ChatCompletionRequest) (*ChatCompletionResponse, error) {
	c.requests = append(c.requests, req)
	if len(c.responses) == 0 {
		return nil, errors.New("no scripted response")
	}
	resp := c.responses[0]
	c.responses = c.responses[1:]
	return resp, nil
}

func assistantMsg(toolCalls ...ToolCall) *ChatCompletionResponse {
	return &ChatCompletionResponse{Choices: []Choice{{
		Message:      Message{Role: "assistant", ToolCalls: toolCalls},
		FinishReason: "tool_calls",
	}}}
}

func textMsg(text string) *ChatCompletionResponse {
	return &ChatCompletionResponse{Choices: []Choice{{
		Message:      Message{Role: "assistant", Content: text},
		FinishReason: "stop",
	}}}
}

func TestRunToolLoopExecutesCallsAndAppendsToolMessages(t *testing.T) {
	call := ToolCall{ID: "call_1", Type: "function", Function: FunctionCall{
		Name: "get_stock_news", Arguments: `{"company":"Maybank","date":"2026-12-14"}`,
	}}
	client := &scriptedClient{responses: []*ChatCompletionResponse{assistantMsg(call), textMsg("done")}}

	var executed []ToolCall
	transcript, last, err := RunToolLoop(context.Background(), client, "test-model",
		[]Message{{Role: "user", Content: "news please"}},
		[]ToolDef{{Type: "function", Function: ToolFunction{Name: "get_stock_news"}}},
		func(_ context.Context, c ToolCall) (string, error) {
			executed = append(executed, c)
			return `{"count":1}`, nil
		}, 6)
	if err != nil {
		t.Fatalf("RunToolLoop: %v", err)
	}
	if len(executed) != 1 || executed[0].ID != "call_1" {
		t.Fatalf("executed = %+v, want call_1", executed)
	}
	// Transcript: user, assistant(tool_calls), tool, assistant(text).
	if len(transcript) != 4 {
		t.Fatalf("transcript len = %d, want 4: %+v", len(transcript), transcript)
	}
	if transcript[1].Role != "assistant" || len(transcript[1].ToolCalls) != 1 || transcript[1].ToolCalls[0].ID != "call_1" {
		t.Errorf("assistant message not appended unchanged: %+v", transcript[1])
	}
	if transcript[2].Role != "tool" || transcript[2].ToolCallID != "call_1" || transcript[2].Content != `{"count":1}` {
		t.Errorf("tool message = %+v", transcript[2])
	}
	if last == nil || last.Choices[0].Message.Content != "done" {
		t.Errorf("last = %+v", last)
	}
	// Second model call saw the tool result.
	if len(client.requests) != 2 || len(client.requests[1].Messages) != 3 {
		t.Errorf("second request messages = %+v", client.requests)
	}
}

func TestRunToolLoopExecutorErrorBecomesSanitizedToolContent(t *testing.T) {
	call := ToolCall{ID: "call_9", Type: "function", Function: FunctionCall{Name: "get_stock_news", Arguments: `{}`}}
	client := &scriptedClient{responses: []*ChatCompletionResponse{assistantMsg(call), textMsg("recovered")}}

	transcript, _, err := RunToolLoop(context.Background(), client, "m",
		[]Message{{Role: "user", Content: "x"}}, nil,
		func(_ context.Context, _ ToolCall) (string, error) {
			return "", errors.New("secret downstream detail")
		}, 6)
	if err != nil {
		t.Fatalf("RunToolLoop: %v", err)
	}
	if len(transcript) != 4 || transcript[2].Content != `{"error":"tool execution failed"}` {
		t.Fatalf("transcript = %+v", transcript)
	}
}

// Provider-specific fields on tool calls (e.g. Gemini's thought_signature,
// which must be echoed back unchanged or the next turn fails with a 400)
// must survive the loop's replay of the assistant message byte-for-byte.
func TestRunToolLoopPreservesProviderToolCallRaw(t *testing.T) {
	wire := []byte(`{"id":"call_1","type":"function","thought_signature":"sig-abc-123","function":{"name":"get_stock_news","arguments":"{}"}}`)
	var call ToolCall
	if err := json.Unmarshal(wire, &call); err != nil {
		t.Fatalf("unmarshal tool call: %v", err)
	}
	client := &scriptedClient{responses: []*ChatCompletionResponse{assistantMsg(call), textMsg("done")}}

	_, _, err := RunToolLoop(context.Background(), client, "m",
		[]Message{{Role: "user", Content: "x"}}, nil,
		func(_ context.Context, _ ToolCall) (string, error) { return "{}", nil }, 6)
	if err != nil {
		t.Fatalf("RunToolLoop: %v", err)
	}
	if len(client.requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(client.requests))
	}
	replayed, err := json.Marshal(client.requests[1])
	if err != nil {
		t.Fatalf("marshal second request: %v", err)
	}
	if !strings.Contains(string(replayed), `"thought_signature":"sig-abc-123"`) {
		t.Errorf("second request lost provider field:\n%s", replayed)
	}
}

func TestMessageRawRoundTrip(t *testing.T) {
	wire := []byte(`{"role":"assistant","content":null,"provider_extra":"keep-me","tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]}`)
	var msg Message
	if err := json.Unmarshal(wire, &msg); err != nil {
		t.Fatalf("unmarshal message: %v", err)
	}
	out, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal message: %v", err)
	}
	if string(out) != string(wire) {
		t.Errorf("round trip mismatch:\n got %s\nwant %s", out, wire)
	}
}

func TestRunToolLoopStopsAtIterationCap(t *testing.T) {
	call := ToolCall{ID: "c", Type: "function", Function: FunctionCall{Name: "t", Arguments: `{}`}}
	client := &scriptedClient{}
	for i := 0; i < 10; i++ {
		client.responses = append(client.responses, assistantMsg(call))
	}
	transcript, _, err := RunToolLoop(context.Background(), client, "m",
		[]Message{{Role: "user", Content: "x"}}, nil,
		func(_ context.Context, _ ToolCall) (string, error) { return "{}", nil }, 2)
	if err != nil {
		t.Fatalf("RunToolLoop: %v", err)
	}
	if len(client.requests) != 2 {
		t.Errorf("model calls = %d, want cap 2", len(client.requests))
	}
	if len(transcript) != 1+2*2 {
		t.Errorf("transcript len = %d, want user + 2*(assistant+tool)", len(transcript))
	}
}
