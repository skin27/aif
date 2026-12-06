package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/testutil"
)

// hubNow is the clock of the hubs under test: a time that is not UTC.
var hubNow = time.Date(2026, 12, 5, 22, 30, 0, 0, cet)

const hubNowWire = "2026-12-05T21:30:00Z"

func summary(id, name string, processed int64) fleet.Summary {
	return fleet.Summary{
		ID: id, Name: name, Desired: store.DesiredRunning, State: fleet.StateRunning, Version: 1,
		ReplicasDesired: 1, ReplicasReady: 1,
		Counters:  fleet.Counters{Processed: processed},
		UpdatedAt: time.Date(2026, 12, 5, 21, 0, 0, 0, time.UTC),
	}
}

// frame is one server-sent event, or one comment line.
type frame struct {
	Event   string
	Data    string
	Comment string
	Bad     string // a line that is none of these
}

// readFrame parses a frame without a test, for a goroutine that may outlive
// one.
func readFrame(raw []byte) frame {
	var f frame
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "event: "):
			f.Event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			f.Data = strings.TrimPrefix(line, "data: ")
		case strings.HasPrefix(line, ":"):
			f.Comment = strings.TrimSpace(strings.TrimPrefix(line, ":"))
		default:
			f.Bad = line
		}
	}
	return f
}

func parseFrame(t *testing.T, raw []byte) frame {
	t.Helper()
	f := readFrame(raw)
	if f.Bad != "" {
		t.Errorf("unexpected line %q in frame %q", f.Bad, raw)
	}
	return f
}

// fleetEvent is the data of a fleet.snapshot or fleet.delta, with the
// summaries reduced to what a test checks.
type fleetEvent struct {
	At           string           `json:"at"`
	Integrations []map[string]any `json:"integrations"`
	Changed      []map[string]any `json:"changed"`
	Removed      []string         `json:"removed"`
	raw          map[string]any
}

func decodeEvent(t *testing.T, f frame) fleetEvent {
	t.Helper()
	var ev fleetEvent
	if err := json.Unmarshal([]byte(f.Data), &ev); err != nil {
		t.Fatalf("data of %s is not JSON: %v\n%s", f.Event, err, f.Data)
	}
	if err := json.Unmarshal([]byte(f.Data), &ev.raw); err != nil {
		t.Fatal(err)
	}
	return ev
}

func ids(list []map[string]any) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, s["id"].(string))
	}
	return out
}

func sameIDs(a, b []string) bool {
	return len(a) == len(b) && (len(a) == 0 || reflect.DeepEqual(a, b))
}

func wantSnapshot(t *testing.T, f frame, wantIDs ...string) fleetEvent {
	t.Helper()
	if f.Event != "fleet.snapshot" {
		t.Fatalf("event = %q, want fleet.snapshot (%+v)", f.Event, f)
	}
	ev := decodeEvent(t, f)
	wantKeys(t, "snapshot", ev.raw, "at", "integrations")
	if ev.At != hubNowWire {
		t.Errorf("at = %q, want %q", ev.At, hubNowWire)
	}
	if got := ids(ev.Integrations); !sameIDs(got, wantIDs) {
		t.Errorf("snapshot ids = %v, want %v", got, wantIDs)
	}
	for _, s := range ev.Integrations {
		wantKeys(t, "summary in snapshot", s, summaryRequired...)
	}
	return ev
}

func wantDelta(t *testing.T, f frame, wantIDs ...string) fleetEvent {
	t.Helper()
	if f.Event != "fleet.delta" {
		t.Fatalf("event = %q, want fleet.delta (%+v)", f.Event, f)
	}
	ev := decodeEvent(t, f)
	wantKeys(t, "delta", ev.raw, "at", "changed", "removed")
	if ev.At != hubNowWire {
		t.Errorf("at = %q, want %q", ev.At, hubNowWire)
	}
	if got := ids(ev.Changed); !sameIDs(got, wantIDs) {
		t.Errorf("delta ids = %v, want %v", got, wantIDs)
	}
	if removed, ok := ev.raw["removed"].([]any); !ok || len(removed) != 0 {
		t.Errorf("removed = %v, want []", ev.raw["removed"])
	}
	return ev
}

