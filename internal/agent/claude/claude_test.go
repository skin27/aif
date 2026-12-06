package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/skin27/aif/internal/agent"
)

// noCredentials makes the SDK's credential chain find nothing: no variable
// and an empty profile directory.
func noCredentials(t *testing.T) {
	t.Helper()
	t.Setenv("ANTHROPIC_CONFIG_DIR", t.TempDir())
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE",
		"ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID", "ANTHROPIC_IDENTITY_TOKEN_FILE", "ANTHROPIC_IDENTITY_TOKEN"} {
		t.Setenv(name, "x") // registers the restore
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStatusWithoutCredentials(t *testing.T) {
	noCredentials(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	m, err := New(Config{Options: []option.RequestOption{option.WithBaseURL(srv.URL)}})
	if err != nil {
		t.Fatal(err)
	}
	st := m.Status(context.Background())
	if st.Available || st.Model != "claude-opus-5-5" || !strings.Contains(st.Reason, "no credentials") || !strings.Contains(st.Reason, "ant auth login") {
		t.Errorf("status = %+v", st)
	}
	if hits.Load() != 0 {
		t.Errorf("a request without credentials reached the API")
	}
}

func TestStatusWithCredentialsIsCached(t *testing.T) {
	var hits atomic.Int32
	status := atomic.Int32{}
	status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/v1/models/claude-opus-5-5" || (r.Header.Get("X-Api-Key") != "test-key" && r.Header.Get("Authorization") != "Bearer test-key") {
			t.Logf("unexpected %s %v", r.URL.String(), r.Header)
			http.Error(w, "unexpected "+r.URL.Path, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if code := int(status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			fmt.Fprint(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		fmt.Fprint(w, `{"type":"model","id":"claude-opus-5-5","display_name":"Claude Opus 5.5","created_at":"2026-11-01T00:00:00Z"}`)
	}))
	t.Cleanup(srv.Close)
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	m, err := New(Config{
		Options: []option.RequestOption{option.WithBaseURL(srv.URL), option.WithAPIKey("test-key")},
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if st := m.Status(context.Background()); !st.Available || st.Reason != "" {
		t.Fatalf("status = %+v", st)
	}
	m.Status(context.Background())
	if hits.Load() != 1 {
		t.Errorf("the status was asked %d times, want once", hits.Load())
	}
	status.Store(http.StatusUnauthorized)
	now = now.Add(6 * time.Minute)
	st := m.Status(context.Background())
	if st.Available || !strings.Contains(st.Reason, "refused") || strings.Contains(st.Reason, "test-key") {
		t.Errorf("after the key was revoked: %+v", st)
	}
	status.Store(http.StatusOK)
	m.Invalidate()
	if st := m.Status(context.Background()); !st.Available {
		t.Errorf("after Invalidate: %+v", st)
	}
}

func TestNewRefusesAnUnknownEffort(t *testing.T) {
	if _, err := New(Config{Effort: "extreme"}); err == nil {
		t.Error("an unknown effort was taken")
	}
}

// sse renders server-sent events of the Messages API.
func sse(w io.Writer, events ...string) {
	for _, e := range events {
		var head struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(e), &head)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", head.Type, e)
	}
}

func TestStreamSendsTheSettingsAndReadsTheStream(t *testing.T) {
	var body map[string]any
	var beta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			http.Error(w, "unexpected "+r.URL.Path, http.StatusBadRequest)
			return
		}
		beta = r.Header.Get("Anthropic-Beta")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w,
			`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"cache_creation_input_tokens":5,"cache_read_input_tokens":100,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig-abc"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Looking "}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"at orders."}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_errors","input":{}}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"integration\":"}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"orders\"}"}}`,
			`{"type":"content_block_stop","index":2}`,
			`{"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_2","name":"get_stats","input":{}}}`,
			`{"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"integration\": \"ord"}}`,
			`{"type":"content_block_stop","index":3}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":42}}`,
			`{"type":"message_stop"}`,
		)
	}))
	t.Cleanup(srv.Close)
	m, err := New(Config{Effort: "high", Options: []option.RequestOption{option.WithBaseURL(srv.URL), option.WithAPIKey("k"), option.WithMaxRetries(0)}})
	if err != nil {
		t.Fatal(err)
	}
	thinking := json.RawMessage(`{"type":"thinking","thinking":"","signature":"earlier"}`)
	req := agent.Request{
		System: "the system prompt",
		Tools: []agent.ToolSpec{
			{Name: "get_errors", Description: "Read failures.", Schema: json.RawMessage(`{"type":"object","properties":{"integration":{"type":"string"}},"required":["integration"],"additionalProperties":false}`)},
			{Name: "get_stats", Description: "Read stats.", Schema: json.RawMessage(`{"type":"object","properties":{"integration":{"type":"string"}},"additionalProperties":false}`)},
		},
		Messages: []agent.Message{
			{Role: agent.RoleUser, Content: []agent.Block{{Type: agent.BlockText, Text: "hello"}}},
			{Role: agent.RoleAssistant, Content: []agent.Block{{Type: agent.BlockThinking, Raw: thinking}, {Type: agent.BlockText, Text: "hi", Raw: json.RawMessage(`{"type":"text","text":"hi"}`)}}},
			{Role: agent.RoleUser, Content: []agent.Block{{Type: agent.BlockText, Text: "why does orders fail?"}}},
		},
	}
	var streamed []string
	resp, err := m.Stream(context.Background(), req, func(s string) { streamed = append(streamed, s) })
	if err != nil {
		t.Fatal(err)
	}

	// The request.
	if body["model"] != "claude-opus-5-5" || body["max_tokens"] != float64(64000) || body["stream"] != true {
		t.Errorf("model, max_tokens, stream: %v %v %v", body["model"], body["max_tokens"], body["stream"])
	}
	if th, _ := body["thinking"].(map[string]any); th["type"] != "adaptive" ||
		th["block_binding"].(map[string]any)["prefix_mismatch_behavior"] != "drop_block" {
		t.Errorf("thinking = %v", body["thinking"])
	}
	if !strings.Contains(beta, "thinking-binding-controls-2026-08-01") {
		t.Errorf("beta = %q", beta)
	}
	if oc, _ := body["output_config"].(map[string]any); oc["effort"] != "high" {
		t.Errorf("output_config = %v", body["output_config"])
	}
	if body["fallbacks"] != "default" || !strings.Contains(beta, "server-side-fallback-2026-07-01") {
		t.Errorf("fallbacks = %v, beta = %q", body["fallbacks"], beta)
	}
	if _, forced := body["tool_choice"]; forced {
		t.Error("tool_choice is set")
	}
	if cc, _ := body["cache_control"].(map[string]any); cc["type"] != "ephemeral" {
		t.Errorf("top-level cache_control = %v", body["cache_control"])
	}
	system := body["system"].([]any)[0].(map[string]any)
	if system["text"] != "the system prompt" || system["cache_control"].(map[string]any)["type"] != "ephemeral" {
		t.Errorf("system = %v", system)
	}
	tools := body["tools"].([]any)
	for _, raw := range tools {
		tool := raw.(map[string]any)
		schema := tool["input_schema"].(map[string]any)
		if tool["eager_input_streaming"] != true || schema["additionalProperties"] != false || schema["type"] != "object" {
			t.Errorf("tool = %v", tool)
		}
	}
	msgs := body["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %v", msgs)
	}
	replayed := msgs[1].(map[string]any)["content"].([]any)[0].(map[string]any)
	if replayed["signature"] != "earlier" || replayed["type"] != "thinking" {
		t.Errorf("the thinking block went back as %v", replayed)
	}

	// The response.
	if !slices.Equal(streamed, []string{"Looking ", "at orders."}) {
		t.Errorf("streamed = %q", streamed)
	}
	if resp.StopReason != agent.StopToolUse || resp.Usage.Input != 115 || resp.Usage.Output != 42 {
		t.Errorf("stop %q, usage %+v", resp.StopReason, resp.Usage)
	}
	if len(resp.Content) != 4 {
		t.Fatalf("content = %+v", resp.Content)
	}
	th, text, good, bad := resp.Content[0], resp.Content[1], resp.Content[2], resp.Content[3]
	if th.Type != agent.BlockThinking || !strings.Contains(string(th.Raw), `"signature":"sig-abc"`) {
		t.Errorf("thinking = %+v %s", th, th.Raw)
	}
	if text.Type != agent.BlockText || text.Text != "Looking at orders." {
		t.Errorf("text = %+v", text)
	}
	if good.Type != agent.BlockToolUse || good.ID != "toolu_1" || good.Name != "get_errors" || string(good.Input) != `{"integration":"orders"}` || good.BadInput != "" {
		t.Errorf("tool use = %+v", good)
	}
	if bad.BadInput != `{"integration": "ord` || string(bad.Input) != `{}` {
		t.Errorf("cut-off tool use = %+v", bad)
	}
	var sent map[string]any
	if err := json.Unmarshal(good.Raw, &sent); err != nil || sent["type"] != "tool_use" || sent["id"] != "toolu_1" {
		t.Errorf("raw tool use = %s", good.Raw)
	}
}

