package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

// The defaults of a Config.
const (
	DefaultBudget       = 2_000_000
	DefaultMaxToolCalls = 40
	DefaultToolTimeout  = 3 * time.Minute
	// MaxSessions is the most conversations Sessions returns.
	MaxSessions = 100
	// MaxTitleRunes is the longest title of a conversation.
	MaxTitleRunes = 80
	// MaxTextRunes is the longest message of the user.
	MaxTextRunes = 20000
)

// Config holds what a Service is made of. Store, Model and the services the
// tools call are required.
type Config struct {
	Store store.Assistant
	Model Model
	// Checker says whether the model can answer; nil: it always can.
	Checker Checker
	// ModelName is the model's id, as the assistant's status reports it.
	ModelName string

	Fleet    Fleet
	Design   Design
	Runtimes Runtimes
	Changes  Changes
	// Traces serves the trace tools; without it they answer that trace mode
	// is not available.
	Traces Traces
	// Sessions is told whenever a conversation changes; may be nil.
	Sessions SessionPublisher

	// Budget is the most tokens a conversation may use. Default 2,000,000.
	Budget int64
	// MaxToolCalls is the most tool calls in one turn. Default 40.
	MaxToolCalls int
	// ToolTimeout bounds one tool call. Default 3m.
	ToolTimeout time.Duration
	Logger      *slog.Logger     // default slog.Default()
	Now         func() time.Time // default time.Now
}

// SessionPublisher is told of every change of a conversation: created,
// deleted, a turn that starts or ends, a message. Publish must not block.
type SessionPublisher interface {
	PublishSession(s Session, deleted bool)
}

// Service is the assistant: its conversations and the turns that run.
type Service struct {
	cfg    Config
	log    *slog.Logger
	reg    *registry
	deps   *deps
	prompt string // the fingerprint of the system prompt and tools
	// user is how a turn of a conversation with a person runs, sentinel
	// how a run of the sentinel does.
	user, sentinel *profile

	ctx    context.Context // the Factory's lifetime: turns run on it
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	running map[string]*Turn
	// sharing are the conversations a payload is being shared into: no turn
	// starts there meanwhile.
	sharing map[string]bool
	closed  bool
}

// New returns a Service.
func New(cfg Config) (*Service, error) {
	if cfg.Store == nil || cfg.Model == nil || cfg.Fleet == nil || cfg.Design == nil || cfg.Runtimes == nil || cfg.Changes == nil {
		return nil, errors.New("agent: store, model, fleet, design, runtimes and changes are required")
	}
	if cfg.Budget <= 0 {
		cfg.Budget = DefaultBudget
	}
	if cfg.MaxToolCalls <= 0 {
		cfg.MaxToolCalls = DefaultMaxToolCalls
	}
	if cfg.ToolTimeout <= 0 {
		cfg.ToolTimeout = DefaultToolTimeout
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	reg, err := newRegistry(slices.Concat(readTools(), traceTools(), uiTools(), draftTools(), mutateTools(), []*tool{replayTool()}))
	if err != nil {
		return nil, err
	}
	// The fingerprint of what binds thinking blocks: the system prompt and
	// the tools. Not the model: across a model switch the blocks go back
	// as they are, and the API drops what the model cannot read.
	h := sha256.New()
	h.Write([]byte(systemPrompt + "\x00"))
	specs, err := json.Marshal(reg.specs)
	if err != nil {
		return nil, err
	}
	h.Write(specs)
	prompt := hex.EncodeToString(h.Sum(nil))[:16]
	sentinel, err := newSentinelProfile(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		cfg: cfg, log: cfg.Logger.With("component", "assistant"), reg: reg,
		deps:     &deps{fleet: cfg.Fleet, design: cfg.Design, runtimes: cfg.Runtimes, changes: cfg.Changes, traces: cfg.Traces, proposals: &proposals{}},
		prompt:   prompt,
		user:     &profile{reg: reg, system: systemPrompt, prompt: prompt, budget: cfg.Budget},
		sentinel: sentinel,
		ctx:      ctx, cancel: cancel, running: make(map[string]*Turn), sharing: make(map[string]bool),
	}, nil
}

// Tools returns the tools as the model sees them, sorted by name.
func (s *Service) Tools() []ToolSpec { return slices.Clone(s.reg.specs) }

// TierOf returns the tier of a tool, and whether there is such a tool.
func (s *Service) TierOf(name string) (Tier, bool) {
	t, ok := s.reg.byName[name]
	if !ok {
		return "", false
	}
	return t.tier, true
}

// Close stops every turn that runs and waits for them until ctx is done.
// What they produced is stored.
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("turns still running: %w", ctx.Err())
	}
}