// runHub runs a hub until the test ends, or until the returned stop is
// called.
func runHub(t *testing.T, h *Hub) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	var done sync.WaitGroup
	done.Go(func() { h.Run(ctx) })
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			done.Wait()
		})
	}
	t.Cleanup(stop)
	return stop
}

func newTestHub(interval time.Duration, buffer int) *Hub {
	return NewHub(HubConfig{Interval: interval, Buffer: buffer, Logger: discard, Now: func() time.Time { return hubNow }})
}

// next takes the next frame of a client of the hub.
func next(t *testing.T, c *client, within time.Duration) (frame, bool) {
	t.Helper()
	select {
	case raw, open := <-c.events:
		if !open {
			return frame{}, false
		}
		return parseFrame(t, raw), true
	case <-time.After(within):
		t.Fatalf("no frame within %v", within)
		return frame{}, false
	}
}

func quiet(t *testing.T, c *client, d time.Duration) {
	t.Helper()
	select {
	case raw, open := <-c.events:
		if open {
			t.Errorf("unexpected frame %q", raw)
		}
	case <-time.After(d):
	}
}

func TestHubSnapshotIsSortedByName(t *testing.T) {
	h := newTestHub(time.Second, 4)
	h.Publish(summary("zeta", "Alpha", 1))
	h.Publish(summary("beta", "Beta", 2))
	h.Publish(summary("alpha", "Beta", 3)) // same name: by id
	h.Publish(summary("beta", "Beta", 4))  // a newer one replaces
	c, ok := h.subscribe()
	if !ok {
		t.Fatal("subscribe refused")
	}
	ev := wantSnapshot(t, parseFrame(t, <-c.events), "zeta", "alpha", "beta")
	if got := ev.Integrations[2]["counters"].(map[string]any)["processed"]; got != float64(4) {
		t.Errorf("snapshot holds processed %v, want the latest 4", got)
	}
}

func TestHubEmptySnapshotIsAnEmptyArray(t *testing.T) {
	h := newTestHub(time.Second, 4)
	c, _ := h.subscribe()
	f := parseFrame(t, <-c.events)
	if !strings.Contains(f.Data, `"integrations":[]`) {
		t.Errorf("data = %s", f.Data)
	}
}

func TestHubDeltasAreCoalesced(t *testing.T) {
	testutil.CheckGoroutines(t)
	const interval = 150 * time.Millisecond
	h := newTestHub(interval, 8)
	h.Publish(summary("a", "A", 1))
	h.Publish(summary("b", "B", 1))
	h.flush() // what happened before anyone listened is in the snapshot
	c, _ := h.subscribe()
	runHub(t, h)

	f, _ := next(t, c, time.Second)
	wantSnapshot(t, f, "a", "b")

	h.Publish(summary("a", "A", 2))
	f, _ = next(t, c, time.Second)
	first := time.Now()
	wantDelta(t, f, "a")

	// Three changes within the interval: one delta, with the latest of each.
	h.Publish(summary("b", "B", 5))
	h.Publish(summary("a", "A", 3))
	h.Publish(summary("a", "A", 4))
	f, _ = next(t, c, time.Second)
	gap := time.Since(first)
	ev := wantDelta(t, f, "a", "b")
	if got := ev.Changed[0]["counters"].(map[string]any)["processed"]; got != float64(4) {
		t.Errorf("a processed = %v, want the latest 4", got)
	}
	if gap < interval-30*time.Millisecond {
		t.Errorf("two deltas %v apart, want at least %v", gap, interval)
	}
	quiet(t, c, 3*interval)
}

