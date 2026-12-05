package process

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/skin27/aif/internal/orchestrator"
)

// DaemonPhase is where a daemon is in its life.
type DaemonPhase string

// The phases of a daemon.
const (
	// DaemonStarting: a run was started and does not serve yet.
	DaemonStarting DaemonPhase = "starting"
	// DaemonReady: the run serves.
	DaemonReady DaemonPhase = "ready"
	// DaemonExited: the run is gone, or could not be started; another
	// follows after a backoff.
	DaemonExited DaemonPhase = "exited"
	// DaemonStopped: the daemon was told to stop and its process is gone.
	DaemonStopped DaemonPhase = "stopped"
)

// DaemonState is what a daemon is doing.
type DaemonState struct {
	Phase DaemonPhase
	// Run counts the runs, from 1; every start is a new run.
	Run int
	// Port is the loopback port the run listens on.
	Port int
	PID  int
	// Restarts is how often the daemon was started again after it exited.
	Restarts int
	// Reason says, for DaemonExited, why: one line, quoted from the process
	// or from how it ended.
	Reason string
}

// DaemonConfig describes a helper process that the Factory runs for itself,
// beside the integrations: one program, always running, restarted with a
// backoff when it exits, stopped with the Factory. It is not an integration
// and nothing of it reaches the fleet. Bin, Dir and Start are required; a
// zero duration or size selects its default.
type DaemonConfig struct {
	// Name names the daemon in log records, such as "workbench".
	Name string
	Bin  string
	// Dir is the working directory of the process; it is created.
	Dir string
	// LogPath is where its output goes, capped at LogMaxBytes (default 4
	// MiB) with one previous file kept at LogPath.1. Default Dir/../<Name>.log.
	LogPath     string
	LogMaxBytes int64
	// Start returns the arguments and the additional environment of the
	// next run, which is to listen on the loopback port it is given. It is
	// called on the daemon's goroutine; an error counts as a failed start.
	Start func(port int) (args, env []string, err error)
	// Ready reports whether the run that listens on port serves. It is
	// called on the daemon's goroutine every ProbeInterval until it says
	// yes. Optional: without it a run serves from its start.
	Ready func(ctx context.Context, port int) bool
	// OnState is told of every change of state, on the daemon's goroutine,
	// in order. It must return at once. Optional.
	OnState func(DaemonState)
	// ListenerName is how the program names its listener in the error it
	// gives when its port is taken, such as "mcp listener": a run that
	// loses the race for its port is started again at once.
	ListenerName string

	StopTimeout   time.Duration // to exit after the request to stop; default 5s
	KillGrace     time.Duration // to exit after a kill; default 2s
	BackoffMin    time.Duration // default 1s
	BackoffMax    time.Duration // default 30s
	StableAfter   time.Duration // ready this long, an exit is a new failure; default 10s
	ProbeInterval time.Duration // default 250ms
	Logger        *slog.Logger  // default slog.Default()
	Now           func() time.Time
}

func (c DaemonConfig) withDefaults() (DaemonConfig, error) {
	if c.Bin == "" || c.Dir == "" || c.Start == nil {
		return c, errors.New("daemon: bin, dir and start are required")
	}
	if err := CheckBinary(c.Bin); err != nil {
		return c, err
	}
	var err error
	if c.Bin, err = filepath.Abs(c.Bin); err != nil {
		return c, fmt.Errorf("daemon binary: %w", err)
	}
	if c.Dir, err = filepath.Abs(c.Dir); err != nil {
		return c, fmt.Errorf("daemon directory: %w", err)
	}
	if c.Name == "" {
		c.Name = filepath.Base(c.Bin)
	}
	if c.LogPath == "" {
		c.LogPath = filepath.Join(filepath.Dir(c.Dir), c.Name+".log")
	}
	if c.LogMaxBytes <= 0 {
		c.LogMaxBytes = 4 << 20
	}
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&c.StopTimeout, 5*time.Second)
	def(&c.KillGrace, 2*time.Second)
	def(&c.BackoffMin, time.Second)
	def(&c.BackoffMax, 30*time.Second)
	def(&c.StableAfter, 10*time.Second)
	def(&c.ProbeInterval, 250*time.Millisecond)
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Ready == nil {
		c.Ready = func(context.Context, int) bool { return true }
	}
	if c.OnState == nil {
		c.OnState = func(DaemonState) {}
	}
	return c, nil
}

// daemon is the state of RunDaemon, owned by its goroutine.
type daemon struct {
	cfg   DaemonConfig
	log   *slog.Logger
	sink  *logSink
	group *group
	state DaemonState
}

// daemonRun is one run of the process.
type daemonRun struct {
	cmd        *exec.Cmd
	port       int
	readySince time.Time
	done       chan struct{} // closed when the process is gone
}

// RunDaemon runs the daemon until ctx is done, then stops its process and
// returns when it is gone. It returns an error only for a configuration it
// cannot run at all; a run that fails is started again.
func RunDaemon(ctx context.Context, cfg DaemonConfig) error {
	cfg, err := cfg.withDefaults()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.Dir, 0o750); err != nil {
		return fmt.Errorf("create %s directory: %w", cfg.Name, err)
	}
	if err := os.MkdirAll(filepath.Dir(cfg.LogPath), 0o750); err != nil {
		return fmt.Errorf("create %s log directory: %w", cfg.Name, err)
	}
	grp, err := newGroup()
	if err != nil {
		return err
	}
	d := &daemon{cfg: cfg, log: cfg.Logger.With("daemon", cfg.Name), sink: newLogSink(cfg.LogPath, cfg.LogMaxBytes), group: grp}
	defer func() {
		if err := d.sink.close(); err != nil {
			d.log.Warn("daemon log not closed", "error", err)
		}
		if err := d.group.close(); err != nil {
			d.log.Warn("daemon process group not closed", "error", err)
		}
	}()
	d.loop(ctx)
	d.set(DaemonState{Phase: DaemonStopped, Run: d.state.Run, Restarts: d.state.Restarts})
	return nil
}

