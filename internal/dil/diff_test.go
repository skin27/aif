package dil

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// render writes a diff as one line per DiffLine: the op, the numbers, the
// text.
func render(d LineDiff) string {
	var b strings.Builder
	for _, l := range d.Lines {
		fmt.Fprintf(&b, "%s %d %d %s\n", l.Op[:1], l.OldLine, l.NewLine, l.Text)
	}
	return b.String()
}

// apply rebuilds both texts from a diff, to check that it is one.
func apply(d LineDiff) (oldText, newText []string) {
	for _, l := range d.Lines {
		if l.Op != DiffAdd {
			oldText = append(oldText, l.Text)
		}
		if l.Op != DiffRemove {
			newText = append(newText, l.Text)
		}
	}
	return oldText, newText
}

func TestDiff(t *testing.T) {
	tests := []struct {
		name, a, b, want string
		added, removed   int
	}{
		{"both empty", "", "", "", 0, 0},
		{"equal", "x\ny\n", "x\ny", "e 1 1 x\ne 2 2 y\n", 0, 0},
		{"added to empty", "", "a\nb\n", "a 0 1 a\na 0 2 b\n", 2, 0},
		{"all removed", "a\nb\n", "", "r 1 0 a\nr 2 0 b\n", 0, 2},
		{"one changed", "a\nb\nc\n", "a\nB\nc\n", "e 1 1 a\nr 2 0 b\na 0 2 B\ne 3 3 c\n", 1, 1},
		{"inserted", "a\nc\n", "a\nb\nc\n", "e 1 1 a\na 0 2 b\ne 2 3 c\n", 1, 0},
		{"crlf", "a\r\nb\r\n", "a\nb\n", "e 1 1 a\ne 2 2 b\n", 0, 0},
		{"myers", "a\nb\nc\na\nb\nb\na\n", "c\nb\na\nb\na\nc\n", "", 2, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Diff(tt.a, tt.b, DiffBound{})
			if tt.want != "" && render(d) != tt.want {
				t.Errorf("diff:\n%s\nwant:\n%s", render(d), tt.want)
			}
			if d.Added != tt.added || d.Removed != tt.removed || d.Bounded {
				t.Errorf("added %d removed %d bounded %v, want %d %d", d.Added, d.Removed, d.Bounded, tt.added, tt.removed)
			}
			oldText, newText := apply(d)
			if strings.Join(oldText, "\n") != strings.Join(SplitLines(tt.a), "\n") || strings.Join(newText, "\n") != strings.Join(SplitLines(tt.b), "\n") {
				t.Errorf("the diff does not rebuild the texts:\n%s", render(d))
			}
		})
	}
}

func TestDiffOfAnEdit(t *testing.T) {
	oldText := ordersText(t)
	newText := strings.Replace(oldText, "period: 1000", "period: 500", 1)
	d := Diff(oldText, newText, DiffBound{})
	if d.Added != 1 || d.Removed != 1 || len(d.Lines) != len(SplitLines(oldText))+1 {
		t.Errorf("added %d removed %d lines %d", d.Added, d.Removed, len(d.Lines))
	}
}

// TestDiffBound: texts that differ beyond the bound give everything removed
// and everything added, quickly, instead of a search without end.
func TestDiffBound(t *testing.T) {
	var a, b strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&a, "old line %d\n", i)
		fmt.Fprintf(&b, "new line %d\n", i)
	}
	start := time.Now()
	d := Diff(a.String(), b.String(), DiffBound{MaxEdits: 500})
	if !d.Bounded || d.Added != 20000 || d.Removed != 20000 || len(d.Lines) != 40000 {
		t.Errorf("bounded %v added %d removed %d", d.Bounded, d.Added, d.Removed)
	}
	if d.Lines[0].Op != DiffRemove || d.Lines[39999].Op != DiffAdd {
		t.Error("not every old line first, then every new line")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("a bounded diff took %v", took)
	}

	// The step bound alone stops it too.
	d = Diff(a.String(), b.String(), DiffBound{MaxEdits: 100000, MaxSteps: 1000})
	if !d.Bounded {
		t.Error("the step bound did not hold")
	}

	// Within the bound, a large text with a few changes is minimal.
	c := strings.Replace(a.String(), "old line 7\n", "", 1)
	c = strings.Replace(c, "old line 19000\n", "old line 19000\nnew\n", 1)
	d = Diff(a.String(), c, DiffBound{MaxEdits: 10})
	if d.Bounded || d.Added != 1 || d.Removed != 1 {
		t.Errorf("bounded %v added %d removed %d", d.Bounded, d.Added, d.Removed)
	}
}