func TestHubDisconnectsASlowClient(t *testing.T) {
	testutil.CheckGoroutines(t)
	h := newTestHub(10*time.Millisecond, 2)
	slow, _ := h.subscribe()
	fast, _ := h.subscribe()
	runHub(t, h)
	next(t, fast, time.Second) // the snapshot

	for i := range 4 {
		h.Publish(summary("a", "A", int64(i)))
		f, open := next(t, fast, time.Second)
		if !open {
			t.Fatalf("the fast client was disconnected at delta %d", i)
		}
		wantDelta(t, f, "a")
	}

	// The slow one got what its buffer holds, and then its stream ended.
	f, _ := next(t, slow, time.Second)
	wantSnapshot(t, f)
	f, _ = next(t, slow, time.Second)
	wantDelta(t, f, "a")
	if _, open := next(t, slow, time.Second); open {
		t.Fatal("the slow client is still connected")
	}
	h.mu.Lock()
	_, slowThere := h.clients[slow]
	_, fastThere := h.clients[fast]
	h.mu.Unlock()
	if slowThere || !fastThere {
		t.Errorf("clients: slow %v, fast %v", slowThere, fastThere)
	}
	h.unsubscribe(slow) // the stream's own cleanup must not close twice
}

func TestHubShutdownEndsEveryStream(t *testing.T) {
	testutil.CheckGoroutines(t)
	h := newTestHub(10*time.Millisecond, 4)
	c, _ := h.subscribe()
	stop := runHub(t, h)
	stop()
	next(t, c, time.Second) // the snapshot
	if _, open := next(t, c, time.Second); open {
		t.Error("stream still open after shutdown")
	}
	if _, ok := h.subscribe(); ok {
		t.Error("subscribe after shutdown was accepted")
	}
	h.Publish(summary("a", "A", 1)) // never blocks, also after shutdown
}

// streamEnv is the real handler on a test server, with a running hub.
type streamEnv struct {
	srv     *httptest.Server
	hub     *Hub
	stopHub func()
}

func newStreamEnv(t *testing.T, hub *Hub, mod func(*Config)) *streamEnv {
	t.Helper()
	h := newTestHandler(t, newFakeFleet(), func(c *Config) {
		c.Hub = hub
		if mod != nil {
			mod(c)
		}
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close) // after the hub stopped, which ends the streams
	return &streamEnv{srv: srv, hub: hub, stopHub: runHub(t, hub)}
}

// stream is one open /api/events with a goroutine that reads its frames.
type stream struct {
	resp   *http.Response
	frames chan frame
	done   chan error // the read error that ended the stream; nil at EOF
}

func (e *streamEnv) open(t *testing.T) *stream {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := e.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	s := &stream{resp: resp, frames: make(chan frame, 64), done: make(chan error, 1)}
	go func() {
		defer close(s.frames)
		r := bufio.NewReader(resp.Body)
		var raw []byte
		for {
			line, err := r.ReadBytes('\n')
			raw = append(raw, line...)
			if err != nil {
				if err == io.EOF && len(raw) == 0 {
					err = nil
				}
				s.done <- err
				return
			}
			if string(line) == "\n" {
				s.frames <- readFrame(raw)
				raw = nil
			}
		}
	}()
	return s
}

func (s *stream) next(t *testing.T, within time.Duration) frame {
	t.Helper()
	select {
	case f, open := <-s.frames:
		if !open {
			t.Fatalf("stream ended: %v", <-s.done)
		}
		if f.Bad != "" {
			t.Errorf("unexpected line %q in the stream", f.Bad)
		}
		return f
	case <-time.After(within):
		t.Fatalf("no frame within %v", within)
		return frame{}
	}
}

// ended waits for the stream to end and reports whether it ended cleanly.
func (s *stream) ended(t *testing.T, within time.Duration) {
	t.Helper()
	timeout := time.After(within)
	for {
		select {
		case f, open := <-s.frames:
			if !open {
				if err := <-s.done; err != nil {
					t.Errorf("stream ended with %v, want a clean end", err)
				}
				return
			}
			if f.Comment == "" {
				t.Errorf("unexpected frame before the end: %+v", f)
			}
		case <-timeout:
			t.Fatalf("stream did not end within %v", within)
		}
	}
}

func TestEventStreamSnapshotThenDeltas(t *testing.T) {
	testutil.CheckGoroutines(t)
	hub := newTestHub(50*time.Millisecond, 8)
	hub.Publish(summary("b", "Beta", 1))
	hub.Publish(summary("a", "Alpha", 1))
	hub.flush()
	env := newStreamEnv(t, hub, nil)

	s := env.open(t)
	wantSnapshot(t, s.next(t, 2*time.Second), "a", "b")

	hub.Publish(summary("b", "Beta", 2))
	ev := wantDelta(t, s.next(t, 2*time.Second), "b")
	if got := ev.Changed[0]["counters"].(map[string]any)["processed"]; got != float64(2) {
		t.Errorf("processed = %v", got)
	}

	// A second client gets the state as it is now.
	s2 := env.open(t)
	ev = wantSnapshot(t, s2.next(t, 2*time.Second), "a", "b")
	if got := ev.Integrations[1]["counters"].(map[string]any)["processed"]; got != float64(2) {
		t.Errorf("snapshot of the second client: processed = %v", got)
	}

	hub.Publish(summary("c", "Gamma", 1))
	wantDelta(t, s.next(t, 2*time.Second), "c")
	wantDelta(t, s2.next(t, 2*time.Second), "c")
}

func TestEventStreamPings(t *testing.T) {
	testutil.CheckGoroutines(t)
	env := newStreamEnv(t, newTestHub(50*time.Millisecond, 8), func(c *Config) { c.PingInterval = 80 * time.Millisecond })
	s := env.open(t)
	wantSnapshot(t, s.next(t, 2*time.Second))
	for range 2 {
		f := s.next(t, 2*time.Second)
		if f.Event != "ping" || f.Data != `{"at":"2026-12-05T21:30:00Z"}` {
			t.Fatalf("frame = %+v, want a ping event", f)
		}
	}
}

// TestEventStreamPingsWhileBusy: a ping comes every interval, also when
// deltas come more often than that.
func TestEventStreamPingsWhileBusy(t *testing.T) {
	testutil.CheckGoroutines(t)
	env := newStreamEnv(t, newTestHub(10*time.Millisecond, 64), func(c *Config) { c.PingInterval = 150 * time.Millisecond })
	s := env.open(t)
	wantSnapshot(t, s.next(t, 2*time.Second))
	stop := make(chan struct{})
	busy := make(chan struct{})
	go func() {
		defer close(busy)
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-tick.C:
				env.hub.Publish(summary("busy", "Busy", int64(i)))
			}
		}
	}()
	defer func() {
		close(stop)
		<-busy
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		f := s.next(t, 2*time.Second)
		if f.Event == "ping" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no ping while deltas kept coming")
		}
	}
}

