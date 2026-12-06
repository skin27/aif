//go:build e2e

// Package e2e runs the real `aif serve` with the real dif and checks the
// demo of slice 1 through the HTTP API and the event stream. It needs
// AIF_DIF_BIN and the build tag e2e:
//
//	AIF_DIF_BIN=/path/to/dif go test -tags e2e -count=1 ./e2e/...
package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// aifBin is the Factory built for this run, by TestMain; aifScriptedBin is
// the same built with the tag aifscripted, whose assistant answers from a
// script.
var aifBin, aifScriptedBin string

func TestMain(m *testing.M) {
	os.Exit(buildAndRun(m))
}

func buildAndRun(m *testing.M) int {
	dir, err := os.MkdirTemp("", "aif-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	aifBin = filepath.Join(dir, "aif")
	aifScriptedBin = filepath.Join(dir, "aif-scripted")
	if runtime.GOOS == "windows" {
		aifBin += ".exe"
		aifScriptedBin += ".exe"
	}
	for _, b := range [][]string{{"-o", aifBin}, {"-tags", "aifscripted", "-o", aifScriptedBin}} {
		build := exec.Command("go", append(append([]string{"build"}, b...), "./cmd/aif")...)
		build.Dir = ".."
		build.Stdout, build.Stderr = os.Stderr, os.Stderr
		if err := build.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "build aif:", err)
			return 1
		}
	}
	return m.Run()
}

// difBin is the dif the Factory runs integrations with.
func difBin(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("AIF_DIF_BIN")
	if bin == "" {
		t.Fatal("AIF_DIF_BIN is not set: the end-to-end tests need a dif binary")
	}
	return bin
}

// logBuffer collects the Factory's log for a failure message and for the
// address it listens on.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

var listening = regexp.MustCompile(`msg="factory listening" addr=(\S+)`)

// workbenchStarted is the log line of every start of the workbench, which is
// a dif process of the Factory too, and not a runtime.
var workbenchStarted = regexp.MustCompile(`msg="daemon started" daemon=workbench pid=(\d+)`)

// factory is one run of `aif serve`.
type factory struct {
	t      *testing.T
	cmd    *exec.Cmd
	log    *logBuffer
	base   string
	done   chan struct{}
	client *http.Client
}

// startFactory starts `aif serve` on a data directory and waits until it
// listens.
func startFactory(t *testing.T, data string, args ...string) *factory {
	t.Helper()
	return startBinary(t, aifBin, data, args...)
}

