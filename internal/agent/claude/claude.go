// Package claude is the assistant's model on Anthropic's Messages API, with
// the official Go SDK. It is the only package of the Factory that knows the
// provider: the rest sees agent.Model and agent.Checker.
//
// Each step of a turn is one streamed request: adaptive thinking, an effort
// set explicitly, eager input streaming on every tool (whose input the agent
// validates), the server-side fallback on a refusal ("fallbacks": "default"),
// and prompt caching: a breakpoint on the system prompt, which caches the
// tools with it, and automatic caching of the conversation.
package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/anthropics/anthropic-sdk-go/v2/packages/param"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/orchestrator"
)

// The defaults of a Config.
const (
	DefaultModel     = "claude-opus-5-5"
	DefaultEffort    = "medium"
	DefaultMaxTokens = 64000
)

// Efforts are the effort levels a Config takes.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

// Config configures a Model. A zero value selects its default.
type Config struct {
	Model     string
	Effort    string
	MaxTokens int64
	// AvailableFor is how long a status that says the model can answer is
	// kept. Default 5m.
	AvailableFor time.Duration
	// UnavailableFor is how long a status that says it cannot is kept, so
	// that a fix shows soon. Default 30s.
	UnavailableFor time.Duration
	// Options are passed to every client, after the SDK's defaults (such as
	// option.WithBaseURL in tests). Credentials come from the SDK's default
	// resolution: ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN, or a profile of
	// `ant auth login`.
	Options []option.RequestOption
	Now     func() time.Time
}

// Model is the assistant's model on the Messages API.
type Model struct {
	cfg Config

	mu      sync.Mutex
	status  agent.Status
	checked time.Time
}

var (
	_ agent.Model   = (*Model)(nil)
	_ agent.Checker = (*Model)(nil)
)

// New returns a Model.
func New(cfg Config) (*Model, error) {
	if cfg.Model == "" {
		cfg.Model = DefaultModel
	}
	if cfg.Effort == "" {
		cfg.Effort = DefaultEffort
	}
	valid := false
	for _, e := range Efforts {
		valid = valid || e == cfg.Effort
	}
	if !valid {
		return nil, fmt.Errorf("claude: effort %q: must be one of %s", cfg.Effort, strings.Join(Efforts, ", "))
	}
	if cfg.MaxTokens <= 0 {
		cfg.MaxTokens = DefaultMaxTokens
	}
	if cfg.AvailableFor <= 0 {
		cfg.AvailableFor = 5 * time.Minute
	}
	if cfg.UnavailableFor <= 0 {
		cfg.UnavailableFor = 30 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Model{cfg: cfg}, nil
}

// client makes a client with the credentials there are now: a profile made
// with `ant auth login` after the Factory started is seen.
func (m *Model) client() anthropic.Client {
	return anthropic.NewClient(m.cfg.Options...)
}

// Status implements agent.Checker. It reads the model on the Models API,
// which spends no tokens, and keeps the answer for a while.
func (m *Model) Status(ctx context.Context) agent.Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.cfg.Now()
	ttl := m.cfg.UnavailableFor
	if m.status.Available {
		ttl = m.cfg.AvailableFor
	}
	if !m.checked.IsZero() && now.Sub(m.checked) < ttl {
		return m.status
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := m.client()
	_, err := client.Models.Get(ctx, m.cfg.Model, anthropic.ModelGetParams{}, option.WithMaxRetries(0))
	st := agent.Status{Model: m.cfg.Model, Available: err == nil}
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			// The caller went away: that says nothing of the model.
			return agent.Status{Model: m.cfg.Model, Reason: "the check was interrupted"}
		}
		st.Reason = m.reason(err)
	}
	m.status, m.checked = st, now
	return st
}

// Invalidate forgets the status: a call found it out of date.
func (m *Model) Invalidate() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checked = time.Time{}
}

