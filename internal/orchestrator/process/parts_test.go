package process

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/testutil"
)

func TestExtension(t *testing.T) {
	tests := []struct {
		name, source, want string
	}{
		{"json", `{"dil": {}}`, ".json"},
		{"json after white space", " \n\t{\"dil\": {}}", ".json"},
		{"json after a byte order mark", string(rune(0xFEFF)) + "{}", ".json"},
		{"xml", `<?xml version="1.0"?><dil/>`, ".xml"},
		{"xml after white space", "\n  <dil/>", ".xml"},
		{"yaml document marker", "---\ndil:\n", ".yaml"},
		{"yaml directive", "%YAML 1.2\n---\n", ".yaml"},
		{"yaml dil key", "dil:\n  integrations: {}\n", ".yaml"},
		{"yaml after comment lines", "# orders\n# more\n\ndil:\n", ".yaml"},
		{"yaml marker after a comment", "  # c\n---\n", ".yaml"},
		{"dil text", "integration orders {\n}\n", ".dil"},
		{"dil text after a comment", "# c\nflow x {}\n", ".dil"},
		{"a comment and nothing else", "# only\n", ".dil"},
		{"empty", "", ".dil"},
		{"dil key not at the start", "x: 1\ndil:\n", ".dil"},
		{"a word that starts like the key", "dilemma\n", ".dil"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Extension(tt.source); got != tt.want {
				t.Errorf("Extension(%q) = %q, want %q", tt.source, got, tt.want)
			}
		})
	}
}

