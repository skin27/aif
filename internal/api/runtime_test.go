package api

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/store"
)

var ungrantableErr = &fleet.UngrantableError{Integration: "orders", Version: 4, Capabilities: []store.Capability{
	{Flow: "fulfil", Step: "post", Kind: "net.connect", Target: "${header.host}:443", Dynamic: true},
}}

func TestUngrantableIs422(t *testing.T) {
	ff := newFakeFleet(ordersDetail())
	var fd *fakeDesign
	h := newTestHandler(t, ff, func(c *Config) { fd = c.Design.(*fakeDesign) })

	ff.err = ungrantableErr
	m := wantProblemCode(t, do(t, h, http.MethodPost, "/api/integrations/orders/play", ""), http.StatusUnprocessableEntity, codeUngrantable)
	caps, _ := m["capabilities"].([]any)
	if len(caps) != 1 {
		t.Fatalf("capabilities = %v", m["capabilities"])
	}
	c := caps[0].(map[string]any)
	wantKeys(t, "capability", c, "flow", "step", "kind", "target")
	if c["target"] != "${header.host}:443" || c["kind"] != "net.connect" {
		t.Errorf("capability = %v", c)
	}
	if d, _ := m["detail"].(string); d == "" {
		t.Error("no detail")
	}
	ff.err = nil

	fd.err = ungrantableErr
	wantProblemCode(t, do(t, h, http.MethodPost, "/api/integrations/orders/deploy", `{"version":4}`), http.StatusUnprocessableEntity, codeUngrantable)
}

func TestDetailGrantsAndAutoscale(t *testing.T) {
	d := ordersDetail()
	at := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	d.Grants = []orchestrator.Grant{{Kind: "net.connect", Target: "api.example.com:443"}}
	d.Scaling.Autoscale = fleet.Autoscale{TargetInFlight: 20, CooldownSeconds: 90, DisabledAt: at, DisabledCause: store.AutoscaleOffScale,
		DisabledBy: fleet.Actor{ID: "u1", Name: "Ann"}, Last: fleet.AutoscaleStep{At: at, From: 1, To: 3, Reason: "in flight 25 over 1 ready instance, target 10"}}
	h := newTestHandler(t, newFakeFleet(d), nil)
	m := wantJSON(t, do(t, h, http.MethodGet, "/api/integrations/orders", ""), http.StatusOK)
	if m["sandboxed"] != true {
		t.Errorf("sandboxed = %v", m["sandboxed"])
	}
	grants := m["grants"].([]any)
	if len(grants) != 1 {
		t.Fatalf("grants = %v", grants)
	}
	wantKeys(t, "grant", grants[0].(map[string]any), "kind", "target")
	sc := m["scaling"].(map[string]any)
	wantKeys(t, "scaling", sc, "class", "minReplicas", "maxReplicas", "autoscale", "lastAutoscale")
	a := sc["autoscale"].(map[string]any)
	wantKeys(t, "autoscale", a, "enabled", "targetInFlight", "cooldownSeconds", "disabled")
	dis := a["disabled"].(map[string]any)
	wantKeys(t, "disabled", dis, "at", "cause", "by")
	if dis["cause"] != "scale" || dis["by"].(map[string]any)["name"] != "Ann" {
		t.Errorf("disabled = %v", dis)
	}
	wantUTC(t, "disabled at", dis["at"], at)
	step := sc["lastAutoscale"].(map[string]any)
	wantKeys(t, "lastAutoscale", step, "at", "from", "to", "reason")
	if step["to"] != float64(3) {
		t.Errorf("lastAutoscale = %v", step)
	}
}

func TestSetAutoscale(t *testing.T) {
	ff := newFakeFleet(ordersDetail())
	h := newTestHandler(t, ff, nil)
	body := `{"minReplicas":1,"maxReplicas":5,"autoscale":{"enabled":true,"targetInFlight":20,"cooldownSeconds":120}}`
	m := wantJSON(t, do(t, h, http.MethodPut, "/api/integrations/orders/scaling", body), http.StatusOK)
	if a := m["scaling"].(map[string]any)["autoscale"].(map[string]any); a["enabled"] != true || a["targetInFlight"] != float64(20) {
		t.Errorf("autoscale = %v", a)
	}
	if !slices.Contains(ff.scaled, "orders autoscale=true/20/120") {
		t.Errorf("scaled %v", ff.scaled)
	}
	// Without autoscale it stays as it is.
	ff.scaled = nil
	wantJSON(t, do(t, h, http.MethodPut, "/api/integrations/orders/scaling", `{"minReplicas":1,"maxReplicas":4}`), http.StatusOK)
	if !slices.Equal(ff.scaled, []string{"orders=1..4"}) {
		t.Errorf("scaled without autoscale: %v", ff.scaled)
	}
	for _, tt := range []struct{ name, autoscale, field string }{
		{"not an object", `3`, "autoscale"},
		{"an unknown field", `{"enabled":true,"targetInFlight":10,"cooldownSeconds":60,"max":3}`, "autoscale"},
		{"no enabled", `{"targetInFlight":10,"cooldownSeconds":60}`, "autoscale.enabled"},
		{"no target", `{"enabled":true,"cooldownSeconds":60}`, "autoscale.targetInFlight"},
		{"no cooldown", `{"enabled":true,"targetInFlight":10}`, "autoscale.cooldownSeconds"},
		{"target 0", `{"enabled":true,"targetInFlight":0,"cooldownSeconds":60}`, "autoscale.targetInFlight"},
		{"target above 10000", `{"enabled":true,"targetInFlight":10001,"cooldownSeconds":60}`, "autoscale.targetInFlight"},
		{"cooldown below 30", `{"enabled":true,"targetInFlight":10,"cooldownSeconds":29}`, "autoscale.cooldownSeconds"},
		{"cooldown above 3600", `{"enabled":true,"targetInFlight":10,"cooldownSeconds":3601}`, "autoscale.cooldownSeconds"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, h, http.MethodPut, "/api/integrations/orders/scaling", `{"minReplicas":1,"maxReplicas":5,"autoscale":`+tt.autoscale+`}`)
			m := wantProblemCode(t, rec, http.StatusBadRequest, "")
			if m["field"] != tt.field {
				t.Errorf("field = %v, want %s", m["field"], tt.field)
			}
		})
	}
	// A singleton cannot enable it.
	ff.scaleErr = &fleet.SingletonError{Integration: "orders", Reason: "flow tick, source t (timer)"}
	rec := do(t, h, http.MethodPut, "/api/integrations/orders/scaling", `{"minReplicas":1,"maxReplicas":1,"autoscale":{"enabled":true,"targetInFlight":10,"cooldownSeconds":60}}`)
	if m := wantProblemCode(t, rec, http.StatusConflict, codeSingleton); m["field"] != "autoscale.enabled" {
		t.Errorf("field = %v", m["field"])
	}
}
