package fleet

import (
	"fmt"
	"slices"
	"strings"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

// UngrantableError refuses to run a version that needs a capability DIF's
// sandbox cannot grant on its own terms: a target known only per message
// (see orchestrator.Grantable). Capabilities are those capabilities.
type UngrantableError struct {
	Integration  string
	Version      int
	Capabilities []store.Capability
}

func (e *UngrantableError) Error() string {
	return fmt.Sprintf("version %d of %s needs %s", e.Version, e.Integration, UngrantableText(e.Capabilities))
}

// UngrantableText says in words which capabilities the sandbox cannot grant.
func UngrantableText(caps []store.Capability) string {
	parts := make([]string, 0, len(caps))
	var undeclared []string
	for _, c := range caps {
		if c.Undeclared {
			undeclared = append(undeclared, c.Flow+"/"+c.Step)
			continue
		}
		parts = append(parts, c.Kind+" "+c.Target)
	}
	slices.Sort(parts)
	parts = slices.Compact(parts)
	var out []string
	if len(parts) > 0 {
		what := "a capability"
		if len(parts) > 1 {
			what = "capabilities"
		}
		out = append(out, what+" the sandbox cannot grant, as each is known only per message: "+strings.Join(parts, ", "))
	}
	if len(undeclared) > 0 {
		slices.Sort(undeclared)
		out = append(out, "steps that declare no capabilities, so that the sandbox cannot tell what they touch: "+strings.Join(slices.Compact(undeclared), ", "))
	}
	return strings.Join(out, "; and ")
}

// Ungrantable returns the capabilities of a manifest that DIF's sandbox
// cannot grant.
func Ungrantable(caps []store.Capability) []store.Capability {
	out := []store.Capability{}
	for _, c := range caps {
		if c.Undeclared || !orchestrator.Grantable(c.Kind, c.Target, c.Dynamic) {
			out = append(out, c)
		}
	}
	return out
}

// Grants returns the grants of a manifest: its capabilities that can be
// granted, one per kind and target, sorted by kind, then target.
func Grants(caps []store.Capability) []orchestrator.Grant {
	grants := make([]orchestrator.Grant, 0, len(caps))
	for _, c := range caps {
		if !c.Undeclared && orchestrator.Grantable(c.Kind, c.Target, c.Dynamic) {
			grants = append(grants, orchestrator.Grant{Kind: c.Kind, Target: c.Target})
		}
	}
	return orchestrator.SortGrants(grants)
}

// manifest is what the fleet knows of the capabilities of a version.
type manifest struct {
	grants      []orchestrator.Grant
	ungrantable []store.Capability
}

// manifestOf is the manifest of a version, and whether it is known. A
// version whose manifest is not known yet runs granted nothing, so that
// it runs only when it needs nothing outside its process: DIF refuses to
// start it otherwise, and says why. The Factory knows the manifest of every
// version it made since slice 6, and derives that of an older one when it
// starts.
func (e *entry) manifestOf(version int) (manifest, bool) {
	m, ok := e.caps[version]
	return m, ok
}

// setManifest records the manifest of a version.
func (e *entry) setManifest(version int, caps []store.Capability) {
	e.caps[version] = manifest{grants: Grants(caps), ungrantable: Ungrantable(caps)}
}

// refuseUngrantable returns an *UngrantableError when a version of the
// integration is known to need what the sandbox cannot grant. The caller
// holds f.mu.
func (e *entry) refuseUngrantable(version int) error {
	if m, ok := e.manifestOf(version); ok && len(m.ungrantable) > 0 {
		return &UngrantableError{Integration: e.in.ID, Version: version, Capabilities: slices.Clone(m.ungrantable)}
	}
	return nil
}

// SetCapabilities records the manifest of a version of an integration, once
// it is known. When the integration runs that version granted less than it
// now knows to grant, it is applied again.
func (f *Fleet) SetCapabilities(id string, version int, caps []store.Capability) {
	now := f.now()
	f.mu.Lock()
	defer f.mu.Unlock()
	e := f.entries[id]
	if e == nil {
		return
	}
	_, known := e.caps[version]
	e.setManifest(version, caps)
	if !known && version == e.in.Version && e.in.Desired == store.DesiredRunning {
		// The poll loop applies it again, with its grants.
		e.unapplied = true
	}
	f.refresh(e, now)
}