func (d *daemon) set(s DaemonState) {
	d.state = s
	d.cfg.OnState(s)
}

func (d *daemon) loop(ctx context.Context) {
	wait := backoff{min: d.cfg.BackoffMin, max: d.cfg.BackoffMax}
	portRetries := 0
	runs := 0
	for ctx.Err() == nil {
		runs++
		restarts := max(runs-1, 0)
		r, err := d.start(runs)
		if err != nil {
			d.log.Error("daemon not started", "error", err)
			d.set(DaemonState{Phase: DaemonExited, Run: runs, Restarts: restarts, Reason: orchestrator.OneLine("not started: " + err.Error())})
			if !sleep(ctx, wait.next()) {
				return
			}
			continue
		}
		d.set(DaemonState{Phase: DaemonStarting, Run: runs, Port: r.port, PID: r.cmd.Process.Pid, Restarts: restarts})
		exited := d.watch(ctx, r, runs, restarts)
		if !exited {
			d.stop(r)
			return
		}
		reason := d.exitReason(r)
		if r.readySince.IsZero() && d.lostPort(reason) && portRetries < maxPortRetries {
			portRetries++
			runs--
			d.log.Info("daemon lost the race for its port, starting it again")
			continue
		}
		portRetries = 0
		delay := wait.afterExit(r.readySince, d.cfg.Now(), d.cfg.StableAfter)
		d.log.Warn("daemon exited", "reason", reason, "restart_in_ms", delay.Milliseconds())
		d.set(DaemonState{Phase: DaemonExited, Run: runs, Port: r.port, Restarts: restarts, Reason: reason})
		if !sleep(ctx, delay) {
			return
		}
	}
}

// watch waits until the run exits (true) or ctx is done (false), and tells
// when it is ready.
func (d *daemon) watch(ctx context.Context, r *daemonRun, run, restarts int) bool {
	probe := time.NewTicker(d.cfg.ProbeInterval)
	defer probe.Stop()
	for {
		select {
		case <-r.done:
			return true
		case <-ctx.Done():
			return false
		case <-probe.C:
			if !r.readySince.IsZero() {
				continue
			}
			probeCtx, cancel := context.WithTimeout(ctx, max(d.cfg.ProbeInterval, time.Second))
			ok := d.cfg.Ready(probeCtx, r.port)
			cancel()
			if ok {
				r.readySince = d.cfg.Now()
				d.log.Info("daemon ready", "port", r.port)
				d.set(DaemonState{Phase: DaemonReady, Run: run, Port: r.port, PID: r.cmd.Process.Pid, Restarts: restarts})
			}
		}
	}
}

func (d *daemon) start(run int) (*daemonRun, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	args, env, err := d.cfg.Start(port)
	if err != nil {
		return nil, err
	}
	d.sink.beginRun()
	cmd := exec.Command(d.cfg.Bin, args...)
	cmd.Dir = d.cfg.Dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = d.sink, d.sink
	cmd.WaitDelay = 5 * time.Second
	configure(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", filepath.Base(d.cfg.Bin), err)
	}
	if err := d.group.add(cmd.Process); err != nil {
		d.log.Warn("daemon not tied to the Factory's life", "error", err)
	}
	r := &daemonRun{cmd: cmd, port: port, done: make(chan struct{})}
	// The waiter is owned by this run: every path out of loop waits for
	// r.done, in watch or in stop.
	go func() {
		defer close(r.done)
		_ = cmd.Wait() // how it ended is read from cmd.ProcessState
	}()
	d.log.Info("daemon started", "pid", cmd.Process.Pid, "port", port, "run", run)
	return r, nil
}

// stop makes the process exit and waits until it has: a request first, a
// kill when that cannot be sent or takes too long.
func (d *daemon) stop(r *daemonRun) {
	if err := interrupt(r.cmd.Process); err == nil {
		timer := time.NewTimer(d.cfg.StopTimeout)
		defer timer.Stop()
		select {
		case <-r.done:
			d.log.Info("daemon stopped")
			return
		case <-timer.C:
			d.log.Warn("daemon did not stop in time, ending it")
		}
	} else {
		select {
		case <-r.done:
			d.log.Info("daemon stopped")
			return
		default:
		}
		d.log.Info("daemon cannot be asked to stop, ending it", "error", err)
	}
	if err := kill(r.cmd.Process); err != nil && !errors.Is(err, os.ErrProcessDone) {
		d.log.Error("daemon not ended", "error", err)
	}
	timer := time.NewTimer(d.cfg.KillGrace + d.cfg.StopTimeout)
	defer timer.Stop()
	select {
	case <-r.done:
		d.log.Info("daemon ended")
	case <-timer.C:
		d.log.Error("daemon survived the end", "pid", r.cmd.Process.Pid)
	}
}

func (d *daemon) exitReason(r *daemonRun) string {
	lastError, writeErr := d.sink.result()
	if writeErr != nil {
		d.log.Warn("daemon log not written", "error", writeErr)
	}
	if lastError != "" {
		return orchestrator.OneLine(lastError)
	}
	if state := r.cmd.ProcessState; state != nil {
		return "the process exited: " + state.String()
	}
	return "the process exited"
}

func (d *daemon) lostPort(reason string) bool {
	return d.cfg.ListenerName != "" && strings.Contains(reason, d.cfg.ListenerName) && strings.Contains(reason, "bind")
}

// sleep waits for d or until ctx is done, and reports whether d passed.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
