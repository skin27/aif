package mcpserver

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// The protocol of MCP as this server speaks it: the stateless revision
// 2026-07-28, and the handshake revisions through `initialize`, without a
// session, as DIF's internal/mcp does.

const (
	jsonRPCVersion = "2.0"
	// statelessVersion is the stateless revision.
	statelessVersion = "2026-07-28"
	// defaultHandshakeVersion is what `initialize` answers for a revision it
	// cannot serve through a handshake.
	defaultHandshakeVersion = "2025-11-25"
	serverName              = "aif"
	resultComplete          = "complete"
	cacheTTL                = 5 * time.Minute
)

// supportedVersions are the revisions served, newest first.
func supportedVersions() []string {
	return []string{statelessVersion, defaultHandshakeVersion, "2025-06-18", "2025-03-26", "2024-11-05"}
}

func isHandshakeVersion(v string) bool {
	return v != statelessVersion && slices.Contains(supportedVersions(), v)
}

// The JSON-RPC and MCP error codes.
const (
	codeParseError         = -32700
	codeInvalidRequest     = -32600
	codeMethodNotFound     = -32601
	codeInvalidParams      = -32602
	codeInternalError      = -32603
	codeHeaderMismatch     = -32020
	codeMissingCapability  = -32021
	codeUnsupportedVersion = -32022
)

// The methods answered.
const (
	methodInitialize = "initialize"
	methodPing       = "ping"
	methodDiscover   = "server/discover"
	methodToolsList  = "tools/list"
	methodToolsCall  = "tools/call"
)

const (
	metaProtocolVersion    = "io.modelcontextprotocol/protocolVersion"
	metaClientCapabilities = "io.modelcontextprotocol/clientCapabilities"
)

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (r *request) isNotification() bool { return len(r.ID) == 0 }

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type unsupportedVersion struct {
	Supported []string `json:"supported"`
	Requested string   `json:"requested"`
}

type implementation struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type capabilities struct {
	Tools *struct{} `json:"tools,omitempty"`
}

type resultBase struct {
	ResultType string      `json:"resultType,omitempty"`
	Meta       *resultMeta `json:"_meta,omitempty"`
}

type resultMeta struct {
	ServerInfo *implementation `json:"io.modelcontextprotocol/serverInfo,omitempty"`
}

type cacheHints struct {
	TTLMs      *int64 `json:"ttlMs,omitempty"`
	CacheScope string `json:"cacheScope,omitempty"`
}

type initializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    capabilities   `json:"capabilities"`
	ServerInfo      implementation `json:"serverInfo"`
	Instructions    string         `json:"instructions,omitempty"`
}

type discoverResult struct {
	resultBase
	SupportedVersions []string     `json:"supportedVersions"`
	Capabilities      capabilities `json:"capabilities"`
	Instructions      string       `json:"instructions,omitempty"`
	cacheHints
}

type annotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type toolDef struct {
	Name        string            `json:"name"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	InputSchema json.RawMessage   `json:"inputSchema"`
	Annotations annotations       `json:"annotations"`
	Meta        map[string]string `json:"_meta"`
}

type toolsListResult struct {
	resultBase
	Tools []toolDef `json:"tools"`
	cacheHints
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallResult struct {
	resultBase
	Content           []contentBlock  `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError,omitempty"`
}

// era is the protocol family of one request, decided per request.
type era int

const (
	eraHandshake era = iota
	eraStateless
)

type requestMeta struct {
	ProtocolVersion    string          `json:"io.modelcontextprotocol/protocolVersion"`
	ClientCapabilities json.RawMessage `json:"io.modelcontextprotocol/clientCapabilities"`
}

// resolveEra decides the era of a request other than `initialize` and a
// notification, from its _meta and the version its header declares.
func resolveEra(req *request, header string) (era, *rpcError) {
	var params struct {
		Meta *requestMeta `json:"_meta"`
	}
	if len(bytes.TrimSpace(req.Params)) > 0 {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return 0, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("invalid %s params: %v", req.Method, err)}
		}
	}
	var body string
	var hasCapabilities bool
	if m := params.Meta; m != nil {
		body = m.ProtocolVersion
		caps := bytes.TrimSpace(m.ClientCapabilities)
		hasCapabilities = len(caps) > 0 && !bytes.Equal(caps, []byte("null"))
	}
	if header != "" && body != "" && header != body {
		return 0, &rpcError{Code: codeHeaderMismatch, Message: fmt.Sprintf("header mismatch: the MCP-Protocol-Version header is %q, _meta %s is %q", header, metaProtocolVersion, body)}
	}
	version := cmp.Or(body, header)
	switch {
	case version == "":
		if hasCapabilities || req.Method == methodDiscover {
			return 0, &rpcError{Code: codeInvalidParams, Message: "missing _meta " + metaProtocolVersion}
		}
		return eraHandshake, nil
	case version == statelessVersion:
		if body == "" {
			return 0, &rpcError{Code: codeInvalidParams, Message: "missing _meta " + metaProtocolVersion}
		}
		if !hasCapabilities {
			return 0, &rpcError{Code: codeInvalidParams, Message: "missing _meta " + metaClientCapabilities}
		}
		return eraStateless, nil
	case isHandshakeVersion(version):
		return eraHandshake, nil
	default:
		return 0, unsupported(version)
	}
}

func unsupported(v string) *rpcError {
	return &rpcError{Code: codeUnsupportedVersion, Message: "unsupported protocol version",
		Data: unsupportedVersion{Supported: supportedVersions(), Requested: v}}
}
