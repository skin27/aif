package process

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
)

// unit supervises the runtime of one integration. Its goroutine (run) is the
// only one that starts, watches and stops the process; other goroutines only
// set what is wanted and read the instance.
type unit struct {
	o    *Orchestrator
	id   string
	dir  string
	log  *slog.Logger
	sink *logSink
	wake chan struct{}

	mu      sync.Mutex
	desired orchestrator.Spec
	inst    *orchestrator.Instance // nil: nothing runs and nothing should
	pid     int                    // of the last runtime started; for tests

	// started says that a runtime was started in this unit's life: before
	// the first, what a runtime of an earlier Factory left in the channels
	// directory goes, as an instance's history dies with it. Only run
	// touches it.
	started bool
}

// child is one run of a runtime process.
type child struct {
	cmd        *exec.Cmd
	version    int
	grants     []orchestrator.Grant // what it was granted
	tracing    string               // the trace profile it records
	path       string               // the document it runs
	url        string
	startedAt  time.Time
	readySince time.Time     // zero until the runtime said it is ready
	done       chan struct{} // closed when the process is gone
}

func newUnit(o *Orchestrator, id string) *unit {
	dir := filepath.Join(o.cfg.Dir, unitDir(id))
	return &unit{
		o:    o,
		id:   id,
		dir:  dir,
		log:  o.cfg.Logger.With("integration", id),
		sink: newLogSink(filepath.Join(dir, "runtime.log"), o.cfg.LogMaxBytes),
		wake: make(chan struct{}, 1),
	}
}

// want records what should run and wakes the supervisor.
func (u *unit) want(spec orchestrator.Spec) {
	u.mu.Lock()
	u.desired = spec
	u.mu.Unlock()
	select {
	case u.wake <- struct{}{}:
	default:
	}
}

func (u *unit) wanted() orchestrator.Spec {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.desired
}

func (u *unit) instances() []orchestrator.Instance {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.inst == nil {
		return nil
	}
	return []orchestrator.Instance{*u.inst}
}

// set replaces the instance (nil: none) and tells the fleet.
func (u *unit) set(inst *orchestrator.Instance) {
	u.mu.Lock()
	changed := (u.inst == nil) != (inst == nil) || (inst != nil && *u.inst != *inst)
	u.inst = inst
	u.mu.Unlock()
	if changed {
		u.o.notifier.Changed(u.id)
	}
}

func (u *unit) instance(version int, phase orchestrator.Phase, c *child, restarts int, reason string) *orchestrator.Instance {
	inst := &orchestrator.Instance{
		ID:            u.id + "-0",
		IntegrationID: u.id,
		Version:       version,
		Phase:         phase,
		Restarts:      restarts,
		Reason:        orchestrator.OneLine(reason),
	}
	if c != nil {
		inst.StartedAt, inst.MonitorURL = c.startedAt, c.url
	}
	return inst
}

