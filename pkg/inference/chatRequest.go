package inference

import "encoding/json"

type ChatCompletionRequest struct {
	Model          string          `json:"model"`
	Messages       []Message       `json:"messages"`
	Tools          []ToolDef       `json:"tools,omitempty"`
	ToolChoice     string          `json:"tool_choice,omitempty"`
	ResponseFormat *ResponseFormat `json:"response_format,omitempty"`
}

// Message is one chat turn in the Chat Completions format. ToolCalls is set
// on assistant turns that request tools; ToolCallID is set on tool turns
// answering a call.
//
// Raw holds the exact JSON this message was unmarshaled from, when it came
// from a provider response. MarshalJSON re-emits it verbatim so
// provider-specific fields we don't model (e.g. Gemini's thought_signature
// on tool-call turns, which must be echoed back unchanged) survive the
// assistant-message replay in the tool loop. Messages constructed locally
// have no Raw and marshal from their fields.
type Message struct {
	Role       string          `json:"role"`
	Content    string          `json:"content,omitempty"`
	ToolCalls  []ToolCall      `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Name       string          `json:"name,omitempty"`
	Raw        json.RawMessage `json:"-"`
}

// MarshalJSON re-emits the original provider JSON when present.
func (m Message) MarshalJSON() ([]byte, error) {
	if len(m.Raw) > 0 {
		return m.Raw, nil
	}
	type Alias Message
	return json.Marshal((*Alias)(&m))
}

// UnmarshalJSON captures the raw object alongside the decoded fields.
func (m *Message) UnmarshalJSON(data []byte) error {
	type Alias Message
	var a Alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*m = Message(a)
	m.Raw = append(json.RawMessage(nil), data...)
	return nil
}

// ToolCall is one model-requested tool invocation. Arguments is raw JSON
// text, per the Chat Completions format. Raw works like Message.Raw:
// provider tool calls round-trip byte-for-byte, preserving fields such as
// Gemini's thought_signature wherever the compat layer places them.
type ToolCall struct {
	ID       string          `json:"id"`
	Type     string          `json:"type,omitempty"`
	Function FunctionCall    `json:"function"`
	Raw      json.RawMessage `json:"-"`
}

// MarshalJSON re-emits the original provider JSON when present.
func (c ToolCall) MarshalJSON() ([]byte, error) {
	if len(c.Raw) > 0 {
		return c.Raw, nil
	}
	type Alias ToolCall
	return json.Marshal((*Alias)(&c))
}

// UnmarshalJSON captures the raw object alongside the decoded fields.
func (c *ToolCall) UnmarshalJSON(data []byte) error {
	type Alias ToolCall
	var a Alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*c = ToolCall(a)
	c.Raw = append(json.RawMessage(nil), data...)
	return nil
}

// FunctionCall carries the invoked function name and its JSON arguments.
type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolDef describes one tool offered to the model.
type ToolDef struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction is the function schema inside a ToolDef.
type ToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

type ResponseFormat struct {
	Type       string     `json:"type"`
	JSONSchema JSONSchema `json:"json_schema"`
}

type JSONSchema struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict"`
	Schema JSONSchemaBody `json:"schema"`
}

// JSONSchemaBody is the root schema object. Nested properties/objects use
// SchemaProperty, which has the same shape so schemas can recurse.
type JSONSchemaBody struct {
	Type                 string                    `json:"type"`
	Properties           map[string]SchemaProperty `json:"properties"`
	Required             []string                  `json:"required,omitempty"`
	AdditionalProperties bool                      `json:"additionalProperties"`
}

// SchemaProperty is one (possibly nested) JSON-schema property definition.
type SchemaProperty struct {
	Type                 string                    `json:"type,omitempty"`
	Description          string                    `json:"description,omitempty"`
	Enum                 []string                  `json:"enum,omitempty"`
	Items                *SchemaProperty           `json:"items,omitempty"`
	Properties           map[string]SchemaProperty `json:"properties,omitempty"`
	Required             []string                  `json:"required,omitempty"`
	AdditionalProperties *bool                     `json:"additionalProperties,omitempty"`
}

// BoolPtr returns a pointer to v (for SchemaProperty.AdditionalProperties).
func BoolPtr(v bool) *bool { return &v }
