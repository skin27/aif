package runtimetest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// MCP is a fake MCP endpoint of a workbench. It checks every request as
// DIF does (method, token, the headers and _meta of the stateless revision)
// and answers tool calls from the recorded answers in api/fixtures/dif-mcp,
// chosen by what is asked: the documents of the recordings are recognised by
// their text. A test can add answers of its own and make the endpoint fail.
type MCP struct {
	// Token is the bearer token every request must carry.
	Token string
	// Fixtures is the directory api/fixtures.
	Fixtures string

	mu       sync.Mutex
	answers  map[string]json.RawMessage // key of a call -> its result
	status   int                        // when not 0, every request gets this HTTP status
	calls    []Call
	inflight int
	peak     int
}

// Call is one request the fake took.
type Call struct {
	Method string
	Tool   string
	Args   map[string]any
}

// NewMCP returns a fake endpoint that answers from the fixtures.
func NewMCP(token, fixtures string) *MCP {
	return &MCP{Token: token, Fixtures: fixtures, answers: make(map[string]json.RawMessage)}
}

// Answer makes a call of tool with the given source (or step name for
// dif_catalog_get) and target format ("" when the tool takes none) answer
// result, a structured content, or a *ToolFailure.
func (m *MCP) Answer(tool, source, to string, result any) {
	var raw json.RawMessage
	switch r := result.(type) {
	case ToolFailure:
		raw = toolError(string(r))
	default:
		body, err := json.Marshal(result)
		if err != nil {
			panic(err) // a test passes a value that encodes
		}
		raw = toolResult(body)
	}
	m.mu.Lock()
	m.answers[callKey(tool, source, to)] = raw
	m.mu.Unlock()
}

// ToolFailure is a result that is a failed tool call with this text.
type ToolFailure string

// Fail makes every request answer the HTTP status; 0 serves again.
func (m *MCP) Fail(status int) {
	m.mu.Lock()
	m.status = status
	m.mu.Unlock()
}

// Calls returns the requests taken so far.
func (m *MCP) Calls() []Call {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Call(nil), m.calls...)
}

// Peak returns the most requests served at once.
func (m *MCP) Peak() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.peak
}

func callKey(tool, source, to string) string { return tool + "\x00" + to + "\x00" + source }

// isScript reports whether a source is a Script of the fake runtime.
func isScript(source string) bool {
	var doc struct {
		Fake *Script `json:"fake"`
	}
	return json.Unmarshal([]byte(source), &doc) == nil && doc.Fake != nil
}