func TestWriteArtefact(t *testing.T) {
	dir := t.TempDir()
	path, err := writeArtefact(dir, 3, "dil:\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "v3", "integration.yaml"); path != want {
		t.Errorf("path = %s, want %s", path, want)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := writeArtefact(dir, 3, "dil:\n")
	if err != nil || again != path {
		t.Fatalf("second write: %s, %v", again, err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Error("a document with the same content was written again")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "v3"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("version directory holds %d entries, want only the document", len(entries))
	}
}

func TestBackoff(t *testing.T) {
	b := backoff{min: time.Second, max: 30 * time.Second}
	var got []time.Duration
	for range 7 {
		got = append(got, b.next())
	}
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30}
	for i := range want {
		if got[i] != want[i]*time.Second {
			t.Fatalf("waits = %v, want %v seconds", got, want)
		}
	}
	b.reset()
	if d := b.next(); d != time.Second {
		t.Errorf("after reset = %v, want 1s", d)
	}
}

func TestBackoffAfterExit(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	stable := 10 * time.Second
	type exit struct {
		readyFor time.Duration // -1: never ready
		want     time.Duration
	}
	tests := []struct {
		name  string
		exits []exit
	}{
		{"never ready: doubling", []exit{{-1, 1}, {-1, 2}, {-1, 4}, {-1, 8}}},
		{"ready briefly: doubling", []exit{{-1, 1}, {time.Second, 2}, {9 * time.Second, 4}}},
		{"ready long enough: from the start again", []exit{{-1, 1}, {-1, 2}, {-1, 4}, {stable, 1}, {-1, 2}}},
		{"stable every time", []exit{{time.Minute, 1}, {time.Minute, 1}, {time.Minute, 1}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := backoff{min: time.Second, max: 30 * time.Second}
			for i, e := range tt.exits {
				var since time.Time
				if e.readyFor >= 0 {
					since = now.Add(-e.readyFor)
				}
				if got := b.afterExit(since, now, stable); got != e.want*time.Second {
					t.Fatalf("exit %d: wait %v, want %v", i, got, e.want*time.Second)
				}
			}
		})
	}
}

func TestLostPort(t *testing.T) {
	tests := []struct {
		reason string
		want   bool
	}{
		{"monitor listener: listen tcp 127.0.0.1:5000: bind: address already in use", true},
		{"monitor listener: listen tcp 127.0.0.1:5000: bind: Only one usage of each socket address (protocol/network address/port) is normally permitted.", true},
		{"program contains no flows", false},
		{"source failed: dial tcp: connect: connection refused", false},
	}
	for _, tt := range tests {
		if got := lostPort(tt.reason); got != tt.want {
			t.Errorf("lostPort(%q) = %v, want %v", tt.reason, got, tt.want)
		}
	}
}

func TestLogSink(t *testing.T) {
	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{"nothing", nil, ""},
		{"info only", []string{`{"level":"INFO","msg":"service ready"}` + "\n"}, ""},
		{"an error record", []string{`{"level":"ERROR","msg":"source stopped","error":"refused"}` + "\n"}, "source stopped: refused"},
		{"an error record without error field", []string{`{"level":"ERROR","msg":"flow failed"}` + "\n"}, "flow failed"},
		{"the last error wins", []string{
			`{"level":"ERROR","msg":"first"}` + "\n",
			`{"level":"INFO","msg":"between"}` + "\n",
			`{"level":"ERROR","msg":"second"}` + "\n",
		}, "second"},
		{"the line dif prints when it gives up", []string{"Error: program contains no flows\n"}, "program contains no flows"},
		{"a line split over writes", []string{`{"level":"ER`, `ROR","msg":"split"}`, "\n"}, "split"},
		{"a last line without a newline", []string{"Error: no newline"}, "no newline"},
		{"not json", []string{"{not json ERROR\n"}, ""},
		{"an overlong line is not read", []string{`{"level":"ERROR","msg":"` + strings.Repeat("x", maxLineBytes) + `"}` + "\n"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newLogSink(filepath.Join(t.TempDir(), "runtime.log"), 1<<20)
			t.Cleanup(func() {
				if err := s.close(); err != nil {
					t.Error(err)
				}
			})
			s.beginRun()
			for _, w := range tt.writes {
				if n, err := s.Write([]byte(w)); err != nil || n != len(w) {
					t.Fatalf("write: %d, %v", n, err)
				}
			}
			got, err := s.result()
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("last error = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLogSinkForgetsTheErrorOfTheLastRun(t *testing.T) {
	s := newLogSink(filepath.Join(t.TempDir(), "runtime.log"), 1<<20)
	defer s.close()
	s.beginRun()
	_, _ = s.Write([]byte("Error: first run\n"))
	s.beginRun()
	if got, _ := s.result(); got != "" {
		t.Errorf("last error of a new run = %q, want none", got)
	}
}

func TestLogSinkIsCapped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.log")
	s := newLogSink(path, 1000)
	line := strings.Repeat("x", 99) + "\n"
	for range 50 {
		if _, err := s.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.result(); err != nil {
		t.Fatal(err)
	}
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + ".1"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > 1000 {
			t.Errorf("%s holds %d bytes, above the cap", filepath.Base(p), info.Size())
		}
	}
}

func TestPortLostToAnotherProcessIsRetried(t *testing.T) {
	testutil.CheckGoroutines(t)
	cfg := fakeConfig(t)
	// A retry that waited for the backoff would take two minutes for the two
	// lost ports, far beyond the deadline below; starting three processes on
	// a busy machine takes seconds, well within it.
	cfg.BackoffMin = time.Minute
	cfg.BackoffMax = time.Minute
	h := newHarness(t, cfg)

	h.apply("racy", 1, runtimetest.Script{LosePort: 2}.Source())
	deadline := time.After(40 * time.Second)
	probe := time.NewTicker(50 * time.Millisecond)
	defer probe.Stop()
	current := "" // the monitor of the latest run
	for {
		select {
		case ev := <-h.o.Events():
			if ev.IntegrationID != "racy" || len(ev.Instances) != 1 {
				continue
			}
			in := ev.Instances[0]
			if in.Phase == orchestrator.PhaseExited {
				t.Fatalf("a lost port was reported as an exit: %+v", in)
			}
			if in.Restarts != 0 {
				t.Fatalf("a lost port counted as a restart: %+v", in)
			}
			if in.Phase == orchestrator.PhaseRunning {
				current = in.MonitorURL
			}
		case <-probe.C:
			// Asked without holding up the events: a run that lost its
			// port never answers, and the next event is its retry.
			if current != "" && h.readyWithin(current, 100*time.Millisecond) {
				return
			}
		case <-deadline:
			t.Fatal("the runtime did not run after losing its port")
		}
	}
}
