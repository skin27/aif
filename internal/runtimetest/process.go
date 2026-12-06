// Package runtimetest stands in for a DIF runtime in tests: Main is a fake
// `dif` executable (a test binary runs it instead of its tests when Env is
// set), and Monitor is a fake monitor port on httptest.
package runtimetest

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// Env is the environment variable that turns a test binary into the fake
// runtime: its TestMain calls Main when the variable is set.
const Env = "AIF_TEST_FAKE_RUNTIME"

// PIDFile is the file in its working directory where the fake runtime
// writes its process id.
const PIDFile = "fake-runtime.pid"

// PermissionsFile is the file in its working directory where the fake
// runtime writes the permissions of its service configuration, as JSON.
const PermissionsFile = "fake-runtime-permissions.json"

// ChannelsFile is the file in its working directory where the fake runtime
// writes the channels block of its service configuration, as JSON ("null"
// when it has none).
const ChannelsFile = "fake-runtime-channels.json"

// TokensFile is the file in its working directory where the fake runtime
// writes the inspect and replay tokens of its environment, as JSON: a test
// reads what the orchestrator gave it. A real runtime never writes them.
const TokensFile = "fake-runtime-tokens.json"

// Script is the "DIL document" of the fake runtime: JSON that says how the
// process behaves. The zero Script is a runtime that becomes ready at once,
// completes a message every 20 ms and stops when asked.
type Script struct {
	// Fail makes the process print "Error: <Fail>" and exit 1 at once, as
	// dif does for a document it cannot run.
	Fail string `json:"fail,omitempty"`
	// LogError makes the process log an ERROR record with this error text
	// and exit 1 at once.
	LogError string `json:"logError,omitempty"`
	// ExitAfterMs makes the process exit with ExitCode that long after its
	// start, without a word.
	ExitAfterMs int `json:"exitAfterMs,omitempty"`
	ExitCode    int `json:"exitCode,omitempty"`
	// IgnoreStop makes the process ignore the request to stop, so that only
	// a kill ends it.
	IgnoreStop bool `json:"ignoreStop,omitempty"`
	// ReadyAfterMs delays readiness.
	ReadyAfterMs int `json:"readyAfterMs,omitempty"`
	// LosePort makes the first LosePort runs in a working directory exit as
	// dif does when its monitor port is taken. The runs are counted in a
	// file in the working directory.
	LosePort int `json:"losePort,omitempty"`
}

// Source renders a Script as the document to give to an orchestrator.
func (s Script) Source() string {
	b, err := json.Marshal(struct {
		Fake Script `json:"fake"`
	}{s})
	if err != nil {
		panic(err) // a Script of plain fields always marshals
	}
	return string(b)
}