func TestEventStreamEndsWhenTheHubDropsTheClient(t *testing.T) {
	testutil.CheckGoroutines(t)
	env := newStreamEnv(t, newTestHub(50*time.Millisecond, 8), nil)
	s := env.open(t)
	wantSnapshot(t, s.next(t, 2*time.Second))

	env.hub.mu.Lock()
	for c := range env.hub.clients {
		env.hub.drop(c) // as for a client that is too slow
	}
	env.hub.mu.Unlock()
	s.ended(t, 2*time.Second)
}

func TestEventStreamEndsCleanlyOnShutdown(t *testing.T) {
	testutil.CheckGoroutines(t)
	env := newStreamEnv(t, newTestHub(50*time.Millisecond, 8), nil)
	s1, s2 := env.open(t), env.open(t)
	wantSnapshot(t, s1.next(t, 2*time.Second))
	wantSnapshot(t, s2.next(t, 2*time.Second))

	env.stopHub()
	s1.ended(t, 2*time.Second)
	s2.ended(t, 2*time.Second)

	resp, err := env.srv.Client().Get(env.srv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status after shutdown = %d, want 503", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q", ct)
	}
}

func TestEventStreamEndsWhenTheClientGoes(t *testing.T) {
	testutil.CheckGoroutines(t)
	env := newStreamEnv(t, newTestHub(50*time.Millisecond, 8), nil)
	s := env.open(t)
	wantSnapshot(t, s.next(t, 2*time.Second))
	if err := s.resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		env.hub.mu.Lock()
		n := len(env.hub.clients)
		env.hub.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d client(s) still subscribed after the client went", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