func (s *Service) now() time.Time { return s.cfg.Now().UTC().Truncate(time.Millisecond) }

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read does not fail
	return prefix + hex.EncodeToString(b)
}

// Status says whether the assistant can answer.
func (s *Service) Status(ctx context.Context) Status {
	if s.cfg.Checker == nil {
		return Status{Available: true, Model: s.cfg.ModelName}
	}
	st := s.cfg.Checker.Status(ctx)
	if st.Model == "" {
		st.Model = s.cfg.ModelName
	}
	return st
}

func (s *Service) sessionOf(sess store.Session) Session {
	s.mu.Lock()
	_, running := s.running[sess.ID]
	s.mu.Unlock()
	kind, owner := ownerOf(sess)
	out := Session{
		ID: sess.ID, Title: sess.Title, CreatedAt: sess.CreatedAt, UpdatedAt: sess.UpdatedAt,
		Running: running, TokensUsed: sess.TokensUsed, TokenBudget: s.cfg.Budget, Kind: kind, Owner: owner,
	}
	if kind == store.SessionSentinel {
		out.TokenBudget = s.sentinel.budget
	}
	return out
}

// Sessions returns the conversations, newest first.
func (s *Service) Sessions(ctx context.Context) ([]Session, error) {
	list, err := s.cfg.Store.Sessions(ctx, MaxSessions)
	if err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(list))
	for _, sess := range list {
		out = append(out, s.sessionOf(sess))
	}
	return out, nil
}

// CreateSession starts a conversation with no messages.
func (s *Service) CreateSession(ctx context.Context) (Session, error) {
	now := s.now()
	owner := auth.Actor(ctx)
	sess := store.Session{ID: newID("cs-"), CreatedAt: now, UpdatedAt: now, Kind: store.SessionUser, OwnerID: owner.ID, OwnerName: owner.Name}
	if err := s.cfg.Store.CreateSession(ctx, sess); err != nil {
		return Session{}, err
	}
	out := s.sessionOf(sess)
	s.publish(out, false)
	return out, nil
}

func (s *Service) publish(sess Session, deleted bool) {
	if s.cfg.Sessions != nil {
		s.cfg.Sessions.PublishSession(sess, deleted)
	}
}

// SessionChanged tells who follows the conversations that one changed, such
// as when the Factory added a note to it. A conversation that does not exist
// is no error.
func (s *Service) SessionChanged(ctx context.Context, id string) {
	if s.cfg.Sessions == nil {
		return
	}
	sess, err := s.cfg.Store.Session(context.WithoutCancel(ctx), id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.log.Warn("a changed conversation was not read", "session", id, "error", err)
		}
		return
	}
	s.publish(s.sessionOf(sess), false)
}

func (s *Service) storedSession(ctx context.Context, id string) (store.Session, error) {
	sess, err := s.cfg.Store.Session(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, ErrNotFound
	}
	return sess, err
}

