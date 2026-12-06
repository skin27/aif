package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
)

// The bounds of what the read tools answer.
const (
	maxListed        = 100
	maxVersions      = 20
	maxNotes         = 20
	maxNoteBytes     = 4096
	maxGraphSteps    = 500
	maxSourceAnswer  = 64 << 10
	maxSourceLines   = 2000
	maxBuckets       = 60
	maxErrorsAnswer  = 50
	maxCatalogListed = 50
	maxOptions       = 100
	maxExamples      = 3
	maxExampleBytes  = 4096
	maxDiagnostics   = 50
	maxDiffLines     = 400
	maxTraceBody     = 4096
	maxTraceSteps    = 50
	maxTextBytes     = 1000
	maxDocumentRunes = design.MaxSourceBytes
)

// The patterns of the inputs.
const (
	idPattern       = `^[a-z][a-z0-9-]{0,38}[a-z0-9]$|^[a-z]$`
	revisionPattern = `^([1-9][0-9]{0,8}|draft)$`
)

var states = []string{"stopped", "starting", "running", "degraded", "failed", "stopping"}

func idSchema() *schema {
	return str("The id of the integration, such as orders.", 40).matching(idPattern)
}

func revisionSchema(desc string) *schema {
	return str(desc, 10).matching(revisionPattern)
}

func statesSchema() *schema {
	return array("Only integrations in one of these states.", 6, enum("A state.", states...))
}

func sourceSchema() *schema {
	return str("A whole DIL document: .dil text, or DIL JSON, YAML or XML.", maxDocumentRunes)
}

func readTools() []*tool {
	return []*tool{
		{
			name: "list_integrations", tier: TierRead,
			description: "List the integrations of the Factory with their state, deployed version, draft and counts. " +
				"Call this first to find integrations by name or state, for example to see what is failing.",
			input: object(nil, map[string]*schema{
				"query":  str("Free text over name and id, as the tile filter takes it.", 200),
				"states": statesSchema(),
			}),
			run: listIntegrations,
		},
		{
			name: "get_integration", tier: TierRead,
			description: "Read one integration: its state, flows with their counts, runtime instances, versions and notes. " +
				"Call this before you explain, change or propose anything about an integration.",
			input: object([]string{"integration"}, map[string]*schema{"integration": idSchema()}),
			run:   getIntegration,
		},
		{
			name: "get_rollout", tier: TierRead,
			description: "Read how an integration is scaled and rolled out: its scaling class and bounds, the instances it " +
				"should run and those ready, the last deploy as it reached the instances (progressing, or reverted or " +
				"failed with the reason), and each instance with the version it runs and where.",
			input: object([]string{"integration"}, map[string]*schema{"integration": idSchema()}),
			run:   getRollout,
		},
		{
			name: "get_graph", tier: TierRead,
			description: "Read the structure of a revision of an integration: its flows, their steps (function, kind, links, " +
				"the names of their options) and the links between flows. Option values are in get_source.",
			input: object([]string{"integration"}, map[string]*schema{
				"integration": idSchema(),
				"revision":    revisionSchema("A version number, or draft. The deployed version when left out."),
			}),
			run: getGraph,
		},
		{
			name: "get_source", tier: TierRead,
			description: "Read the DIL source of a revision of an integration, in lines. Call this when you need option " +
				"values or the exact text, for example before you write a draft.",
			input: object([]string{"integration"}, map[string]*schema{
				"integration": idSchema(),
				"revision":    revisionSchema("A version number, or draft. The deployed version when left out."),
				"fromLine":    integer("The first line to return, from 1.", 1, 1_000_000),
				"maxLines":    integer("How many lines to return at most; 400 when left out.", 1, maxSourceLines),
			}),
			run: getSource,
		},
		{
			name: "get_stats", tier: TierRead,
			description: "Read what an integration, or one of its flows, processed and failed per minute over the last " +
				"minutes. Call this to see whether and since when something fails or slows down.",
			input: object([]string{"integration"}, map[string]*schema{
				"integration": idSchema(),
				"flow":        str("Only this flow.", 200),
				"minutes":     integer("How many minutes back; 60 when left out.", 1, 1440),
			}),
			run: getStats,
		},
		{
			name: "get_errors", tier: TierRead,
			description: "Read the most recent failures the running runtimes of an integration recorded: when, which flow " +
				"and step, the error class and text, and what handled it. Call this to find out why an integration fails.",
			input: object([]string{"integration"}, map[string]*schema{
				"integration": idSchema(),
				"flow":        str("Only the failures of this flow.", 200),
				"last":        integer("How many of the most recent failures; 20 when left out.", 1, maxErrorsAnswer),
			}),
			run: getErrors,
		},
		{
			name: "search_catalog", tier: TierRead,
			description: "Search the step catalog of the runtime: the functions a step can use, such as timer, https or " +
				"setbody. Call this to find the step for a job before you write DIL.",
			input: object(nil, map[string]*schema{
				"query": str("Words to look for in the name, pattern and description.", 200),
				"kind":  enum("Only steps of this kind.", "source", "action", "router", "sink"),
			}),
			run: searchCatalog,
		},
		{
			name: "get_catalog_step", tier: TierRead,
			description: "Read one step of the catalog: its options with types and defaults, and examples in DIL. Call this " +
				"before you use a step whose options you do not know.",
			input: object([]string{"name"}, map[string]*schema{"name": str("The name of the step, such as https.", 100)}),
			run:   getCatalogStep,
		},
		{
			name: "validate", tier: TierRead,
			description: "Validate a DIL document in the workbench: its diagnostics, and the capabilities it needs " +
				"(hosts, files, environment variables). Call this on every document before you write it as a draft.",
			input: object([]string{"source"}, map[string]*schema{"source": sourceSchema()}),
			run:   validateTool,
		},
		{
			name: "test", tier: TierRead,
			description: "Run the test blocks of a DIL document in the workbench's sandbox and report which pass. Call this " +
				"before you propose to deploy a version that has tests.",
			input: object([]string{"source"}, map[string]*schema{"source": sourceSchema()}),
			run:   testTool,
		},
		{
			name: "trace", tier: TierRead,
			description: "Run one message through a flow of a DIL document in the workbench's sandbox and show the body " +
				"before and after each step. Flows that reach outside systems are refused.",
			input: object([]string{"source"}, map[string]*schema{
				"source": sourceSchema(),
				"flow":   str("The flow to trace, needed when the document has several.", 200),
				"body":   str("The body of the message.", 64<<10),
				"headers": array("Headers of the message.", 50, object([]string{"name", "value"}, map[string]*schema{
					"name":  str("The header name.", 200),
					"value": &schema{Type: []string{"string"}, Description: "The header value.", MaxLength: 4096},
				})),
			}),
			run: traceTool,
		},
		{
			name: "diff", tier: TierRead,
			description: "Compare two revisions of an integration: the changed lines of their canonical DIL and what changed " +
				"in flows and steps. Call this to show what a draft or a version changes.",
			input: object([]string{"integration", "from", "to"}, map[string]*schema{
				"integration": idSchema(),
				"from":        revisionSchema("A version number, or draft."),
				"to":          revisionSchema("A version number, or draft."),
			}),
			run: diffTool,
		},
	}
}

