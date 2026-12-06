package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/webui"
)

func newTestHandler(t *testing.T, ff *fakeFleet, mod func(*Config)) http.Handler {
	t.Helper()
	ui, closeUI, err := webui.Handler("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := closeUI(); err != nil {
			t.Error(err)
		}
	})
	cfg := Config{
		Fleet:   ff,
		Design:  &fakeDesign{fleet: ff},
		Hub:     NewHub(HubConfig{Logger: discard}),
		UI:      ui,
		Version: "test-version",
		Logger:  discard,
	}
	if mod != nil {
		mod(&cfg)
	}
	h, err := NewHandler(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// do serves one request to a loopback host.
func do(t *testing.T, h http.Handler, method, target, body string, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	req.Host = "127.0.0.1:8080"
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeObject(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("body is not a JSON object: %v\n%s", err, rec.Body.String())
	}
	return m
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func wantKeys(t *testing.T, what string, m map[string]any, want ...string) {
	t.Helper()
	sort.Strings(want)
	if got := keysOf(m); !reflect.DeepEqual(got, want) {
		t.Errorf("%s keys = %v, want %v", what, got, want)
	}
}

func wantJSON(t *testing.T, rec *httptest.ResponseRecorder, status int) map[string]any {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	wantNoStore(t, rec)
	return decodeObject(t, rec)
}

func wantNoStore(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}

// wantProblem checks that the answer is a Problem of the contract with the
// status, and returns its detail.
func wantProblem(t *testing.T, rec *httptest.ResponseRecorder, status int) string {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
	wantNoStore(t, rec)
	m := decodeObject(t, rec)
	wantKeys(t, "problem", m, "title", "status", "detail")
	if m["title"] != http.StatusText(status) {
		t.Errorf("title = %v, want %q", m["title"], http.StatusText(status))
	}
	if m["status"] != float64(status) {
		t.Errorf("status field = %v, want %d", m["status"], status)
	}
	detail, _ := m["detail"].(string)
	if detail == "" {
		t.Error("problem has no detail")
	}
	return detail
}

func wantUTC(t *testing.T, what string, v any, want time.Time) {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("%s = %v, not a string", what, v)
	}
	if !strings.HasSuffix(s, "Z") {
		t.Errorf("%s = %q, not UTC", what, s)
	}
	got, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("%s = %q: %v", what, s, err)
	}
	if !got.Equal(want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

var (
	summaryRequired = []string{"id", "name", "desiredState", "state", "version", "latestVersion", "hasDraft", "replicas", "scaling", "counters", "updatedAt"}
	summaryAll      = append([]string{"reason", "rollout", "lastProcessedAt", "lastFailedAt"}, summaryRequired...)
)

func TestHealth(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(), nil)
	m := wantJSON(t, do(t, h, http.MethodGet, "/api/health", ""), http.StatusOK)
	if !reflect.DeepEqual(m, map[string]any{"status": "ok", "version": "test-version"}) {
		t.Errorf("health = %v", m)
	}
}

func TestListIntegrations(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(ordersDetail(), billingDetail()), nil)
	m := wantJSON(t, do(t, h, http.MethodGet, "/api/integrations", ""), http.StatusOK)
	wantKeys(t, "list", m, "integrations")
	list, ok := m["integrations"].([]any)
	if !ok || len(list) != 2 {
		t.Fatalf("integrations = %v", m["integrations"])
	}
	billing, orders := list[0].(map[string]any), list[1].(map[string]any)
	if billing["name"] != "Billing" || orders["name"] != "Orders" {
		t.Errorf("not sorted by name: %v, %v", billing["name"], orders["name"])
	}

	// A summary that never ran leaves its optional fields out.
	wantKeys(t, "stopped summary", billing, summaryRequired...)
	// One that ran has them all.
	wantKeys(t, "degraded summary", orders, summaryAll...)
	want := map[string]any{
		"id": "orders", "name": "Orders", "desiredState": "running", "state": "degraded",
		"reason": "the runtime does not answer", "version": float64(3),
		"replicas": map[string]any{"desired": float64(1), "ready": float64(0), "wanted": float64(1)},
		"counters": map[string]any{"processed": float64(42), "failed": float64(2), "inFlight": float64(1)},
		"scaling": map[string]any{"class": "scalable", "minReplicas": float64(1), "maxReplicas": float64(5),
			"autoscale": map[string]any{"enabled": false, "targetInFlight": float64(10), "cooldownSeconds": float64(60)}},
	}
	for k, v := range want {
		if !reflect.DeepEqual(orders[k], v) {
			t.Errorf("%s = %v, want %v", k, orders[k], v)
		}
	}
	at := ordersDetail().UpdatedAt
	for _, k := range []string{"lastProcessedAt", "lastFailedAt", "updatedAt"} {
		wantUTC(t, k, orders[k], at)
	}
	ro := orders["rollout"].(map[string]any)
	wantKeys(t, "rollout", ro, "fromVersion", "toVersion", "phase", "reason", "updated", "ready", "startedAt", "endedAt")
	if ro["fromVersion"] != float64(2) || ro["toVersion"] != float64(3) || ro["phase"] != "reverted" || ro["reason"] != "version 3 kept failing (3 restarts): bind" ||
		ro["updated"] != float64(1) || ro["ready"] != float64(0) {
		t.Errorf("rollout = %v", ro)
	}
	wantUTC(t, "rollout startedAt", ro["startedAt"], at)
	wantKeys(t, "singleton scaling", billing["scaling"].(map[string]any), "class", "reason", "minReplicas", "maxReplicas", "autoscale")
	if billing["scaling"].(map[string]any)["reason"] != "flow tick, source t (timer)" {
		t.Errorf("scaling = %v", billing["scaling"])
	}
}

