package changes

import (
	"strconv"
	"testing"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
)

func TestBoundKeepsChangesWithContext(t *testing.T) {
	var d design.Diff
	// 20 equal lines, one change, 20 equal lines.
	for i := range 41 {
		op := dil.DiffEqual
		if i == 20 {
			op = dil.DiffAdd
			d.Added++
		}
		d.Lines = append(d.Lines, dil.DiffLine{Op: op, Text: strconv.Itoa(i)})
	}
	b := Bound(d)
	if len(b.Lines) != 7 || b.Lines[0].Text != "17" || b.Lines[6].Text != "23" || b.Truncated || b.Added != 1 {
		t.Errorf("bounded = %+v", b)
	}
}

func TestBoundCutsALargeDiff(t *testing.T) {
	var d design.Diff
	for i := range 30000 {
		if i%2 == 0 {
			d.Lines = append(d.Lines, dil.DiffLine{Op: dil.DiffRemove, Text: "old " + strconv.Itoa(i)})
			d.Removed++
		} else {
			d.Lines = append(d.Lines, dil.DiffLine{Op: dil.DiffAdd, Text: "new " + strconv.Itoa(i)})
			d.Added++
		}
	}
	b := Bound(d)
	if len(b.Lines) != maxDiffLines || !b.Truncated || b.Added != 15000 || b.Removed != 15000 {
		t.Errorf("bounded: %d lines, truncated %v, +%d -%d", len(b.Lines), b.Truncated, b.Added, b.Removed)
	}
	if len(d.Lines) != 30000 {
		t.Error("the diff given was changed")
	}
}
