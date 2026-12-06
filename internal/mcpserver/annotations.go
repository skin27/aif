package mcpserver

import (
	"strings"
	"unicode"

	"github.com/skin27/aif/internal/agent"
)

// describe returns the title and DIF's four annotations of a tool. They are
// hints a host uses to decide what to confirm with its user, chosen for the
// worst case of each tool. No tool reaches outside the Factory: every one is
// closed-world. A read tool changes nothing; a mutate tool changes nothing
// either until a person approves its change request, and each call makes
// one more; a draft tool writes, and those that replace or discard what is
// there are destructive.
func describe(t agent.ExternalTool) (string, annotations) {
	title := titles[t.Name]
	if title == "" {
		title = titleOf(t.Name)
	}
	switch t.Tier {
	case agent.TierRead:
		return title, annotations{ReadOnlyHint: true, IdempotentHint: true}
	case agent.TierDraft:
		a, ok := draftAnnotations[t.Name]
		if !ok {
			a = annotations{DestructiveHint: true}
		}
		return title, a
	default:
		return title, annotations{}
	}
}

// titles are the titles of the tools, for people.
var titles = map[string]string{
	"list_integrations":  "List the integrations",
	"get_integration":    "Get an integration",
	"get_rollout":        "Get the rollout and scaling of an integration",
	"get_graph":          "Get the graph of a version",
	"get_source":         "Get the DIL source of a version or draft",
	"get_stats":          "Get the counts of an integration per minute",
	"get_errors":         "Get the recent failures of an integration",
	"search_catalog":     "Search the step catalog",
	"get_catalog_step":   "Get a step of the catalog",
	"validate":           "Validate a DIL document",
	"test":               "Run the tests of a DIL document",
	"trace":              "Trace a message through a flow",
	"diff":               "Diff two revisions of an integration",
	"create_integration": "Create a stopped integration",
	"write_draft":        "Write the draft of an integration",
	"edit_draft":         "Edit options in the draft of an integration",
	"save_draft":         "Save the draft as a version",
	"discard_draft":      "Discard the draft of an integration",
	"set_note":           "Write a note",
	"propose_deploy":     "Propose to deploy a version",
	"propose_play":       "Propose to start an integration",
	"propose_stop":       "Propose to stop an integration",
	"propose_scale":      "Propose to scale an integration",
}

// draftAnnotations are the annotations of the draft tools.
var draftAnnotations = map[string]annotations{
	// A new integration, stopped; the same call again is refused.
	"create_integration": {},
	// It replaces the draft's source; the same document again changes
	// nothing more.
	"write_draft": {DestructiveHint: true, IdempotentHint: true},
	// It changes options of the draft, which stays.
	"edit_draft": {IdempotentHint: true},
	// A new version; the same call again finds no change.
	"save_draft": {},
	// It deletes the draft; a second call finds none.
	"discard_draft": {DestructiveHint: true, IdempotentHint: true},
	// It replaces a note of an agent.
	"set_note": {DestructiveHint: true, IdempotentHint: true},
}

// titleOf makes a title of a tool's name: "get_errors" is "Get errors".
func titleOf(name string) string {
	words := strings.ReplaceAll(name, "_", " ")
	r := []rune(words)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}
