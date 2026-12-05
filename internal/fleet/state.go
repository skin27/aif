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
	Desired   store.DesiredState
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
func deriveState(o observation) (State, string) {
	if o.Desired != store.DesiredRunning {
		if len(o.Instances) == 0 {
			return StateStopped, ""
		}
		return StateStopping, ""
	}
	ready := 0
	for _, in := range o.Instances {
		if in.State == InstanceReady {
			ready++
		}
	}
	if o.Failure != "" && ready == 0 {
		return StateFailed, o.Failure
	}
	if ready > 0 && ready == len(o.Instances) && o.FailedSource == "" {
		return StateRunning, ""
	}
	if !o.Ran && ready == 0 {
		return StateStarting, ""
	}
	return StateDegraded, degradedReason(o)
}

// degradedReason names the first thing that is wrong. With one instance the
// instance is not named: there is nothing to tell apart.
func degradedReason(o observation) string {
	for _, in := range o.Instances {
		if in.State == InstanceReady {
			continue
		}
		reason := in.Reason
		if reason == "" {
			reason = "the runtime is " + string(in.State)
		}
		if len(o.Instances) > 1 {
			reason = "instance " + in.ID + ": " + reason
		}
		return orchestrator.OneLine(reason)
	}
	if o.FailedSource != "" {
		return orchestrator.OneLine("the source of flow " + o.FailedSource + " failed")
	}
	return "no runtime instance runs"
}