type integrationRow struct {
	ID            string     `json:"id"`
	Name          *untrusted `json:"name"`
	State         string     `json:"state"`
	DesiredState  string     `json:"desiredState"`
	Reason        *untrusted `json:"reason,omitempty"`
	Version       int        `json:"version"`
	LatestVersion int        `json:"latestVersion"`
	HasDraft      bool       `json:"hasDraft"`
	Processed     int64      `json:"processed"`
	Failed        int64      `json:"failed"`
	InFlight      int64      `json:"inFlight"`
	LastFailedAt  string     `json:"lastFailedAt,omitempty"`
	// Replicas is how many instances run while it runs; Scaling its class.
	Replicas      int    `json:"replicas"`
	ReplicasReady int    `json:"replicasReady"`
	Scaling       string `json:"scaling"`
	Rollout       string `json:"rollout,omitempty"` // the phase of the last rollout, when there is one
}

func rowOf(s fleet.Summary) integrationRow {
	return integrationRow{
		ID: s.ID, Name: data(s.Name, 200), State: string(s.State), DesiredState: string(s.Desired), Reason: data(s.Reason, 300),
		Version: s.Version, LatestVersion: s.LatestVersion, HasDraft: s.HasDraft,
		Replicas: s.Replicas, ReplicasReady: s.ReplicasReady, Scaling: s.Scaling.Class, Rollout: s.Rollout.Phase,
		Processed: s.Counters.Processed, Failed: s.Counters.Failed, InFlight: s.Counters.InFlight, LastFailedAt: stamp(s.LastFailedAt),
	}
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// matches is the tile filter: free text over name and id, and states.
func matches(s fleet.Summary, query string, wanted []string) bool {
	if len(wanted) > 0 && !slices.Contains(wanted, string(s.State)) {
		return false
	}
	q := strings.ToLower(strings.TrimSpace(query))
	return q == "" || strings.Contains(strings.ToLower(s.Name), q) || strings.Contains(s.ID, q)
}

func listIntegrations(_ context.Context, c *call) (any, error) {
	var in struct {
		Query  string   `json:"query"`
		States []string `json:"states"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	all := c.deps.fleet.List()
	out := struct {
		Integrations []integrationRow `json:"integrations"`
		Total        int              `json:"total"`
		Truncated    bool             `json:"truncated"`
	}{Integrations: []integrationRow{}}
	for _, s := range all {
		if !matches(s, in.Query, in.States) {
			continue
		}
		out.Total++
		if len(out.Integrations) == maxListed {
			out.Truncated = true
			continue
		}
		out.Integrations = append(out.Integrations, rowOf(s))
	}
	c.summary = fmt.Sprintf("Listed %d of %d integrations", out.Total, len(all))
	return out, nil
}

type integrationIn struct {
	Integration string `json:"integration"`
}

func getIntegration(ctx context.Context, c *call) (any, error) {
	var in integrationIn
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	d, err := c.deps.fleet.Get(in.Integration)
	if err != nil {
		return nil, err
	}
	type flowRow struct {
		ID           any    `json:"id"`
		Entry        bool   `json:"entry"`
		State        any    `json:"state"`
		Source       any    `json:"source,omitempty"`
		Processed    int64  `json:"processed"`
		Failed       int64  `json:"failed"`
		InFlight     int64  `json:"inFlight"`
		LastFailedAt string `json:"lastFailedAt,omitempty"`
	}
	type instanceRow struct {
		ID       any        `json:"id"`
		Version  int        `json:"version,omitempty"`
		State    string     `json:"state"`
		Restarts int        `json:"restarts"`
		Reason   *untrusted `json:"reason,omitempty"`
	}
	type versionRow struct {
		Number    int        `json:"number"`
		Author    string     `json:"author"`
		Message   *untrusted `json:"message,omitempty"`
		Deployed  bool       `json:"deployed"`
		FlowCount int        `json:"flowCount"`
		CreatedAt string     `json:"createdAt"`
	}
	type noteRow struct {
		Flow     any        `json:"flow,omitempty"`
		Step     any        `json:"step,omitempty"`
		Author   string     `json:"author"`
		Markdown *untrusted `json:"markdown"`
	}
	out := struct {
		integrationRow
		Flows             []flowRow     `json:"flows"`
		Instances         []instanceRow `json:"instances"`
		Versions          []versionRow  `json:"versions"`
		VersionsTruncated bool          `json:"versionsTruncated,omitempty"`
		Notes             []noteRow     `json:"notes"`
		NotesTruncated    bool          `json:"notesTruncated,omitempty"`
	}{integrationRow: rowOf(d.Summary), Flows: []flowRow{}, Instances: []instanceRow{}, Versions: []versionRow{}, Notes: []noteRow{}}
	for _, f := range d.Flows {
		out.Flows = append(out.Flows, flowRow{
			ID: ident(f.ID), Entry: f.Entry, State: ident(f.State), Source: ident(f.Source),
			Processed: f.Counters.Processed, Failed: f.Counters.Failed, InFlight: f.Counters.InFlight, LastFailedAt: stamp(f.LastFailedAt),
		})
	}
	for _, in := range d.Instances {
		out.Instances = append(out.Instances, instanceRow{ID: ident(in.ID), Version: in.Version, State: string(in.State), Restarts: in.Restarts, Reason: data(in.Reason, 300)})
	}
	versions, err := c.deps.design.Versions(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	for _, v := range versions {
		if len(out.Versions) == maxVersions {
			out.VersionsTruncated = true
			break
		}
		out.Versions = append(out.Versions, versionRow{
			Number: v.Number, Author: v.Author, Message: data(v.Message, 500), Deployed: v.Deployed, FlowCount: v.FlowCount, CreatedAt: stamp(v.CreatedAt),
		})
	}
	notes, err := c.deps.design.Notes(ctx, d.ID)
	if err != nil {
		return nil, err
	}
	for _, n := range notes {
		if len(out.Notes) == maxNotes {
			out.NotesTruncated = true
			break
		}
		out.Notes = append(out.Notes, noteRow{Flow: ident(n.Flow), Step: ident(n.Step), Author: n.Author, Markdown: data(n.Markdown, maxNoteBytes)})
	}
	c.summary = fmt.Sprintf("Read %s (%s, v%d)", d.ID, d.State, d.Version)
	return out, nil
}

// rolloutView is what get_rollout answers.
type rolloutView struct {
	Integration  string `json:"integration"`
	Version      int    `json:"version"`
	State        string `json:"state"`
	DesiredState string `json:"desiredState"`
	Scaling      struct {
		Class       string     `json:"class"`
		Reason      *untrusted `json:"reason,omitempty"`
		MinReplicas int        `json:"minReplicas"`
		MaxReplicas int        `json:"maxReplicas"`
	} `json:"scaling"`
	Replicas struct {
		Set     int `json:"set"`
		Desired int `json:"desired"`
		Ready   int `json:"ready"`
	} `json:"replicas"`
	Rollout   *rolloutRow    `json:"rollout"`
	Note      string         `json:"note,omitempty"`
	Instances []instanceInfo `json:"instances"`
}

type rolloutRow struct {
	FromVersion int        `json:"fromVersion,omitempty"`
	ToVersion   int        `json:"toVersion"`
	Phase       string     `json:"phase"`
	Reason      *untrusted `json:"reason,omitempty"`
	Updated     int        `json:"updated"` // instances that run toVersion now
	Ready       int        `json:"ready"`   // of those, the ready ones
	StartedAt   string     `json:"startedAt"`
	EndedAt     string     `json:"endedAt,omitempty"`
}

type instanceInfo struct {
	ID        any        `json:"id"`
	Version   int        `json:"version"`
	Node      any        `json:"node,omitempty"`
	State     string     `json:"state"`
	Restarts  int        `json:"restarts"`
	StartedAt string     `json:"startedAt,omitempty"`
	Reason    *untrusted `json:"reason,omitempty"`
}

func getRollout(_ context.Context, c *call) (any, error) {
	var in integrationIn
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	d, err := c.deps.fleet.Get(in.Integration)
	if err != nil {
		return nil, err
	}
	out := rolloutView{Integration: d.ID, Version: d.Version, State: string(d.State), DesiredState: string(d.Desired), Instances: []instanceInfo{}}
	out.Scaling.Class, out.Scaling.Reason = d.Scaling.Class, data(d.Scaling.Reason, 300)
	out.Scaling.MinReplicas, out.Scaling.MaxReplicas = d.Scaling.Min, d.Scaling.Max
	out.Replicas.Set, out.Replicas.Desired, out.Replicas.Ready = d.Replicas, d.ReplicasDesired, d.ReplicasReady
	if r := d.Rollout; r.Active() {
		out.Rollout = &rolloutRow{
			FromVersion: r.From, ToVersion: r.To, Phase: r.Phase, Reason: data(r.Reason, 500),
			Updated: r.Updated, Ready: r.Ready, StartedAt: stamp(r.StartedAt), EndedAt: stamp(r.EndedAt),
		}
	} else {
		out.Note = "no rollout to show: no version was deployed while the integration ran"
	}
	for _, i := range d.Instances {
		var node any
		if i.Node != "" {
			node = ident(i.Node)
		}
		out.Instances = append(out.Instances, instanceInfo{
			ID: ident(i.ID), Version: i.Version, Node: node, State: string(i.State), Restarts: i.Restarts,
			StartedAt: stamp(i.StartedAt), Reason: data(i.Reason, 300),
		})
	}
	phase := "no rollout"
	if out.Rollout != nil {
		phase = "rollout " + out.Rollout.Phase
	}
	c.summary = fmt.Sprintf("Read the rollout of %s (%s, %d of %d ready)", d.ID, phase, d.ReplicasReady, d.ReplicasDesired)
	return out, nil
}

type revisionIn struct {
	Integration string `json:"integration"`
	Revision    string `json:"revision"`
}

// revision resolves a revision of a tool's input: the deployed version when
// none is given.
func (in revisionIn) revision(c *call) (string, error) {
	if in.Revision != "" {
		return in.Revision, nil
	}
	d, err := c.deps.fleet.Get(in.Integration)
	if err != nil {
		return "", err
	}
	return strconv.Itoa(d.Version), nil
}

// revisionOf reads a revision: its source, and its graph when it parses.
func revisionOf(ctx context.Context, c *call, id, rev string) (string, *dil.Graph, error) {
	if rev == "draft" {
		d, err := c.deps.design.Draft(ctx, id)
		if err != nil {
			return "", nil, err
		}
		return d.Source, d.Graph, nil
	}
	n, err := strconv.Atoi(rev)
	if err != nil {
		return "", nil, &toolError{Message: "a revision is a version number or draft"}
	}
	v, err := c.deps.design.Version(ctx, id, n)
	if err != nil {
		return "", nil, err
	}
	return v.Source, v.Graph, nil
}

func getGraph(ctx context.Context, c *call) (any, error) {
	var in revisionIn
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	rev, err := in.revision(c)
	if err != nil {
		return nil, err
	}
	_, g, err := revisionOf(ctx, c, in.Integration, rev)
	if err != nil {
		return nil, err
	}
	type stepRow struct {
		ID        any   `json:"id"`
		Kind      any   `json:"kind"`
		Function  any   `json:"function"`
		Options   []any `json:"options,omitempty"`
		Links     []any `json:"links,omitempty"`
		ErrorStep any   `json:"errorStep,omitempty"`
	}
	type flowRow struct {
		ID     any       `json:"id"`
		Entry  bool      `json:"entry"`
		Source any       `json:"source,omitempty"`
		Steps  []stepRow `json:"steps"`
	}
	type linkRow struct {
		From any `json:"from"`
		Step any `json:"step"`
		To   any `json:"to"`
		Kind any `json:"kind"`
	}
	out := struct {
		Revision  string    `json:"revision"`
		Parses    bool      `json:"parses"`
		Flows     []flowRow `json:"flows"`
		Links     []linkRow `json:"links"`
		Truncated bool      `json:"truncated"`
	}{Revision: rev, Flows: []flowRow{}, Links: []linkRow{}}
	steps := 0
	if g != nil {
		out.Parses = true
		for _, f := range g.Flows {
			row := flowRow{ID: ident(f.ID), Entry: f.Entry, Source: ident(f.Source), Steps: []stepRow{}}
			for _, s := range f.Steps {
				if steps == maxGraphSteps {
					out.Truncated = true
					break
				}
				steps++
				sr := stepRow{ID: ident(s.ID), Kind: ident(s.Kind), Function: ident(s.Function), ErrorStep: ident(s.ErrorStep)}
				for _, opt := range s.Options {
					sr.Options = append(sr.Options, ident(opt.Name))
				}
				for _, l := range s.Links {
					sr.Links = append(sr.Links, ident(l.Target))
				}
				row.Steps = append(row.Steps, sr)
			}
			out.Flows = append(out.Flows, row)
		}
		for _, l := range g.Links {
			if len(out.Links) == maxGraphSteps {
				out.Truncated = true
				break
			}
			out.Links = append(out.Links, linkRow{From: ident(l.From), Step: ident(l.Step), To: ident(l.To), Kind: ident(l.Kind)})
		}
	}
	c.summary = fmt.Sprintf("Read the graph of %s %s: %d flows", in.Integration, revisionName(rev), len(out.Flows))
	return out, nil
}

func revisionName(rev string) string {
	if rev == "draft" {
		return "(draft)"
	}
	return "v" + rev
}

func getSource(ctx context.Context, c *call) (any, error) {
	var in struct {
		revisionIn
		FromLine int `json:"fromLine"`
		MaxLines int `json:"maxLines"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	rev, err := in.revision(c)
	if err != nil {
		return nil, err
	}
	source, _, err := revisionOf(ctx, c, in.Integration, rev)
	if err != nil {
		return nil, err
	}
	from, limit := max(in.FromLine, 1), in.MaxLines
	if limit == 0 {
		limit = 400
	}
	lines := strings.SplitAfter(source, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	var b strings.Builder
	shown := 0
	for i := from - 1; i < len(lines) && shown < limit; i++ {
		if b.Len()+len(lines[i]) > maxSourceAnswer {
			break
		}
		b.WriteString(lines[i])
		shown++
	}
	out := struct {
		Revision   string     `json:"revision"`
		FromLine   int        `json:"fromLine"`
		Lines      int        `json:"lines"`
		TotalLines int        `json:"totalLines"`
		Truncated  bool       `json:"truncated"`
		Source     *untrusted `json:"source"`
	}{Revision: rev, FromLine: from, Lines: shown, TotalLines: len(lines), Source: &untrusted{Text: b.String()}}
	out.Truncated = from-1+shown < len(lines)
	c.summary = fmt.Sprintf("Read %d lines of the source of %s %s", shown, in.Integration, revisionName(rev))
	return out, nil
}

func getStats(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		Flow        string `json:"flow"`
		Minutes     int    `json:"minutes"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if in.Minutes == 0 {
		in.Minutes = 60
	}
	buckets, err := c.deps.fleet.Stats(ctx, in.Integration, in.Flow, in.Minutes)
	if err != nil {
		return nil, err
	}
	type bucketRow struct {
		Start       string `json:"start"`
		Processed   int64  `json:"processed"`
		Failed      int64  `json:"failed"`
		InFlightMax int64  `json:"inFlightMax"`
	}
	out := struct {
		Minutes   int         `json:"minutes"`
		Processed int64       `json:"processed"`
		Failed    int64       `json:"failed"`
		Buckets   []bucketRow `json:"buckets"`
		Truncated bool        `json:"truncated"`
		Note      string      `json:"note"`
	}{Minutes: in.Minutes, Buckets: []bucketRow{}, Note: "buckets are the minutes in which something was counted, the most recent last"}
	var busy []bucketRow
	for _, b := range buckets {
		out.Processed += b.Processed
		out.Failed += b.Failed
		if b.Processed > 0 || b.Failed > 0 || b.InFlightMax > 0 {
			busy = append(busy, bucketRow{Start: stamp(b.Start), Processed: b.Processed, Failed: b.Failed, InFlightMax: b.InFlightMax})
		}
	}
	if len(busy) > maxBuckets {
		busy, out.Truncated = busy[len(busy)-maxBuckets:], true
	}
	out.Buckets = append(out.Buckets, busy...)
	what := in.Integration
	if in.Flow != "" {
		what += "/" + in.Flow
	}
	c.summary = fmt.Sprintf("Read %d minutes of %s: %d processed, %d failed", in.Minutes, what, out.Processed, out.Failed)
	return out, nil
}

func getErrors(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		Flow        string `json:"flow"`
		Last        int    `json:"last"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	if in.Last == 0 {
		in.Last = 20
	}
	d, err := c.deps.fleet.Get(in.Integration)
	if err != nil {
		return nil, err
	}
	monitors, err := c.deps.fleet.Monitors(in.Integration)
	if err != nil {
		return nil, err
	}
	// A record is about a flow of what is deployed, or it is dropped: the
	// runtime writes it, and nothing else bounds what it says.
	flows := map[string]bool{}
	if v, err := c.deps.design.Version(ctx, d.ID, d.Version); err == nil && v.Graph != nil {
		for _, f := range v.Graph.Flows {
			flows[f.ID] = true
		}
	}
	type errorRow struct {
		Time     string     `json:"time"`
		Instance any        `json:"instance"`
		Flow     *untrusted `json:"flow"`
		Step     *untrusted `json:"step,omitempty"`
		Class    *untrusted `json:"class,omitempty"`
		Error    *untrusted `json:"error,omitempty"`
		Handler  *untrusted `json:"handler,omitempty"`
		Attempts int        `json:"attempts,omitempty"`
		Outcome  *untrusted `json:"outcome,omitempty"`
		at       time.Time
	}
	type unreachable struct {
		Instance string     `json:"-"`
		Name     any        `json:"instance"`
		Error    *untrusted `json:"error"`
	}
	out := struct {
		Errors      []errorRow    `json:"errors"`
		Truncated   bool          `json:"truncated"`
		Dropped     int           `json:"dropped,omitempty"`
		Unreachable []unreachable `json:"unreachable,omitempty"`
		Note        string        `json:"note,omitempty"`
	}{Errors: []errorRow{}}
	if len(monitors) == 0 {
		out.Note = "no runtime of this integration runs now, so none can be asked; failures are kept by a runtime and gone with it"
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, m := range monitors {
		wg.Go(func() {
			records, err := c.deps.runtimes.Errors(ctx, m.URL, in.Flow, in.Last)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				out.Unreachable = append(out.Unreachable, unreachable{Instance: m.Instance, Name: ident(m.Instance), Error: data(err.Error(), 300)})
				return
			}
			for _, r := range records {
				if !flows[r.Flow] {
					out.Dropped++
					continue
				}
				out.Errors = append(out.Errors, errorRow{
					Time: r.Time.UTC().Format(time.RFC3339Nano), Instance: ident(m.Instance), Flow: data(r.Flow, 200),
					Step: data(r.Step, 200), Class: data(r.Class, 200), Error: data(r.Error, maxTextBytes),
					Handler: data(r.Handler, 200), Attempts: r.Attempts, Outcome: data(r.Outcome, 50), at: r.Time,
				})
			}
		})
	}
	wg.Wait()
	slices.SortStableFunc(out.Errors, func(a, b errorRow) int { return a.at.Compare(b.at) })
	slices.SortFunc(out.Unreachable, func(a, b unreachable) int { return strings.Compare(a.Instance, b.Instance) })
	if len(out.Errors) > in.Last {
		out.Errors, out.Truncated = out.Errors[len(out.Errors)-in.Last:], true
	}
	if out.Dropped > 0 {
		out.Note = "failures of flows the deployed version does not have were left out"
	}
	c.summary = fmt.Sprintf("Read %d recent failures of %s", len(out.Errors), in.Integration)
	return out, nil
}

// literalOf is a JSON literal of the catalog: a number or boolean as it is,
// a string as a name, anything else as untrusted text.
func literalOf(raw json.RawMessage) any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	switch raw[0] {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return ident(s)
		}
		return nil
	case '{', '[':
		return data(string(raw), 500)
	}
	return raw
}

func searchCatalog(ctx context.Context, c *call) (any, error) {
	var in struct {
		Query string `json:"query"`
		Kind  string `json:"kind"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	items, err := c.deps.design.Catalog(ctx)
	if err != nil {
		return nil, err
	}
	type itemRow struct {
		Name        any        `json:"name"`
		Kind        any        `json:"kind"`
		Tier        any        `json:"tier"`
		Pattern     any        `json:"pattern,omitempty"`
		Description *untrusted `json:"description,omitempty"`
	}
	words := strings.Fields(strings.ToLower(in.Query))
	out := struct {
		Steps     []itemRow `json:"steps"`
		Total     int       `json:"total"`
		Truncated bool      `json:"truncated"`
	}{Steps: []itemRow{}}
	for _, it := range items {
		if in.Kind != "" && it.Kind != in.Kind {
			continue
		}
		text := strings.ToLower(it.Name + " " + it.Pattern + " " + it.Description)
		found := true
		for _, w := range words {
			found = found && strings.Contains(text, w)
		}
		if !found {
			continue
		}
		out.Total++
		if len(out.Steps) == maxCatalogListed {
			out.Truncated = true
			continue
		}
		out.Steps = append(out.Steps, itemRow{
			Name: ident(it.Name), Kind: ident(it.Kind), Tier: ident(it.Tier), Pattern: ident(it.Pattern), Description: data(it.Description, 300),
		})
	}
	c.summary = fmt.Sprintf("Found %d steps in the catalog", out.Total)
	return out, nil
}

func getCatalogStep(ctx context.Context, c *call) (any, error) {
	var in struct {
		Name string `json:"name"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	entry, err := c.deps.design.CatalogEntry(ctx, in.Name)
	if err != nil {
		return nil, err
	}
	type optionRow struct {
		Name        any        `json:"name"`
		Type        any        `json:"type"`
		Required    bool       `json:"required,omitempty"`
		Default     any        `json:"default,omitempty"`
		Enum        []any      `json:"enum,omitempty"`
		Description *untrusted `json:"description,omitempty"`
	}
	type stepRow struct {
		Kind             any          `json:"kind"`
		Tier             any          `json:"tier"`
		Description      *untrusted   `json:"description,omitempty"`
		Options          []optionRow  `json:"options"`
		OptionsTruncated bool         `json:"optionsTruncated,omitempty"`
		Examples         []*untrusted `json:"examples"`
	}
	out := struct {
		Name  any       `json:"name"`
		Steps []stepRow `json:"steps"`
	}{Name: ident(entry.Name), Steps: []stepRow{}}
	for _, s := range entry.Steps {
		row := stepRow{Kind: ident(s.Kind), Tier: ident(s.Tier), Description: data(s.Description, 2000), Options: []optionRow{}, Examples: []*untrusted{}}
		for _, o := range s.Options {
			if len(row.Options) == maxOptions {
				row.OptionsTruncated = true
				break
			}
			opt := optionRow{Name: ident(o.Name), Type: ident(o.Type), Required: o.Required, Description: data(o.Description, 500), Default: literalOf(o.Default)}
			for _, e := range o.Enum {
				if len(opt.Enum) == 50 {
					break
				}
				opt.Enum = append(opt.Enum, literalOf(e))
			}
			row.Options = append(row.Options, opt)
		}
		for _, ex := range s.Examples {
			if len(row.Examples) == maxExamples {
				break
			}
			row.Examples = append(row.Examples, data(ex.DIL, maxExampleBytes))
		}
		out.Steps = append(out.Steps, row)
	}
	c.summary = "Read the catalog step " + cut(in.Name, 100)
	return out, nil
}

type diagnosticView struct {
	Severity string     `json:"severity"`
	Code     any        `json:"code"`
	Message  *untrusted `json:"message"`
	Flow     any        `json:"flow,omitempty"`
	Step     any        `json:"step,omitempty"`
	Option   any        `json:"option,omitempty"`
	Line     int        `json:"line,omitempty"`
}

func diagnosticViews(list []design.Diagnostic) []diagnosticView {
	out := []diagnosticView{}
	for _, d := range list {
		if len(out) == maxDiagnostics {
			break
		}
		out = append(out, diagnosticView{
			Severity: d.Severity, Code: ident(d.Code), Message: data(d.Message, maxTextBytes),
			Flow: ident(d.Flow), Step: ident(d.Step), Option: ident(d.Option), Line: d.Line,
		})
	}
	return out
}

type validationView struct {
	Valid       bool             `json:"valid"`
	Error       *untrusted       `json:"error,omitempty"`
	Diagnostics []diagnosticView `json:"diagnostics"`
	Truncated   bool             `json:"diagnosticsTruncated,omitempty"`
}

func validationOf(v design.Validation) validationView {
	return validationView{
		Valid: v.Valid, Error: data(v.Error, maxTextBytes), Diagnostics: diagnosticViews(v.Diagnostics),
		Truncated: len(v.Diagnostics) > maxDiagnostics,
	}
}

func validateTool(ctx context.Context, c *call) (any, error) {
	var in struct {
		Source string `json:"source"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	v, caps, err := c.deps.design.Check(ctx, in.Source)
	if err != nil {
		return nil, err
	}
	if len(caps) > maxOptions {
		caps = caps[:maxOptions]
	}
	type capabilityRow struct {
		Flow   any        `json:"flow,omitempty"`
		Step   any        `json:"step,omitempty"`
		Kind   any        `json:"kind"`
		Target *untrusted `json:"target"`
	}
	out := struct {
		validationView
		Capabilities []capabilityRow `json:"capabilities"`
	}{validationOf(v), []capabilityRow{}}
	for _, cp := range caps {
		out.Capabilities = append(out.Capabilities, capabilityRow{Flow: ident(cp.Flow), Step: ident(cp.Step), Kind: ident(cp.Kind), Target: data(cp.Target, 500)})
	}
	errs := 0
	for _, d := range v.Diagnostics {
		if d.Severity == "error" {
			errs++
		}
	}
	if v.Valid {
		c.summary = fmt.Sprintf("Validated a document: valid, %d capabilities", len(caps))
	} else {
		c.summary = fmt.Sprintf("Validated a document: not valid, %d errors", errs)
	}
	return out, nil
}

func testTool(ctx context.Context, c *call) (any, error) {
	var in struct {
		Source string `json:"source"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	r, err := c.deps.design.Test(ctx, in.Source)
	if err != nil {
		return nil, err
	}
	type resultRow struct {
		Name     *untrusted   `json:"name"`
		Flow     any          `json:"flow,omitempty"`
		Passed   bool         `json:"passed"`
		Failures []*untrusted `json:"failures,omitempty"`
	}
	out := struct {
		Total   int         `json:"total"`
		Passed  int         `json:"passed"`
		Failed  int         `json:"failed"`
		Results []resultRow `json:"results"`
	}{Total: r.Total, Passed: r.Passed, Failed: r.Failed, Results: []resultRow{}}
	for _, res := range r.Results {
		if len(out.Results) == maxDiagnostics {
			break
		}
		row := resultRow{Name: data(res.Name, 300), Flow: ident(res.Flow), Passed: res.Passed}
		for _, f := range res.Failures {
			row.Failures = append(row.Failures, data(f, maxTextBytes))
		}
		out.Results = append(out.Results, row)
	}
	c.summary = fmt.Sprintf("Ran the tests of a document: %d passed, %d failed", r.Passed, r.Failed)
	return out, nil
}

func traceTool(ctx context.Context, c *call) (any, error) {
	var in struct {
		Source  string  `json:"source"`
		Flow    string  `json:"flow"`
		Body    *string `json:"body"`
		Headers []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"headers"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	req := design.TraceRequest{Source: in.Source, Flow: in.Flow, Body: in.Body}
	if len(in.Headers) > 0 {
		req.Headers = make(map[string]string, len(in.Headers))
		for _, h := range in.Headers {
			req.Headers[h.Name] = h.Value
		}
	}
	t, err := c.deps.design.Trace(ctx, req)
	if err != nil {
		return nil, err
	}
	type stepRow struct {
		StepID     any        `json:"stepId"`
		Kind       any        `json:"kind"`
		URI        *untrusted `json:"uri,omitempty"`
		Error      *untrusted `json:"error,omitempty"`
		BodyBefore *untrusted `json:"bodyBefore,omitempty"`
		BodyAfter  *untrusted `json:"bodyAfter,omitempty"`
	}
	type headerRow struct {
		Name  *untrusted `json:"name"`
		Value *untrusted `json:"value,omitempty"`
	}
	names := slices.Sorted(maps.Keys(t.Output.Headers))
	headers := []headerRow{}
	for _, k := range names {
		if len(headers) == 50 {
			break
		}
		headers = append(headers, headerRow{Name: data(k, 200), Value: data(t.Output.Headers[k], 500)})
	}
	out := struct {
		Flow    any         `json:"flow"`
		Status  any         `json:"status"`
		Error   *untrusted  `json:"error,omitempty"`
		Trail   []any       `json:"trail"`
		Body    *untrusted  `json:"body,omitempty"`
		Headers []headerRow `json:"headers"`
		Steps   []stepRow   `json:"steps"`
		Sandbox string      `json:"sandbox"`
	}{
		Flow: ident(t.Flow), Status: ident(t.Status), Error: data(t.Error, maxTextBytes), Trail: []any{}, Body: data(t.Output.Body, maxTraceBody),
		Headers: headers, Steps: []stepRow{}, Sandbox: "a run in the workbench's sandbox, not in a runtime",
	}
	for _, s := range t.Trail {
		if len(out.Trail) == maxTraceSteps {
			break
		}
		out.Trail = append(out.Trail, ident(s))
	}
	for _, s := range t.Steps {
		if len(out.Steps) == maxTraceSteps {
			break
		}
		out.Steps = append(out.Steps, stepRow{
			StepID: ident(s.StepID), Kind: ident(s.Kind), URI: data(s.URI, 300), Error: data(s.Error, maxTextBytes),
			BodyBefore: data(s.BodyBefore, maxTraceBody), BodyAfter: data(s.BodyAfter, maxTraceBody),
		})
	}
	c.summary = fmt.Sprintf("Traced a message through %s: %s", cut(t.Flow, 100), cut(t.Status, 50))
	return out, nil
}

func diffTool(ctx context.Context, c *call) (any, error) {
	var in struct {
		Integration string `json:"integration"`
		From        string `json:"from"`
		To          string `json:"to"`
	}
	if err := c.decode(&in); err != nil {
		return nil, err
	}
	d, err := c.deps.design.Diff(ctx, in.Integration, in.From, in.To)
	if err != nil {
		return nil, err
	}
	type lineRow struct {
		Op      string     `json:"op"`
		OldLine int        `json:"oldLine,omitempty"`
		NewLine int        `json:"newLine,omitempty"`
		Text    *untrusted `json:"text"`
	}
	out := struct {
		From      string       `json:"from"`
		To        string       `json:"to"`
		Added     int          `json:"added"`
		Removed   int          `json:"removed"`
		Changes   *changesView `json:"changes,omitempty"`
		Lines     []lineRow    `json:"changedLines"`
		Truncated bool         `json:"truncated"`
	}{From: d.From, To: d.To, Added: d.Added, Removed: d.Removed, Changes: changesOf(d.Changes), Lines: []lineRow{}}
	for _, l := range d.Lines {
		if l.Op == dil.DiffEqual {
			continue
		}
		if len(out.Lines) == maxDiffLines {
			out.Truncated = true
			break
		}
		out.Lines = append(out.Lines, lineRow{Op: l.Op, OldLine: l.OldLine, NewLine: l.NewLine, Text: &untrusted{Text: cut(l.Text, 2000)}})
	}
	c.summary = fmt.Sprintf("Compared %s %s with %s: +%d -%d", in.Integration, revisionName(in.From), revisionName(in.To), d.Added, d.Removed)
	return out, nil
}
