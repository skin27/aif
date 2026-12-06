package fleet

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

var (
	reach = []store.Capability{
		{Flow: "fetch-rates", Step: "get-rates", Kind: "net.connect", Target: "api.example.com:443"},
		{Flow: "fetch-rates", Step: "get-rates", Kind: "fs.read", Target: "security/outbound-truststore.p12"},
		{Flow: "fetch-rates", Step: "get-rates", Kind: "env", Target: "DIF_TRUSTSTORE_PASSWORD"},
		{Flow: "fetch-rates", Step: "store", Kind: "fs.write", Target: "out/rates"},
		{Flow: "other", Step: "get", Kind: "net.connect", Target: "api.example.com:443"},
	}
	dynamic = []store.Capability{
		{Flow: "dyn", Step: "fetch", Kind: "net.connect", Target: "${header.host}:443", Dynamic: true},
		{Flow: "dyn", Step: "fetch", Kind: "env", Target: "DIF_TRUSTSTORE_PASSWORD"},
	}
)

// createWith creates an integration whose version 1 has a manifest.
func (r *rig) createWith(id string, caps []store.Capability, desired store.DesiredState) {
	r.t.Helper()
	v := store.NewVersion{Source: "source of " + id, Derived: &store.Derived{
		Parsed: true, Graph: "{}", FlowCount: 1, Scaling: store.ScalingScalable, Capabilities: caps, HasCapabilities: true,
	}}
	if _, err := r.f.Create(context.Background(), NewIntegration{ID: id, Name: id, Desired: desired, Version: v}); err != nil {
		r.t.Fatal(err)
	}
}

func TestGrantsOfTheVersion(t *testing.T) {
	r := newRig(t)
	r.createWith("reach", reach, store.DesiredRunning)
	want := []orchestrator.Grant{
		{Kind: "env", Target: "DIF_TRUSTSTORE_PASSWORD"},
		{Kind: "fs.read", Target: "security/outbound-truststore.p12"},
		{Kind: "fs.write", Target: "out/rates"},
		{Kind: "net.connect", Target: "api.example.com:443"},
	}
	if got := r.lastSpecOf("reach").Grants; !reflect.DeepEqual(got, want) {
		t.Errorf("grants applied = %v", got)
	}
	if got := r.detail("reach").Grants; !reflect.DeepEqual(got, want) {
		t.Errorf("grants of the detail = %v", got)
	}
	// A version whose manifest is not known runs granted nothing.
	r.create("plain", store.DesiredRunning)
	if spec := r.lastSpecOf("plain"); len(spec.Grants) != 0 || spec.Replicas != 1 {
		t.Errorf("spec of a version without a manifest = %+v", spec)
	}
	if g := r.detail("plain").Grants; g == nil || len(g) != 0 {
		t.Errorf("grants of a version without a manifest = %#v", g)
	}
	// Once known, it is applied again with its grants.
	r.f.SetCapabilities("plain", 1, reach)
	r.f.retryUnapplied(context.Background())
	if got := r.lastSpecOf("plain").Grants; !reflect.DeepEqual(got, want) {
		t.Errorf("grants once known = %v", got)
	}
}

func TestUngrantableIsRefused(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.createWith("dyn", dynamic, store.DesiredStopped)
	var ungrantable *UngrantableError
	if _, err := r.f.Play(ctx, "dyn"); !errors.As(err, &ungrantable) {
		t.Fatalf("play: %v", err)
	}
	if len(ungrantable.Capabilities) != 1 || ungrantable.Capabilities[0].Target != "${header.host}:443" || ungrantable.Version != 1 {
		t.Errorf("refusal = %+v", ungrantable)
	}
	if !strings.Contains(ungrantable.Error(), "net.connect ${header.host}:443") {
		t.Errorf("error = %q", ungrantable.Error())
	}
	if s := r.summary("dyn"); s.Desired != store.DesiredStopped {
		t.Errorf("desired after a refused play = %s", s.Desired)
	}

	// Deploying such a version is refused, and nothing changes.
	r.createWith("ok", reach, store.DesiredRunning)
	if _, err := r.db.AddVersion(ctx, "ok", 1, store.NewVersion{Source: "v2", Derived: &store.Derived{
		Parsed: true, Graph: "{}", Scaling: store.ScalingScalable, Capabilities: dynamic, HasCapabilities: true,
	}}); err != nil {
		t.Fatal(err)
	}
	r.f.SetCapabilities("ok", 2, dynamic)
	if _, err := r.f.Deploy(ctx, "ok", 2); !errors.As(err, &ungrantable) {
		t.Errorf("deploy: %v", err)
	}
	if s := r.summary("ok"); s.Version != 1 {
		t.Errorf("deployed after a refused deploy = %d", s.Version)
	}
}

// After an upgrade, a version that runs and needs what the sandbox cannot
// grant is not started again: its integration reads failed with the reason.
func TestUngrantableAfterTheUpgrade(t *testing.T) {
	r := newRig(t)
	r.create("old", store.DesiredRunning) // deployed before manifests were kept
	if err := r.db.Store.(store.Runtime).SetCapabilities(context.Background(), "old", 1, dynamic); err != nil {
		t.Fatal(err)
	}
	r.configure = persisted
	r.reopen()
	r.f.applyAll(context.Background())
	if spec := r.lastSpecOf("old"); spec.Replicas != 0 {
		t.Errorf("an ungrantable version was started: %+v", spec)
	}
	s := r.summary("old")
	if s.State != StateFailed || !strings.Contains(s.Reason, "${header.host}:443") || !strings.Contains(s.Reason, "not started") {
		t.Errorf("state = %s: %q", s.State, s.Reason)
	}
}
