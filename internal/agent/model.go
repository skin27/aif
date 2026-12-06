// Package agent is the assistant of the Factory: a conversation with a model
// that can look at everything through tools, write drafts, and propose
// changes to what runs, which a human approves or rejects. The loop runs in
// the Factory; the model is behind Model, so that the provider is one
// package (internal/agent/claude) and everything else is tested with a
// scripted model (internal/agent/agenttest).
package agent

import (
	"context"
	"encoding/json"
)

// Model is a language model the assistant runs on: one streaming call per
// step of a turn.
type Model interface {
	// Stream sends the conversation and returns the model's next message.
	// onText receives its text as it is generated. A refusal is a Response
	// with StopReason StopRefusal, not an error.
	Stream(ctx context.Context, req Request, onText func(text string)) (Response, error)
}

// Status says whether the model can answer.
type Status struct {
	Available bool
	Model     string
	Reason    string // when not available: why, and what to do. Plain text
}

// Checker finds out whether the model can answer without spending tokens.
type Checker interface {
	Status(ctx context.Context) Status
}

// Request is one call of a model: a system prompt that never changes, the
// tools, sorted by name, and the conversation.
type Request struct {
	System   string
	Tools    []ToolSpec
	Messages []Message
}

// ToolSpec is a tool as the model sees it.
type ToolSpec struct {
	Name        string
	Description string
	// Schema is the JSON schema of its input: an object with
	// additionalProperties false.
	Schema json.RawMessage
}

// The roles of a Message.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
)

// Message is one message of the conversation as the model's API sees it.
type Message struct {
	Role    string  `json:"role"`
	Content []Block `json:"content"`
}

// The types of a Block.
const (
	BlockText       = "text"
	BlockToolUse    = "tool_use"
	BlockToolResult = "tool_result"
	// BlockThinking is a thinking block of the model, which must go back
	// exactly as it came.
	BlockThinking = "thinking"
	// BlockOther is any other block of the model, which goes back as it
	// came.
	BlockOther = "other"
)

// Block is one content block. A block the model produced carries Raw, its
// exact form in the provider's API, which is what is sent back; the typed
// fields are what the loop reads of it. A block the Factory makes (the
// user's text, a tool result) has no Raw: the provider renders it from the
// typed fields, always the same way.
type Block struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`

	// A tool use.
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// Input is a JSON value, {} when what streamed is not one.
	Input json.RawMessage `json:"input,omitempty"`
	// BadInput is the input as it streamed when it is not one whole JSON
	// value (cut off or malformed); empty when it is.
	BadInput string `json:"badInput,omitempty"`

	// A tool result.
	ToolUseID string `json:"toolUseId,omitempty"`
	IsError   bool   `json:"isError,omitempty"`
	Content   string `json:"content,omitempty"`

	Raw json.RawMessage `json:"raw,omitempty"`
}

// The stop reasons of a Response, as the provider says them.
const (
	StopEndTurn   = "end_turn"
	StopToolUse   = "tool_use"
	StopMaxTokens = "max_tokens"
	StopRefusal   = "refusal"
)

// Response is a message of the model.
type Response struct {
	// Content is what goes into the conversation, as it must be sent back.
	Content    []Block
	StopReason string
	Usage      Usage
}

// Usage is what one call used. Input counts every input token, cached or
// not.
type Usage struct {
	Input  int64
	Output int64
}

// ModelError is a call of the model that failed. Message is one line for
// people, without anything secret.
type ModelError struct {
	Message string
	// Unavailable says that the model cannot be used now (credentials,
	// network): the cached status is out of date.
	Unavailable bool
}

func (e *ModelError) Error() string { return e.Message }