// run is the supervisor. It returns when ctx is done and the runtime is
// gone.
func (u *unit) run(ctx context.Context) {
	cfg := u.o.cfg
	var (
		cur    *child      // the running process, if any
		retry  *time.Timer // set while a start waits for its backoff
		starts int         // start attempts since the integration was last stopped
		// portRetries counts starts in a row that lost their port.
		portRetries int
		wait        = backoff{min: cfg.BackoffMin, max: cfg.BackoffMax}
	)
	probe := time.NewTicker(cfg.ProbeInterval)
	defer probe.Stop()
	defer func() {
		if retry != nil {
			retry.Stop()
		}
		if err := u.sink.close(); err != nil {
			u.log.Warn("runtime log not closed", "error", err)
		}
	}()

	for {
		spec := u.wanted()
		run := spec.Replicas > 0 && ctx.Err() == nil
		switch {
		case cur != nil && (!run || spec.Version != cur.version || !slices.Equal(spec.Grants, cur.grants) ||
			orchestrator.ProfileOf(spec.Tracing) != cur.tracing):
			u.set(u.instance(cur.version, orchestrator.PhaseStopping, cur, max(starts-1, 0), ""))
			u.stop(cur)
			cur = nil
			if !run {
				// The Factory stopped the instance: its history dies with it.
				u.clearChannels()
			}
			starts = 0 // another version starts as a new instance
			wait.reset()

		case cur == nil && !run:
			if retry != nil {
				retry.Stop()
				retry = nil
			}
			starts = 0
			wait.reset()
			u.set(nil)
			if ctx.Err() != nil {
				return
			}
			select {
			case <-u.wake:
			case <-ctx.Done():
			}

		case cur == nil && retry != nil:
			select {
			case <-retry.C:
				retry = nil
			case <-u.wake:
			case <-ctx.Done():
			}

		case cur == nil:
			starts++
			c, err := u.start(spec)
			if err != nil {
				u.log.Error("runtime not started", "error", err)
				u.set(u.instance(spec.Version, orchestrator.PhaseExited, nil, starts-1, "the runtime could not be started: "+err.Error()))
				retry = time.NewTimer(wait.next())
				continue
			}
			cur = c
			u.log.Info("runtime started", "version", spec.Version, "pid", c.cmd.Process.Pid, "monitor", c.url)
			u.set(u.instance(spec.Version, orchestrator.PhaseRunning, c, starts-1, ""))

		default:
			select {
			case <-cur.done:
				reason := u.exitReason(cur)
				if cur.readySince.IsZero() && lostPort(reason) && portRetries < maxPortRetries {
					// Another process took the port between freePort and
					// the runtime's bind: not a failure of the runtime.
					portRetries++
					starts--
					u.log.Info("runtime lost the race for its port, starting it again")
					cur = nil
					continue
				}
				portRetries = 0
				delay := wait.afterExit(cur.readySince, cfg.Now(), cfg.StableAfter)
				u.log.Warn("runtime exited", "reason", reason, "restart_in_ms", delay.Milliseconds())
				u.set(u.instance(cur.version, orchestrator.PhaseExited, cur, starts-1, reason))
				retry = time.NewTimer(delay)
				cur = nil
			case <-probe.C:
				u.probe(ctx, cur)
			case <-u.wake:
			case <-ctx.Done():
			}
		}
	}
}

// start writes the document of the version and starts a runtime on it.
func (u *unit) start(spec orchestrator.Spec) (*child, error) {
	cfg := u.o.cfg
	path, err := writeArtefact(u.dir, spec.Version, spec.Source)
	if err != nil {
		return nil, err
	}
	// The channels of the instance, its journal and message history, are a
	// directory of its own, which lives as long as the instance does.
	channels, err := u.channels(spec.Tracing)
	if err != nil {
		return nil, err
	}
	// The runtime runs in DIF's sandbox, granted exactly the version's
	// capabilities: its service.json carries them as permissions, and
	// --sandbox denies everything else, also should the file lose them.
	config, err := writeConfig(u.dir, spec.Version, path, spec.Grants, channels)
	if err != nil {
		return nil, err
	}
	work := filepath.Join(u.dir, "work")
	if err := os.MkdirAll(work, 0o750); err != nil {
		return nil, fmt.Errorf("create working directory: %w", err)
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))

	u.sink.beginRun()
	cmd := exec.Command(cfg.DifBin, "run",
		"--config", config,
		"--sandbox",
		"--monitor-address", addr,
		"--log-format", "json",
		"--shutdown-timeout", cfg.StopTimeout.String())
	cmd.Dir = work
	// The runtime's tokens, which open its inspect and replay routes, are in
	// its environment only: never in a file, an argument or a log.
	cmd.Env = runtimeEnv(os.Environ(), u.o.tokensOf(u.id))
	cmd.Stdout, cmd.Stderr = u.sink, u.sink
	cmd.WaitDelay = 5 * time.Second // bounds the wait for output after the process is gone
	configure(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", filepath.Base(cfg.DifBin), err)
	}
	if err := u.o.group.add(cmd.Process); err != nil {
		u.log.Warn("runtime not tied to the Factory's life", "error", err)
	}
	c := &child{
		cmd:       cmd,
		version:   spec.Version,
		grants:    slices.Clone(spec.Grants),
		tracing:   orchestrator.ProfileOf(spec.Tracing),
		path:      path,
		url:       "http://" + addr,
		startedAt: cfg.Now().UTC(),
		done:      make(chan struct{}),
	}
	if cfg.Ready == nil {
		c.readySince = c.startedAt
	}
	u.mu.Lock()
	u.pid = cmd.Process.Pid
	u.mu.Unlock()
	// The waiter is owned by this unit: every path out of run waits for
	// c.done, in stop or in the select of the supervisor.
	go func() {
		defer close(c.done)
		_ = cmd.Wait() // how it ended is read from cmd.ProcessState
	}()
	return c, nil
}