// Session returns a conversation with its messages, or ErrNotFound.
func (s *Service) Session(ctx context.Context, id string) (SessionDetail, error) {
	sess, err := s.storedSession(ctx, id)
	if err != nil {
		return SessionDetail{}, err
	}
	msgs, err := s.cfg.Store.Messages(ctx, id)
	if err != nil {
		return SessionDetail{}, err
	}
	out := SessionDetail{Session: s.sessionOf(sess), Messages: make([]ChatMessage, 0, len(msgs))}
	for _, m := range msgs {
		cm := ChatMessage{ID: m.ID, Role: m.Role, CreatedAt: m.CreatedAt, Text: m.Text, StopReason: m.StopReason, Error: m.Error}
		if m.Share != "" {
			var share PayloadShare
			if err := json.Unmarshal([]byte(m.Share), &share); err == nil {
				cm.Share = &share
			} else {
				s.log.Warn("a stored share not read", "message", m.ID, "error", err)
			}
		}
		if m.Context != "" {
			var c Context
			if err := json.Unmarshal([]byte(m.Context), &c); err == nil {
				cm.Context = &c
			}
		}
		if m.ToolCalls != "" {
			if err := json.Unmarshal([]byte(m.ToolCalls), &cm.ToolCalls); err != nil {
				s.log.Warn("stored tool calls not read", "message", m.ID, "error", err)
			}
			for i := range cm.ToolCalls {
				cm.ToolCalls[i].Done = true
			}
		}
		out.Messages = append(out.Messages, cm)
	}
	return out, nil
}

// DeleteSession deletes a conversation and its messages, or returns
// ErrNotFound. Its change requests stay.
func (s *Service) DeleteSession(ctx context.Context, id string) error {
	sess, err := s.storedSession(ctx, id)
	if err != nil {
		return err
	}
	err = s.cfg.Store.DeleteSession(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	if err == nil {
		out := s.sessionOf(sess)
		out.Running = false
		s.publish(out, true)
	}
	return err
}

// Send sends a message of the user and starts the assistant's turn, which
// runs on the Factory until it ends, whoever reads it. The message is
// stored before Send returns. It fails with an *UnavailableError, ErrNotFound,
// ErrBusy, ErrBudget or ErrStopping.
func (s *Service) Send(ctx context.Context, sessionID, text string, page *Context) (*Turn, error) {
	if st := s.Status(ctx); !st.Available {
		return nil, &UnavailableError{Reason: st.Reason}
	}
	sess, err := s.storedSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Kind == store.SessionSentinel {
		// Written to by no one.
		return nil, ErrSentinelRun
	}
	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return nil, ErrStopping
	case s.running[sessionID] != nil || s.sharing[sessionID]:
		s.mu.Unlock()
		return nil, ErrBusy
	case sess.TokensUsed >= s.cfg.Budget:
		s.mu.Unlock()
		return nil, ErrBudget
	}
	t := newTurn(newID("msg-"))
	if id, ok := auth.FromContext(ctx); ok {
		t.payloads = id.HasPayloads()
	}
	s.running[sessionID] = t
	s.wg.Add(1)
	s.mu.Unlock()
	release := func(changed bool) {
		s.mu.Lock()
		delete(s.running, sessionID)
		s.mu.Unlock()
		if changed {
			// The turn ended: the conversation has the assistant's message.
			s.SessionChanged(context.Background(), sessionID)
		}
		s.wg.Done()
	}
	history, err := s.prepare(ctx, sessionID, text, page, sess.Title == "")
	if err != nil {
		release(false)
		return nil, err
	}
	// The turn starts: the conversation has the user's message and runs.
	s.SessionChanged(ctx, sessionID)
	go func() {
		defer release(true)
		s.run(t, sess, history, s.user)
	}()
	return t, nil
}

// history reads the transcript as the model receives it. An entry made under
// another prompt (another system prompt or tools) goes without its
// thinking blocks, which are bound to the prompt they were made under; the
// rest goes as it was stored.
func (s *Service) history(ctx context.Context, sessionID string) ([]Message, error) {
	entries, err := s.cfg.Store.Transcript(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(entries))
	for _, e := range entries {
		var blocks []Block
		if err := json.Unmarshal([]byte(e.Content), &blocks); err != nil {
			return nil, fmt.Errorf("read the transcript of %s: %w", sessionID, err)
		}
		if e.Prompt != s.prompt {
			kept := blocks[:0]
			for _, b := range blocks {
				if b.Type != BlockThinking {
					kept = append(kept, b)
				}
			}
			blocks = kept
			if len(blocks) == 0 {
				blocks = []Block{{Type: BlockText, Text: "(no text)"}}
			}
		}
		out = append(out, Message{Role: e.Role, Content: blocks})
	}
	return out, nil
}

