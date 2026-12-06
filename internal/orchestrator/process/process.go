// Package process is the Orchestrator for development: every integration
// runs as one local `dif run` process, a child of the Factory. It is not a
// way to run production: the runtimes stop with the Factory.
package process

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
)

// Config configures the process orchestrator. DifBin and Dir are required;
// a zero duration or size selects its default.
type Config struct {
	// DifBin is the dif executable.
	DifBin string
	// Dir holds one directory per integration, i-<id>: the documents of its
	// versions, the working directory of its runtime and the runtime's log.
	Dir string
	// StopTimeout is the drain budget given to a runtime (its
	// --shutdown-timeout). Default 10s.
	StopTimeout time.Duration
	// KillGrace is how long past StopTimeout a runtime may take to exit by
	// itself before it is killed. Default 2s.
	KillGrace time.Duration
	// BackoffMin and BackoffMax bound the wait before a runtime that exited
	// is started again: BackoffMin, doubling up to BackoffMax. Defaults 1s
	// and 30s.
	BackoffMin time.Duration
	BackoffMax time.Duration
	// StableAfter is how long a runtime must have been ready for its exit to
	// count as a new failure, so the backoff starts at BackoffMin again.
	// Default 10s.
	StableAfter time.Duration
	// ProbeInterval is how often a runtime that is not ready yet is asked
	// whether it is. Default 1s.
	ProbeInterval time.Duration
	// LogMaxBytes caps runtime.log; the previous file is kept as
	// runtime.log.1. Default 4 MiB.
	LogMaxBytes int64
	// Ready asks a runtime's monitor port whether it is ready. It is used
	// only to decide when the backoff starts over. Optional: without it a
	// runtime counts as ready from its start.
	Ready func(ctx context.Context, baseURL string) (bool, error)
	// Logger defaults to slog.Default().
	Logger *slog.Logger
	// Now defaults to time.Now.
	Now func() time.Time
}

func (c Config) withDefaults() Config {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&c.StopTimeout, 10*time.Second)
	def(&c.KillGrace, 2*time.Second)
	def(&c.BackoffMin, time.Second)
	def(&c.BackoffMax, 30*time.Second)
	def(&c.StableAfter, 10*time.Second)
	def(&c.ProbeInterval, time.Second)
	if c.LogMaxBytes <= 0 {
		c.LogMaxBytes = 4 << 20
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return c
}

// Orchestrator runs integrations as local processes. One supervisor
// goroutine per integration owns its runtime process; Close stops them all.
type Orchestrator struct {
	cfg      Config
	notifier *orchestrator.Notifier
	group    *group

	cancel         context.CancelFunc // stops the supervisors
	force          chan struct{}      // closed: kill instead of waiting for a drain
	supervisors    sync.WaitGroup
	notifierCancel context.CancelFunc
	notifierDone   chan struct{}

	mu     sync.Mutex
	ctx    context.Context // the supervisors' context
	closed bool
	units  map[string]*unit
	// tokens are the runtime tokens of each integration, made when first
	// needed and kept in memory only: a runtime gets them in its
	// environment, the trace router from RuntimeTokens.
	tokens map[string]orchestrator.Tokens
}

var _ orchestrator.Orchestrator = (*Orchestrator)(nil)

