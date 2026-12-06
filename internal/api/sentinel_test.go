package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/sentinel"
)

type fakeSentinel struct {
	mu          sync.Mutex
	st          sentinel.Status
	unavailable bool
	sets        []string
}

func (f *fakeSentinel) Status(context.Context) (sentinel.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st, nil
}

func (f *fakeSentinel) Set(_ context.Context, enabled bool, interval int) (sentinel.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.st.Enabled, f.st.IntervalMinutes = enabled, interval
	f.sets = append(f.sets, "set")
	return f.st, nil
}

func (f *fakeSentinel) RunNow(context.Context) (sentinel.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.unavailable {
		return sentinel.Status{}, &sentinel.UnavailableError{Reason: "no credentials for the model's API"}
	}
	f.st.Running = true
	return f.st, nil
}

func TestSentinelRoutes(t *testing.T) {
	at := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)
	fs := &fakeSentinel{st: sentinel.Status{IntervalMinutes: 15, LastRunAt: at,
		LastOutcome: &sentinel.Outcome{Result: sentinel.ResultTriaged, Integrations: []string{"orders"}, Notes: 1, Changes: []string{"cr-1"}},
		SessionID:   "cs-1"}}
	h := newTestHandler(t, newFakeFleet(), func(c *Config) { c.Sentinel = fs })

	m := wantJSON(t, do(t, h, http.MethodGet, "/api/sentinel", ""), http.StatusOK)
	wantKeys(t, "sentinel", m, "enabled", "intervalMinutes", "running", "lastRunAt", "lastOutcome", "sessionId")
	wantKeys(t, "outcome", m["lastOutcome"].(map[string]any), "result", "integrations", "notes", "changes")
	wantUTC(t, "lastRunAt", m["lastRunAt"], at)

	m = wantJSON(t, do(t, h, http.MethodPut, "/api/sentinel", `{"enabled":true,"intervalMinutes":30}`), http.StatusOK)
	if m["enabled"] != true || m["intervalMinutes"] != float64(30) {
		t.Errorf("after PUT: %v", m)
	}
	for _, body := range []string{``, `{}`, `{"enabled":true}`, `{"intervalMinutes":15}`, `{"enabled":true,"intervalMinutes":4}`,
		`{"enabled":true,"intervalMinutes":1441}`, `{"enabled":true,"intervalMinutes":15,"x":1}`} {
		wantProblemCode(t, do(t, h, http.MethodPut, "/api/sentinel", body), http.StatusBadRequest, "")
	}

	m = wantJSON(t, do(t, h, http.MethodPost, "/api/sentinel/run", ""), http.StatusAccepted)
	if m["running"] != true {
		t.Errorf("run: %v", m)
	}
	fs.unavailable = true
	p := wantProblemCode(t, do(t, h, http.MethodPost, "/api/sentinel/run", ""), http.StatusServiceUnavailable, "")
	if !strings.Contains(p["detail"].(string), "credentials") {
		t.Errorf("unavailable = %v", p)
	}
	wantProblemCode(t, do(t, h, http.MethodDelete, "/api/sentinel", ""), http.StatusMethodNotAllowed, "")
}

func TestWithoutTheSentinel(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(), nil)
	wantProblemCode(t, do(t, h, http.MethodGet, "/api/sentinel", ""), http.StatusServiceUnavailable, "")
	wantProblemCode(t, do(t, h, http.MethodPost, "/api/sentinel/run", ""), http.StatusServiceUnavailable, "")
}

func TestSentinelEvent(t *testing.T) {
	hub := NewHub(HubConfig{Logger: discard})
	c, ok := hub.subscribe()
	if !ok {
		t.Fatal("not subscribed")
	}
	<-c.events // the snapshot
	hub.PublishSentinel(sentinel.Status{Enabled: true, IntervalMinutes: 15, Running: true})
	frame := string(<-c.events)
	if !strings.HasPrefix(frame, "event: sentinel.updated\ndata: {") || !strings.Contains(frame, `"running":true`) {
		t.Errorf("frame = %q", frame)
	}
}
