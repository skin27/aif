package agent

import (
	"errors"
	"time"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/changes"
)

// Tier is what a tool may change.
type Tier string

// The tiers of a tool, as api/openapi.yaml's ToolTier describes them.
const (
	TierRead   Tier = "read"
	TierUI     Tier = "ui"
	TierDraft  Tier = "draft"
	TierMutate Tier = "mutate"
)

// ToolCall is a call of a tool as people see it. Its JSON form is what the
// store keeps of a turn.
type ToolCall struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Tier       Tier    `json:"tier"`
	Summary    string  `json:"summary"`
	OK         bool    `json:"ok"`
	Error      string  `json:"error,omitempty"`
	DurationMs float64 `json:"durationMs"`
	ChangeID   string  `json:"changeId,omitempty"`
	// Done is false on the event that a call started.
	Done bool `json:"-"`
}

// TileFilter is the filter of the tiles.
type TileFilter struct {
	Query  string   `json:"query,omitempty"`
	States []string `json:"states,omitempty"`
}

// The actions of a UIDirective.
const (
	ActionFilterTiles = "filterTiles"
	ActionOpen        = "open"
)

// UIDirective is something the assistant asks the user's page to show.
type UIDirective struct {
	Action      string
	Filter      *TileFilter // for filterTiles; empty clears the filter
	Integration string      // for open
	Flow        string
	Step        string
}

// Context is what the user looked at when they sent a message. Its JSON form
// is what the store keeps and what the model reads.
type Context struct {
	Route       string      `json:"route,omitempty"`
	Integration string      `json:"integration,omitempty"`
	Flow        string      `json:"flow,omitempty"`
	Step        string      `json:"step,omitempty"`
	Filter      *TileFilter `json:"filter,omitempty"`
}

func (c *Context) empty() bool {
	return c.Route == "" && c.Integration == "" && c.Flow == "" && c.Step == "" &&
		(c.Filter == nil || (c.Filter.Query == "" && len(c.Filter.States) == 0))
}

// The kinds of an Event, as the stream of a turn names them.
const (
	EventTurnStart     = "turn.start"
	EventTextDelta     = "text.delta"
	EventToolStart     = "tool.start"
	EventToolEnd       = "tool.end"
	EventUIDirective   = "ui.directive"
	EventChangeCreated = "change.created"
	EventTurnEnd       = "turn.end"
)

// The stop reasons of a turn, as api/openapi.yaml's StopReason names them.
const (
	StopEnd     = "end"
	StopBudget  = "budget"
	StopLimit   = "limit"
	StopRefused = "refusal"
	StopError   = "error"
)

// Event is one event of a turn.
type Event struct {
	Kind       string
	At         time.Time
	MessageID  string          // turn.start, turn.end
	Text       string          // text.delta
	Tool       *ToolCall       // tool.start, tool.end
	Directive  *UIDirective    // ui.directive
	Change     *changes.Change // change.created
	StopReason string          // turn.end
	Error      string          // turn.end with StopError
	Usage      *Usage          // turn.end
}

// Session is a conversation.
type Session struct {
	ID          string
	Title       string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Running     bool
	TokensUsed  int64
	TokenBudget int64
	// Kind is store.SessionUser, a conversation of Owner, or
	// store.SessionSentinel, a run of the sentinel, owned by no one.
	Kind  string
	Owner auth.User
}

// ChatMessage is a message of a conversation as people see it.
type ChatMessage struct {
	ID         string
	Role       string // user, assistant, note or share
	CreatedAt  time.Time
	Text       string
	Context    *Context
	ToolCalls  []ToolCall
	StopReason string
	Error      string // for an assistant message whose turn ended in an error
	// Share is, for a share, the payload that was shared.
	Share *PayloadShare
}

// SessionDetail is a conversation with its messages.
type SessionDetail struct {
	Session
	Messages []ChatMessage
}

// Errors of Send.
var (
	// ErrNotFound: the conversation does not exist.
	ErrNotFound = errors.New("no such conversation")
	// ErrBusy: a turn of the conversation is running.
	ErrBusy = errors.New("a turn of this conversation is still running")
	// ErrBudget: the conversation used its token budget.
	ErrBudget = errors.New("the conversation used its token budget")
	// ErrStopping: the Factory is stopping.
	ErrStopping = errors.New("the Factory is stopping")
	// ErrSentinelRun: the conversation is a run of the sentinel, which no
	// one writes to.
	ErrSentinelRun = errors.New("a run of the sentinel is written to by no one")
)

// UnavailableError says that the assistant cannot answer, and why.
type UnavailableError struct{ Reason string }

func (e *UnavailableError) Error() string { return "the assistant is not available: " + e.Reason }
