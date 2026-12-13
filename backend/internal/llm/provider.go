// Package llm defines the provider-agnostic LLM contract. No SDK type leaks out,
// so providers and test fakes are just Provider implementations.
package llm

import (
	"context"
	"encoding/json"
)

// Role identifies the author of a Message, matching the OpenAI chat roles.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is one turn of a conversation. ToolCallID links a RoleTool message to
// the call it answers; ToolCalls holds an assistant's tool requests for replay.
type Message struct {
	Role       Role
	Content    string
	ToolCallID string
	ToolCalls  []ToolCall
}

// Request is a single generation request. Model and MaxTokens fall back to the
// provider's configured defaults when zero.
type Request struct {
	Model     string
	System    string
	Messages  []Message
	MaxTokens int
}

// ToolDef describes a tool the model may call. Parameters is a JSON Schema
// object describing the tool's arguments.
type ToolDef struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

// ToolCall is the model's request to invoke a tool. Arguments is raw model JSON,
// not guaranteed to match the schema: validate before executing.
type ToolCall struct {
	ID        string
	Name      string
	Arguments json.RawMessage
}

// Response is the result of a generation. Text and ToolCalls are mutually
// exclusive in practice: the model either answers or asks for tools.
type Response struct {
	Text         string
	ToolCalls    []ToolCall
	InputTokens  int
	OutputTokens int
}

// Schema names a structured-output contract. Definition is sent in OpenAI strict
// mode: every property must be in "required" and every object must set
// "additionalProperties": false, or the request is rejected.
type Schema struct {
	// Name: letters, digits, underscores and dashes only.
	Name string
	// Description tells the model what the shape is for.
	Description string
	// Definition is the JSON Schema object itself.
	Definition json.RawMessage
}

// Provider is the interface every LLM backend implements.
type Provider interface {
	Generate(ctx context.Context, req Request) (Response, error)
	// GenerateWithTools produces either a text completion or a set of tool
	// calls, given the tools the model is allowed to use.
	GenerateWithTools(ctx context.Context, req Request, tools []ToolDef) (Response, error)
	// GenerateStructured produces a completion constrained to schema. Callers
	// still decode defensively: conformance is only as strict as the provider.
	GenerateStructured(ctx context.Context, req Request, schema Schema) (Response, error)
	// Embed returns one embedding vector per input text, in input order.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}
