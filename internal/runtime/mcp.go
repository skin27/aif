package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// MCPProtocolVersion is the revision of the Model Context Protocol the
// client speaks: the stateless one, where every request carries its version
// and capabilities and is answered on its own.
const MCPProtocolVersion = "2026-07-28"

// MaxToolMessageRunes bounds the text of a tool error the client keeps. The
// text comes from a runtime: it is data, shortened and never read.
const MaxToolMessageRunes = 1000

// ErrUnavailable is wrapped by an MCP error when the endpoint cannot be
// reached or does not serve: no endpoint is set, the connection fails, the
// endpoint is busy or refuses the token.
var ErrUnavailable = errors.New("mcp endpoint unavailable")

// ErrTooLarge is wrapped by an MCP error when the endpoint refuses a request
// as too large (HTTP 413).
var ErrTooLarge = errors.New("mcp request too large for the endpoint")

// ErrTimeout is wrapped by an MCP error when the endpoint did not answer in
// time: it can be reached, but took too long.
var ErrTimeout = errors.New("mcp endpoint took too long")

// ToolError is a tool call that the endpoint answered as failed (isError):
// the tool ran and said no. Message is its text, shortened.
type ToolError struct {
	Tool    string
	Message string
}

func (e *ToolError) Error() string { return e.Tool + ": " + e.Message }

// ProtocolError is a JSON-RPC error: the request itself was refused, such
// as a call of a tool the endpoint does not have.
type ProtocolError struct {
	Code    int
	Message string
}

func (e *ProtocolError) Error() string {
	return fmt.Sprintf("mcp protocol error %d: %s", e.Code, e.Message)
}

// MCPConfig configures an MCPClient. A zero value selects its default.
type MCPConfig struct {
	// Timeout bounds one call, connection and answer included. Default 30s.
	Timeout time.Duration
	// MaxAnswerBytes bounds one answer. Default 128 MiB: the canonical JSON
	// of a document (at most 512 KiB) is about ten times its size, and comes
	// back twice, as text and as structured content, escaped; this leaves
	// headroom.
	MaxAnswerBytes int64
	// MaxConcurrent is how many calls run at once; more wait for a turn.
	// Default 8, the most DIF serves at once.
	MaxConcurrent int
}

// MCPClient calls the MCP endpoint of a DIF runtime: one JSON-RPC POST per
// call, with a bearer token. The endpoint can change (a workbench that
// restarts listens elsewhere with another token); SetEndpoint moves the
// client. It is safe for concurrent use.
type MCPClient struct {
	http      *http.Client
	slots     chan struct{}
	maxAnswer int64
	nextID    atomic.Int64

	mu    sync.Mutex
	url   string
	token string
}

