package claude

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/skin27/aif/internal/agent"
)

// A mid-stream fallback: the first model emits thinking, text and a cut
// tool call, declines, and the fallback model continues.
func TestAMidStreamFallbackKeepsNoThinkingOrToolCallsBeforeIt(t *testing.T) {
	var second map[string]any
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		raw, _ := io.ReadAll(r.Body)
		if calls == 2 {
			_ = json.Unmarshal(raw, &second)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w,
			`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-first"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Partial "}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_a","name":"propose_stop","input":{}}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"integration\":\"orders\",\"rationale\":\"x\"}"}}`,
			`{"type":"content_block_stop","index":2}`,
			`{"type":"content_block_start","index":3,"content_block":{"type":"fallback","from":{"model":"claude-opus-5-5"},"to":{"model":"claude-opus-5"}}}`,
			`{"type":"content_block_stop","index":3}`,
			`{"type":"content_block_start","index":4,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":4,"delta":{"type":"text_delta","text":"continued"}}`,
			`{"type":"content_block_stop","index":4}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`,
			`{"type":"message_stop"}`,
		)
	}))
	t.Cleanup(srv.Close)
	m, err := New(Config{Options: []option.RequestOption{option.WithBaseURL(srv.URL), option.WithAPIKey("k"), option.WithMaxRetries(0)}})
	if err != nil {
		t.Fatal(err)
	}
	req := agent.Request{System: "s", Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Block{{Type: agent.BlockText, Text: "x"}}}}}
	resp, err := m.Stream(context.Background(), req, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range resp.Content {
		t.Logf("%s %s raw=%s", b.Type, b.Name, b.Raw)
		if b.Type == agent.BlockToolUse {
			t.Errorf("a tool call before the fallback is kept: %+v", b)
		}
		if b.Type == agent.BlockThinking {
			t.Errorf("a thinking block before the fallback is kept")
		}
	}
	// Sent back as the next request's history.
	req.Messages = append(req.Messages, agent.Message{Role: agent.RoleAssistant, Content: resp.Content},
		agent.Message{Role: agent.RoleUser, Content: []agent.Block{{Type: agent.BlockText, Text: "y"}}})
	if _, err := m.Stream(context.Background(), req, func(string) {}); err != nil {
		t.Fatal(err)
	}
	echoed := second["messages"].([]any)[1].(map[string]any)["content"].([]any)
	var types []string
	for _, b := range echoed {
		types = append(types, b.(map[string]any)["type"].(string))
	}
	if strings.Join(types, ",") != "text,fallback,text" {
		t.Errorf("echoed blocks = %v", types)
	}
}
