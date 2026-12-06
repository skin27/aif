package design

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/skin27/aif/internal/store"
)

// DefaultRetryInterval is how often the versions whose derivation failed
// when the Factory started are tried again.
const DefaultRetryInterval = 30 * time.Second

// versionKey names a version of an integration.
type versionKey struct {
	id      string
	version int
}

// retryLater remembers a version the fleet runs by whose canonical forms or
// manifest could not be derived, to try it again (see Run).
func (s *Service) retryLater(id string, version int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retry == nil {
		s.retry = make(map[versionKey]struct{})
	}
	s.retry[versionKey{id, version}] = struct{}{}
}

// RetryDerivations tries again what Prime could not derive, and returns how
// many versions are still left. Once a version's manifest is known, the
// fleet is told, and runs the version with its grants.
func (s *Service) RetryDerivations(ctx context.Context) int {
	s.mu.Lock()
	keys := make([]versionKey, 0, len(s.retry))
	for k := range s.retry {
		keys = append(keys, k)
	}
	s.mu.Unlock()
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].id != keys[j].id {
			return keys[i].id < keys[j].id
		}
		return keys[i].version < keys[j].version
	})
	for _, k := range keys {
		if ctx.Err() != nil {
			break
		}
		err := s.deriveForFleet(ctx, k)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.log.Debug("a version is still not derived", "integration", k.id, "version", k.version, "error", err)
			continue
		}
		s.mu.Lock()
		delete(s.retry, k)
		s.mu.Unlock()
		if err == nil {
			s.log.Info("a version was derived at last", "integration", k.id, "version", k.version)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.retry)
}

// deriveForFleet derives what the fleet needs of a version: its canonical
// forms, scaling class and entry flows, and its manifest.
func (s *Service) deriveForFleet(ctx context.Context, k versionKey) error {
	v, err := s.cfg.Store.Version(ctx, k.id, k.version)
	if err != nil {
		return err
	}
	if v.Derived == nil {
		if _, _, err := s.deriveNow(ctx, k.id, &v, false); err != nil {
			return err
		}
	} else if _, _, err := s.derive(ctx, k.id, &v); err != nil {
		return err
	}
	_, err = s.manifest(ctx, k.id, &v)
	return err
}

// Run tries again, every RetryInterval until ctx is done, what Prime could
// not derive.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(s.cfg.RetryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			left := len(s.retry)
			s.mu.Unlock()
			if left > 0 {
				s.RetryDerivations(ctx)
			}
		}
	}
}
