package design

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/dil"
)

// manyFlows makes a document of pairs of flows, a timer flow that sends to
// a queue and the flow that takes it, of about size bytes and at most
// MaxSourceBytes.
func manyFlows(size int) string {
	pair := func(i int) string {
		return fmt.Sprintf("flow f%d(name: \"Flow %d\") {\n  timer:t%d(period: 1000) as tick\n"+
			"    -> setheader(name: \"n\", language: \"simple\", value: \"${body}\") as h\n"+
			"    -> queue:q%d as out\n}\n\nflow g%d {\n  queue:q%d as in\n    -> log(showBody: true) as done\n}\n\n", i, i, i, i, i, i)
	}
	var b strings.Builder
	for i := 0; ; i++ {
		next := pair(i)
		if b.Len()+len(next) > min(size, MaxSourceBytes) {
			return b.String()
		}
		b.WriteString(next)
	}
}

// TestRealLargeDocuments creates, edits and saves documents of many flows,
// up to the largest the Factory takes, on a real workbench, and logs how
// long each takes. It needs AIF_DIF_BIN. AIF_LARGE_KIB lists other sizes,
// in KiB, such as 700,800,900.
//
// The workbench is given 60 seconds a call. Documents up to 500 KiB must
// make it; for larger ones a call that takes longer is logged, not failed:
// how large a document finishes in time depends on the machine.
func TestRealLargeDocuments(t *testing.T) {
	l := realWorkbench(t)
	r := &rig{t: t, path: filepath.Join(t.TempDir(), "aif.db")}
	r.open(l)
	sizes := []int{100 << 10, 500 << 10, MaxSourceBytes}
	if raw := os.Getenv("AIF_LARGE_KIB"); raw != "" {
		sizes = nil
		for _, part := range strings.Split(raw, ",") {
			kib, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil {
				t.Fatalf("AIF_LARGE_KIB: %v", err)
			}
			sizes = append(sizes, kib<<10)
		}
	}
	for _, size := range sizes {
		source := manyFlows(size)
		id := fmt.Sprintf("big%d", size>>10)
		t.Run(id, func(t *testing.T) {
			ctx := context.Background()
			check := func(what string, took time.Duration, err error) {
				t.Helper()
				if err == nil {
					return
				}
				if errors.Is(err, ErrTimeout) && size > 500<<10 {
					t.Skipf("%d bytes: %s took longer than the workbench is given (%v): %v", len(source), what, took.Round(time.Second), err)
				}
				t.Fatalf("%d bytes: %s after %v: %v", len(source), what, took, err)
			}
			start := time.Now()
			_, err := r.s.Create(ctx, NewIntegration{ID: id, Name: id, Source: source})
			created := time.Since(start)
			check("create", created, err)

			start = time.Now()
			d, err := r.s.EditDraft(ctx, id, nil, []dil.Edit{{Op: dil.OpSetOption, Flow: "f0", Step: "tick", Option: "period", Value: []byte("500")}})
			edited := time.Since(start)
			check("edit", edited, err)
			if !d.Validation.Valid || d.Changes == nil || len(d.Changes.Steps) != 1 {
				t.Errorf("draft: valid %v, changes %+v", d.Validation.Valid, d.Changes)
			}

			start = time.Now()
			v, err := r.s.SaveDraft(ctx, id, "")
			saved := time.Since(start)
			check("save", saved, err)
			t.Logf("%d bytes, %d flows: create %v, edit %v, save %v", len(source), v.FlowCount,
				created.Round(10*time.Millisecond), edited.Round(10*time.Millisecond), saved.Round(10*time.Millisecond))
		})
	}

	// Larger than the Factory takes: refused before the workbench is asked.
	tooLarge := strings.Repeat("# a comment\n", MaxSourceBytes/12+1)
	if _, err := r.s.Create(context.Background(), NewIntegration{ID: "huge", Name: "huge", Source: tooLarge}); err == nil {
		t.Error("a document over 1 MiB was taken")
	} else if !strings.Contains(err.Error(), "larger than 1 MiB") {
		t.Errorf("err = %v", err)
	}
}