// Main is the fake `dif`. It understands `run --file F --monitor-address A
// --log-format json --shutdown-timeout D` (or --config C --sandbox instead
// of --file, C holding files and permissions), serves /status and /readyz on A,
// and returns the exit code. With --mcp-address it is a fake workbench
// instead (see WorkbenchScript).
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "run" {
		fmt.Fprintln(stderr, "Error: the fake runtime only knows run")
		return 2
	}
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	file := flags.String("file", "", "")
	config := flags.String("config", "", "")
	addr := flags.String("monitor-address", "", "")
	dir := flags.String("dir", "", "")
	watch := flags.Bool("watch", false, "")
	sandbox := flags.Bool("sandbox", false, "")
	mcpAddr := flags.String("mcp-address", "", "")
	maxBytes := flags.Int64("max-bytes", 4<<20, "")
	flags.String("log-format", "json", "")
	flags.Duration("shutdown-timeout", 0, "")
	if err := flags.Parse(args[1:]); err != nil {
		return 2
	}
	if *mcpAddr != "" {
		if *maxBytes != 64<<20 {
			fmt.Fprintln(stderr, "Error: a workbench takes documents of up to 64 MiB (--max-bytes 67108864)")
			return 2
		}
		return mainWorkbench(*dir, *mcpAddr, *watch, *sandbox, args, stdout, stderr)
	}
	if *config != "" {
		// As dif: the files of the configuration, and its permissions,
		// which the fake keeps in its working directory for tests to read.
		raw, err := os.ReadFile(*config)
		if err != nil {
			fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		var cfg struct {
			Files       []string            `json:"files"`
			Permissions map[string][]string `json:"permissions"`
			Channels    json.RawMessage     `json:"channels"`
		}
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil || len(cfg.Files) != 1 {
			fmt.Fprintf(stderr, "Error: config %s: want one file and permissions\n", *config)
			return 2
		}
		if cfg.Permissions == nil || !*sandbox {
			fmt.Fprintln(stderr, "Error: the fake runtime runs only in the sandbox (permissions and --sandbox)")
			return 2
		}
		granted, _ := json.Marshal(cfg.Permissions)
		if err := os.WriteFile(PermissionsFile, granted, 0o600); err != nil {
			fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		channels := cfg.Channels
		if len(channels) == 0 {
			channels = json.RawMessage("null")
		}
		if err := os.WriteFile(ChannelsFile, channels, 0o600); err != nil {
			fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		tokens, _ := json.Marshal(map[string]string{"inspect": os.Getenv("DIF_INSPECT_TOKEN"), "replay": os.Getenv("DIF_REPLAY_TOKEN")})
		if err := os.WriteFile(TokensFile, tokens, 0o600); err != nil {
			fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		*file = cfg.Files[0]
	}
	raw, err := os.ReadFile(*file)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}
	var doc struct {
		Fake *Script `json:"fake"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Fake == nil {
		fmt.Fprintf(stderr, "Error: static validation failed: %s:1:1: not a fake runtime script\n", *file)
		return 1
	}
	script := *doc.Fake
	record := func(level, msg string, extra map[string]any) {
		rec := map[string]any{"time": time.Now().Format(time.RFC3339Nano), "level": level, "msg": msg}
		for k, v := range extra {
			rec[k] = v
		}
		line, _ := json.Marshal(rec)
		fmt.Fprintln(stdout, string(line))
	}
	// Tests find the process by this file in its working directory.
	if err := os.WriteFile(PIDFile, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}
	if script.LosePort > 0 {
		lost, err := countRun("lost-ports")
		if err != nil {
			fmt.Fprintf(stderr, "Error: %v\n", err)
			return 1
		}
		if lost <= script.LosePort {
			fmt.Fprintf(stderr, "Error: monitor listener: listen tcp %s: bind: address already in use\n", *addr)
			return 1
		}
	}
	switch {
	case script.Fail != "":
		record("INFO", "service draining", nil)
		fmt.Fprintf(stderr, "Error: %s\n", script.Fail)
		return 1
	case script.LogError != "":
		record("ERROR", "source stopped", map[string]any{"flow": "ticker", "error": script.LogError})
		return 1
	}

	ctx := context.Background()
	if script.IgnoreStop {
		// Taken and dropped: signal.Ignore does not hold back a console
		// event on Windows.
		deaf := make(chan os.Signal, 1)
		signal.Notify(deaf, os.Interrupt, syscall.SIGTERM)
		defer signal.Stop(deaf)
	} else {
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
	}

	start := time.Now()
	var stopping atomic.Bool
	ready := func() bool {
		return !stopping.Load() && time.Since(start) >= time.Duration(script.ReadyAfterMs)*time.Millisecond
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready() {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, _ *http.Request) {
		completed := int64(0)
		if ready() {
			completed = int64(time.Since(start) / (20 * time.Millisecond))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ready": ready(), "started": true, "stopping": stopping.Load(), "active": 0, "queued": 0,
			"flows": []map[string]any{{
				"ID": "ticker", "State": "started", "Since": start, "Completed": completed, "Failed": 0,
				"Source": "ready", "InFlight": 0, "DurationNanos": completed * 1000,
				"LastCompleted": time.Now(), "LastFailed": time.Time{},
				"MaxDurationNanos": 1000, "LastDurationNanos": 1000,
			}},
		})
	})
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(stderr, "Error: monitor listener: %v\n", err)
		return 1
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	record("INFO", "service ready", map[string]any{"flows": 1})

	var exit <-chan time.Time
	if script.ExitAfterMs > 0 {
		timer := time.NewTimer(time.Duration(script.ExitAfterMs) * time.Millisecond)
		defer timer.Stop()
		exit = timer.C
	}
	code := 0
	select {
	case <-ctx.Done():
		stopping.Store(true)
		record("INFO", "service draining", nil)
	case <-exit:
		code = script.ExitCode
	case err := <-served:
		fmt.Fprintf(stderr, "Error: monitor listener: %v\n", err)
		return 1
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}
	<-served
	if code == 0 {
		record("INFO", "service stopped", nil)
	}
	return code
}

// countRun adds one to the number in the file name of the working directory
// and returns the new number.
func countRun(name string) (int, error) {
	n := 0
	if raw, err := os.ReadFile(name); err == nil {
		n, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
	}
	n++
	if err := os.WriteFile(name, []byte(strconv.Itoa(n)), 0o600); err != nil {
		return 0, fmt.Errorf("count runs: %w", err)
	}
	return n, nil
}
