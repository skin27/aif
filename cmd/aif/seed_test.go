package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/testutil"
)

func fixturesDir(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "api", "fixtures"))
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// TestASeedThatDoesNotValidateStopsTheStart: serve exits 1, says why on
// stderr with the diagnostics, and leaves no workbench behind.
func TestASeedThatDoesNotValidateStopsTheStart(t *testing.T) {
	testutil.CheckGoroutines(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(runtimetest.Env, "1")
	t.Setenv(runtimetest.FixturesEnv, fixturesDir(t))
	data := t.TempDir()
	seed := filepath.Join(fixturesDir(t), "orders-bad-options.dil")

	var stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	code := run(ctx, []string{"serve", "--addr", "127.0.0.1:0", "--data", data, "--dif-bin", self, "--seed", "orders=" + seed},
		env(nil), &bytes.Buffer{}, &stderr)
	if code != exitFailure {
		t.Fatalf("exit code %d, want %d; stderr:\n%s", code, exitFailure, stderr.String())
	}
	out := stderr.String()
	for _, want := range []string{
		"seed orders: " + seed + " does not pass validation",
		"orders-bad-options.dil:21:16: error unknown-option: queue: unknown option nosuch (flow review, step next, option nosuch)",
		"orders-bad-options.dil:29:28: error unknown-option: log: unknown option level (flow fulfil, step done, option level)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stderr lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "factory listening") {
		t.Error("serve listened before its seeds were in")
	}
	raw, err := os.ReadFile(filepath.Join(data, "workbench", "work", runtimetest.PIDFile))
	if err != nil {
		t.Fatal(err)
	}
	if pid, err := strconv.Atoi(string(raw)); err != nil || testutil.Alive(pid) {
		t.Errorf("the workbench %q outlived serve (%v)", raw, err)
	}
}

func TestSeedErrorText(t *testing.T) {
	e := &seedError{id: "x", path: "/a/x.dil", validation: design.Validation{
		Error: "no flow",
		Diagnostics: []design.Diagnostic{
			{Severity: "warning", Code: "w", Message: "careful"},
			{Severity: "error", Code: "syntax-error", Message: "found '{'", Line: 12, Col: 30},
		},
	}}
	want := "seed x: /a/x.dil does not pass validation: no flow\n  x.dil: warning w: careful\n  x.dil:12:30: error syntax-error: found '{'"
	if got := e.Error(); got != want {
		t.Errorf("text:\n%s\nwant:\n%s", got, want)
	}
}
