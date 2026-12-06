package design

import (
	"time"

	"github.com/skin27/aif/internal/dil"
)

// Diagnostic is one problem a validation found. Line, Col and Length are
// known when Line is not 0.
type Diagnostic struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Message  string `json:"message"`
	Flow     string `json:"flow,omitempty"`
	Step     string `json:"step,omitempty"`
	Option   string `json:"option,omitempty"`
	Line     int    `json:"line,omitempty"`
	Col      int    `json:"col,omitempty"`
	Length   int    `json:"length,omitempty"`
}

// Validation is what the workbench found of a document. Its JSON form is
// what the store keeps of a draft.
type Validation struct {
	Valid       bool         `json:"valid"`
	Error       string       `json:"error,omitempty"`
	Diagnostics []Diagnostic `json:"diagnostics"`
	CheckedAt   time.Time    `json:"checkedAt"`
}

// Version is a version of an integration. Source, Canonical and Graph are
// set by Version, not by Versions.
type Version struct {
	Number    int
	CreatedAt time.Time
	Author    string
	Message   string
	FlowCount int
	SHA256    string
	Deployed  bool
	// ByID and ByName are the user on whose behalf it was made.
	ByID   string
	ByName string

	Source    string
	Canonical string
	Graph     *dil.Graph
	// Capabilities is the version's manifest, per flow and step, and
	// Ungrantable those of it the sandbox cannot grant.
	Capabilities []Capability
	Ungrantable  []Capability
}

// Draft is the draft of an integration.
type Draft struct {
	BaseVersion int
	Source      string
	Validation  Validation
	Graph       *dil.Graph   // nil when the source does not parse
	Changes     *dil.Changes // against the base version; nil when there is no graph
	UpdatedAt   time.Time
	// Capabilities is the draft's manifest and Ungrantable those of it the
	// sandbox cannot grant; both nil when the draft is not valid.
	Capabilities []Capability
	Ungrantable  []Capability
}

// Diff is the difference between two revisions.
type Diff struct {
	From, To string
	Lines    []dil.DiffLine
	Added    int
	Removed  int
	Changes  *dil.Changes // nil when one of the two does not parse
	// Truncated says that Lines was cut, in the diff of a review; Added
	// and Removed are the totals all the same.
	Truncated bool
}

// Note is the note of a target of an integration.
type Note struct {
	Flow      string
	Step      string
	Markdown  string
	Author    string
	UpdatedAt time.Time
	// By is the name of the user it was written for, or sentinel.
	By string
}

// NewIntegration is what Create needs.
type NewIntegration struct {
	ID      string
	Name    string
	Source  string
	Running bool
	// Author made version 1: AuthorHuman (the default) or AuthorAI.
	Author string
}

// The authors of a version or a note.
const (
	AuthorHuman = "human"
	AuthorAI    = "ai"
)

// The limits of what the service takes and gives.
const (
	// MaxSourceBytes is the largest document: at 1 MiB DIF's validation
	// alone takes about the workbench's 60 s, at 512 KiB about 30-40 s.
	MaxSourceBytes = 512 << 10
	// MaxDiagnostics is the most diagnostics in an answer.
	MaxDiagnostics = 200
	// MaxEdits is the most edits in one request.
	MaxEdits = 100
	// MaxNoteRunes is the longest note.
	MaxNoteRunes = 65536
	// RevisionDraft names the draft in a diff.
	RevisionDraft = "draft"
)