func TestStreamReportsARefusalAndAnError(t *testing.T) {
	mode := "refusal"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		start := `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":1}}}`
		switch mode {
		case "refusal":
			sse(w, start,
				`{"type":"message_delta","delta":{"stop_reason":"refusal","stop_sequence":null,"stop_details":{"type":"refusal","category":"cyber","explanation":null}},"usage":{"output_tokens":0,"iterations":[{"type":"message","input_tokens":10,"cache_read_input_tokens":5,"output_tokens":0},{"type":"fallback_message","input_tokens":12,"output_tokens":3}]}}`,
				`{"type":"message_stop"}`)
		case "error":
			sse(w, start,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Half"}}`,
				`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
		}
	}))
	t.Cleanup(srv.Close)
	m, err := New(Config{Options: []option.RequestOption{option.WithBaseURL(srv.URL), option.WithAPIKey("k"), option.WithMaxRetries(0)}})
	if err != nil {
		t.Fatal(err)
	}
	req := agent.Request{System: "s", Messages: []agent.Message{{Role: agent.RoleUser, Content: []agent.Block{{Type: agent.BlockText, Text: "x"}}}}}
	resp, err := m.Stream(context.Background(), req, func(string) {})
	if err != nil || resp.StopReason != agent.StopRefusal {
		t.Errorf("refusal: %+v, %v", resp, err)
	}
	// Every attempt of a fallback chain counts.
	if resp.Usage.Input != 27 || resp.Usage.Output != 3 {
		t.Errorf("usage over the iterations = %+v", resp.Usage)
	}
	mode = "error"
	_, err = m.Stream(context.Background(), req, func(string) {})
	var me *agent.ModelError
	if !errors.As(err, &me) || !strings.Contains(me.Message, "overloaded_error") {
		t.Errorf("error mid-stream: %v", err)
	}
}