func TestListOfAnEmptyFleetIsAnEmptyArray(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(), nil)
	rec := do(t, h, http.MethodGet, "/api/integrations", "")
	wantJSON(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"integrations":[]}` {
		t.Errorf("body = %s", got)
	}
}

func TestGetIntegration(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(ordersDetail(), billingDetail()), nil)

	m := wantJSON(t, do(t, h, http.MethodGet, "/api/integrations/orders", ""), http.StatusOK)
	wantKeys(t, "detail", m, append([]string{"flows", "instances", "createdAt", "grants", "sandboxed", "tracing"}, summaryAll...)...)
	at := ordersDetail().CreatedAt
	wantUTC(t, "createdAt", m["createdAt"], at)

	flows := m["flows"].([]any)
	if len(flows) != 2 {
		t.Fatalf("flows = %v", flows)
	}
	intake, quiet := flows[0].(map[string]any), flows[1].(map[string]any)
	wantKeys(t, "flow with durations", intake, "id", "entry", "state", "source", "counters", "lastProcessedAt", "lastFailedAt",
		"meanDurationMs", "maxDurationMs", "lastDurationMs")
	if intake["meanDurationMs"] != 0.5 || intake["maxDurationMs"] != float64(2) || intake["lastDurationMs"] != 0.25 {
		t.Errorf("durations = %v %v %v", intake["meanDurationMs"], intake["maxDurationMs"], intake["lastDurationMs"])
	}
	wantUTC(t, "flow lastProcessedAt", intake["lastProcessedAt"], at)
	wantKeys(t, "flow without a runtime", quiet, "id", "entry", "state", "counters")
	if quiet["state"] != "unknown" {
		t.Errorf("flow state = %v", quiet["state"])
	}
	wantKeys(t, "flow counters", quiet["counters"].(map[string]any), "processed", "failed", "inFlight")

	instances := m["instances"].([]any)
	if len(instances) != 2 {
		t.Fatalf("instances = %v", instances)
	}
	first, second := instances[0].(map[string]any), instances[1].(map[string]any)
	wantKeys(t, "instance", first, "id", "version", "node", "state", "startedAt", "restarts", "reason")
	if first["state"] != "unreachable" || first["restarts"] != float64(2) || first["version"] != float64(3) || first["node"] != "kind-worker" {
		t.Errorf("instance = %v", first)
	}
	wantUTC(t, "startedAt", first["startedAt"], at)
	wantKeys(t, "instance that never started", second, "id", "state", "restarts")

	// Empty lists are arrays, never null.
	rec := do(t, h, http.MethodGet, "/api/integrations/billing", "")
	m = wantJSON(t, rec, http.StatusOK)
	if _, ok := m["flows"].([]any); !ok {
		t.Errorf("flows = %v, want []", m["flows"])
	}
	if _, ok := m["instances"].([]any); !ok {
		t.Errorf("instances = %v, want []", m["instances"])
	}
}

func TestPlayAndStop(t *testing.T) {
	ff := newFakeFleet(billingDetail())
	h := newTestHandler(t, ff, nil)

	m := wantJSON(t, do(t, h, http.MethodPost, "/api/integrations/billing/play", ""), http.StatusAccepted)
	wantKeys(t, "summary", m, summaryRequired...)
	if m["desiredState"] != "running" || m["state"] != "starting" {
		t.Errorf("after play: %v", m)
	}
	m = wantJSON(t, do(t, h, http.MethodPost, "/api/integrations/billing/stop", ""), http.StatusAccepted)
	if m["desiredState"] != "stopped" || m["state"] != "stopping" {
		t.Errorf("after stop: %v", m)
	}
	if !reflect.DeepEqual(ff.played, []string{"billing"}) || !reflect.DeepEqual(ff.stopped, []string{"billing"}) {
		t.Errorf("calls: play %v, stop %v", ff.played, ff.stopped)
	}
}

func TestStats(t *testing.T) {
	ff := newFakeFleet(billingDetail())
	start := time.Date(2026, 12, 5, 21, 3, 0, 0, cet)
	ff.buckets = []store.Bucket{
		{Start: start, Processed: 7, Failed: 1, InFlightMax: 3},
		{Start: start.Add(time.Minute)},
	}
	h := newTestHandler(t, ff, nil)

	m := wantJSON(t, do(t, h, http.MethodGet, "/api/integrations/billing/stats", ""), http.StatusOK)
	wantKeys(t, "series", m, "bucketSeconds", "buckets")
	if m["bucketSeconds"] != float64(60) {
		t.Errorf("bucketSeconds = %v", m["bucketSeconds"])
	}
	buckets := m["buckets"].([]any)
	if len(buckets) != 2 {
		t.Fatalf("buckets = %v", buckets)
	}
	b := buckets[0].(map[string]any)
	wantKeys(t, "bucket", b, "start", "processed", "failed", "inFlightMax")
	wantUTC(t, "start", b["start"], start)
	if b["processed"] != float64(7) || b["failed"] != float64(1) || b["inFlightMax"] != float64(3) {
		t.Errorf("bucket = %v", b)
	}
	wantKeys(t, "empty bucket", buckets[1].(map[string]any), "start", "processed", "failed", "inFlightMax")

	do(t, h, http.MethodGet, "/api/integrations/billing/stats?minutes=1", "")
	do(t, h, http.MethodGet, "/api/integrations/billing/stats?minutes=1440", "")
	want := []statsCall{{"billing", "", 60}, {"billing", "", 1}, {"billing", "", 1440}}
	if !reflect.DeepEqual(ff.stats, want) {
		t.Errorf("stats calls = %v, want %v", ff.stats, want)
	}
}

func TestStatsRefusesABadRange(t *testing.T) {
	ff := newFakeFleet(billingDetail())
	h := newTestHandler(t, ff, nil)
	for _, query := range []string{"minutes=0", "minutes=1441", "minutes=x", "minutes=", "minutes=-5", "minutes=1.5", "minutes=5&minutes=6"} {
		t.Run(query, func(t *testing.T) {
			wantProblem(t, do(t, h, http.MethodGet, "/api/integrations/billing/stats?"+query, ""), http.StatusBadRequest)
		})
	}
	if len(ff.stats) != 0 {
		t.Errorf("the fleet was asked: %v", ff.stats)
	}
}

func TestUnknownIntegrationIsNotFound(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(billingDetail()), nil)
	tests := []struct{ method, path string }{
		{http.MethodGet, "/api/integrations/nope"},
		{http.MethodPost, "/api/integrations/nope/play"},
		{http.MethodPost, "/api/integrations/nope/stop"},
		{http.MethodGet, "/api/integrations/nope/stats"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			detail := wantProblem(t, do(t, h, tt.method, tt.path, ""), http.StatusNotFound)
			if !strings.Contains(detail, `"nope"`) {
				t.Errorf("detail = %q", detail)
			}
		})
	}
}

func TestUnknownAPIPathIsAProblemNotThePage(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(billingDetail()), nil)
	for _, path := range []string{"/api/", "/api/nope", "/api/integrations/billing/nope", "/api/integrations/billing/play/x", "/api/health/x"} {
		t.Run(path, func(t *testing.T) {
			wantProblem(t, do(t, h, http.MethodGet, path, ""), http.StatusNotFound)
		})
	}
}

func TestWrongMethodIs405(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(billingDetail()), nil)
	tests := []struct{ method, path, allow string }{
		{http.MethodPost, "/api/health", "GET"},
		{http.MethodDelete, "/api/integrations", "GET, POST"},
		{http.MethodPut, "/api/integrations/billing", "GET"},
		{http.MethodGet, "/api/integrations/billing/play", "POST"},
		{http.MethodGet, "/api/integrations/billing/stop", "POST"},
		{http.MethodPost, "/api/integrations/billing/stats", "GET"},
		{http.MethodPost, "/api/events", "GET"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := do(t, h, tt.method, tt.path, "")
			wantProblem(t, rec, http.StatusMethodNotAllowed)
			if got := rec.Header().Get("Allow"); got != tt.allow {
				t.Errorf("Allow = %q, want %q", got, tt.allow)
			}
		})
	}
}

func TestFleetFailureIs500WithoutItsText(t *testing.T) {
	ff := newFakeFleet(billingDetail())
	ff.err = errors.New("disk on fire at /secret/path")
	h := newTestHandler(t, ff, nil)
	tests := []struct{ method, path, body string }{
		{http.MethodGet, "/api/integrations/billing", ""},
		{http.MethodPost, "/api/integrations/billing/play", ""},
		{http.MethodPost, "/api/integrations/billing/stop", ""},
		{http.MethodGet, "/api/integrations/billing/stats", ""},
		{http.MethodPost, "/api/integrations", `{"name":"New","source":"x"}`},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := do(t, h, tt.method, tt.path, tt.body)
			wantProblem(t, rec, http.StatusInternalServerError)
			if strings.Contains(rec.Body.String(), "fire") || strings.Contains(rec.Body.String(), "secret") {
				t.Errorf("the error leaked: %s", rec.Body.String())
			}
		})
	}
}

func TestCreateIntegration(t *testing.T) {
	ff := newFakeFleet()
	h := newTestHandler(t, ff, nil)

	rec := do(t, h, http.MethodPost, "/api/integrations", `{"name":"Orders Sync!","source":"flow x {}"}`)
	m := wantJSON(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); loc != "/api/integrations/orders-sync" {
		t.Errorf("Location = %q", loc)
	}
	wantKeys(t, "created detail", m, append([]string{"flows", "instances", "createdAt", "grants", "sandboxed", "tracing"}, summaryRequired...)...)
	if m["id"] != "orders-sync" || m["name"] != "Orders Sync!" || m["desiredState"] != "stopped" || m["version"] != float64(1) {
		t.Errorf("created = %v", m)
	}

	rec = do(t, h, http.MethodPost, "/api/integrations", `{"id":"billing","name":"Billing","source":"<dil/>"}`)
	wantJSON(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); loc != "/api/integrations/billing" {
		t.Errorf("Location = %q", loc)
	}

	want := []fleet.NewIntegration{
		{ID: "orders-sync", Name: "Orders Sync!", Version: store.NewVersion{Source: "flow x {}"}, Desired: store.DesiredStopped},
		{ID: "billing", Name: "Billing", Version: store.NewVersion{Source: "<dil/>"}, Desired: store.DesiredStopped},
	}
	if !reflect.DeepEqual(ff.created, want) {
		t.Errorf("created = %+v, want %+v", ff.created, want)
	}
}

func TestCreateConflicts(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(ordersDetail()), nil)
	for _, body := range []string{
		`{"id":"orders","name":"Other","source":"x"}`,
		`{"name":"ORDERS","source":"x"}`, // the derived id exists
	} {
		t.Run(body, func(t *testing.T) {
			wantProblem(t, do(t, h, http.MethodPost, "/api/integrations", body), http.StatusConflict)
		})
	}
}

func TestCreateRefusesABadBody(t *testing.T) {
	longName := strings.Repeat("é", maxNameRunes+1)
	tests := []struct {
		name   string
		body   string
		status int
	}{
		{"empty body", "", http.StatusBadRequest},
		{"not JSON", `{name:`, http.StatusBadRequest},
		{"cut off", `{"name":"a","source":"b"`, http.StatusBadRequest},
		{"an array", `[]`, http.StatusBadRequest},
		{"a string", `"x"`, http.StatusBadRequest},
		{"two values", `{"name":"a","source":"b"} {}`, http.StatusBadRequest},
		{"trailing garbage", `{"name":"a","source":"b"} x`, http.StatusBadRequest},
		{"unknown field", `{"name":"a","source":"b","replicas":3}`, http.StatusBadRequest},
		{"keys in another case", `{"NAME":"x","Source":"y"}`, http.StatusBadRequest},
		{"one key in another case", `{"name":"x","source":"y","Id":"z"}`, http.StatusBadRequest},
		{"null", `null`, http.StatusBadRequest},
		{"escaped source over 512 KiB", `{"name":"a","source":"` + strings.Repeat(`\n`, maxSourceBytes+1) + `"}`, http.StatusRequestEntityTooLarge},
		{"wrong type", `{"name":5,"source":"b"}`, http.StatusBadRequest},
		{"null name", `{"name":null,"source":"b"}`, http.StatusBadRequest},
		{"missing name", `{"source":"b"}`, http.StatusBadRequest},
		{"blank name", `{"name":"  \t","source":"b"}`, http.StatusBadRequest},
		{"name over 100 characters", `{"name":"` + longName + `","source":"b"}`, http.StatusBadRequest},
		{"missing source", `{"name":"a"}`, http.StatusBadRequest},
		{"empty source", `{"name":"a","source":""}`, http.StatusBadRequest},
		{"invalid id", `{"id":"Orders","name":"a","source":"b"}`, http.StatusBadRequest},
		{"id with a trailing hyphen", `{"id":"orders-","name":"a","source":"b"}`, http.StatusBadRequest},
		{"empty id", `{"id":"","name":"a","source":"b"}`, http.StatusBadRequest},
		{"no id derivable", `{"name":"123 !!","source":"b"}`, http.StatusBadRequest},
		{"source over 512 KiB", `{"name":"a","source":"` + strings.Repeat("x", maxSourceBytes+1) + `"}`, http.StatusRequestEntityTooLarge},
		{"body over the limit", `{"name":"a","source":"` + strings.Repeat("x", maxBodyBytes) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ff := newFakeFleet()
			h := newTestHandler(t, ff, nil)
			wantProblem(t, do(t, h, http.MethodPost, "/api/integrations", tt.body), tt.status)
			if len(ff.created) != 0 {
				t.Errorf("the fleet was asked to create %+v", ff.created)
			}
		})
	}
}

