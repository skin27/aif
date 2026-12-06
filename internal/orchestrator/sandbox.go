package orchestrator

import (
	"net"
	"slices"
	"strconv"
	"strings"
)

// The kinds of a capability, as DIF names them: what a grant of DIF's
// sandbox permits.
const (
	KindNetConnect = "net.connect"
	KindNetListen  = "net.listen"
	KindFSRead     = "fs.read"
	KindFSWrite    = "fs.write"
	KindEnv        = "env"
)

// Grant is one capability a runtime is granted in DIF's sandbox: a kind and
// a target, as DIF's validation reports the capability.
type Grant struct {
	Kind   string
	Target string
}

// Grantable reports whether DIF's sandbox can grant a capability on its own
// terms. A target that is known only per message (DIF marks it dynamic, and
// shows it with its placeholders, such as ${header.host}:443, or as * when
// nothing of it is known) is not: DIF lets it load when its kind has any
// grant and checks it when the step runs, so the only grant that covers
// every target it may have is *, which covers every target of its kind. A
// kind DIF does not know is not grantable either.
func Grantable(kind, target string, dynamic bool) bool {
	if dynamic || !slices.Contains([]string{KindNetConnect, KindNetListen, KindFSRead, KindFSWrite, KindEnv}, kind) {
		return false
	}
	t := strings.TrimSpace(target)
	switch {
	case t == "", t == "*", strings.Contains(t, "${"), strings.HasPrefix(t, "ENC("):
		return false
	case kind == KindNetConnect || kind == KindNetListen:
		host, port, err := net.SplitHostPort(t)
		if err != nil || host == "" || strings.Contains(host, "*") {
			return false
		}
		n, err := strconv.Atoi(port)
		return err == nil && n >= 1 && n <= 65535
	}
	return true
}

// SortGrants sorts grants by kind, then target, and drops duplicates.
func SortGrants(grants []Grant) []Grant {
	out := slices.Clone(grants)
	slices.SortFunc(out, func(a, b Grant) int {
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return strings.Compare(a.Target, b.Target)
	})
	return slices.Compact(out)
}

// Permissions renders grants as the permissions of DIF's service
// configuration: a list of targets per kind. It is never nil: an empty map
// is a sandbox that grants nothing, which DIF tells apart from no policy.
func Permissions(grants []Grant) map[string][]string {
	out := map[string][]string{}
	for _, g := range SortGrants(grants) {
		out[g.Kind] = append(out[g.Kind], g.Target)
	}
	return out
}

// ConnectPorts returns the ports of the net.connect grants, sorted, once
// each.
func ConnectPorts(grants []Grant) []int32 {
	var out []int32
	for _, g := range grants {
		if g.Kind != KindNetConnect {
			continue
		}
		_, port, err := net.SplitHostPort(g.Target)
		if err != nil {
			continue
		}
		if n, err := strconv.Atoi(port); err == nil && n >= 1 && n <= 65535 {
			out = append(out, int32(n))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