// startBinary starts `serve` of a build of the Factory.
func startBinary(t *testing.T, bin, data string, args ...string) *factory {
	t.Helper()
	log := &logBuffer{}
	all := append([]string{"serve", "--addr", "127.0.0.1:0", "--data", data, "--dif-bin", difBin(t), "--poll-interval", "500ms"}, args...)
	cmd := exec.Command(bin, all...)
	cmd.Stdout, cmd.Stderr = log, log
	newProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	f := &factory{t: t, cmd: cmd, log: log, done: make(chan struct{}), client: &http.Client{Timeout: 10 * time.Second}}
	go func() {
		defer close(f.done)
		_ = cmd.Wait() // the exit code is read in stop
	}()
	t.Cleanup(func() {
		select {
		case <-f.done:
		default:
			_ = cmd.Process.Kill() // the test failed before it stopped the Factory
			<-f.done
		}
		f.client.CloseIdleConnections()
		if t.Failed() {
			t.Logf("factory log:\n%s", log.String())
		}
	})
	deadline := time.Now().Add(15 * time.Second)
	for {
		if m := listening.FindStringSubmatch(log.String()); m != nil {
			f.base = "http://" + m[1]
			return f
		}
		select {
		case <-f.done:
			t.Fatalf("aif serve exited at once:\n%s", log.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("aif serve did not listen:\n%s", log.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// stop stops the Factory as Ctrl+C does and checks that it exits 0 and
// leaves no runtime and no workbench process.
func (f *factory) stop() {
	f.t.Helper()
	runtimes := append(f.runtimes(), f.workbenches()...)
	if err := interrupt(f.cmd.Process); err != nil {
		f.t.Fatalf("interrupt aif: %v", err)
	}
	select {
	case <-f.done:
	case <-time.After(30 * time.Second):
		f.t.Fatal("aif serve did not stop within 30s")
	}
	if code := f.cmd.ProcessState.ExitCode(); code != 0 {
		f.t.Errorf("aif serve exited with %d, want 0", code)
	}
	for _, pid := range runtimes {
		if alive(pid) {
			f.t.Errorf("runtime process %d outlived aif serve", pid)
		}
	}
	log := f.log.String()
	if !strings.Contains(log, `msg="factory stopped"`) {
		f.t.Error("the log does not say the Factory stopped in order")
	}
	for _, forced := range []string{"killing it", "runtime killed"} {
		if strings.Contains(log, forced) {
			f.t.Errorf("a runtime was killed instead of stopped gracefully (log: %q)", forced)
		}
	}
}

// runtimes returns the dif processes the Factory runs now for its
// integrations: every dif child but the workbench.
func (f *factory) runtimes() []int {
	f.t.Helper()
	pids, err := children(f.cmd.Process.Pid, filepath.Base(difBin(f.t)))
	if err != nil {
		f.t.Fatalf("list the runtimes: %v", err)
	}
	workbenches := map[int]bool{}
	for _, pid := range f.workbenchPIDs() {
		workbenches[pid] = true
	}
	out := pids[:0]
	for _, pid := range pids {
		if !workbenches[pid] {
			out = append(out, pid)
		}
	}
	return out
}

// workbenchPIDs returns the process ids of every start of the workbench.
func (f *factory) workbenchPIDs() []int {
	var out []int
	for _, m := range workbenchStarted.FindAllStringSubmatch(f.log.String(), -1) {
		if pid, err := strconv.Atoi(m[1]); err == nil {
			out = append(out, pid)
		}
	}
	return out
}

// workbenches returns the workbench processes that run now.
func (f *factory) workbenches() []int {
	var out []int
	for _, pid := range f.workbenchPIDs() {
		if alive(pid) {
			out = append(out, pid)
		}
	}
	return out
}

type counters struct {
	Processed int64 `json:"processed"`
	Failed    int64 `json:"failed"`
	InFlight  int64 `json:"inFlight"`
}

type summary struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	DesiredState  string   `json:"desiredState"`
	State         string   `json:"state"`
	Reason        string   `json:"reason"`
	Version       int      `json:"version"`
	LatestVersion int      `json:"latestVersion"`
	HasDraft      bool     `json:"hasDraft"`
	Counters      counters `json:"counters"`
	UpdatedAt     string   `json:"updatedAt"`
	Replicas      struct {
		Desired int `json:"desired"`
		Ready   int `json:"ready"`
		Wanted  int `json:"wanted"`
	} `json:"replicas"`
	Scaling struct {
		Class       string `json:"class"`
		Reason      string `json:"reason"`
		MinReplicas int    `json:"minReplicas"`
		MaxReplicas int    `json:"maxReplicas"`
	} `json:"scaling"`
	Rollout *struct {
		FromVersion int    `json:"fromVersion"`
		ToVersion   int    `json:"toVersion"`
		Phase       string `json:"phase"`
		Reason      string `json:"reason"`
		Updated     int    `json:"updated"`
		Ready       int    `json:"ready"`
		StartedAt   string `json:"startedAt"`
		EndedAt     string `json:"endedAt"`
	} `json:"rollout"`
}

// do sends a request and decodes the answer into out, checking the status.
func (f *factory) do(method, path string, body any, want int, out any) {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, f.base+path, reader)
	if err != nil {
		f.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := f.client.Do(req)
	if err != nil {
		f.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	if resp.StatusCode != want {
		f.t.Fatalf("%s %s: %d, want %d: %s", method, path, resp.StatusCode, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			f.t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
}

func (f *factory) get(id string) summary {
	f.t.Helper()
	var s summary
	f.do(http.MethodGet, "/api/integrations/"+id, nil, http.StatusOK, &s)
	return s
}

// stream is an open /api/events: it keeps the latest summary of every
// integration and checks that processed never goes down.
type stream struct {
	t      *testing.T
	cancel context.CancelFunc
	done   chan struct{}

	mu       sync.Mutex
	latest   map[string]summary
	snapshot bool
	backward []string
	err      error
}

func (f *factory) events() *stream {
	f.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.base+"/api/events", nil)
	if err != nil {
		cancel()
		f.t.Fatal(err)
	}
	resp, err := (&http.Client{}).Do(req) // no timeout: the stream is one long answer
	if err != nil {
		cancel()
		f.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		cancel()
		f.t.Fatalf("events: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	s := &stream{t: f.t, cancel: cancel, done: make(chan struct{}), latest: map[string]summary{}}
	go func() {
		defer close(s.done)
		defer resp.Body.Close()
		s.read(resp.Body)
	}()
	f.t.Cleanup(s.close)
	return s
}

func (s *stream) close() {
	s.cancel()
	<-s.done
}

func (s *stream) read(body io.Reader) {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	event := ""
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			s.take(event, []byte(strings.TrimPrefix(line, "data: ")))
		}
	}
	s.mu.Lock()
	s.err = scanner.Err()
	s.mu.Unlock()
}

func (s *stream) take(event string, data []byte) {
	var msg struct {
		Integrations []summary `json:"integrations"`
		Changed      []summary `json:"changed"`
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := json.Unmarshal(data, &msg); err != nil {
		s.err = fmt.Errorf("%s: %w", event, err)
		return
	}
	list := msg.Changed
	if event == "fleet.snapshot" {
		s.snapshot = true
		list = msg.Integrations
	}
	for _, sum := range list {
		if old, ok := s.latest[sum.ID]; ok && sum.Counters.Processed < old.Counters.Processed {
			s.backward = append(s.backward, fmt.Sprintf("%s: processed %d after %d", sum.ID, sum.Counters.Processed, old.Counters.Processed))
		}
		s.latest[sum.ID] = sum
	}
}

// await waits until the summary of id satisfies ok, and returns it.
func (s *stream) await(id, what string, timeout time.Duration, ok func(summary) bool) summary {
	s.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		sum, seen := s.latest[id]
		err := s.err
		s.mu.Unlock()
		if seen && ok(sum) {
			return sum
		}
		if err != nil {
			s.t.Fatalf("event stream: %v", err)
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("timed out after %v waiting for %s; last summary: %+v", timeout, what, sum)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// check fails the test if a count went backwards on the stream.
func (s *stream) check() {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.snapshot {
		s.t.Error("the stream did not start with a snapshot")
	}
	for _, b := range s.backward {
		s.t.Errorf("a count went down: %s", b)
	}
}

// ended reports whether the stream ended by itself within the timeout.
func (s *stream) ended(timeout time.Duration) bool {
	select {
	case <-s.done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// ticks counts the messages the ticker flow of an integration logged, over
// every run of its runtime: its log step writes one record per message
// before the message completes. processed may be below it (what a killed
// runtime completed after the last poll is lost) and never above it.
func ticks(t *testing.T, data, id string) int64 {
	t.Helper()
	var n int64
	for _, name := range []string{"runtime.log.1", "runtime.log"} {
		raw, err := os.ReadFile(filepath.Join(data, "runtimes", "i-"+id, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.Contains(line, `"msg":"message"`) && strings.Contains(line, `"flow":"ticker"`) {
				n++
			}
		}
	}
	return n
}

// notOverCounted checks that what the Factory counted is not more than what
// the runtime processed, and returns both.
func notOverCounted(t *testing.T, f *factory, data, id string) (processed, logged int64) {
	t.Helper()
	processed = f.get(id).Counters.Processed // first: the log only grows
	logged = ticks(t, data, id)
	if processed > logged {
		t.Errorf("over-counted: processed %d, but the runtime logged %d messages", processed, logged)
	}
	return processed, logged
}
