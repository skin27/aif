// Package orchestrator is the seam between the Factory and whatever runs
// integration runtimes: local processes in development (package process),
// pods in Kubernetes (package kube). The fleet states what it wants with Apply and learns what
// exists from Events; it never learns how an instance is run.
package orchestrator

import (
	"context"
	"errors"
	"time"
)

// ErrClosed is returned by Apply after Close.
var ErrClosed = errors.New("orchestrator is closed")

// ErrRefused is wrapped by an Apply error for a spec this orchestrator can
// never run as it is: trying it again changes nothing.
var ErrRefused = errors.New("refused")

// Spec is the desired deployment of one integration: one immutable version
// of its DIL document, on a number of identical runtime instances.
type Spec struct {
	IntegrationID string
	// Version numbers the document. A version never changes: the same id and
	// number always carry the same Source, so an implementation may render
	// its artefact (a file, a Secret) once per version.
	Version int
	// Source is one DIL document: DIL text, JSON, YAML or XML.
	Source string
	// Replicas is how many instances should run; 0 stops the integration. An
	// implementation that cannot run that many runs what it can (see
	// Limited).
	Replicas int
	// Singleton says that two instances must never run at once, not even
	// while a new version replaces an old one: the old instance stops
	// before the new one starts. Otherwise instances are replaced one at a
	// time, a new one ready before an old one stops.
	Singleton bool
	// Grants are the capabilities the runtime is granted in DIF's sandbox,
	// which every runtime runs in: exactly those of the version's manifest,
	// sorted by kind and target (see SortGrants). Empty grants nothing. Like
	// Source, they never change for a version.
	Grants []Grant
	// Tracing is the integration's trace profile: TraceOff, TraceMarked or
	// TraceAll ("" is TraceAll). A runtime records DIF's message history as
	// it says, in a directory of its own instance. A change of it replaces
	// the instances, as a change of grants does.
	Tracing string
}

// Restarting is implemented by an orchestrator that replaces the running
// instances of an integration when it applies a spec though the spec did
// not change, such as when its runtime image changed.
type Restarting interface {
	// Restarts says why applying spec now would replace the instances that
	// run, or "" when it would not.
	Restarts(spec Spec) string
}

// Limited is implemented by an orchestrator that runs at most a number of
// instances of an integration, whatever Spec.Replicas asks.
type Limited interface {
	// MaxInstances is that number, at least 1.
	MaxInstances() int
}

// Phase is where an instance is in its life, as its orchestrator sees it.
// Whether a running instance is ready is not a phase: the fleet asks the
// instance itself.
type Phase string

// The phases of an instance.
const (
	// PhasePending: the instance is being created; it has no monitor port
	// yet.
	PhasePending Phase = "pending"
	// PhaseRunning: its runtime process runs and MonitorURL is where it
	// listens (or will, once it is up).
	PhaseRunning Phase = "running"
	// PhaseStopping: it was told to stop and still drains.
	PhaseStopping Phase = "stopping"
	// PhaseExited: its runtime is gone, or could not be started, though it
	// should run. Reason says why. The orchestrator starts it again by
	// itself, with a backoff.
	PhaseExited Phase = "exited"
)

// Instance is one runtime of an integration: a process, or a pod.
type Instance struct {
	// ID is unique within the orchestrator and stable across restarts of
	// the runtime inside the instance: a pod's name in Kubernetes.
	ID            string
	IntegrationID string
	// Version is the version of the document the instance runs.
	Version int
	// Node is where the instance runs, when the orchestrator knows: a
	// Kubernetes node. "" otherwise.
	Node  string
	Phase Phase
	// StartedAt is when the current run of the runtime started; zero before
	// the first. A runtime counts from zero in every run, so a different
	// StartedAt tells the fleet that the counts started again.
	StartedAt time.Time
	// Restarts is how often the runtime was started again after it exited.
	Restarts int
	// Reason is one line of plain text on why the phase is what it is, at
	// most MaxReasonRunes long; see OneLine. It may quote the runtime.
	Reason string
	// MonitorURL is the base URL of the instance's monitor port, such as
	// http://10.0.0.7:9090; empty when it has none (yet).
	MonitorURL string
}

// Event says that the instances of one integration changed. It always holds
// all of them, as they are when the event is delivered: a receiver replaces
// what it knew. No instances means that nothing runs for the integration.
type Event struct {
	IntegrationID string
	Instances     []Instance
}

// Orchestrator runs integration runtimes.
type Orchestrator interface {
	// Apply records spec as what should run for its integration and returns;
	// convergence happens in the background and shows on Events. It is
	// idempotent. A start that fails is not an error of Apply: it shows as an
	// instance in PhaseExited with a reason. An error that wraps ErrRefused
	// is final for that spec.
	Apply(ctx context.Context, spec Spec) error
	// Events delivers a change of every integration's instances. Changes of
	// one integration that the receiver has not taken yet are merged into
	// one event, so a slow receiver sees fewer events, never stale ones. The
	// channel is closed by Close.
	Events() <-chan Event
	// Close releases the orchestrator and waits for its goroutines. What
	// happens to the runtimes is the implementation's: local processes are
	// stopped, because nothing else would own them; pods keep running.
	Close(ctx context.Context) error
}
