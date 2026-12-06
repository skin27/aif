package kube

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8slabels "k8s.io/apimachinery/pkg/labels"
)

// keepSecrets is how many of the newest versions keep their Secret even
// when no pod uses it: the version that runs and the one to go back to.
const keepSecrets = 2

// cleaner deletes the Secrets of versions that no pod uses any more, but
// for the newest keepSecrets. It works through the integrations that were
// marked, one at a time, in its own goroutine.
type cleaner struct {
	o    *Orchestrator
	wake chan struct{}

	mu    sync.Mutex
	dirty map[string]struct{}
}

func newCleaner(o *Orchestrator) *cleaner {
	return &cleaner{o: o, wake: make(chan struct{}, 1), dirty: make(map[string]struct{})}
}

// mark asks for the Secrets of an integration to be looked at. It never
// blocks.
func (c *cleaner) mark(id string) {
	c.mu.Lock()
	c.dirty[id] = struct{}{}
	c.mu.Unlock()
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *cleaner) take() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]string, 0, len(c.dirty))
	for id := range c.dirty {
		ids = append(ids, id)
	}
	clear(c.dirty)
	sort.Strings(ids)
	return ids
}

func (c *cleaner) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		}
		for _, id := range c.take() {
			callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			if err := c.o.cleanup(callCtx, id); err != nil && ctx.Err() == nil {
				c.o.log.Warn("old secrets not deleted", "integration", id, "error", err)
			}
			cancel()
		}
	}
}

// cleanup deletes the Secrets of an integration that no pod and not its
// Deployment uses, except those of the keepSecrets newest versions. It takes
// the integration's turn, so that no Apply of an old version runs
// meanwhile.
func (o *Orchestrator) cleanup(ctx context.Context, id string) error {
	defer o.turn(id)()
	used, err := o.usedVersions(id)
	if err != nil {
		return err
	}
	secrets := o.cfg.Client.CoreV1().Secrets(o.cfg.Namespace)
	list, err := secrets.List(ctx, metav1.ListOptions{LabelSelector: k8slabels.SelectorFromSet(selector(id)).String()})
	if err != nil {
		return err
	}
	type versioned struct {
		name    string
		version int
	}
	var all []versioned
	for _, s := range list.Items {
		v, err := strconv.Atoi(s.Labels[LabelVersion])
		if err != nil || s.Name != SecretName(id, v) {
			continue // not one the Factory made
		}
		all = append(all, versioned{s.Name, v})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].version > all[j].version })
	for i, s := range all {
		if i < keepSecrets || used[s.version] {
			continue
		}
		if err := secrets.Delete(ctx, s.name, metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		o.mu.Lock()
		delete(o.secrets, s.name)
		o.mu.Unlock()
		o.log.Info("secret of an old version deleted", "integration", id, "secret", s.name)
	}
	// The ports of a version no pod runs any more are closed.
	o.mu.Lock()
	_, applied := o.applied[id]
	o.mu.Unlock()
	if applied {
		return o.ensureEgress(ctx, id)
	}
	return nil
}