func TestCreateTakesASourceOfExactly512KiB(t *testing.T) {
	ff := newFakeFleet()
	h := newTestHandler(t, ff, nil)
	body := `{"name":"big","source":"` + strings.Repeat("x", maxSourceBytes) + `"}`
	wantJSON(t, do(t, h, http.MethodPost, "/api/integrations", body), http.StatusCreated)
}

// TestCreateTakesASourceFullOfNewlines sends a source just under 512 KiB of
// newlines: as a JSON string it is twice as large, and still taken.
func TestCreateTakesASourceFullOfNewlines(t *testing.T) {
	ff := newFakeFleet()
	h := newTestHandler(t, ff, nil)
	source := "integration x {}" + strings.Repeat("\n", maxSourceBytes-100)
	raw, err := json.Marshal(map[string]string{"name": "big", "source": source})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= maxSourceBytes+64<<10 {
		t.Fatalf("the body is %d bytes; the test needs one above the old cap", len(raw))
	}
	wantJSON(t, do(t, h, http.MethodPost, "/api/integrations", string(raw)), http.StatusCreated)
	if len(ff.created) != 1 || ff.created[0].Version.Source != source {
		t.Error("the fleet did not get the source as it was sent")
	}
}

func TestNameOfExactly100CharactersIsTaken(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(), nil)
	body := `{"name":"` + strings.Repeat("é", maxNameRunes) + `","id":"long","source":"b"}`
	wantJSON(t, do(t, h, http.MethodPost, "/api/integrations", body), http.StatusCreated)
}