// channelsDir is the directory of the instance's channels: its channel
// journal and, under history, its message history.
func (u *unit) channelsDir() string { return filepath.Join(u.dir, "channels") }

// channels prepares the channels directory of the next run and returns the
// channels block of its service.json. Before the first run of this unit's
// life the directory is emptied: what an instance recorded dies with it. A
// runtime that records nothing (profile off) keeps no history of before
// either.
func (u *unit) channels(profile string) (*orchestrator.ChannelsConfig, error) {
	dir, err := filepath.Abs(u.channelsDir())
	if err != nil {
		return nil, fmt.Errorf("resolve the channels directory: %w", err)
	}
	if !u.started {
		u.clearChannels()
		u.started = true
	}
	if orchestrator.ProfileOf(profile) == orchestrator.TraceOff {
		if err := os.RemoveAll(filepath.Join(dir, "history")); err != nil {
			return nil, fmt.Errorf("remove the history of the instance: %w", err)
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create the channels directory: %w", err)
	}
	c := orchestrator.Channels(dir, profile)
	return &c, nil
}

// clearChannels removes the channels directory of the instance, with its
// message history.
func (u *unit) clearChannels() {
	if err := os.RemoveAll(u.channelsDir()); err != nil {
		u.log.Warn("the channels of the instance were not removed", "error", err)
	}
}

// runtimeEnv is the environment of a runtime: the Factory's, without any
// token of DIF's it may hold, and the integration's own tokens.
func runtimeEnv(base []string, t orchestrator.Tokens) []string {
	out := make([]string, 0, len(base)+2)
	for _, kv := range base {
		name, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(name)
		if strings.HasPrefix(upper, orchestrator.InspectTokenEnv) || strings.HasPrefix(upper, orchestrator.ReplayTokenEnv) {
			continue
		}
		out = append(out, kv)
	}
	return append(out, orchestrator.InspectTokenEnv+"="+t.Inspect, orchestrator.ReplayTokenEnv+"="+t.Replay)
}

// probe asks a runtime that has not been ready yet whether it is now.
func (u *unit) probe(ctx context.Context, c *child) {
	if !c.readySince.IsZero() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, u.o.cfg.ProbeInterval/2)
	defer cancel()
	if ok, err := u.o.cfg.Ready(ctx, c.url); err == nil && ok {
		c.readySince = u.o.cfg.Now()
	}
}

// stop makes a runtime exit and waits until it has: a request to drain
// first, a kill when that cannot be sent, takes too long or the orchestrator
// is being closed by force.
func (u *unit) stop(c *child) {
	cfg := u.o.cfg
	if err := interrupt(c.cmd.Process); err != nil {
		select {
		case <-c.done:
			return
		default:
		}
		u.log.Warn("runtime cannot be asked to stop, killing it", "error", err)
	} else {
		timer := time.NewTimer(cfg.StopTimeout + cfg.KillGrace)
		defer timer.Stop()
		select {
		case <-c.done:
			u.log.Info("runtime stopped")
			return
		case <-timer.C:
			u.log.Warn("runtime did not stop in time, killing it")
		case <-u.o.force:
			u.log.Warn("runtime killed, the Factory cannot wait")
		}
	}
	if err := kill(c.cmd.Process); err != nil && !errors.Is(err, os.ErrProcessDone) {
		u.log.Error("runtime not killed", "error", err)
	}
	timer := time.NewTimer(cfg.StopTimeout)
	defer timer.Stop()
	select {
	case <-c.done:
		u.log.Info("runtime killed")
	case <-timer.C:
		u.log.Error("runtime survived the kill", "pid", c.cmd.Process.Pid)
	}
}

// exitReason says in one line why a runtime is gone: the last error it
// logged, or else how its process ended. The path of the document, which the
// Factory chose, is shortened to its file name.
func (u *unit) exitReason(c *child) string {
	lastError, writeErr := u.sink.result()
	if writeErr != nil {
		u.log.Warn("runtime log not written", "error", writeErr)
	}
	if lastError != "" {
		name := filepath.Base(c.path)
		lastError = strings.ReplaceAll(lastError, c.path, name)
		lastError = strings.ReplaceAll(lastError, filepath.ToSlash(c.path), name)
		return orchestrator.OneLine(lastError)
	}
	if state := c.cmd.ProcessState; state != nil {
		return "the runtime exited: " + state.String()
	}
	return "the runtime exited"
}
