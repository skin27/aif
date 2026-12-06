package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/skin27/aif/internal/fleet"
)

func TestScale(t *testing.T) {
	ff := newFakeFleet(ordersDetail(), billingDetail())
	h := newTestHandler(t, ff, nil)

	m := wantJSON(t, do(t, h, http.MethodPost, "/api/integrations/orders/scale", `{"replicas":3}`), http.StatusAccepted)
	wantKeys(t, "summary", m, summaryAll...)
	if m["replicas"].(map[string]any)["desired"] != float64(3) {
		t.Errorf("replicas = %v", m["replicas"])
	}
	if !slices.Equal(ff.scaled, []string{"orders=3"}) {
		t.Errorf("scaled %v", ff.scaled)
	}

	if r := m["replicas"].(map[string]any); r["wanted"] != float64(3) {
		t.Errorf("wanted = %v", r)
	}
	for _, tt := range []struct {
		name, body string
		status     int
		code       string
		field      string
	}{
		{"no body", ``, http.StatusBadRequest, "", ""},
		{"no replicas", `{}`, http.StatusBadRequest, "", "replicas"},
		{"not a number", `{"replicas":"3"}`, http.StatusBadRequest, "", ""},
		{"not whole", `{"replicas":1.5}`, http.StatusBadRequest, "", ""},
		{"an unknown field", `{"replicas":2,"min":1}`, http.StatusBadRequest, "", ""},
		{"zero", `{"replicas":0}`, http.StatusBadRequest, codeOutOfBounds, "replicas"},
		{"above 100", `{"replicas":101}`, http.StatusBadRequest, codeOutOfBounds, "replicas"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, h, http.MethodPost, "/api/integrations/orders/scale", tt.body)
			m := wantProblemCode(t, rec, tt.status, tt.code)
			if got, _ := m["field"].(string); got != tt.field {
				t.Errorf("field = %q, want %q", got, tt.field)
			}
		})
	}

	ff.scaleErr = &fleet.SingletonError{Integration: "billing", Reason: "flow tick, source t (timer)"}
	rec := do(t, h, http.MethodPost, "/api/integrations/billing/scale", `{"replicas":2}`)
	m = wantProblemCode(t, rec, http.StatusConflict, codeSingleton)
	if m["title"] != "The integration is a singleton" || m["detail"] != "it may run only one instance: flow tick, source t (timer) fires or polls by itself" || m["field"] != "replicas" {
		t.Errorf("singleton = %v", m)
	}
	ff.scaleErr = &fleet.BoundsError{Replicas: 9, Min: 1, Max: 5}
	m = wantProblemCode(t, do(t, h, http.MethodPost, "/api/integrations/orders/scale", `{"replicas":9}`), http.StatusBadRequest, codeOutOfBounds)
	if m["detail"] != "9 replicas is outside the scaling bounds, 1 to 5" || m["field"] != "replicas" {
		t.Errorf("out of bounds = %v", m)
	}
	ff.scaleErr = nil
	wantProblem(t, do(t, h, http.MethodPost, "/api/integrations/nope/scale", `{"replicas":1}`), http.StatusNotFound)
	if rec := do(t, h, http.MethodGet, "/api/integrations/orders/scale", ""); rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Errorf("GET = %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestSetScaling(t *testing.T) {
	ff := newFakeFleet(ordersDetail(), billingDetail())
	h := newTestHandler(t, ff, nil)
	m := wantJSON(t, do(t, h, http.MethodPut, "/api/integrations/orders/scaling", `{"minReplicas":2,"maxReplicas":8}`), http.StatusOK)
	if s := m["scaling"].(map[string]any); s["minReplicas"] != float64(2) || s["maxReplicas"] != float64(8) {
		t.Errorf("scaling = %v", s)
	}
	for _, tt := range []struct{ name, body, field string }{
		{"no body", ``, ""},
		{"no max", `{"minReplicas":1}`, "maxReplicas"},
		{"no min", `{"maxReplicas":1}`, "minReplicas"},
		{"zero", `{"minReplicas":0,"maxReplicas":3}`, "minReplicas"},
		{"above 100", `{"minReplicas":1,"maxReplicas":101}`, "maxReplicas"},
		{"min above max", `{"minReplicas":4,"maxReplicas":3}`, "maxReplicas"},
		{"not whole", `{"minReplicas":1,"maxReplicas":2.5}`, ""},
		{"an unknown field", `{"minReplicas":1,"maxReplicas":2,"replicas":1}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := wantProblemCode(t, do(t, h, http.MethodPut, "/api/integrations/orders/scaling", tt.body), http.StatusBadRequest, "")
			if got, _ := m["field"].(string); got != tt.field {
				t.Errorf("field = %q, want %q", got, tt.field)
			}
		})
	}
	ff.scaleErr = &fleet.SingletonError{Integration: "billing", Reason: "flow tick, source t (timer)"}
	m = wantProblemCode(t, do(t, h, http.MethodPut, "/api/integrations/billing/scaling", `{"minReplicas":1,"maxReplicas":2}`), http.StatusConflict, codeSingleton)
	if m["field"] != "maxReplicas" {
		t.Errorf("field = %v", m["field"])
	}
	ff.scaleErr = errors.Join(fleet.ErrInvalidBounds)
	wantProblemCode(t, do(t, h, http.MethodPut, "/api/integrations/orders/scaling", `{"minReplicas":1,"maxReplicas":2}`), http.StatusBadRequest, "")
	ff.scaleErr = nil
	wantProblem(t, do(t, h, http.MethodPut, "/api/integrations/nope/scaling", `{"minReplicas":1,"maxReplicas":2}`), http.StatusNotFound)
}

// wantProblemCode checks a Problem with a status and a code ("" for none),
// whatever its title, and returns it.
func wantProblemCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q", ct)
	}
	m := decodeObject(t, rec)
	if got, _ := m["code"].(string); got != code {
		t.Errorf("code = %q, want %q (%v)", got, code, m)
	}
	if d, _ := m["detail"].(string); d == "" {
		t.Error("problem has no detail")
	}
	return m
}
