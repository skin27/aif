package trace

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
)

// The bounds of a sandbox run, as api/openapi.yaml sets them.
const (
	MaxSandboxHeaders   = 50
	MaxSandboxBodyBytes = 1 << 20
	// maxSandboxValue bounds a body of a sandbox run's answer.
	maxSandboxValue = 256 << 10
)

// SandboxRequest is a run of one message through one flow of the draft or
// of a version: SandboxRunRequest of api/openapi.yaml.
type SandboxRequest struct {
	Version int               `json:"version,omitempty"`
	Flow    string            `json:"flow"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    *string           `json:"body,omitempty"`
}

// SandboxStep is one step of a sandbox run.
type SandboxStep struct {
	Step           string         `json:"step"`
	Kind           string         `json:"kind"`
	Scheme         string         `json:"scheme,omitempty"`
	DurationMs     *float64       `json:"durationMs,omitempty"`
	BodyBefore     *string        `json:"bodyBefore,omitempty"`
	BodyAfter      *string        `json:"bodyAfter,omitempty"`
	HeadersSet     map[string]any `json:"headersSet,omitempty"`
	HeadersRemoved []string       `json:"headersRemoved,omitempty"`
	Error          string         `json:"error,omitempty"`
}

// SandboxOutput is the message a sandbox run ended with.
type SandboxOutput struct {
	Headers map[string]any `json:"headers,omitempty"`
	Body    *string        `json:"body,omitempty"`
}

// SandboxRun is a run in the workbench's sandbox, never in a runtime.
type SandboxRun struct {
	Sandbox    bool           `json:"sandbox"`
	Flow       string         `json:"flow"`
	Status     string         `json:"status"`
	DurationMs *float64       `json:"durationMs,omitempty"`
	Trail      []string       `json:"trail,omitempty"`
	Output     *SandboxOutput `json:"output,omitempty"`
	Steps      []SandboxStep  `json:"steps"`
	Error      string         `json:"error,omitempty"`
}

// ErrNoDesign is the error of a sandbox run of a router without the Design
// mode.
var ErrNoDesign = errors.New("the Factory runs sandbox runs with a workbench, which it has not")

// Sandbox runs one message through one flow of an integration's draft (or a
// version), in the workbench, under an empty sandbox: DIF's dif_trace.
// Nothing that runs is touched, and nothing is recorded. A flow whose steps
// other than its source reach outside their process is refused before it
// runs (422 not-hermetic, with what they need), as judged from the
// capabilities DIF's validation reports. Errors of the Design mode (no
// draft, an invalid one, the workbench away) are returned as they are.
func (s *Service) Sandbox(ctx context.Context, integration string, r SandboxRequest) (SandboxRun, error) {
	if s.cfg.Design == nil {
		return SandboxRun{}, ErrNoDesign
	}
	switch {
	case strings.TrimSpace(r.Flow) == "" || utf8.RuneCountInString(r.Flow) > 200:
		return SandboxRun{}, invalid("flow", "flow must name a flow of the document")
	case len(r.Headers) > MaxSandboxHeaders:
		return SandboxRun{}, invalid("headers", "at most 50 headers")
	case r.Body != nil && len(*r.Body) > MaxSandboxBodyBytes:
		return SandboxRun{}, invalid("body", "the body may be at most 1 MiB")
	case r.Version < 0:
		return SandboxRun{}, invalid("version", "version must be a version number, from 1")
	}
	if _, err := s.cfg.Fleet.Get(integration); err != nil {
		return SandboxRun{}, s.fleetError(integration, err)
	}
	var (
		source string
		graph  *dil.Graph
		caps   []design.Capability
		known  bool
	)
	if r.Version > 0 {
		v, err := s.cfg.Design.Version(ctx, integration, r.Version)
		if err != nil {
			return SandboxRun{}, err
		}
		source, graph, caps, known = v.Source, v.Graph, v.Capabilities, v.Capabilities != nil
	} else {
		d, err := s.cfg.Design.Draft(ctx, integration)
		if err != nil {
			return SandboxRun{}, err
		}
		if !d.Validation.Valid {
			return SandboxRun{}, &design.InvalidError{Validation: d.Validation}
		}
		source, graph, caps, known = d.Source, d.Graph, d.Capabilities, d.Capabilities != nil
	}
	if !known {
		validation, checked, err := s.cfg.Design.Check(ctx, source)
		if err != nil {
			return SandboxRun{}, err
		}
		if !validation.Valid {
			return SandboxRun{}, &design.InvalidError{Validation: validation}
		}
		caps = checked
	}
	var flow *dil.Flow
	if graph != nil {
		for i := range graph.Flows {
			if graph.Flows[i].ID == r.Flow {
				flow = &graph.Flows[i]
			}
		}
	}
	if flow == nil {
		return SandboxRun{}, invalid("flow", "the document has no flow "+r.Flow)
	}
	// Hermetic: no step but the source reaches outside its process. The
	// source is fed the message, so what it would touch is not touched.
	var needs []design.Capability
	for _, c := range caps {
		if c.Flow == flow.ID && c.Step != flow.Source {
			needs = append(needs, c)
		}
	}
	if len(needs) > 0 {
		return SandboxRun{}, &Error{Status: http.StatusUnprocessableEntity, Code: CodeNotHermetic, Capabilities: needs,
			Detail: "flow " + flow.ID + " reaches outside its process in steps other than its source, which a sandbox run does not grant"}
	}
	t, err := s.cfg.Design.Trace(ctx, design.TraceRequest{Source: source, Flow: r.Flow, Body: r.Body, Headers: r.Headers})
	if err != nil {
		return SandboxRun{}, err
	}
	return sandboxRunOf(t), nil
}

// sandboxRunOf maps what dif_trace answered, with bodies cut at 256 KiB.
func sandboxRunOf(t design.Trace) SandboxRun {
	out := SandboxRun{Sandbox: true, Flow: t.Flow, Status: "ok", Trail: t.Trail, Steps: []SandboxStep{}, Error: t.Error}
	if t.Status != "ok" || t.Error != "" {
		out.Status = "failed"
	}
	if t.DurationMs != nil {
		d := *t.DurationMs
		out.DurationMs = &d
	}
	if t.Output.Body != "" || len(t.Output.Headers) > 0 {
		body := cutBytes(t.Output.Body, maxSandboxValue)
		out.Output = &SandboxOutput{Headers: anyMap(t.Output.Headers), Body: &body}
	}
	for _, st := range t.Steps {
		step := SandboxStep{Step: st.StepID, Kind: st.Kind, Error: st.Error, HeadersRemoved: st.HeadersRemoved}
		step.Scheme, _, _ = strings.Cut(st.URI, ":")
		if st.DurationMs != nil {
			d := *st.DurationMs
			step.DurationMs = &d
		}
		before, after := cutBytes(st.BodyBefore, maxSandboxValue), cutBytes(st.BodyAfter, maxSandboxValue)
		step.BodyBefore, step.BodyAfter = &before, &after
		set := map[string]any{}
		for k, v := range st.HeadersAdded {
			set[k] = v
		}
		for k, v := range st.HeadersChanged {
			if len(v.After) > 0 {
				set[k] = v.After
			}
		}
		if len(set) > 0 {
			step.HeadersSet = set
		}
		out.Steps = append(out.Steps, step)
	}
	return out
}

func anyMap(m map[string]string) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// cutBytes shortens text to at most n bytes, on a character boundary.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	end := n
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}
