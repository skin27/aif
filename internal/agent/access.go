package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// ownerOf reads whose a stored conversation is: a run of the sentinel is no
// one's; a conversation of a user that names no owner (made before there
// were users) is the user local's.
func ownerOf(sess store.Session) (kind string, owner auth.User) {
	if sess.Kind == store.SessionSentinel {
		return store.SessionSentinel, auth.User{}
	}
	owner = auth.User{ID: sess.OwnerID, Name: sess.OwnerName}
	if owner.ID == "" {
		owner = auth.Local
	}
	if owner.Name == "" {
		owner.Name = owner.ID
	}
	return store.SessionUser, owner
}

// EveryOwner asks SessionsOf for the conversations of every user.
const EveryOwner = "*"

// actorOf is who the tools of a conversation's turn act as: the owner of a
// conversation of a user, and the sentinel in a run of the sentinel, so that
// its notes are by sentinel and its proposals the sentinel's.
func actorOf(sess store.Session) auth.User {
	kind, owner := ownerOf(sess)
	if kind == store.SessionSentinel {
		return auth.Sentinel
	}
	return owner
}

// SessionsOf returns the conversations of a kind (store.SessionUser or
// store.SessionSentinel) and, for store.SessionUser, of an owner (EveryOwner
// for every owner's; "" is nobody's, so none), newest first, at most
// MaxSessions.
func (s *Service) SessionsOf(ctx context.Context, kind, ownerID string) ([]Session, error) {
	f := store.SessionFilter{Kind: kind, Limit: MaxSessions}
	if kind != store.SessionSentinel {
		switch ownerID {
		case "":
			return []Session{}, nil
		case EveryOwner:
		default:
			f.OwnerID = ownerID
		}
	}
	list, err := s.cfg.Store.SessionsBy(ctx, f)
	if err != nil {
		return nil, err
	}
	out := make([]Session, 0, len(list))
	for _, sess := range list {
		out = append(out, s.sessionOf(sess))
	}
	return out, nil
}

// SessionInfo returns a conversation without its messages, or ErrNotFound.
func (s *Service) SessionInfo(ctx context.Context, id string) (Session, error) {
	sess, err := s.storedSession(ctx, id)
	if err != nil {
		return Session{}, err
	}
	return s.sessionOf(sess), nil
}

// ExternalTool is a tool of the assistant as a client outside the UI sees
// it: every tool but those of the ui tier, which only a page can follow.
type ExternalTool struct {
	Name        string
	Description string
	Tier        Tier
	// Schema is the JSON schema of its input.
	Schema json.RawMessage
}

// ExternalTools returns the tools a client outside the UI may be offered,
// sorted by name: the same names, descriptions and schemas the model has.
func (s *Service) ExternalTools() []ExternalTool {
	out := make([]ExternalTool, 0, len(s.reg.specs))
	for _, spec := range s.reg.specs {
		t := s.reg.byName[spec.Name]
		if t.tier == TierUI {
			continue
		}
		out = append(out, ExternalTool{Name: spec.Name, Description: spec.Description, Tier: t.tier, Schema: spec.Schema})
	}
	return out
}

// Caller is who calls a tool from outside the UI: the user of a token.
type Caller struct {
	User    auth.User
	TokenID string
}

// ToolResult is the outcome of a call from outside the UI.
type ToolResult struct {
	// Found is false for a tool that does not exist or is of the ui tier.
	Found bool
	Tier  Tier
	// Answer is the tool's answer, as JSON, when it did not fail.
	Answer json.RawMessage
	// Error is one line on why it failed, and ErrorJSON what the model
	// would have read: the error with its detail and diagnostics.
	Error     string
	ErrorJSON json.RawMessage
	// ChangeID is the change request a mutate tool made.
	ChangeID string
}

// CallTool runs a tool for a client outside the UI, as the caller: what a
// draft tool writes is by the caller's user, and a mutate tool proposes a
// change request of kind mcp for that user, with no conversation. It is
// audited with the user and the token, never the input. The caller's roles
// are checked by whoever calls it.
func (s *Service) CallTool(ctx context.Context, name string, input json.RawMessage, caller Caller) ToolResult {
	tl := s.reg.byName[name]
	if tl == nil || tl.tier == TierUI {
		return ToolResult{}
	}
	if len(bytes.TrimSpace(input)) == 0 || bytes.Equal(bytes.TrimSpace(input), []byte("null")) {
		input = json.RawMessage("{}")
	}
	ctx = auth.WithActor(ctx, caller.User)
	began := time.Now()
	c := &call{input: input, deps: s.deps, requester: changes.Requester{Kind: changes.ByMCP, User: caller.User}}
	var answer any
	err := tl.input.validate(input)
	if err != nil {
		err = &toolError{Message: "the input does not fit the tool's schema: " + err.Error()}
	} else {
		callCtx, cancel := context.WithTimeout(ctx, s.cfg.ToolTimeout)
		answer, err = tl.run(callCtx, c)
		cancel()
	}
	out := ToolResult{Found: true, Tier: tl.tier}
	if err == nil {
		raw, merr := json.Marshal(answer)
		switch {
		case merr != nil:
			err = merr
		case len(raw) > maxResultBytes:
			err = &toolError{Message: "the answer is too large; narrow the request"}
		default:
			out.Answer = raw
		}
	}
	if err != nil {
		te := failed(err)
		if !isKnown(err) {
			s.log.Error("a tool failed", "tool", name, "via", "mcp", "error", err)
		}
		out.Error = orchestrator.OneLine(te.Message)
		out.ErrorJSON, _ = json.Marshal(te) // a toolError always encodes
	} else if c.change != nil {
		out.ChangeID = c.change.ID
	}
	outcome := "ok"
	if err != nil {
		outcome = "error"
	}
	duration := time.Since(began).Milliseconds()
	s.log.Info("audit", "kind", "mcp", "tool", name, "tier", string(tl.tier), "outcome", outcome, "duration_ms", duration,
		"user", caller.User.ID, "token", caller.TokenID)
	if aerr := s.cfg.Store.Audit(context.WithoutCancel(ctx), store.AuditEntry{
		At: s.now(), Kind: "mcp", Tool: name, Tier: string(tl.tier), ChangeID: out.ChangeID, Outcome: outcome, DurationMs: duration,
		UserID: caller.User.ID, TokenID: caller.TokenID,
	}); aerr != nil {
		s.log.Error("audit line not written", "tool", name, "error", aerr)
	}
	return out
}