// reason says why the model cannot answer, and what to do about it. It never
// holds a key or a token.
func (m *Model) reason(err error) string {
	const login = "Run `ant auth login` on the machine of the Factory (or start the Factory with ANTHROPIC_API_KEY set)."
	var apierr *anthropic.Error
	if errors.As(err, &apierr) {
		switch apierr.StatusCode {
		case 401:
			return "The Claude API refused the Factory's credentials. " + login
		case 403:
			return "The Factory's credentials may not use the Claude API, or this model. Check the organization and workspace of the credentials."
		case 404:
			return fmt.Sprintf("The model %s is not available to the Factory's credentials. Start the Factory with --agent-model naming a model they can use.", m.cfg.Model)
		case 429:
			return "The Claude API is rate limiting the Factory's credentials; try again shortly."
		default:
			return fmt.Sprintf("The Claude API answered HTTP %d; try again shortly.", apierr.StatusCode)
		}
	}
	// The SDK's own error when its credential chain found nothing; it has
	// no exported type.
	if strings.Contains(err.Error(), "no Anthropic credentials found") {
		return "The Factory has no credentials for the Claude API. " + login
	}
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, context.DeadlineExceeded) {
		return "The Claude API cannot be reached from the Factory: " + orchestrator.OneLine(err.Error())
	}
	return "The Claude API cannot be used: " + orchestrator.OneLine(err.Error())
}

// Stream implements agent.Model.
func (m *Model) Stream(ctx context.Context, req agent.Request, onText func(string)) (agent.Response, error) {
	params, err := m.params(req)
	if err != nil {
		return agent.Response{}, err
	}
	client := m.client()
	stream := client.Beta.Messages.NewStreaming(ctx, params)
	defer stream.Close()
	var msg anthropic.BetaMessage
	// What streamed of each tool input, exactly: the SDK empties an input
	// that is not JSON, and the agent must see it to say so.
	inputs := map[int64]*strings.Builder{}
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return agent.Response{}, &agent.ModelError{Message: "the stream of the Claude API could not be read: " + orchestrator.OneLine(err.Error())}
		}
		switch ev.Type {
		case "content_block_start":
			if ev.ContentBlock.Type == "tool_use" {
				inputs[ev.Index] = &strings.Builder{}
			}
		case "content_block_delta":
			switch ev.Delta.Type {
			case "text_delta":
				onText(ev.Delta.Text)
			case "input_json_delta":
				if b := inputs[ev.Index]; b != nil {
					b.WriteString(ev.Delta.PartialJSON)
				}
			}
		}
	}
	usage := usageOf(msg.Usage)
	if err := stream.Err(); err != nil {
		return agent.Response{Usage: usage}, streamError(err)
	}
	return agent.Response{Content: contentOf(msg, inputs), StopReason: string(msg.StopReason), Usage: usage}, nil
}

// usageOf is what a message used. After a fallback the top-level usage
// covers only the attempt that answered; every attempt is in iterations.
func usageOf(u anthropic.BetaUsage) agent.Usage {
	if len(u.Iterations) > 0 {
		var out agent.Usage
		for _, it := range u.Iterations {
			out.Input += it.InputTokens + it.CacheCreationInputTokens + it.CacheReadInputTokens
			out.Output += it.OutputTokens
		}
		return out
	}
	return agent.Usage{Input: u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens, Output: u.OutputTokens}
}

// streamError is the agent's error of a failed stream.
func streamError(err error) error {
	var apierr *anthropic.Error
	if errors.As(err, &apierr) {
		code := apierr.StatusCode
		kind := string(apierr.Type())
		msg := fmt.Sprintf("the Claude API failed (%s)", kind)
		if code != 0 && code != 200 {
			msg = fmt.Sprintf("the Claude API answered HTTP %d (%s)", code, kind)
		}
		return &agent.ModelError{Message: msg, Unavailable: code == 401 || code == 403}
	}
	if errors.Is(err, context.Canceled) {
		return &agent.ModelError{Message: "the Factory is stopping"}
	}
	if strings.Contains(err.Error(), "no Anthropic credentials found") {
		return &agent.ModelError{Message: "the Factory has no credentials for the Claude API", Unavailable: true}
	}
	return &agent.ModelError{Message: "the Claude API cannot be reached: " + orchestrator.OneLine(err.Error()), Unavailable: true}
}

