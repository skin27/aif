package fleet

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/store"
)

// 300 runtimes, each a monitor port of its own that takes 50ms to answer,
// are all polled within one poll interval of 2s, by the default pool.
func TestPollManyRuntimesWithinOneInterval(t *testing.T) {
	const (
		integrations   = 100
		perIntegration = 3
		latency        = 50 * time.Millisecond
		interval       = 2 * time.Second
	)
	var asked atomic.Int64
	status := func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		select {
		case <-time.After(latency):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ready": true, "started": true,
			"flows": []map[string]any{{"ID": "intake", "State": "started", "Source": "ready", "Completed": 7}},
		})
	}
	client := runtime.NewClient(interval * 3 / 4)
	t.Cleanup(client.Close)
	r := &rig{t: t, dir: t.TempDir(), clock: newClock(), status: client}
	r.configure = func(c *Config) {
		c.PollInterval, c.PollTimeout = interval, interval*3/4
		c.PollConcurrency = 0 // the default
	}
	r.open()
	for i := range integrations {
		id := fmt.Sprintf("i%03d", i)
		r.createScaled(id, store.ScalingScalable, "", store.DesiredRunning)
		var instances []orchestrator.Instance
		for j := range perIntegration {
			srv := httptest.NewServer(http.HandlerFunc(status))
			t.Cleanup(srv.Close)
			instances = append(instances, orchestrator.Instance{
				ID: fmt.Sprintf("%s-%d", id, j), IntegrationID: id, Version: 1, Phase: orchestrator.PhaseRunning,
				StartedAt: r.clock.Now(), MonitorURL: srv.URL,
			})
		}
		r.event(id, instances...)
	}

	start := time.Now()
	r.f.pollOnce(context.Background())
	took := time.Since(start)
	if took >= interval {
		t.Errorf("polling %d runtimes took %v, more than the interval of %v", integrations*perIntegration, took, interval)
	}
	if n := asked.Load(); n != integrations*perIntegration {
		t.Errorf("%d runtimes asked, want %d", n, integrations*perIntegration)
	}
	ready := 0
	var processed int64
	for _, s := range r.f.List() {
		ready += s.ReplicasReady
		processed += s.Counters.Processed
	}
	if ready != integrations*perIntegration || processed != integrations*perIntegration*7 {
		t.Errorf("%d instances ready, %d processed; want %d and %d", ready, processed, integrations*perIntegration, integrations*perIntegration*7)
	}
	t.Logf("polled %d runtimes in %v", integrations*perIntegration, took)
}
