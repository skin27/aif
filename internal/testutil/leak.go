// Package testutil holds what several packages' tests share: a check that a
// test leaves no goroutine behind, and a look at whether a process lives.
package testutil

import (
	"bytes"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// CheckGoroutines fails the test when goroutines that started during it are
// still there some time after it (and its other cleanups) ended. Call it
// first in a test, so that its cleanup runs last.
func CheckGoroutines(t testing.TB) {
	t.Helper()
	before := goroutines()
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		for {
			leaked := leakedSince(before)
			if len(leaked) == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("%d goroutine(s) left behind:\n\n%s", len(leaked), strings.Join(leaked, "\n\n"))
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
}

// goroutines returns the stack of every goroutine by its id.
func goroutines() map[int]string {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	out := make(map[int]string)
	for _, stack := range bytes.Split(buf, []byte("\n\n")) {
		// "goroutine 12 [running]:\n..."
		fields := bytes.Fields(stack)
		if len(fields) < 2 || string(fields[0]) != "goroutine" {
			continue
		}
		id, err := strconv.Atoi(string(fields[1]))
		if err != nil {
			continue
		}
		out[id] = string(stack)
	}
	return out
}

// leakedSince returns the stacks of the goroutines that are not in before
// and that a test is answerable for.
func leakedSince(before map[int]string) []string {
	var leaked []string
	for id, stack := range goroutines() {
		if _, was := before[id]; was {
			continue
		}
		// Not leaks: the goroutine that runs this check, and what the
		// runtime starts once per process for signals.
		if strings.Contains(stack, "testutil.goroutines") ||
			strings.Contains(stack, "runtime.ensureSigM") ||
			strings.Contains(stack, "os/signal.loop") ||
			strings.Contains(stack, "os/signal.signal_recv") {
			continue
		}
		leaked = append(leaked, stack)
	}
	return leaked
}
