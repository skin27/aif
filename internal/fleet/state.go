package fleet

import (
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// probe is what polling told the fleet about one run of an instance.
type probe struct {
	answered  bool   // /status was read at least once in this run
	wasReady  bool   // the runtime has been ready in this run
	ready     bool   // the last answer said ready
	stopping  bool   // the last answer said stopping
	failures  int    // polls in a row without an answer
	lastError string // why the last poll had no answer
}

// instanceState derives the state of an instance, and for a state that
// needs one its reason, from the phase its orchestrator gives it and what
// polling saw. unreachableAfter is how many polls in a row must go
// unanswered before an instance that answered before counts as unreachable;
// startupGrace is how long a new run may take to answer for the first time.
func instanceState(in orchestrator.Instance, p probe, now time.Time, unreachableAfter int, startupGrace time.Duration) (InstanceState, string) {
	switch in.Phase {
	case orchestrator.PhaseExited:
		if in.Reason == "" {
			return InstanceExited, "the runtime exited"
		}
		return InstanceExited, in.Reason
	case orchestrator.PhaseStopping:
		return InstanceUnready, "the runtime is stopping"
	case orchestrator.PhaseRunning:
	default:
		return InstanceStarting, ""
	}
	if p.failures >= unreachableAfter {
		if p.answered || now.Sub(in.StartedAt) > startupGrace {
			reason := "the runtime does not answer on its monitor port"
			if p.lastError != "" {
				reason += ": " + p.lastError
			}
			return InstanceUnreachable, orchestrator.OneLine(reason)
		}
		return InstanceStarting, ""
	}
	switch {
	case p.ready:
		return InstanceReady, ""
	case p.stopping:
		return InstanceUnready, "the runtime is stopping"
	case p.wasReady:
		return InstanceUnready, "the runtime reports that it is not ready"
	default:
		return InstanceStarting, ""
	}
}

// observation is what the state of an integration is derived from.
type observation struct {
	Desired store.DesiredState
	// Deployed is the deployed version. An instance of another version, or
	// one that stops, is being removed: it does not count.
	Deployed  int
	Instances []Instance // sorted by id
	// Ran: an instance has been ready since the integration was last asked
	// to run.
	Ran bool
	// Failure: why an instance exited or could not be started, when none
	// has been ready since; "" otherwise.
	Failure string
	// FailedSource names a flow whose source failed on a ready instance; ""
	// when there is none.
	FailedSource string
}

// deriveState is the table of IntegrationState in api/openapi.yaml. The
// reason is empty unless the state is degraded or failed.
//
// An instance that stops is being removed and does not count. A ready
// instance serves: of the deployed version, or of the version a rollout
// replaces one at a time (an instance of another version that is about to
// be replaced reads unready, not ready). Faults are looked for in the
// instances of the deployed version only, and one that is starting is no
// fault: while the integration scales up or rolls out it runs with fewer
// ready instances than it should. A fault is an instance that exited, does
// not answer, or was ready and is not.
func deriveState(o observation) (State, string) {
	if o.Desired != store.DesiredRunning {
		if len(o.Instances) == 0 {
			return StateStopped, ""
		}
		return StateStopping, ""
	}
	ready, serving, counted := 0, 0, 0
	var fault *Instance
	for i, in := range o.Instances {
		if in.State == InstanceReady {
			ready++
			if !in.removing {
				serving++
			}
		}
		if in.removing || in.Version != o.Deployed {
			continue
		}
		counted++
		switch in.State {
		case InstanceReady, InstanceStarting:
		default:
			if fault == nil {
				fault = &o.Instances[i]
			}
		}
	}
	if o.Failure != "" && ready == 0 {
		return StateFailed, o.Failure
	}
	switch {
	case fault != nil:
		return StateDegraded, faultReason(*fault, counted)
	case o.FailedSource != "":
		return StateDegraded, orchestrator.OneLine("the source of flow " + o.FailedSource + " failed")
	case serving > 0:
		return StateRunning, ""
	case o.Ran && counted == 0 && ready == 0:
		return StateDegraded, "no runtime instance runs"
	}
	return StateStarting, ""
}

// faultReason says what is wrong with an instance. With one instance the
// instance is not named: there is nothing to tell apart.
func faultReason(in Instance, counted int) string {
	reason := in.Reason
	if reason == "" {
		reason = "the runtime is " + string(in.State)
	}
	if counted > 1 {
		reason = "instance " + in.ID + ": " + reason
	}
	return orchestrator.OneLine(reason)
}
