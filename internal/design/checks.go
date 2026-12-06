package design

import (
	"context"
	"errors"
	"fmt"

	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/workbench"
)

// Capability is one thing a program may touch outside its process:
// net.connect, net.listen, fs.read, fs.write or env, and its target.
type Capability = workbench.Capability

// TestReport is the outcome of the test blocks of a document, without the
// traces and bodies.
type TestReport = workbench.TestReport

// TestResult is one test of a TestReport.
type TestResult = workbench.TestResult

// Trace is one message through a flow, in the workbench's sandbox.
type Trace = workbench.Trace

// TraceRequest is what a trace is asked for.
type TraceRequest = workbench.TraceRequest

// Bounds of what a check gives of the workbench's texts.
const (
	maxCapabilities = 200
	maxTestResults  = 100
	maxFailures     = 10
)

// Check validates a document that need not belong to any integration, and
// returns what it may touch outside its process.
func (s *Service) Check(ctx context.Context, source string) (Validation, []Capability, error) {
	if len(source) > MaxSourceBytes {
		return Validation{}, nil, fmt.Errorf("%w: the document is larger than 512 KiB", ErrTooLarge)
	}
	v, err := s.cfg.Workbench.Validate(ctx, source)
	if err != nil {
		return Validation{}, nil, fmt.Errorf("validate: %w", err)
	}
	caps := make([]Capability, 0, min(len(v.Capabilities), maxCapabilities))
	for _, c := range v.Capabilities {
		if len(caps) == maxCapabilities {
			break
		}
		if c.Undeclared || c.Kind == "" {
			// As the store keeps it: see storeCaps.
			c.Kind, c.Target, c.Dynamic, c.Undeclared = "*", "*", false, true
		}
		caps = append(caps, Capability{
			Flow: runtime.Truncate(c.Flow, maxFieldRunes), Step: runtime.Truncate(c.Step, maxFieldRunes),
			Kind: runtime.Truncate(c.Kind, maxFieldRunes), Target: runtime.Truncate(c.Target, maxMessageRunes), Dynamic: c.Dynamic, Undeclared: c.Undeclared,
		})
	}
	return validationOf(v, true, s.now()), caps, nil
}

// Test runs the test blocks of a document in the workbench's sandbox. A
// document the workbench cannot test is a *RefusedError.
func (s *Service) Test(ctx context.Context, source string) (TestReport, error) {
	if len(source) > MaxSourceBytes {
		return TestReport{}, fmt.Errorf("%w: the document is larger than 512 KiB", ErrTooLarge)
	}
	r, err := s.cfg.Workbench.Test(ctx, source)
	var te *runtime.ToolError
	if errors.As(err, &te) {
		return TestReport{}, &RefusedError{Op: "the workbench cannot run the tests of this document", Detail: te.Message}
	}
	if err != nil {
		return TestReport{}, fmt.Errorf("test: %w", err)
	}
	out := TestReport{Total: r.Total, Passed: r.Passed, Failed: r.Failed, DurationMs: r.DurationMs, Results: []TestResult{}}
	for _, res := range r.Results {
		if len(out.Results) == maxTestResults {
			break
		}
		t := TestResult{Name: runtime.Truncate(res.Name, maxFieldRunes), Flow: runtime.Truncate(res.Flow, maxFieldRunes), Passed: res.Passed}
		for _, f := range res.Failures {
			if len(t.Failures) == maxFailures {
				break
			}
			t.Failures = append(t.Failures, runtime.Truncate(f, maxMessageRunes))
		}
		out.Results = append(out.Results, t)
	}
	return out, nil
}

// Trace runs one message through a flow of a document in the workbench's
// sandbox. A flow the workbench refuses to trace is a *RefusedError.
func (s *Service) Trace(ctx context.Context, req TraceRequest) (Trace, error) {
	if len(req.Source) > MaxSourceBytes {
		return Trace{}, fmt.Errorf("%w: the document is larger than 512 KiB", ErrTooLarge)
	}
	t, err := s.cfg.Workbench.Trace(ctx, req)
	var te *runtime.ToolError
	if errors.As(err, &te) {
		return Trace{}, &RefusedError{Op: "the workbench cannot trace this flow", Detail: te.Message}
	}
	if err != nil {
		return Trace{}, fmt.Errorf("trace: %w", err)
	}
	return t, nil
}
