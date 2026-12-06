package agent_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/skin27/aif/internal/agent/agentrig"
	"github.com/skin27/aif/internal/agent/claude"
)

// fakeAPI is the Messages API as far as a turn uses it: it answers each
// request with the next of its streams and keeps the bodies it got.
type fakeAPI struct {
	mu      sync.Mutex
	streams [][]string
	bodies  [][]byte
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.bodies = append(f.bodies, raw)
	var events []string
	if len(f.streams) > 0 {
		events, f.streams = f.streams[0], f.streams[1:]
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range events {
		var head struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(e), &head)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", head.Type, e)
	}
}

// messages returns the messages of request i, each as the bytes sent.
func (f *fakeAPI) messages(t *testing.T, i int) []json.RawMessage {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	var body struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(f.bodies[i], &body); err != nil {
		t.Fatal(err)
	}
	return body.Messages
}

func textStream(sig, text string, tool string) []string {
	out := []string{
		`{"type":"message_start","message":{"id":"msg","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"` + sig + `"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"` + text + `"}}`,
		`{"type":"content_block_stop","index":1}`,
	}
	stop := "end_turn"
	if tool != "" {
		stop = "tool_use"
		out = append(out,
			`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_w","name":"`+tool+`","input":{}}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{}"}}`,
			`{"type":"content_block_stop","index":2}`)
	}
	return append(out,
		`{"type":"message_delta","delta":{"stop_reason":"`+stop+`","stop_sequence":null},"usage":{"output_tokens":5}}`,
		`{"type":"message_stop"}`)
}

// TestTheWireSurvivesAReopen checks what goes to the Messages API: every
// request sends the earlier one's messages again byte for byte, across a
// restart of the Factory.
func TestTheWireSurvivesAReopen(t *testing.T) {
	api := &fakeAPI{streams: [][]string{
		textStream("sig-1", "Listing.", "list_integrations"),
		textStream("sig-2", "One integration.", ""),
		textStream("sig-3", "Still one.", ""),
		textStream("sig-4", "Yes.", ""),
	}}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	model, err := claude.New(claude.Config{Options: []option.RequestOption{option.WithBaseURL(srv.URL), option.WithAPIKey("k"), option.WithMaxRetries(0)}})
	if err != nil {
		t.Fatal(err)
	}
	r := agentrig.New(t, agentrig.Options{Model: model})
	r.SeedOrders(false)
	s := r.Session()
	r.Turn(s, "what is there?")
	r.Turn(s, "sure?")
	r.Reopen()
	r.Turn(s, "after a restart?")

	for i := 1; i < 4; i++ {
		before, after := api.messages(t, i-1), api.messages(t, i)
		if len(after) <= len(before) {
			t.Fatalf("request %d has %d messages, request %d has %d", i, len(after), i-1, len(before))
		}
		for j := range before {
			if !bytes.Equal(before[j], after[j]) {
				t.Errorf("message %d of request %d differs from request %d:\n%s\n%s", j, i, i-1, after[j], before[j])
			}
		}
	}
	last := api.messages(t, 3)
	if !bytes.Contains(last[1], []byte(`"signature":"sig-1"`)) {
		t.Errorf("the thinking block went back as %s", last[1])
	}
}
