package workbench

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/skin27/aif/internal/orchestrator/process"
	"github.com/skin27/aif/internal/runtime"
)

// LocalConfig configures a Local workbench. DifBin and Dir are required; a
// zero value selects its default.
type LocalConfig struct {
	DifBin string
	// Dir holds what the workbench needs: flows (an empty directory it
	// watches), work (its working directory) and runtime.log.
	Dir string
	// CallTimeout bounds one call. Default 60s: a document of 512 KiB, the
	// largest, takes about 30-40 s to validate.
	CallTimeout time.Duration
	// Daemon timings; see process.DaemonConfig. Defaults as there.
	BackoffMin    time.Duration
	BackoffMax    time.Duration
	ProbeInterval time.Duration
	StopTimeout   time.Duration
	Logger        *slog.Logger
}

// Local is the workbench as a local process: `dif run` on an empty
// directory with its MCP endpoint on a loopback port and the sandbox on. It
// is started by Run and restarted with a backoff when it exits; every start
// has a new port and a new token, which the process gets in its environment
// only. While no run serves, every operation is ErrUnavailable.
type Local struct {
	*MCP
	cfg    LocalConfig
	client *runtime.MCPClient
	probe  *runtime.MCPClient
	log    *slog.Logger

	readyOnce sync.Once
	ready     chan struct{} // closed when a run serves for the first time
	ended     chan struct{} // closed when Run returns

	mu      sync.Mutex
	pending endpoint // of the run being started, until it serves
	state   process.DaemonState
}

// MaxRequestBytes is the most the workbench takes in one request, set with
// --max-bytes: DIF's largest.
const MaxRequestBytes = 64 << 20

type endpoint struct {
	url, token string
}

// NewLocal returns a Local workbench that runs nothing yet.
func NewLocal(cfg LocalConfig) (*Local, error) {
	if err := process.CheckBinary(cfg.DifBin); err != nil {
		return nil, err
	}
	if cfg.Dir == "" {
		return nil, errors.New("workbench: no directory given")
	}
	if cfg.CallTimeout <= 0 {
		cfg.CallTimeout = 60 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	client := runtime.NewMCPClient(runtime.MCPConfig{Timeout: cfg.CallTimeout})
	return &Local{
		MCP:    NewMCP(client),
		cfg:    cfg,
		client: client,
		probe:  runtime.NewMCPClient(runtime.MCPConfig{Timeout: 5 * time.Second, MaxConcurrent: 1}),
		log:    cfg.Logger.With("component", "workbench"),
		ready:  make(chan struct{}),
		ended:  make(chan struct{}),
	}, nil
}

// Run runs the workbench until ctx is done and returns when its process is
// gone.
func (l *Local) Run(ctx context.Context) error {
	defer close(l.ended)
	defer l.client.Close()
	defer l.probe.Close()
	flows := filepath.Join(l.cfg.Dir, "flows")
	// The workbench runs what is in flows: it must hold nothing.
	if err := os.RemoveAll(flows); err != nil {
		return fmt.Errorf("workbench: clear %s: %w", flows, err)
	}
	if err := os.MkdirAll(flows, 0o750); err != nil {
		return fmt.Errorf("workbench: create %s: %w", flows, err)
	}
	return process.RunDaemon(ctx, process.DaemonConfig{
		Name:          "workbench",
		Bin:           l.cfg.DifBin,
		Dir:           filepath.Join(l.cfg.Dir, "work"),
		LogPath:       filepath.Join(l.cfg.Dir, "runtime.log"),
		Start:         func(port int) ([]string, []string, error) { return l.start(flows, port) },
		Ready:         l.serves,
		OnState:       l.changed,
		ListenerName:  "mcp listener",
		BackoffMin:    l.cfg.BackoffMin,
		BackoffMax:    l.cfg.BackoffMax,
		ProbeInterval: l.cfg.ProbeInterval,
		StopTimeout:   l.cfg.StopTimeout,
		Logger:        l.cfg.Logger,
	})
}

// start makes the command line and environment of a run: a new token for
// every run, in the environment only.
func (l *Local) start(flows string, port int) (args, env []string, err error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, nil, fmt.Errorf("make a token: %w", err)
	}
	token := hex.EncodeToString(secret)
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	l.mu.Lock()
	l.pending = endpoint{url: "http://" + addr + "/mcp", token: token}
	l.mu.Unlock()
	// --max-bytes is DIF's largest: the canonical JSON of a document, which
	// the Factory sends back to be printed, is about ten times its text.
	args = []string{"run", "--dir", flows, "--watch", "--mcp-address", addr, "--sandbox", "--log-format", "json",
		"--max-bytes", strconv.Itoa(MaxRequestBytes)}
	return args, []string{"DIF_MCP_TOKEN=" + token}, nil
}

// serves reports whether the run being started answers server/discover.
func (l *Local) serves(ctx context.Context, _ int) bool {
	l.mu.Lock()
	ep := l.pending
	l.mu.Unlock()
	l.probe.SetEndpoint(ep.url, ep.token)
	return l.probe.Discover(ctx) == nil
}

// changed follows the daemon: calls go to a run that serves, and to nothing
// otherwise.
func (l *Local) changed(s process.DaemonState) {
	l.mu.Lock()
	l.state = s
	ep := l.pending
	l.mu.Unlock()
	if s.Phase == process.DaemonReady {
		l.MCP.Reset() // another run may have another catalog
		l.client.SetEndpoint(ep.url, ep.token)
		l.readyOnce.Do(func() { close(l.ready) })
		return
	}
	l.client.SetEndpoint("", "")
	l.probe.SetEndpoint("", "")
}

// State returns what the workbench process is doing.
func (l *Local) State() process.DaemonState {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.state
}

// WaitReady waits until the workbench serves for the first time. It fails
// when ctx is done first or Run has returned.
func (l *Local) WaitReady(ctx context.Context) error {
	select {
	case <-l.ready:
		return nil
	case <-l.ended:
		return errors.New("workbench: stopped before it served")
	case <-ctx.Done():
		state := l.State()
		if state.Reason != "" {
			return fmt.Errorf("workbench: not serving: %s: %w", state.Reason, ctx.Err())
		}
		return fmt.Errorf("workbench: not serving: %w", ctx.Err())
	}
}
