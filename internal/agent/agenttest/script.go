// Package agenttest is a scripted model for the assistant: each call answers
// the next step of a script, so that a conversation runs the same way every
// time, without the model's API. Tests use it, and so does the end-to-end
// demo of slice 3, through a binary built with the tag aifscripted only.
package agenttest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/skin27/aif/internal/agent"
)

// Step is one answer of the model.
type Step struct {
	// Text is streamed and becomes a text block, after the thinking block
	// and before the tool calls.
	Text string `json:"text,omitempty"`
	// Tools are the tool calls of the answer.
	Tools []ToolUse `json:"tools,omitempty"`
	// StopReason is the provider's: end_turn, tool_use, max_tokens or
	// refusal. Default tool_use when there are tools, else end_turn.
	StopReason string `json:"stopReason,omitempty"`
	// Usage is what the call used. Default 100 in, 20 out.
	Usage *agent.Usage `json:"usage,omitempty"`
	// Error makes the call fail with this message, after Text streamed.
	Error string `json:"error,omitempty"`

	// Wait, when set, is waited for before the answer is given.
	Wait <-chan struct{} `json:"-"`
	// Func, when set, makes the step from the request instead.
	Func func(req agent.Request) Step `json:"-"`
}

// ToolUse is one tool call of a step.
type ToolUse struct {
	ID    string `json:"id,omitempty"` // default toolu_<n>
	Name  string `json:"name"`
	Input any    `json:"input,omitempty"`
	// RawInput, when set, is the input exactly as it streamed, valid JSON
	// or not.
	RawInput string `json:"rawInput,omitempty"`
}

// Script is a Model that answers its steps in order.
type Script struct {
	mu       sync.Mutex
	steps    []Step
	requests []agent.Request
	next     int // counts tool calls, for their ids
}

var _ agent.Model = (*Script)(nil)

// New returns a Script of steps.
func New(steps ...Step) *Script { return &Script{steps: steps} }

// Load reads a script from a JSON file: {"steps": [Step, ...]}.
func Load(path string) (*Script, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file struct {
		Steps []Step `json:"steps"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return nil, fmt.Errorf("script %s: %w", path, err)
	}
	return New(file.Steps...), nil
}

// Add appends steps.
func (s *Script) Add(steps ...Step) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steps = append(s.steps, steps...)
}

// Requests returns the requests the script answered so far.
func (s *Script) Requests() []agent.Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agent.Request(nil), s.requests...)
}

// Left returns how many steps are not answered yet.
func (s *Script) Left() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.steps)
}

// ErrNoStep is the error of a call the script has no step for.
var ErrNoStep = errors.New("the script has no more steps")

// Stream implements agent.Model.
func (s *Script) Stream(ctx context.Context, req agent.Request, onText func(string)) (agent.Response, error) {
	s.mu.Lock()
	// The request is copied: its messages are the caller's.
	clone := req
	clone.Messages = append([]agent.Message(nil), req.Messages...)
	s.requests = append(s.requests, clone)
	if len(s.steps) == 0 {
		s.mu.Unlock()
		return agent.Response{}, &agent.ModelError{Message: ErrNoStep.Error()}
	}
	step := s.steps[0]
	s.steps = s.steps[1:]
	s.mu.Unlock()

	if step.Wait != nil {
		select {
		case <-step.Wait:
		case <-ctx.Done():
			return agent.Response{}, ctx.Err()
		}
	}
	if step.Func != nil {
		step = step.Func(req)
	}
	usage := agent.Usage{Input: 100, Output: 20}
	if step.Usage != nil {
		usage = *step.Usage
	}
	if step.Text != "" {
		// In two pieces, as a stream would give it.
		half := len(step.Text) / 2
		for half > 0 && half < len(step.Text) && step.Text[half]&0xC0 == 0x80 {
			half++
		}
		onText(step.Text[:half])
		onText(step.Text[half:])
	}
	if step.Error != "" {
		return agent.Response{Usage: usage}, &agent.ModelError{Message: step.Error}
	}
	s.mu.Lock()
	n := s.next
	s.next += len(step.Tools)
	s.mu.Unlock()

	sig := fmt.Sprintf("sig-%d", n)
	thinking, _ := json.Marshal(map[string]string{"type": "thinking", "thinking": "", "signature": sig})
	content := []agent.Block{{Type: agent.BlockThinking, Raw: thinking}}
	if step.Text != "" {
		raw, _ := json.Marshal(map[string]string{"type": "text", "text": step.Text})
		content = append(content, agent.Block{Type: agent.BlockText, Text: step.Text, Raw: raw})
	}
	for i, tu := range step.Tools {
		id := tu.ID
		if id == "" {
			id = fmt.Sprintf("toolu_%d", n+i)
		}
		input := []byte(tu.RawInput)
		if tu.RawInput == "" {
			var err error
			if input, err = json.Marshal(tu.Input); err != nil {
				return agent.Response{}, err
			}
			if tu.Input == nil {
				input = []byte(`{}`)
			}
		}
		complete := json.Valid(input)
		sent, bad := input, ""
		if !complete {
			sent, bad = []byte(`{}`), string(input)
		}
		raw, _ := json.Marshal(map[string]any{"type": "tool_use", "id": id, "name": tu.Name, "input": json.RawMessage(sent)})
		content = append(content, agent.Block{
			Type: agent.BlockToolUse, ID: id, Name: tu.Name, Input: sent, BadInput: bad, Raw: raw,
		})
	}
	stop := step.StopReason
	if stop == "" {
		stop = agent.StopEndTurn
		if len(step.Tools) > 0 {
			stop = agent.StopToolUse
		}
	}
	if stop == agent.StopRefusal {
		// A refusal keeps nothing of what it began.
		return agent.Response{StopReason: stop, Usage: usage}, nil
	}
	return agent.Response{Content: content, StopReason: stop, Usage: usage}, nil
}
