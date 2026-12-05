package runtimetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// WorkbenchEnv holds, as JSON, the WorkbenchScript of a fake workbench.
const WorkbenchEnv = "AIF_TEST_FAKE_WORKBENCH"

// FixturesEnv names the directory api/fixtures for a fake workbench.
const FixturesEnv = "AIF_TEST_FIXTURES"

// WorkbenchScript says how a fake workbench behaves. The zero value serves
// at once and stops when asked.
type WorkbenchScript struct {
	// ExitRuns makes the first ExitRuns runs in a working directory exit
	// with an error ExitAfterMs after their start. The runs are counted in
	// a file in the working directory.
	ExitRuns    int `json:"exitRuns,omitempty"`
	ExitAfterMs int `json:"exitAfterMs,omitempty"`
	// LosePort makes the first LosePort runs exit as dif does when its MCP
	// port is taken.
	LosePort int `json:"losePort,omitempty"`
}

// Env renders the script as the environment entry of WorkbenchEnv.
func (s WorkbenchScript) Env() string {
	raw, err := json.Marshal(s)
	if err != nil {
		panic(err) // a script of plain fields always marshals
	}
	return WorkbenchEnv + "=" + string(raw)
}

// mainWorkbench is the fake `dif run --dir D --watch --mcp-address A
// --sandbox --log-format json`: it checks what the Factory must give a
// workbench and serves the fake MCP endpoint on A.
func mainWorkbench(dir, addr string, watch, sandbox bool, args []string, stdout, stderr io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "Error: "+format+"\n", a...)
		return 1
	}
	token := os.Getenv("DIF_MCP_TOKEN")
	switch {
	case len(token) < 32:
		return fail("mcp: DIF_MCP_TOKEN must be at least 32 characters")
	case strings.Contains(strings.Join(args, " "), token):
		return fail("the token is on the command line")
	case !watch || !sandbox:
		return fail("a workbench runs with --watch and --sandbox")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fail("--dir: %v", err)
	}
	if len(entries) > 0 {
		return fail("--dir %s is not empty", dir)
	}
	var script WorkbenchScript
	if raw := os.Getenv(WorkbenchEnv); raw != "" {
		if err := json.Unmarshal([]byte(raw), &script); err != nil {
			return fail("%s: %v", WorkbenchEnv, err)
		}
	}
	if err := os.WriteFile(PIDFile, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return fail("%v", err)
	}
	if script.LosePort > 0 {
		lost, err := countRun("lost-ports")
		if err != nil {
			return fail("%v", err)
		}
		if lost <= script.LosePort {
			return fail("mcp listener: listen tcp %s: bind: address already in use", addr)
		}
	}
	var exit <-chan time.Time
	if script.ExitRuns > 0 {
		run, err := countRun("runs")
		if err != nil {
			return fail("%v", err)
		}
		if run <= script.ExitRuns {
			timer := time.NewTimer(time.Duration(script.ExitAfterMs) * time.Millisecond)
			defer timer.Stop()
			exit = timer.C
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fail("mcp listener: %v", err)
	}
	server := &http.Server{Handler: NewMCP(token, os.Getenv(FixturesEnv)), ReadHeaderTimeout: 5 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	line, _ := json.Marshal(map[string]any{"level": "INFO", "msg": "mcp listener started", "address": addr})
	fmt.Fprintln(stdout, string(line))

	code := 0
	select {
	case <-ctx.Done():
	case <-exit:
		fmt.Fprintln(stderr, "Error: the fake workbench exits on purpose")
		code = 1
	case err := <-served:
		return fail("mcp listener: %v", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return fail("%v", err)
	}
	<-served
	return code
}
