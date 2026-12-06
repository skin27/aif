package dil

import "strings"

// The operations of a DiffLine.
const (
	DiffEqual  = "equal"
	DiffAdd    = "add"
	DiffRemove = "remove"
)

// DiffLine is one line of a line diff. OldLine and NewLine count from 1; 0
// means the line is not in that text.
type DiffLine struct {
	Op      string
	Text    string
	OldLine int
	NewLine int
}

// LineDiff is the line diff of two texts.
type LineDiff struct {
	Lines   []DiffLine
	Added   int
	Removed int
	// Bounded is true when the texts differed too much for a shortest diff
	// within the bound: every line of the old text is then removed and every
	// line of the new one added.
	Bounded bool
}

// DiffBound limits the work of a diff. The zero value selects the defaults.
type DiffBound struct {
	// MaxEdits is the most lines a shortest diff may add and remove in all.
	// Memory grows with its square. Default 2000.
	MaxEdits int
	// MaxSteps bounds the comparisons of lines. Default 50 million.
	MaxSteps int
}

func (b DiffBound) withDefaults() DiffBound {
	if b.MaxEdits <= 0 {
		b.MaxEdits = 2000
	}
	if b.MaxSteps <= 0 {
		b.MaxSteps = 50_000_000
	}
	return b
}

// SplitLines splits a text into lines without their line breaks. A final
// line break ends the last line; it does not start another.
func SplitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

// Diff is a shortest line diff of two texts, by Myers' algorithm, within the
// bound. Beyond it the diff is every old line removed, then every new line
// added: correct, but not minimal.
func Diff(oldText, newText string, bound DiffBound) LineDiff {
	bound = bound.withDefaults()
	a, b := SplitLines(oldText), SplitLines(newText)
	ia, ib := intern(a, b)

	// What both share at the start and the end is equal; only the middle
	// needs the search.
	prefix := 0
	for prefix < len(ia) && prefix < len(ib) && ia[prefix] == ib[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(ia)-prefix && suffix < len(ib)-prefix && ia[len(ia)-1-suffix] == ib[len(ib)-1-suffix] {
		suffix++
	}
	ops, ok := myers(ia[prefix:len(ia)-suffix], ib[prefix:len(ib)-suffix], bound)

	d := LineDiff{Lines: make([]DiffLine, 0, len(a)+len(b)), Bounded: !ok}
	x, y := 0, 0
	emit := func(op byte) {
		switch op {
		case '=':
			d.Lines = append(d.Lines, DiffLine{Op: DiffEqual, Text: a[x], OldLine: x + 1, NewLine: y + 1})
			x++
			y++
		case '-':
			d.Lines = append(d.Lines, DiffLine{Op: DiffRemove, Text: a[x], OldLine: x + 1})
			d.Removed++
			x++
		case '+':
			d.Lines = append(d.Lines, DiffLine{Op: DiffAdd, Text: b[y], NewLine: y + 1})
			d.Added++
			y++
		}
	}
	for range prefix {
		emit('=')
	}
	if !ok {
		for range len(a) - prefix - suffix {
			emit('-')
		}
		for range len(b) - prefix - suffix {
			emit('+')
		}
	} else {
		for _, op := range ops {
			emit(op)
		}
	}
	for range suffix {
		emit('=')
	}
	return d
}

// intern numbers the distinct lines of both texts, so that lines compare as
// integers.
func intern(a, b []string) ([]int32, []int32) {
	ids := make(map[string]int32, len(a)+len(b))
	conv := func(lines []string) []int32 {
		out := make([]int32, len(lines))
		for i, l := range lines {
			id, ok := ids[l]
			if !ok {
				id = int32(len(ids))
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	return conv(a), conv(b)
}

// myers returns the edit script from a to b as '=', '-' and '+', or false
// when it needs more than the bound allows.
func myers(a, b []int32, bound DiffBound) ([]byte, bool) {
	n, m := len(a), len(b)
	if n == 0 || m == 0 {
		if n+m > bound.MaxEdits {
			return nil, false
		}
		ops := make([]byte, 0, n+m)
		for range n {
			ops = append(ops, '-')
		}
		for range m {
			ops = append(ops, '+')
		}
		return ops, true
	}
	maxD := min(n+m, bound.MaxEdits)
	steps := 0
	// v[k+maxD] is the furthest x on diagonal k; trace[d] keeps v[-d..d]
	// as it was after round d, for the way back.
	v := make([]int32, 2*maxD+3)
	off := maxD + 1
	trace := make([][]int32, 0, 16)
	for d := 0; d <= maxD; d++ {
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = int(v[off+k+1]) // down: an insertion
			} else {
				x = int(v[off+k-1]) + 1 // right: a deletion
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
				steps++
			}
			steps++
			if steps > bound.MaxSteps {
				return nil, false
			}
			v[off+k] = int32(x)
			if x >= n && y >= m {
				snapshot := make([]int32, 2*d+1)
				copy(snapshot, v[off-d:off+d+1])
				trace = append(trace, snapshot)
				return backtrack(trace, n, m), true
			}
		}
		snapshot := make([]int32, 2*d+1)
		copy(snapshot, v[off-d:off+d+1])
		trace = append(trace, snapshot)
	}
	return nil, false
}

// backtrack walks the trace of myers from the end to the start and returns
// the edit script in order.
func backtrack(trace [][]int32, n, m int) []byte {
	at := func(d, k int) int { return int(trace[d][k+d]) }
	var rev []byte
	x, y := n, m
	for d := len(trace) - 1; d > 0; d-- {
		k := x - y
		var prevK int
		if k == -d || (k != d && at(d-1, k-1) < at(d-1, k+1)) {
			prevK = k + 1
		} else {
			prevK = k - 1
		}
		prevX := at(d-1, prevK)
		prevY := prevX - prevK
		for x > prevX && y > prevY {
			rev = append(rev, '=')
			x--
			y--
		}
		if x == prevX {
			rev = append(rev, '+')
		} else {
			rev = append(rev, '-')
		}
		x, y = prevX, prevY
	}
	for x > 0 && y > 0 {
		rev = append(rev, '=')
		x--
		y--
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}