// ServeHTTP implements http.Handler.
func (m *MCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	status := m.status
	m.inflight++
	m.peak = max(m.peak, m.inflight)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.inflight--
		m.mu.Unlock()
	}()
	if status != 0 {
		http.Error(w, "failing on purpose", status)
		return
	}
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+m.Token || m.Token == "" {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		http.Error(w, "cannot read", http.StatusBadRequest)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
			Meta      map[string]any `json:"_meta"`
		} `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		rpcError(w, nil, -32700, "parse error")
		return
	}
	switch {
	case r.Header.Get("MCP-Protocol-Version") != "2026-07-28" ||
		req.Params.Meta["io.modelcontextprotocol/protocolVersion"] != "2026-07-28":
		rpcError(w, req.ID, -32022, "unsupported protocol version")
		return
	case r.Header.Get("Mcp-Method") != req.Method:
		rpcError(w, req.ID, -32020, "Mcp-Method does not match the body")
		return
	case req.Method == "tools/call" && r.Header.Get("Mcp-Name") != req.Params.Name:
		rpcError(w, req.ID, -32020, "Mcp-Name does not match the body")
		return
	}
	m.mu.Lock()
	m.calls = append(m.calls, Call{Method: req.Method, Tool: req.Params.Name, Args: req.Params.Arguments})
	m.mu.Unlock()

	var result json.RawMessage
	switch req.Method {
	case "server/discover":
		result = json.RawMessage(`{"resultType":"complete","supportedVersions":["2026-07-28"],"capabilities":{"tools":{}}}`)
	case "tools/list":
		result, err = m.fixtureResult("tools-list.json")
	case "tools/call":
		result, err = m.toolCall(req.Params.Name, req.Params.Arguments)
	default:
		rpcError(w, req.ID, -32601, "method not found: "+req.Method)
		return
	}
	if err != nil {
		rpcError(w, req.ID, -32603, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
}

func (m *MCP) toolCall(tool string, args map[string]any) (json.RawMessage, error) {
	str := func(key string) string {
		s, _ := args[key].(string)
		return s
	}
	source, to := str("source"), str("to")
	if tool == "dif_catalog_get" {
		source = str("name")
	}
	m.mu.Lock()
	answer, ok := m.answers[callKey(tool, source, to)]
	m.mu.Unlock()
	if ok {
		return answer, nil
	}
	if isScript(source) {
		// The "document" of the fake runtime: valid, and without flows, as
		// DIF says of {"dil": {"integrations": {}}}.
		switch {
		case tool == "dif_validate":
			return toolResult([]byte(`{"valid":true,"diagnostics":[],"capabilities":[]}`)), nil
		case tool == "dif_convert" && to == "dil":
			return toolResult([]byte(`{"format":"dil","content":""}`)), nil
		}
	}
	name := m.recorded(tool, source, to)
	if name == "" {
		return toolError("the fake workbench has no recorded answer for this call of " + tool), nil
	}
	return m.fixtureResult(name)
}

// recorded names the recording that answers a call, or "".
func (m *MCP) recorded(tool, source, to string) string {
	doc := m.document(source)
	switch tool {
	case "dif_validate":
		switch doc {
		case "orders", "canonical":
			return "validate-orders.json"
		case "bad-options":
			return "validate-orders-bad-options.json"
		case "reach":
			return "validate-capabilities.json"
		}
	case "dif_describe":
		switch doc {
		case "orders", "canonical":
			return "describe-orders.json"
		case "bad-options":
			return "describe-orders-bad-options.json"
		}
	case "dif_convert":
		switch {
		case (doc == "orders" || doc == "canonical") && to == "json":
			return "convert-orders-to-json.json"
		case doc == "canonical-json" && to == "dil":
			return "convert-orders-json-to-dil.json"
		}
	case "dif_catalog_list":
		return "catalog-list.json"
	case "dif_catalog_get":
		name := "catalog-get-" + source + ".json"
		if _, err := os.Stat(filepath.Join(m.Fixtures, "dif-mcp", name)); err == nil && !strings.ContainsAny(source, `/\.`) {
			return name
		}
	}
	return ""
}

// document recognises the documents of the recordings.
func (m *MCP) document(source string) string {
	if source == "" {
		return ""
	}
	for name, file := range map[string]string{
		"orders":      filepath.Join("..", "..", "examples", "orders.dil"),
		"bad-options": "orders-bad-options.dil",
		"canonical":   "orders-canonical.dil",
		"reach":       "reach.dil",
	} {
		if raw, err := os.ReadFile(filepath.Join(m.Fixtures, file)); err == nil && string(raw) == source {
			return name
		}
	}
	if canonical, err := CanonicalOrdersJSON(m.Fixtures); err == nil && canonical == source {
		return "canonical-json"
	}
	return ""
}

// CanonicalOrdersJSON returns the canonical DIL JSON of examples/orders.dil
// from the recordings in fixtures.
func CanonicalOrdersJSON(fixtures string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(fixtures, "dif-mcp", "convert-orders-to-json.json"))
	if err != nil {
		return "", err
	}
	var answer struct {
		Result struct {
			StructuredContent struct {
				Content string `json:"content"`
			} `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return "", fmt.Errorf("convert-orders-to-json.json: %w", err)
	}
	return answer.Result.StructuredContent.Content, nil
}

// Structured returns the structured content of a recorded answer in
// fixtures/dif-mcp, for a test to answer with it (see Answer).
func Structured(fixtures, name string) (json.RawMessage, error) {
	raw, err := os.ReadFile(filepath.Join(fixtures, "dif-mcp", name))
	if err != nil {
		return nil, err
	}
	var answer struct {
		Result struct {
			StructuredContent json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return answer.Result.StructuredContent, nil
}

func (m *MCP) fixtureResult(name string) (json.RawMessage, error) {
	raw, err := os.ReadFile(filepath.Join(m.Fixtures, "dif-mcp", name))
	if err != nil {
		return nil, err
	}
	var answer struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return answer.Result, nil
}

func toolResult(structured []byte) json.RawMessage {
	out, _ := json.Marshal(map[string]any{
		"resultType":        "complete",
		"content":           []map[string]string{{"type": "text", "text": string(structured)}},
		"structuredContent": json.RawMessage(structured),
	})
	return out
}

func toolError(text string) json.RawMessage {
	out, _ := json.Marshal(map[string]any{
		"resultType": "complete",
		"content":    []map[string]string{{"type": "text", "text": text}},
		"isError":    true,
	})
	return out
}

func rpcError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	if id == nil {
		id = json.RawMessage("null")
	}
	writeJSON(w, http.StatusBadRequest, map[string]any{
		"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v) // the values of this file always encode
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(b.Bytes()) // a client that is gone is not the fake's problem
}