func TestUIIsServedOutsideTheAPI(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(), nil)
	for _, path := range []string{"/", "/index.html", "/i/orders", "/i/orders/f/intake", "/apix"} {
		t.Run(path, func(t *testing.T) {
			rec := do(t, h, http.MethodGet, path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Errorf("Content-Type = %q", ct)
			}
			wantNoStore(t, rec)
			if !strings.Contains(rec.Body.String(), "not built into this binary") {
				t.Errorf("not the placeholder page:\n%s", rec.Body.String())
			}
		})
	}
	rec := do(t, h, http.MethodPost, "/i/orders", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST on the UI = %d", rec.Code)
	}
	wantNoStore(t, rec)
}

func TestUIHandlerIsTheConfiguredOne(t *testing.T) {
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("the ui"))
	})
	h := newTestHandler(t, newFakeFleet(), func(c *Config) { c.UI = ui })
	rec := do(t, h, http.MethodGet, "/anything", "")
	if rec.Body.String() != "the ui" {
		t.Errorf("body = %q", rec.Body.String())
	}
	wantNoStore(t, rec)
	wantProblem(t, do(t, h, http.MethodGet, "/api/anything", ""), http.StatusNotFound)
}

func TestNewHandlerNeedsItsParts(t *testing.T) {
	hub := NewHub(HubConfig{})
	ui := http.NotFoundHandler()
	ff := newFakeFleet()
	fd := &fakeDesign{fleet: ff}
	for _, cfg := range []Config{{Hub: hub, UI: ui, Design: fd}, {Fleet: ff, UI: ui, Design: fd}, {Fleet: ff, Hub: hub, Design: fd}, {Fleet: ff, Hub: hub, UI: ui}} {
		if _, err := NewHandler(cfg); err == nil {
			t.Errorf("NewHandler(%+v) accepted", cfg)
		}
	}
}