// contentOf turns a message into the blocks of the conversation, as they
// must go back. After a mid-stream fallback to another model, the thinking
// and tool calls before the last switch are left out, as the API asks.
func contentOf(msg anthropic.BetaMessage, inputs map[int64]*strings.Builder) []agent.Block {
	boundary := -1
	for i, c := range msg.Content {
		if c.Type == "fallback" {
			boundary = i
		}
	}
	out := make([]agent.Block, 0, len(msg.Content))
	for i, c := range msg.Content {
		if i < boundary && (c.Type == "thinking" || c.Type == "redacted_thinking" || c.Type == "tool_use") {
			continue
		}
		raw, err := json.Marshal(c.ToParam())
		if err != nil {
			raw = []byte(c.RawJSON())
		}
		b := agent.Block{Type: agent.BlockOther, Raw: raw}
		switch c.Type {
		case "text":
			b.Type, b.Text = agent.BlockText, c.Text
		case "thinking", "redacted_thinking":
			b.Type = agent.BlockThinking
		case "tool_use":
			b.Type, b.ID, b.Name = agent.BlockToolUse, c.ID, c.Name
			streamed := "{}"
			if in := inputs[int64(i)]; in != nil && in.Len() > 0 {
				streamed = in.String()
			}
			if json.Valid([]byte(streamed)) {
				b.Input = json.RawMessage(streamed)
			} else {
				b.Input, b.BadInput = json.RawMessage(`{}`), streamed
			}
		}
		out = append(out, b)
	}
	return out
}

// params builds the request of one step.
func (m *Model) params(req agent.Request) (anthropic.BetaMessageNewParams, error) {
	tools := make([]anthropic.BetaToolUnionParam, 0, len(req.Tools))
	for _, t := range req.Tools {
		var s struct {
			Properties any      `json:"properties"`
			Required   []string `json:"required"`
		}
		if err := json.Unmarshal(t.Schema, &s); err != nil {
			return anthropic.BetaMessageNewParams{}, fmt.Errorf("claude: the schema of %s: %w", t.Name, err)
		}
		tools = append(tools, anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
			Name:        t.Name,
			Description: param.NewOpt(t.Description),
			InputSchema: anthropic.BetaToolInputSchemaParam{
				Properties:  s.Properties,
				Required:    s.Required,
				ExtraFields: map[string]any{"additionalProperties": false},
			},
			EagerInputStreaming: param.NewOpt(true),
		}})
	}
	messages := make([]anthropic.BetaMessageParam, 0, len(req.Messages))
	for _, msg := range req.Messages {
		blocks := make([]anthropic.BetaContentBlockParamUnion, 0, len(msg.Content))
		for _, b := range msg.Content {
			blocks = append(blocks, blockParam(b))
		}
		switch msg.Role {
		case agent.RoleUser:
			messages = append(messages, anthropic.BetaMessageParam{OfUser: &anthropic.BetaUserMessageParam{Content: blocks}})
		case agent.RoleAssistant:
			messages = append(messages, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{Content: blocks}})
		default:
			return anthropic.BetaMessageNewParams{}, fmt.Errorf("claude: a message of role %q", msg.Role)
		}
	}
	return anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(m.cfg.Model),
		MaxTokens: m.cfg.MaxTokens,
		System: []anthropic.BetaTextBlockParam{{
			Text: req.System,
			// Tools render before the system prompt: this caches both.
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		}},
		Tools:    tools,
		Messages: messages,
		// The history goes back as it was, appended to only; a thinking
		// block that does not fit it any more (a conversation the Factory
		// could not keep intact) is dropped rather than failing the turn.
		Thinking: anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{
			BlockBinding: anthropic.BetaThinkingBlockBindingParam{PrefixMismatchBehavior: anthropic.BetaThinkingPrefixMismatchBehavior("drop_block")},
		}},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffort(m.cfg.Effort),
		},
		// The conversation's tail, cached as it grows.
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		Fallbacks:    anthropic.BetaFallbacksParamOfDefault(),
		Betas: []anthropic.AnthropicBeta{
			anthropic.AnthropicBetaServerSideFallback2026_07_01,
			anthropic.AnthropicBetaThinkingBindingControls2026_08_01,
		},
	}, nil
}

// blockParam is a block as the API takes it: a block of the model exactly as
// it came, a block of the Factory rendered from its fields.
func blockParam(b agent.Block) anthropic.BetaContentBlockParamUnion {
	if len(b.Raw) > 0 {
		return param.Override[anthropic.BetaContentBlockParamUnion](json.RawMessage(b.Raw))
	}
	switch b.Type {
	case agent.BlockToolResult:
		return anthropic.NewBetaToolResultBlock(b.ToolUseID, b.Content, b.IsError)
	default:
		return anthropic.NewBetaTextBlock(b.Text)
	}
}
