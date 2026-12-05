package orchestrator

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestOneLine(t *testing.T) {
	long := strings.Repeat("é", 400)
	tests := []struct {
		name, in, want string
	}{
		{"plain", "exit status 1", "exit status 1"},
		{"lines and tabs become one space", "first\r\n\tsecond  third\n", "first second third"},
		{"leading white space goes", "  \n x", "x"},
		{"control characters", "a\x00b\x1bc", "a b c"},
		{"markup stays text", "<b>bold</b>", "<b>bold</b>"},
		{"empty", "", ""},
		{"cut at 300 characters", long, strings.Repeat("é", 299) + "…"},
		{"exactly 300 is not cut", strings.Repeat("x", 300), strings.Repeat("x", 300)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := OneLine(tt.in)
			if got != tt.want {
				t.Errorf("OneLine(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if n := utf8.RuneCountInString(got); n > MaxReasonRunes {
				t.Errorf("%d characters", n)
			}
		})
	}
}

func TestNotifierMergesChanges(t *testing.T) {
	var mu sync.Mutex
	state := map[string]int{}
	n := NewNotifier(func(id string) []Instance {
		mu.Lock()
		defer mu.Unlock()
		return []Instance{{ID: id, Restarts: state[id]}}
	})
	// Changes before anyone takes them merge into one event per
	// integration, holding the latest state.
	for i := 1; i <= 5; i++ {
		mu.Lock()
		state["a"] = i
		mu.Unlock()
		n.Changed("a")
	}
	n.Changed("b")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		n.Run(ctx)
	}()
	got := map[string]int{}
	for range 2 {
		select {
		case ev := <-n.Events():
			got[ev.IntegrationID] = ev.Instances[0].Restarts
		case <-time.After(5 * time.Second):
			t.Fatal("no event")
		}
	}
	if got["a"] != 5 || len(got) != 2 {
		t.Errorf("events: %v, want a=5 and b", got)
	}
	select {
	case ev := <-n.Events():
		t.Errorf("an extra event: %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	<-done
	if _, open := <-n.Events(); open {
		t.Error("the channel is open after Run returned")
	}
}