// CheckBinary reports why path cannot be the dif executable: it is missing
// or it is not a file.
func CheckBinary(path string) error {
	if path == "" {
		return errors.New("no dif binary given")
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("dif binary: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("dif binary %s is not a file", path)
	}
	return nil
}

// New returns an orchestrator that runs nothing yet.
func New(cfg Config) (*Orchestrator, error) {
	cfg = cfg.withDefaults()
	if err := CheckBinary(cfg.DifBin); err != nil {
		return nil, err
	}
	bin, err := filepath.Abs(cfg.DifBin)
	if err != nil {
		return nil, fmt.Errorf("dif binary: %w", err)
	}
	cfg.DifBin = bin
	if cfg.Dir == "" {
		return nil, errors.New("no directory for runtimes given")
	}
	if cfg.Dir, err = filepath.Abs(cfg.Dir); err != nil {
		return nil, fmt.Errorf("runtimes directory: %w", err)
	}
	if err := os.MkdirAll(cfg.Dir, 0o750); err != nil {
		return nil, fmt.Errorf("create runtimes directory: %w", err)
	}
	grp, err := newGroup()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	notifierCtx, notifierCancel := context.WithCancel(context.Background())
	o := &Orchestrator{
		cfg:            cfg,
		group:          grp,
		ctx:            ctx,
		cancel:         cancel,
		force:          make(chan struct{}),
		notifierCancel: notifierCancel,
		notifierDone:   make(chan struct{}),
		units:          make(map[string]*unit),
		tokens:         make(map[string]orchestrator.Tokens),
	}
	o.notifier = orchestrator.NewNotifier(o.instances)
	go func() {
		defer close(o.notifierDone)
		o.notifier.Run(notifierCtx)
	}()
	return o, nil
}

// MaxInstances implements orchestrator.Limited: more than one replica is run
// as one, as a local process is a development stand-in for a pod.
func (o *Orchestrator) MaxInstances() int { return 1 }

var _ orchestrator.Limited = (*Orchestrator)(nil)

// Apply implements orchestrator.Orchestrator. More than one replica is run
// as one: a local process is a development stand-in for a pod.
func (o *Orchestrator) Apply(ctx context.Context, spec orchestrator.Spec) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !safeName(spec.IntegrationID) {
		return fmt.Errorf("integration id %q cannot name a directory: %w", spec.IntegrationID, orchestrator.ErrRefused)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return orchestrator.ErrClosed
	}
	u, ok := o.units[spec.IntegrationID]
	if !ok {
		u = newUnit(o, spec.IntegrationID)
		o.units[spec.IntegrationID] = u
		o.supervisors.Add(1)
		go func() {
			defer o.supervisors.Done()
			u.run(o.ctx)
		}()
	}
	u.want(spec)
	return nil
}

var _ orchestrator.TokenSource = (*Orchestrator)(nil)

// RuntimeTokens implements orchestrator.TokenSource: the tokens of an
// integration's runtime, made when first needed, kept in memory.
func (o *Orchestrator) RuntimeTokens(_ context.Context, integrationID string) (orchestrator.Tokens, error) {
	return o.tokensOf(integrationID), nil
}

func (o *Orchestrator) tokensOf(id string) orchestrator.Tokens {
	o.mu.Lock()
	defer o.mu.Unlock()
	t, ok := o.tokens[id]
	if !ok {
		t = orchestrator.NewTokens()
		o.tokens[id] = t
	}
	return t
}

// unitDir is the name of the directory of an integration under Config.Dir.
// The prefix keeps an id that is a reserved name on Windows (con, nul,
// com1, ...) from being one.
func unitDir(id string) string { return "i-" + id }

// safeName reports whether an integration id makes one plain path element.
func safeName(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, `/\:`) && filepath.IsLocal(unitDir(id))
}

// Events implements orchestrator.Orchestrator.
func (o *Orchestrator) Events() <-chan orchestrator.Event { return o.notifier.Events() }

func (o *Orchestrator) instances(integrationID string) []orchestrator.Instance {
	o.mu.Lock()
	u := o.units[integrationID]
	o.mu.Unlock()
	if u == nil {
		return nil
	}
	return u.instances()
}

// Close stops every runtime, gracefully while ctx allows and by force when
// it is done, and waits until none is left.
func (o *Orchestrator) Close(ctx context.Context) error {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return nil
	}
	o.closed = true
	o.mu.Unlock()

	o.cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		o.supervisors.Wait()
	}()
	var errs []error
	select {
	case <-stopped:
	case <-ctx.Done():
		close(o.force)
		<-stopped
		errs = append(errs, fmt.Errorf("runtimes did not stop in time and were killed: %w", ctx.Err()))
	}
	o.notifierCancel()
	<-o.notifierDone
	if err := o.group.close(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