// entry is a transcript entry of a message.
func (s *Service) entry(m Message) (store.TranscriptEntry, error) { return s.entryUnder(m, s.prompt) }

// entryUnder is a transcript entry of a message made under a prompt.
func (s *Service) entryUnder(m Message, prompt string) (store.TranscriptEntry, error) {
	raw, err := json.Marshal(m.Content)
	if err != nil {
		return store.TranscriptEntry{}, err
	}
	return store.TranscriptEntry{Role: m.Role, Content: string(raw), Prompt: prompt, CreatedAt: s.now()}, nil
}

// closer is the message that ends a turn the model did not end, so that the
// transcript goes on with a message of the user.
func closer(reason string) Message {
	return Message{Role: RoleAssistant, Content: []Block{{Type: BlockText, Text: "(This turn ended without an answer: " + reason + ".)"}}}
}

// prepare stores the message of the user, as people see it and as the model
// receives it, and returns the conversation to send.
func (s *Service) prepare(ctx context.Context, sessionID, text string, page *Context, first bool) ([]Message, error) {
	history, err := s.history(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var blocks []Block
	if n := len(history); n > 0 {
		last := history[n-1]
		switch last.Role {
		case RoleUser:
			// A turn that the Factory did not see to its end: it ends now.
			c := closer("the Factory stopped during it")
			e, err := s.entry(c)
			if err != nil {
				return nil, err
			}
			if err := s.cfg.Store.AppendTranscript(ctx, sessionID, 0, e); err != nil {
				return nil, err
			}
			history = append(history, c)
		case RoleAssistant:
			// Tool calls the Factory did not answer: they get their answer now.
			for _, b := range last.Content {
				if b.Type == BlockToolUse {
					blocks = append(blocks, s.recovered(ctx, sessionID, b))
				}
			}
		}
	}
	notes, err := s.cfg.Store.PendingNotes(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	var delivered []string
	var decisions, shares []store.ChatMessage
	for _, n := range notes {
		delivered = append(delivered, n.ID)
		if n.Role == store.RoleShare {
			shares = append(shares, n)
		} else {
			decisions = append(decisions, n)
		}
	}
	if len(decisions) > 0 {
		var b strings.Builder
		b.WriteString("<factory-notes>\nThe Factory, not the user, reports what was decided on change requests you proposed:\n")
		for _, n := range decisions {
			b.WriteString("- ")
			b.WriteString(n.Text)
			b.WriteString("\n")
		}
		b.WriteString("</factory-notes>")
		blocks = append(blocks, Block{Type: BlockText, Text: b.String()})
	}
	// What the user shared since the last turn, marked as untrusted data.
	for _, sh := range shares {
		blocks = append(blocks, Block{Type: BlockText, Text: sharedBlock(sh)})
	}
	contextJSON := ""
	if page != nil && !page.empty() {
		raw, err := json.Marshal(page)
		if err != nil {
			return nil, err
		}
		contextJSON = string(raw)
		blocks = append(blocks, Block{Type: BlockText, Text: "<page-context>" + contextJSON + "</page-context>"})
	}
	blocks = append(blocks, Block{Type: BlockText, Text: text})
	user := Message{Role: RoleUser, Content: blocks}
	e, err := s.entry(user)
	if err != nil {
		return nil, err
	}
	title := ""
	if first {
		title = runtime.Truncate(orchestrator.OneLine(text), MaxTitleRunes)
	}
	if err := s.cfg.Store.StartTurn(ctx, store.TurnStart{
		SessionID: sessionID, Title: title, Delivered: delivered, Entry: e,
		Message: store.ChatMessage{ID: newID("msg-"), Role: store.RoleUser, CreatedAt: e.CreatedAt, Text: text, Context: contextJSON, Delivered: true},
	}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return append(history, user), nil
}

// recovered answers a tool call of a turn the Factory did not see to its
// end. A proposal that made its change request before the Factory stopped
// is answered with that request, so that the model does not propose it
// again; any other call is answered as not run.
func (s *Service) recovered(ctx context.Context, sessionID string, u Block) Block {
	if tl := s.reg.byName[u.Name]; tl != nil && tl.tier == TierMutate {
		if ch, err := s.cfg.Changes.ByToolUse(ctx, sessionID, u.ID); err == nil {
			if raw, err := json.Marshal(proposed(ch)); err == nil {
				return Block{Type: BlockToolResult, ToolUseID: u.ID, Content: string(raw)}
			}
		}
	}
	return errorResult(u.ID, &toolError{Message: "not run: the Factory stopped during the turn"})
}

// errorResult is the result of a tool call that failed.
func errorResult(toolUseID string, te *toolError) Block {
	raw, err := json.Marshal(te)
	if err != nil {
		raw = []byte(`{"error":"the tool failed"}`)
	}
	return Block{Type: BlockToolResult, ToolUseID: toolUseID, IsError: true, Content: string(raw)}
}

// run runs a turn until the model ends it, or it hits a limit, and stores
// what it produced.
func (s *Service) run(t *Turn, sess store.Session, history []Message, p *profile) {
	// The tools act as the owner of the conversation: a note it writes is
	// by the owner, a change it proposes is proposed for the owner; in a
	// run of the sentinel, as the sentinel.
	ctx := auth.WithActor(s.ctx, actorOf(sess))
	log := s.log.With("session", sess.ID, "message", t.MessageID)
	t.emit(Event{Kind: EventTurnStart, At: s.now(), MessageID: t.MessageID})

	var (
		text     strings.Builder
		calls    []ToolCall
		usage    Usage
		tokens   = sess.TokensUsed
		executed int
		stop     string
		errText  string
		lastRole = RoleUser
	)
	persist := func(spent int64, msgs ...Message) bool {
		entries := make([]store.TranscriptEntry, 0, len(msgs))
		for _, m := range msgs {
			e, err := s.entryUnder(m, p.prompt)
			if err != nil {
				log.Error("transcript entry not encoded", "error", err)
				return false
			}
			entries = append(entries, e)
		}
		if err := s.cfg.Store.AppendTranscript(context.WithoutCancel(ctx), sess.ID, spent, entries...); err != nil {
			log.Error("transcript not stored", "error", err)
			return false
		}
		if n := len(msgs); n > 0 {
			lastRole = msgs[n-1].Role
		}
		return true
	}

	for {
		if tokens >= p.budget {
			stop = StopBudget
			break
		}
		if ctx.Err() != nil {
			stop, errText = StopError, "the Factory is stopping"
			break
		}
		before := text.Len()
		started := false
		resp, err := s.cfg.Model.Stream(ctx, Request{System: p.system, Tools: p.reg.specs, Messages: history}, func(delta string) {
			if delta == "" {
				return
			}
			if !started && text.Len() > 0 {
				text.WriteString("\n\n")
				t.emit(Event{Kind: EventTextDelta, At: s.now(), Text: "\n\n"})
			}
			started = true
			text.WriteString(delta)
			t.emit(Event{Kind: EventTextDelta, At: s.now(), Text: delta})
		})
		spent := resp.Usage.Input + resp.Usage.Output
		usage.Input += resp.Usage.Input
		usage.Output += resp.Usage.Output
		tokens += spent
		if err != nil || resp.StopReason == StopRefusal || len(resp.Content) == 0 {
			// What streamed of a message that is not kept is not kept either.
			kept := text.String()[:before]
			text.Reset()
			text.WriteString(kept)
			persist(spent)
			switch {
			case err != nil:
				stop, errText = StopError, modelError(err)
				s.invalidate(err)
				log.Warn("the model failed", "error", errText)
			case resp.StopReason == StopRefusal:
				stop = StopRefused
			default:
				stop = StopEnd
			}
			break
		}
		assistant := Message{Role: RoleAssistant, Content: resp.Content}
		history = append(history, assistant)
		if !persist(spent, assistant) {
			stop, errText = StopError, "the conversation could not be stored"
			break
		}
		var uses []Block
		for _, b := range resp.Content {
			if b.Type == BlockToolUse {
				uses = append(uses, b)
			}
		}
		if len(uses) == 0 {
			stop = StopEnd
			break
		}
		results := make([]Block, len(uses))
		run := uses
		limitHit := executed+len(uses) > s.cfg.MaxToolCalls
		if limitHit {
			run = uses[:s.cfg.MaxToolCalls-executed]
		}
		budgetHit := tokens >= p.budget
		switch {
		case budgetHit:
			run = nil
			for i, u := range uses {
				results[i] = errorResult(u.ID, &toolError{Message: "not run: the conversation used its token budget"})
			}
		case resp.StopReason == StopMaxTokens:
			// The input of a call can be cut off at the output limit even
			// when it parses: none of them runs.
			for i, u := range run {
				results[i] = errorResult(u.ID, &toolError{Message: "not run: your message reached its output limit, so this input may be cut off; send it again, shorter"})
			}
			run = nil
		}
		turnCalls := s.runTools(ctx, t, sess.ID, run, results, p)
		calls = append(calls, turnCalls...)
		executed += len(run)
		for i := range uses {
			if results[i].Type == "" {
				results[i] = errorResult(uses[i].ID, &toolError{Message: fmt.Sprintf("not run: this turn reached its limit of %d tool calls", s.cfg.MaxToolCalls)})
			}
		}
		user := Message{Role: RoleUser, Content: results}
		history = append(history, user)
		if !persist(0, user) {
			stop, errText = StopError, "the conversation could not be stored"
			break
		}
		if budgetHit {
			stop = StopBudget
			break
		}
		if limitHit {
			stop = StopLimit
			break
		}
	}
	if lastRole == RoleUser {
		reason := stop
		if errText != "" {
			reason += ": " + errText
		}
		persist(0, closer(reason))
	}
	toolJSON := ""
	if len(calls) > 0 {
		if raw, err := json.Marshal(calls); err == nil {
			toolJSON = string(raw)
		}
	}
	at := s.now()
	if err := s.cfg.Store.AppendMessage(context.WithoutCancel(ctx), sess.ID, store.ChatMessage{
		ID: t.MessageID, Role: store.RoleAssistant, CreatedAt: at, Text: text.String(), ToolCalls: toolJSON, StopReason: stop, Error: errText, Delivered: true,
	}); err != nil {
		log.Error("the assistant's message was not stored", "error", err)
	}
	t.emit(Event{Kind: EventTurnEnd, At: at, MessageID: t.MessageID, StopReason: stop, Error: errText, Usage: &usage})
	t.finish()
	log.Info("turn ended", "stop", stop, "tool_calls", executed, "input_tokens", usage.Input, "output_tokens", usage.Output)
}

// modelError is the one line a turn ends with when the model failed.
func modelError(err error) string {
	var me *ModelError
	if errors.As(err, &me) {
		return me.Message
	}
	if errors.Is(err, context.Canceled) {
		return "the Factory is stopping"
	}
	return "the model's API failed"
}

// invalidate tells the checker that its status may be out of date.
func (s *Service) invalidate(err error) {
	var me *ModelError
	if errors.As(err, &me) && me.Unavailable {
		if inv, ok := s.cfg.Checker.(interface{ Invalidate() }); ok {
			inv.Invalidate()
		}
	}
}

// runTools runs the tool calls at once and puts their results in results, in
// the order of the calls. It returns the calls as people see them.
func (s *Service) runTools(ctx context.Context, t *Turn, sessionID string, uses []Block, results []Block, p *profile) []ToolCall {
	calls := make([]ToolCall, len(uses))
	var wg sync.WaitGroup
	for i, u := range uses {
		wg.Go(func() {
			calls[i], results[i] = s.runTool(ctx, t, sessionID, u, p)
		})
	}
	wg.Wait()
	return calls
}

// runTool runs one tool call, with its events and its audit line.
func (s *Service) runTool(ctx context.Context, t *Turn, sessionID string, u Block, p *profile) (ToolCall, Block) {
	tl := p.reg.byName[u.Name]
	tc := ToolCall{ID: u.ID, Name: u.Name, Tier: TierRead, Summary: "Calling " + u.Name}
	if tl != nil {
		tc.Tier = tl.tier
	}
	start := tc
	t.emit(Event{Kind: EventToolStart, At: s.now(), Tool: &start})
	began := time.Now()

	c := &call{session: sessionID, toolUse: u.ID, input: u.Input, deps: s.deps, sentinel: p.sentinel, payloads: t.payloads && !p.sentinel}
	var answer any
	var err error
	var result Block
	switch {
	case tl == nil:
		err = &toolError{Message: "there is no tool " + u.Name}
	case u.BadInput != "":
		// The input that streamed is cut off or malformed: it goes back as
		// it came, for the model to send again.
		raw, _ := json.Marshal(map[string]string{"INVALID_JSON": u.BadInput})
		result = Block{Type: BlockToolResult, ToolUseID: u.ID, IsError: true, Content: string(raw)}
		err = &toolError{Message: "the input is not valid JSON"}
	default:
		if verr := tl.input.validate(u.Input); verr != nil {
			err = &toolError{Message: "the input does not fit the tool's schema: " + verr.Error()}
			break
		}
		callCtx, cancel := context.WithTimeout(ctx, s.cfg.ToolTimeout)
		answer, err = tl.run(callCtx, c)
		cancel()
	}
	if err == nil {
		raw, merr := json.Marshal(answer)
		switch {
		case merr != nil:
			err = merr
		case len(raw) > maxResultBytes:
			err = &toolError{Message: "the answer is too large for the conversation; narrow the request"}
		default:
			result = Block{Type: BlockToolResult, ToolUseID: u.ID, Content: string(raw)}
		}
	}
	tc.DurationMs = float64(time.Since(began).Microseconds()) / 1000
	if err != nil {
		te := failed(err)
		if !isKnown(err) {
			s.log.Error("a tool failed", "tool", u.Name, "session", sessionID, "error", err)
		}
		if result.Type == "" {
			result = errorResult(u.ID, te)
		}
		tc.OK, tc.Error = false, orchestrator.OneLine(te.Message)
		tc.Summary = u.Name + " failed"
	} else {
		tc.OK = true
		if c.summary != "" {
			tc.Summary = orchestrator.OneLine(c.summary)
		}
		if c.change != nil {
			tc.ChangeID = c.change.ID
		}
	}
	tc.Done = true
	outcome := "ok"
	if !tc.OK {
		outcome = "error"
	}
	s.log.Info("audit", "kind", "tool", "tool", u.Name, "tier", string(tc.Tier), "outcome", outcome,
		"duration_ms", int64(tc.DurationMs), "session", sessionID)
	if aerr := s.cfg.Store.Audit(context.WithoutCancel(ctx), store.AuditEntry{
		At: s.now(), Kind: "tool", SessionID: sessionID, Tool: u.Name, Tier: string(tc.Tier), ChangeID: tc.ChangeID,
		Outcome: outcome, DurationMs: int64(tc.DurationMs), UserID: auth.Actor(ctx).ID,
	}); aerr != nil {
		s.log.Error("audit line not written", "tool", u.Name, "error", aerr)
	}
	if tc.OK && c.directive != nil {
		t.emit(Event{Kind: EventUIDirective, At: s.now(), Directive: c.directive})
	}
	if tc.OK && c.change != nil {
		t.emit(Event{Kind: EventChangeCreated, At: s.now(), Change: c.change})
	}
	end := tc
	t.emit(Event{Kind: EventToolEnd, At: s.now(), Tool: &end})
	return tc, result
}

// isKnown reports whether an error of a tool is one the model is told about
// in its own words, rather than a failure of the Factory the log explains.
func isKnown(err error) bool {
	return failed(err).Message != failed(errors.New("")).Message
}
