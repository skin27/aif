package store

import (
	"context"
	"errors"
	"time"
)

// ErrDecided is returned by DecideChange for a change request that is not
// pending any more.
var ErrDecided = errors.New("the change request is decided")

// Session is a conversation with the assistant.
type Session struct {
	ID         string
	Title      string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	TokensUsed int64
	// Kind is SessionUser or SessionSentinel; "" reads as SessionUser.
	// OwnerID and OwnerName are the user whose conversation it is ("" reads
	// as LocalUser), none for a run of the sentinel. The store keeps them as
	// they are given; rows from before they were kept hold LocalUser.
	Kind      string
	OwnerID   string
	OwnerName string
}

// The kinds of a Session.
const (
	SessionUser     = "user"
	SessionSentinel = "sentinel"
)

// SessionFilter selects conversations: of a kind ("" for every kind) and an
// owner ("" for every owner), at most Limit.
type SessionFilter struct {
	Kind    string
	OwnerID string
	Limit   int
}

// The roles of a ChatMessage.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleNote      = "note"
	// RoleShare is a payload the user shared with the assistant: delivered
	// at its next turn, as a note is.
	RoleShare = "share"
)

// ChatMessage is a message of a conversation as people see it. Context and
// ToolCalls are JSON, opaque to the store, "" when there are none.
type ChatMessage struct {
	ID         string
	Role       string
	CreatedAt  time.Time
	Text       string
	Context    string
	ToolCalls  string
	StopReason string
	Error      string // for an assistant message whose turn failed
	// Delivered says whether the assistant received a note or a share;
	// true for the other roles.
	Delivered bool
	// Share is, for a share, the JSON of what was shared; "" otherwise.
	Share string
}

// TranscriptEntry is one message sent to or received from the model's API.
// Content is the JSON of its blocks, kept as it is.
type TranscriptEntry struct {
	Role      string // user or assistant
	Content   string
	Prompt    string // the fingerprint of the prompt it was made under
	CreatedAt time.Time
}

// TurnStart is what a turn of the user appends, in one transaction: the
// message as people see it, what the model receives, and the notes it
// delivers.
type TurnStart struct {
	SessionID string
	Message   ChatMessage
	Entry     TranscriptEntry
	// Title is set on the session when it has none.
	Title string
	// Delivered are the ids of the notes the entry carries.
	Delivered []string
}

// Change is a stored change request. Review is JSON, opaque to the store.
type Change struct {
	ID             string
	IntegrationID  string
	Kind           string
	Version        int
	Replicas       int // for a scale
	Status         string
	Title          string
	Rationale      string
	PayloadHash    string
	AssumedVersion int
	AssumedDesired string
	// AssumedReplicas is, for a scale, the replicas it assumes; 0 otherwise.
	AssumedReplicas int
	Review          string
	SessionID       string
	ToolUseID       string
	CreatedAt       time.Time
	DecidedAt       time.Time
	Outcome         string
	// RequestedByKind is assistant, sentinel or mcp ("" reads as
	// assistant), with the user it was proposed for (none for the sentinel).
	// DecidedByID and DecidedByName are who decided it, "" while it is
	// pending. The store keeps them as they are given; rows from before they
	// were kept hold LocalUser.
	RequestedByKind string
	RequestedByID   string
	RequestedByName string
	DecidedByID     string
	DecidedByName   string
	// Replay is, for a replay, the JSON of what it replays; "" otherwise.
	Replay string
}

// ChangeFilter selects change requests; an empty field selects all.
type ChangeFilter struct {
	Status        string
	IntegrationID string
	Limit         int
}

// AuditEntry is one line of the audit log.
type AuditEntry struct {
	At         time.Time
	Kind       string // tool, mcp, decision, payload-read, share, dry-run or replay
	SessionID  string
	Tool       string
	Tier       string
	ChangeID   string
	Outcome    string
	DurationMs int64
	// UserID is who the line is for, TokenID the token the call carried;
	// "" when none.
	UserID  string
	TokenID string
	// IntegrationID, TraceID and StateID are what a payload read, a share, a
	// dry run or a replay was about; "" when none. Never a value.
	IntegrationID string
	TraceID       string
	StateID       string
}

// Assistant is what the Factory keeps of the assistant: conversations,
// change requests and the audit log. Every method is safe for concurrent
// use; the SQLite store implements it.
type Assistant interface {
	// CreateSession stores a new conversation.
	CreateSession(ctx context.Context, s Session) error
	// Sessions returns the newest conversations first, at most limit.
	Sessions(ctx context.Context, limit int) ([]Session, error)
	// Session returns one conversation, or ErrNotFound.
	Session(ctx context.Context, id string) (Session, error)
	// SessionsBy returns the newest conversations first that f selects.
	SessionsBy(ctx context.Context, f SessionFilter) ([]Session, error)
	// DeleteSession deletes a conversation with its messages and
	// transcript, or returns ErrNotFound.
	DeleteSession(ctx context.Context, id string) error
	// Messages returns the messages of a conversation, oldest first.
	Messages(ctx context.Context, sessionID string) ([]ChatMessage, error)
	// Transcript returns what was sent to and received from the model,
	// oldest first.
	Transcript(ctx context.Context, sessionID string) ([]TranscriptEntry, error)
	// StartTurn appends the user's message of a turn. It returns ErrNotFound
	// for a conversation that does not exist.
	StartTurn(ctx context.Context, t TurnStart) error
	// AppendTranscript appends entries to the transcript and adds tokens to
	// what the conversation used, in one transaction.
	AppendTranscript(ctx context.Context, sessionID string, tokens int64, entries ...TranscriptEntry) error
	// AppendMessage appends a message as people see it. It returns
	// ErrNotFound for a conversation that does not exist.
	AppendMessage(ctx context.Context, sessionID string, m ChatMessage) error
	// PendingNotes returns the notes and shares the assistant has not
	// received yet, oldest first.
	PendingNotes(ctx context.Context, sessionID string) ([]ChatMessage, error)

	// CreateChange stores a new change request.
	CreateChange(ctx context.Context, c Change) error
	// ChangeByToolUse returns the change request a tool call of a
	// conversation made, or ErrNotFound.
	ChangeByToolUse(ctx context.Context, sessionID, toolUseID string) (Change, error)
	// Change returns one change request, or ErrNotFound.
	Change(ctx context.Context, id string) (Change, error)
	// Changes returns change requests, newest first.
	Changes(ctx context.Context, f ChangeFilter) ([]Change, error)
	// DecideChange sets the status, outcome and time of the decision of a
	// pending change request. It returns ErrDecided when it is not pending,
	// ErrNotFound when it does not exist.
	DecideChange(ctx context.Context, id, status, outcome string, at time.Time) error
	// DecideChangeBy is DecideChange by a user, whose id and name it keeps.
	DecideChangeBy(ctx context.Context, id, status, outcome string, at time.Time, byID, byName string) error

	// Audit appends a line to the audit log.
	Audit(ctx context.Context, e AuditEntry) error
	// AuditLog returns the newest lines first, at most limit.
	AuditLog(ctx context.Context, limit int) ([]AuditEntry, error)
}