// NewMCPClient returns a client without an endpoint: every call is
// ErrUnavailable until SetEndpoint.
func NewMCPClient(cfg MCPConfig) *MCPClient {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.MaxAnswerBytes <= 0 {
		cfg.MaxAnswerBytes = 128 << 20
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 8
	}
	transport := &http.Transport{
		Proxy:                 nil, // the endpoint is reached directly
		DialContext:           (&net.Dialer{Timeout: min(cfg.Timeout, 5*time.Second)}).DialContext,
		ResponseHeaderTimeout: cfg.Timeout,
		MaxIdleConnsPerHost:   cfg.MaxConcurrent,
		IdleConnTimeout:       30 * time.Second,
	}
	return &MCPClient{
		http: &http.Client{
			Transport: transport,
			Timeout:   cfg.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		slots:     make(chan struct{}, cfg.MaxConcurrent),
		maxAnswer: cfg.MaxAnswerBytes,
	}
}

// SetEndpoint points the client at url (such as http://127.0.0.1:8090/mcp)
// with token. An empty url leaves it without an endpoint.
func (c *MCPClient) SetEndpoint(url, token string) {
	c.mu.Lock()
	c.url, c.token = url, token
	c.mu.Unlock()
	c.http.CloseIdleConnections()
}

// Close drops the idle connections.
func (c *MCPClient) Close() { c.http.CloseIdleConnections() }

// Discover asks the endpoint to describe itself; it answers when it serves.
func (c *MCPClient) Discover(ctx context.Context) error {
	_, err := c.call(ctx, "server/discover", "", map[string]any{})
	return err
}

// CallTool calls a tool with arguments and returns its structured content.
// A tool that fails is a *ToolError, a refused request a *ProtocolError.
func (c *MCPClient) CallTool(ctx context.Context, name string, arguments any) (json.RawMessage, error) {
	raw, err := c.call(ctx, "tools/call", name, map[string]any{"name": name, "arguments": arguments})
	if err != nil {
		return nil, err
	}
	var result struct {
		IsError           bool            `json:"isError"`
		StructuredContent json.RawMessage `json:"structuredContent"`
		Content           []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("%s: decode result: %w", name, err)
	}
	if result.IsError {
		text := ""
		for _, part := range result.Content {
			if part.Type == "text" {
				text = part.Text
				break
			}
		}
		return nil, &ToolError{Tool: name, Message: Truncate(text, MaxToolMessageRunes)}
	}
	if len(result.StructuredContent) == 0 || string(result.StructuredContent) == "null" {
		return nil, fmt.Errorf("%s: the result has no structured content", name)
	}
	return result.StructuredContent, nil
}

func (c *MCPClient) endpoint() (url, token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.url, c.token
}

// call sends one request and returns its result.
func (c *MCPClient) call(ctx context.Context, method, name string, params map[string]any) (json.RawMessage, error) {
	url, token := c.endpoint()
	if url == "" {
		return nil, fmt.Errorf("%s: %w: no endpoint", method, ErrUnavailable)
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, fmt.Errorf("%s: waiting for a turn: %w", method, ctx.Err())
	}

	params["_meta"] = map[string]any{
		"io.modelcontextprotocol/protocolVersion":    MCPProtocolVersion,
		"io.modelcontextprotocol/clientCapabilities": map[string]any{},
	}
	id := c.nextID.Add(1)
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, fmt.Errorf("%s: encode request: %w", method, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("MCP-Protocol-Version", MCPProtocolVersion)
	req.Header.Set("Mcp-Method", method)
	if name != "" {
		req.Header.Set("Mcp-Name", name)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, fmt.Errorf("%s: %w: %w", method, ErrTimeout, ctx.Err())
			}
			return nil, fmt.Errorf("%s: %w", method, ctx.Err())
		}
		var timeout interface{ Timeout() bool }
		if errors.As(err, &timeout) && timeout.Timeout() {
			return nil, fmt.Errorf("%s: %w: %w", method, ErrTimeout, unwrapURLError(err))
		}
		return nil, fmt.Errorf("%s: %w: %w", method, ErrUnavailable, unwrapURLError(err))
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, c.maxAnswer+1))
	if err != nil {
		var timeout interface{ Timeout() bool }
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
			return nil, fmt.Errorf("%s: read answer: %w: %w", method, ErrTimeout, err)
		}
		return nil, fmt.Errorf("%s: read answer: %w", method, err)
	}
	if int64(len(answer)) > c.maxAnswer {
		return nil, fmt.Errorf("%s: the answer exceeds %d bytes", method, c.maxAnswer)
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusBadRequest:
		// A JSON-RPC answer: a result, or an error that says why.
	case http.StatusRequestEntityTooLarge:
		return nil, fmt.Errorf("%s: %w", method, ErrTooLarge)
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusServiceUnavailable,
		http.StatusBadGateway, http.StatusGatewayTimeout, http.StatusTooManyRequests:
		return nil, fmt.Errorf("%s: %w: HTTP %d", method, ErrUnavailable, resp.StatusCode)
	default:
		return nil, fmt.Errorf("%s: unexpected HTTP %d", method, resp.StatusCode)
	}
	var rpc struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(answer, &rpc); err != nil {
		return nil, fmt.Errorf("%s: HTTP %d: the answer is not JSON-RPC: %w", method, resp.StatusCode, err)
	}
	if rpc.Error != nil {
		return nil, &ProtocolError{Code: rpc.Error.Code, Message: Truncate(rpc.Error.Message, MaxToolMessageRunes)}
	}
	if string(rpc.ID) != strconv.FormatInt(id, 10) {
		return nil, fmt.Errorf("%s: the answer is for another request", method)
	}
	if len(rpc.Result) == 0 {
		return nil, fmt.Errorf("%s: the answer has no result", method)
	}
	return rpc.Result, nil
}

// Truncate cuts text to at most n characters, ending in an ellipsis when it
// was cut. Invalid UTF-8 becomes U+FFFD.
func Truncate(text string, n int) string {
	if !utf8.ValidString(text) {
		text = string([]rune(text))
	}
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	runes := []rune(text)[:n]
	runes[n-1] = '…'
	return string(runes)
}
