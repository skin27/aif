package fleet

import (
	"context"
	"fmt"
	"time"
)

// flushLoop writes what is pending every flush interval, and removes
// rollups that are older than the retention once an hour, until ctx is done.
// The last write is Run's.
func (f *Fleet) flushLoop(ctx context.Context) {
	ticker := time.NewTicker(f.cfg.FlushInterval)
	defer ticker.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	f.prune(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := f.flush(ctx); err != nil && ctx.Err() == nil {
				f.log.Error("counts not written, kept for the next write", "error", err)
			}
		case <-prune.C:
			f.prune(ctx)
		}
	}
}

func (f *Fleet) prune(ctx context.Context) {
	if err := f.cfg.Store.PruneStats(ctx, f.now().Add(-f.cfg.StatsRetention)); err != nil && ctx.Err() == nil {
		f.log.Error("old rollups not removed", "error", err)
	}
}

// flush writes everything pending in one transaction. When the write fails
// nothing is lost: it is put back and goes with the next one.
func (f *Fleet) flush(ctx context.Context) error {
	f.flushing.Lock()
	defer f.flushing.Unlock()

	f.mu.Lock()
	taken := f.pending
	f.pending = newPending()
	f.mu.Unlock()

	batch := taken.batch()
	if batch.Empty() {
		return nil
	}
	if err := f.cfg.Store.Apply(ctx, batch); err != nil {
		f.mu.Lock()
		f.pending.restore(taken)
		f.mu.Unlock()
		return fmt.Errorf("write counts: %w", err)
	}
	return nil
}
