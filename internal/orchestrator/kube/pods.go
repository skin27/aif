package kube

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/skin27/aif/internal/orchestrator"
)

// instanceOf is what the fleet sees of a runtime pod: the pod's name, the
// version of its label, its node, its container's restarts, and a phase:
//
//   - stopping once it is being deleted;
//   - running while its container runs, with the monitor URL;
//   - exited when its container is not running though it should (crashed
//     and waiting to be started again, or not startable at all, such as an
//     image that cannot be pulled), with the reason;
//   - pending before its container ran.
func (o *Orchestrator) instanceOf(p *corev1.Pod) orchestrator.Instance {
	in := orchestrator.Instance{
		ID:            p.Name,
		IntegrationID: p.Labels[LabelIntegration],
		Node:          p.Spec.NodeName,
		Phase:         orchestrator.PhasePending,
	}
	in.Version, _ = strconv.Atoi(p.Labels[LabelVersion])
	cs := runtimeStatus(p)
	runs := false
	if cs != nil {
		in.Restarts = int(cs.RestartCount)
		if r := cs.State.Running; r != nil {
			runs = true
			in.StartedAt = r.StartedAt.Time
		}
	}
	switch {
	case p.DeletionTimestamp != nil:
		in.Phase = orchestrator.PhaseStopping
	case p.Status.Phase == corev1.PodFailed || p.Status.Phase == corev1.PodSucceeded:
		in.Phase = orchestrator.PhaseExited
		in.Reason = podEnded(p, cs)
		if cs != nil && cs.State.Terminated != nil {
			in.StartedAt = cs.State.Terminated.StartedAt.Time
		}
	case cs == nil:
		// Not started yet; a pod that cannot be scheduled says so.
		in.Reason = unscheduled(p)
	case runs:
		in.Phase = orchestrator.PhaseRunning
	case cs.State.Terminated != nil:
		in.Phase = orchestrator.PhaseExited
		in.Reason = exitReason(cs.State.Terminated)
		in.StartedAt = cs.State.Terminated.StartedAt.Time
	case cs.State.Waiting != nil && !creating(cs.State.Waiting.Reason):
		in.Phase = orchestrator.PhaseExited
		if last := cs.LastTerminationState.Terminated; last != nil {
			// Crashed, and waiting to be started again.
			in.Reason = exitReason(last)
			in.StartedAt = last.StartedAt.Time
		} else {
			w := cs.State.Waiting
			in.Reason = "the runtime could not be started: " + w.Reason
			if w.Message != "" {
				in.Reason += ": " + w.Message
			}
		}
	}
	in.Reason = orchestrator.OneLine(in.Reason)
	if runs && p.Status.PodIP != "" && (in.Phase == orchestrator.PhaseRunning || in.Phase == orchestrator.PhaseStopping) {
		in.MonitorURL = o.monitorURL(p)
	}
	if in.StartedAt.IsZero() && in.Phase != orchestrator.PhasePending {
		// A run must be named; a pod that never ran is named by its creation.
		in.StartedAt = p.CreationTimestamp.Time
	}
	in.StartedAt = in.StartedAt.UTC().Truncate(time.Millisecond)
	return in
}

// monitorURL is how the Factory reaches a pod's monitor port: its IP, or
// the API server's proxy of the pod.
func (o *Orchestrator) monitorURL(p *corev1.Pod) string {
	if o.cfg.MonitorAccess == AccessProxy {
		return ProxyURL(o.cfg.ProxyBase, p.Namespace, p.Name)
	}
	return "http://" + net.JoinHostPort(p.Status.PodIP, strconv.Itoa(MonitorPort))
}

// ProxyURL is the base URL of a pod's monitor port through the API server's
// pod proxy: base is the API server's URL.
func ProxyURL(base, namespace, pod string) string {
	return fmt.Sprintf("%s/api/v1/namespaces/%s/pods/%s:%d/proxy", strings.TrimRight(base, "/"), namespace, pod, MonitorPort)
}

// runtimeStatus is the status of the runtime's container, nil before it has
// one.
func runtimeStatus(p *corev1.Pod) *corev1.ContainerStatus {
	for i := range p.Status.ContainerStatuses {
		if p.Status.ContainerStatuses[i].Name == containerName {
			return &p.Status.ContainerStatuses[i]
		}
	}
	return nil
}

// creating reports whether a container waits to be created, not to be
// started again.
func creating(reason string) bool {
	return reason == "" || reason == "ContainerCreating" || reason == "PodInitializing"
}

// unscheduled says why a pod is not placed on a node, or "".
func unscheduled(p *corev1.Pod) string {
	for _, c := range p.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Message != "" {
			return "not scheduled: " + c.Message
		}
	}
	return ""
}

// podEnded says why a pod ended for good, such as an eviction.
func podEnded(p *corev1.Pod, cs *corev1.ContainerStatus) string {
	if cs != nil && cs.State.Terminated != nil {
		return exitReason(cs.State.Terminated)
	}
	reason := "the pod ended"
	if p.Status.Reason != "" {
		reason += ": " + p.Status.Reason
	}
	if p.Status.Message != "" {
		reason += ": " + p.Status.Message
	}
	return reason
}

// exitReason says in one line why a runtime exited: the last error it
// logged, which the termination message holds (the end of its log), or
// else its exit code and what Kubernetes calls it.
func exitReason(t *corev1.ContainerStateTerminated) string {
	if text := lastError(t.Message); text != "" {
		return text
	}
	reason := fmt.Sprintf("the runtime exited with code %d", t.ExitCode)
	if t.Reason != "" && t.Reason != "Error" && t.Reason != "Completed" {
		reason += " (" + t.Reason + ")"
	}
	return reason
}

// lastError finds the last error in the end of a runtime's log: a record of
// level ERROR, as JSON or as key=value text, or the line "Error: ..." that
// dif prints when it gives up.
func lastError(log string) string {
	lines := strings.Split(log, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if text, ok := errorOf(strings.TrimSpace(lines[i])); ok {
			return text
		}
	}
	return ""
}

func errorOf(line string) (string, bool) {
	switch {
	case line == "":
		return "", false
	case strings.HasPrefix(line, "Error: "):
		return strings.TrimPrefix(line, "Error: "), true
	case line[0] == '{':
		var rec struct {
			Level string `json:"level"`
			Msg   string `json:"msg"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil || !strings.EqualFold(rec.Level, "ERROR") {
			return "", false
		}
		return joinError(rec.Msg, rec.Error), true
	}
	fields := logfmt(line)
	if !strings.EqualFold(fields["level"], "ERROR") {
		return "", false
	}
	return joinError(fields["msg"], fields["error"]), true
}

func joinError(msg, err string) string {
	if err == "" {
		return msg
	}
	if msg == "" {
		return err
	}
	return msg + ": " + err
}

// logfmt reads a line of key=value pairs as Go's slog writes them: a value
// is a bare word or a quoted Go string.
func logfmt(line string) map[string]string {
	out := make(map[string]string)
	for line != "" {
		line = strings.TrimLeft(line, " ")
		key, rest, ok := strings.Cut(line, "=")
		if !ok || key == "" || strings.ContainsAny(key, " \"") {
			return out
		}
		var value string
		if strings.HasPrefix(rest, `"`) {
			quoted, err := strconv.QuotedPrefix(rest)
			if err != nil {
				return out
			}
			value, _ = strconv.Unquote(quoted)
			rest = rest[len(quoted):]
		} else {
			value, rest, _ = strings.Cut(rest, " ")
		}
		out[key] = value
		line = rest
	}
	return out
}
