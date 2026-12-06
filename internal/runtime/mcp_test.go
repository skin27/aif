package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skin27/aif/internal/runtimetest"
)

const testToken = "0123456789abcdef0123456789abcdef"

var fixtures = filepath.Join("..", "..", "api", "fixtures")

func newFakeMCP(t *testing.T) (*runtimetest.MCP, *MCPClient, *httptest.Server) {
	t.Helper()
	fake := runtimetest.NewMCP(testToken, fixtures)
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	c := NewMCPClient(MCPConfig{Timeout: 5 * time.Second})
	t.Cleanup(c.Close)
	c.SetEndpoint(srv.URL+"/mcp", testToken)
	return fake, c, srv
}

func TestMCPCallTool(t *testing.T) {
	fake, c, _ := newFakeMCP(t)
	orders, err := os.ReadFile(filepath.Join(fixtures, "..", "..", "examples", "orders.dil"))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Discover(context.Background()); err != nil {
		t.Fatalf("discover: %v", err)
	}
	raw, err := c.CallTool(context.Background(), "dif_validate", map[string]any{"source": string(orders)})
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Valid       bool  `json:"valid"`
		Diagnostics []any `json:"diagnostics"`
	}
	if err := json.Unmarshal(raw, &v); err != nil || !v.Valid || len(v.Diagnostics) != 0 {
		t.Errorf("validate: %s (%v)", raw, err)
	}
	calls := fake.Calls()
	if len(calls) != 2 || calls[0].Method != "server/discover" || calls[1].Tool != "dif_validate" {
		t.Errorf("calls: %+v", calls)
	}
}

func TestMCPToolError(t *testing.T) {
	_, c, _ := newFakeMCP(t)
	_, err := c.CallTool(context.Background(), "dif_catalog_get", map[string]any{"name": "nosuch"})
	var te *ToolError
	if !errors.As(err, &te) || te.Tool != "dif_catalog_get" || te.Message == "" {
		t.Fatalf("err = %v, want a ToolError", err)
	}
	if errors.Is(err, ErrUnavailable) {
		t.Error("a tool error is not unavailability")
	}
}

func TestMCPUnavailable(t *testing.T) {
	fake, c, srv := newFakeMCP(t)
	ctx := context.Background()

	fake.Fail(http.StatusServiceUnavailable)
	if _, err := c.CallTool(ctx, "dif_catalog_list", map[string]any{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("503: err = %v", err)
	}
	fake.Fail(0)

	c.SetEndpoint(srv.URL+"/mcp", "wrong-token-wrong-token-wrong-token")
	if _, err := c.CallTool(ctx, "dif_catalog_list", map[string]any{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("wrong token: err = %v", err)
	}

	c.SetEndpoint("", "")
	if err := c.Discover(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no endpoint: err = %v", err)
	}

	gone := httptest.NewServer(http.NotFoundHandler())
	url := gone.URL
	gone.Close()
	c.SetEndpoint(url+"/mcp", testToken)
	if err := c.Discover(ctx); !errors.Is(err, ErrUnavailable) {
		t.Errorf("nothing listens: err = %v", err)
	}
}

func TestMCPAnswers(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		body    string
		check   func(error) bool
		maxSize int64
	}{
		{"protocol error", http.StatusBadRequest, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"unknown tool: x"}}`,
			func(err error) bool {
				var pe *ProtocolError
				return errors.As(err, &pe) && pe.Code == -32602
			}, 0},
		{"another id", http.StatusOK, `{"jsonrpc":"2.0","id":7,"result":{"structuredContent":{}}}`,
			func(err error) bool { return err != nil && strings.Contains(err.Error(), "another request") }, 0},
		{"not json", http.StatusOK, `<html>`, func(err error) bool { return err != nil }, 0},
		{"no structured content", http.StatusOK, `{"jsonrpc":"2.0","id":1,"result":{"content":[]}}`,
			func(err error) bool { return err != nil && strings.Contains(err.Error(), "no structured content") }, 0},
		{"too large", http.StatusOK, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"x":"` + strings.Repeat("a", 2000) + `"}}}`,
			func(err error) bool { return err != nil && strings.Contains(err.Error(), "exceeds") }, 1000},
		{"server error", http.StatusInternalServerError, `oops`,
			func(err error) bool { return err != nil && !errors.Is(err, ErrUnavailable) }, 0},
		{"long tool error", http.StatusOK, `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"` + strings.Repeat("é", 3000) + `"}]}}`,
			func(err error) bool {
				var te *ToolError
				return errors.As(err, &te) && len([]rune(te.Message)) == MaxToolMessageRunes && strings.HasSuffix(te.Message, "…")
			}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()
			c := NewMCPClient(MCPConfig{Timeout: 5 * time.Second, MaxAnswerBytes: tt.maxSize})
			defer c.Close()
			c.SetEndpoint(srv.URL+"/mcp", testToken)
			_, err := c.CallTool(context.Background(), "dif_x", map[string]any{})
			if !tt.check(err) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestMCPTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	c := NewMCPClient(MCPConfig{Timeout: 200 * time.Millisecond})
	defer c.Close()
	c.SetEndpoint(srv.URL+"/mcp", testToken)
	start := time.Now()
	if err := c.Discover(context.Background()); err == nil {
		t.Fatal("a call that never got an answer succeeded")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the timeout held for %v", took)
	}
	err := c.Discover(context.Background())
	if !errors.Is(err, ErrTimeout) || errors.Is(err, ErrUnavailable) {
		t.Errorf("a timeout is %v, want ErrTimeout and not ErrUnavailable", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.Discover(ctx); !errors.Is(err, ErrTimeout) {
		t.Errorf("a deadline of the caller is %v, want ErrTimeout", err)
	}
}

func TestMCPTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
	}))
	defer srv.Close()
	c := NewMCPClient(MCPConfig{Timeout: 5 * time.Second})
	defer c.Close()
	c.SetEndpoint(srv.URL+"/mcp", testToken)
	if _, err := c.CallTool(context.Background(), "dif_convert", map[string]any{}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("413 is %v, want ErrTooLarge", err)
	}
}

func TestMCPAtMostEightAtOnce(t *testing.T) {
	var inflight, peak atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inflight.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		inflight.Add(-1)
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(req.ID) + `,"result":{}}`))
	}))
	defer srv.Close()
	c := NewMCPClient(MCPConfig{Timeout: 5 * time.Second})
	defer c.Close()
	c.SetEndpoint(srv.URL+"/mcp", testToken)
	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			if err := c.Discover(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if p := peak.Load(); p > 8 || p < 2 {
		t.Errorf("peak concurrency = %d, want 2..8", p)
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		in   string
		n    int
		want string
	}{
		{"short", 10, "short"},
		{"exactly", 7, "exactly"},
		{"too long", 5, "too …"},
		{"\xffx", 5, "�x"},
	}
	for _, tt := range tests {
		if got := Truncate(tt.in, tt.n); got != tt.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", tt.in, tt.n, got, tt.want)
		}
	}
}
