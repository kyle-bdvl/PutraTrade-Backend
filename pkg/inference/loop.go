package inference

import (
	"context"
	"fmt"
	"strings"
)

// ChatCompleter is the surface RunToolLoop needs from a Client.
type ChatCompleter interface {
	ChatCompletion(ctx context.Context, req ChatCompletionRequest) (*ChatCompletionResponse, error)
}

// ToolExecutor runs one model-requested tool call and returns the tool
// message content. A returned error is surfaced to the model as a sanitized
// {"error": ...} tool result so it can recover; raw error text never reaches
// it.
type ToolExecutor func(ctx context.Context, call ToolCall) (string, error)

// DefaultMaxToolIterations bounds the tool loop when the caller passes a
// non-positive cap.
const DefaultMaxToolIterations = 6

// RunToolLoop runs the Chat Completions tool-calling loop: call the model
// with tools, append any assistant tool-call message unchanged, execute each
// call, and append one tool message per call with the matching tool_call_id.
// It stops when the model replies without tool calls, or after maxIterations
// model calls (in which case the transcript still ends with the last tool
// results, so the caller can make a final response_format call). The
// returned transcript includes the assistant messages; the final response is
// the last model reply (which may still carry tool calls if the cap hit).
func RunToolLoop(ctx context.Context, client ChatCompleter, model string, messages []Message, tools []ToolDef, exec ToolExecutor, maxIterations int) ([]Message, *ChatCompletionResponse, error) {
	if client == nil {
		return nil, nil, fmt.Errorf("inference: client is required")
	}
	if maxIterations <= 0 {
		maxIterations = DefaultMaxToolIterations
	}
	transcript := append([]Message(nil), messages...)
	var last *ChatCompletionResponse
	for i := 0; i < maxIterations; i++ {
		resp, err := client.ChatCompletion(ctx, ChatCompletionRequest{
			Model:    model,
			Messages: transcript,
			Tools:    tools,
		})
		if err != nil {
			return transcript, last, fmt.Errorf("inference tool loop: %w", err)
		}
		last = resp
		if len(resp.Choices) == 0 {
			return transcript, last, fmt.Errorf("inference tool loop: provider returned no choices")
		}
		msg := resp.Choices[0].Message
		transcript = append(transcript, msg)
		if len(msg.ToolCalls) == 0 {
			return transcript, last, nil
		}
		if exec == nil {
			return transcript, last, fmt.Errorf("inference tool loop: model requested tools but no executor is configured")
		}
		for _, call := range msg.ToolCalls {
			content, err := exec(ctx, call)
			if err != nil {
				content = `{"error":"tool execution failed"}`
			}
			transcript = append(transcript, Message{
				Role:       "tool",
				ToolCallID: call.ID,
				Content:    content,
			})
		}
	}
	return transcript, last, nil
}

// ToolCallName is a small accessor used by executors/logging.
func ToolCallName(call ToolCall) string { return strings.TrimSpace(call.Function.Name) }
