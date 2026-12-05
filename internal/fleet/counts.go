package fleet

import (
	"time"

	"github.com/skin27/aif/internal/store"
)

// delta is what a runtime counted since the fleet last looked. A runtime
// counts from zero in every process, and may start again within one (a
// reload): a count below the last one seen means it started again, and
// everything it shows is new. A count never is negative; one that claims to
// be counts as zero.
func delta(last, current int64) int64 {
	if current < 0 {
		current = 0
	}
	if current >= last {
		return current - last
	}
	return current
}

// counts is a pair of cumulative counts of one flow in one run of an
// instance: the last the fleet saw.
type counts struct {
	completed int64
	failed    int64
}

// advance moves c to what the runtime shows now and returns what was added.
func (c *counts) advance(completed, failed int64) (dCompleted, dFailed int64) {
	dCompleted, dFailed = delta(c.completed, completed), delta(c.failed, failed)
	c.completed, c.failed = max(completed, 0), max(failed, 0)
	return dCompleted, dFailed
}

// later returns the later of two times. A runtime's clock is not the
// Factory's: a "last" time only ever moves forward.
func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// stamp turns a time a runtime reported into what the fleet keeps: UTC, to
// the millisecond, which is what the store holds. The zero time stays zero.
func stamp(t time.Time) time.Time {
	if t.IsZero() || t.Year() <= 1 {
		return time.Time{}
	}
	return t.UTC().Truncate(time.Millisecond)
}

// minuteStart is the start of the minute t is in.
func minuteStart(t time.Time) time.Time { return t.UTC().Truncate(time.Minute) }

// fillBuckets returns one bucket for every minute of [from, to), oldest
// first, with zeroes where rows has none. rows must be sorted by time.
func fillBuckets(rows []store.Bucket, from, to time.Time) []store.Bucket {
	n := int(to.Sub(from) / time.Minute)
	out := make([]store.Bucket, 0, n)
	i := 0
	for start := from; start.Before(to); start = start.Add(time.Minute) {
		for i < len(rows) && rows[i].Start.Before(start) {
			i++
		}
		b := store.Bucket{Start: start}
		if i < len(rows) && rows[i].Start.Equal(start) {
			b = rows[i]
			b.Start = start
		}
		out = append(out, b)
	}
	return out
}
