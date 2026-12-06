package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/agent/claude"
	"github.com/skin27/aif/internal/api"
	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/mcpserver"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/orchestrator/process"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/sentinel"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/trace"
	"github.com/skin27/aif/internal/webui"
	"github.com/skin27/aif/internal/workbench"
)

// Budgets of an orderly stop. A runtime gets 10s to drain and 2s more to
// exit before it is killed, so the runtimes are given a little over that.
const (
	httpShutdownTimeout    = 5 * time.Second
	runtimeShutdownTimeout = 15 * time.Second
	maxSeedBytes           = design.MaxSourceBytes
	// workbenchStartTimeout is how long the workbench may take to serve
	// before the Factory gives up starting.
	workbenchStartTimeout = 60 * time.Second
	// assistantShutdownTimeout is how long running turns get to end.
	assistantShutdownTimeout = 3 * time.Second
)

// testModel, when set (by scripted.go, in a binary built with the tag
// aifscripted), makes the assistant's model of a script instead of the
// Claude API. A normal build has no way to set it.
var testModel func(opts options) (agent.Model, error)

// newModel returns the assistant's model and what says whether it can
// answer: the Claude API, or a script in a test build.
func newModel(opts options) (agent.Model, agent.Checker, error) {
	if testModel != nil && opts.agentScript != "" {
		m, err := testModel(opts)
		return m, nil, err
	}
	m, err := claude.New(claude.Config{Model: opts.agentModel, Effort: opts.agentEffort})
	if err != nil {
		return nil, nil, err
	}
	return m, m, nil
}

// serve runs the Factory until ctx is done or something it cannot do
// without fails. It returns nil after an orderly stop. Whatever it started
// is stopped when it returns: the listener, every goroutine and every
// runtime process.
func serve(ctx context.Context, opts options, stderr io.Writer) (err error) {
	log := slog.New(slog.NewTextHandler(stderr, nil))

	if opts.needsDif() {
		if opts.difBin == "" {
			return errors.New("no dif binary: give --dif-bin or set AIF_DIF_BIN")
		}
		if err := process.CheckBinary(opts.difBin); err != nil {
			return err
		}
	}
	ui, closeUI, err := webui.Handler(opts.webDir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeUI()) }()

	db, err := store.OpenSQLite(ctx, filepath.Join(opts.dataDir, "aif.db"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	pollTimeout := opts.pollInterval * 3 / 4
	var orch orchestrator.Orchestrator
	var monitorTransport http.RoundTripper
	if opts.orchestrator == orchestratorKubernetes {
		k, err := startKube(ctx, opts, log)
		if err != nil {
			return err
		}
		orch, monitorTransport = k, k.MonitorTransport()
	}
	client := runtime.NewClientWith(pollTimeout, monitorTransport)
	defer client.Close()
	if orch == nil {
		p, err := process.New(process.Config{
			DifBin: opts.difBin,
			Dir:    filepath.Join(opts.dataDir, "runtimes"),
			Ready:  client.Ready,
			Logger: log,
		})
		if err != nil {
			return err
		}
		orch = p
	}
	// Last of all that runs, whatever happens above it: no local runtime
	// outlives the Factory. Pods in Kubernetes keep running.
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runtimeShutdownTimeout)
		defer cancel()
		err = errors.Join(err, orch.Close(stopCtx))
	}()

	// The workbench runs from here until the end, after HTTP has stopped:
	// everything on DIL documents needs it.
	wb, stopWorkbench, err := startWorkbench(ctx, opts, log)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stopWorkbench()) }()

	hub := api.NewHub(api.HubConfig{Logger: log})
	fl, err := fleet.New(fleet.Config{
		Store:           db,
		Orchestrator:    orch,
		Client:          client,
		Sink:            hub,
		Logger:          log,
		PollInterval:    opts.pollInterval,
		PollTimeout:     pollTimeout,
		RolloutDeadline: opts.rolloutDeadline,

		AutoscaleInterval: opts.autoscaleInterval,
	})
	if err != nil {
		return err
	}
	ds, err := design.New(design.Config{Store: db, Workbench: wb, Fleet: fl, Logger: log})
	if err != nil {
		return err
	}
	// The versions the fleet counts by are derived before it loads, so that
	// it counts over their entry flows from the start.
	if err := ds.Prime(ctx); err != nil {
		return err
	}
	if err := fl.Load(ctx); err != nil {
		return err
	}
	if err := seedFleet(ctx, fl, ds, opts.seeds, log); err != nil {
		return err
	}
	// The trace router reaches the runtimes' history with their own tokens,
	// which only the orchestrator knows.
	tokens, ok := orch.(orchestrator.TokenSource)
	if !ok {
		return errors.New("the orchestrator gives its runtimes no tokens")
	}
	traceCfg := trace.Config{Fleet: fl, Tokens: tokens, Design: ds, Audit: db, Transport: monitorTransport, Logger: log}
	if opts.orchestrator == orchestratorKubernetes && opts.monitorAccess == "proxy" {
		// The API server's pod proxy would receive a runtime's token as its
		// own credentials: none is sent that way.
		traceCfg.NoTokens = "the Factory reaches its runtimes through the Kubernetes API server's pod proxy, which would " +
			"receive the runtime's token: reading a state, a trace and replaying need a Factory in the cluster (--monitor-access direct)"
		log.Warn("trace mode reads no trace, state or replay: the runtimes are reached through the API server's pod proxy")
	}
	traces, err := trace.New(traceCfg)
	if err != nil {
		return err
	}
	// The live streams of trace mode end with the Factory; this runs again
	// below in the orderly stop.
	defer traces.Close()
	chg, err := changes.New(changes.Config{Store: db, Fleet: fl, Design: ds, Publisher: hub, Replayer: traces, Logger: log})
	if err != nil {
		return err
	}
	model, checker, err := newModel(opts)
	if err != nil {
		return err
	}
	assistant, err := agent.New(agent.Config{
		Store: db, Model: model, Checker: checker, ModelName: opts.agentModel,
		Fleet: fl, Design: ds, Runtimes: client, Changes: chg, Traces: traces, Sessions: hub,
		Budget: opts.agentBudget, Logger: log,
	})
	if err != nil {
		return err
	}
	chg.SetNoted(assistant.SessionChanged)
	sen, err := sentinel.New(ctx, sentinel.Config{
		Store: db, Fleet: fl, Assistant: assistant, Publisher: hub, Tick: opts.sentinelTick, Logger: log,
		Expired: func(ids []string) {
			for _, id := range ids {
				hub.PublishSession(agent.Session{ID: id, Kind: store.SessionSentinel, TokenBudget: agent.SentinelBudget}, true)
			}
		},
	})
	if err != nil {
		return err
	}
	// A sentinel run that still runs when the Factory stops ends with the
	// assistant's turns; this runs again below in the orderly stop.
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), assistantShutdownTimeout)
		defer cancel()
		if closeErr := sen.Close(closeCtx); closeErr != nil {
			log.Warn("the sentinel's run did not end in time", "error", closeErr)
		}
	}()
	// Turns that still run when the Factory stops are ended, and what they
	// produced is kept; this runs again below in the orderly stop, before HTTP.
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), assistantShutdownTimeout)
		defer cancel()
		if closeErr := assistant.Close(closeCtx); closeErr != nil {
			log.Warn("assistant turns did not end in time", "error", closeErr)
		}
	}()
	access, err := startAuth(ctx, opts, db, log)
	if err != nil {
		return err
	}
	mcp, err := mcpserver.New(mcpserver.Config{Tools: assistant, Auth: access, Version: version, MaxBodyBytes: api.MaxBodyBytes, Logger: log})
	if err != nil {
		return err
	}
	handler, err := api.NewHandler(api.Config{
		Fleet:       fl,
		Design:      ds,
		Hub:         hub,
		Assistant:   assistant,
		Changes:     chg,
		Sentinel:    sen,
		Traces:      traces,
		UI:          ui,
		Auth:        access,
		MCP:         mcp,
		Version:     version,
		AllowRemote: opts.allowRemote,
		Logger:      log,
	})
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", opts.addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", opts.addr, err)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		// No WriteTimeout: an event stream is one long answer. The handler
		// sets a deadline for every write instead.
	}

	// Three goroutines do the work; each is stopped by its own cancel and
	// joined below, in the order an orderly stop needs.
	hubCtx, stopHub := context.WithCancel(context.WithoutCancel(ctx))
	fleetCtx, stopFleet := context.WithCancel(context.WithoutCancel(ctx))
	sentinelCtx, stopSentinel := context.WithCancel(context.WithoutCancel(ctx))
	defer stopHub()
	defer stopFleet()
	defer stopSentinel()
	var hubDone, fleetDone, serverDone, sentinelDone sync.WaitGroup
	failed := make(chan error, 2)

	hubDone.Go(func() { hub.Run(hubCtx) })
	sentinelDone.Go(func() { sen.Run(sentinelCtx) })
	fleetDone.Go(func() {
		if err := fl.Run(fleetCtx); err != nil {
			failed <- err
		}
	})
	// What Prime could not derive (the workbench was down) is tried again,
	// so that a version that runs gets its grants.
	fleetDone.Go(func() { ds.Run(fleetCtx) })
	serverDone.Go(func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			failed <- fmt.Errorf("serve: %w", err)
		}
	})
	log.Info("factory listening", "addr", listener.Addr().String(), "version", version, "data", opts.dataDir)

	select {
	case <-ctx.Done():
		log.Info("factory stopping")
	case err = <-failed:
		log.Error("factory stopping after a failure", "error", err)
	}

	// 1. End the event streams and the turns of the assistant, whose streams
	// end with them, or the server would wait for them; and the sentinel,
	// whose run ends with its turn.
	stopHub()
	hubDone.Wait()
	traces.Close()
	stopSentinel()
	sentinelDone.Wait()
	closeCtx, cancelClose := context.WithTimeout(context.WithoutCancel(ctx), assistantShutdownTimeout)
	if closeErr := assistant.Close(closeCtx); closeErr != nil {
		log.Warn("assistant turns did not end in time", "error", closeErr)
	}
	if closeErr := sen.Close(closeCtx); closeErr != nil {
		log.Warn("the sentinel's run did not end in time", "error", closeErr)
	}
	cancelClose()
	// 2. Stop accepting, and let the requests that are being served finish.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpShutdownTimeout)
	if shutdownErr := server.Shutdown(shutdownCtx); shutdownErr != nil {
		err = errors.Join(err, fmt.Errorf("stop serving: %w", shutdownErr), server.Close())
	}
	cancel()
	serverDone.Wait()
	// 3. Stop the local runtimes while the fleet still watches them drain,
	// so that what they complete until they exit is counted. Pods in
	// Kubernetes do not depend on the Factory: they keep running.
	if opts.orchestrator == orchestratorProcess {
		drainCtx, cancelDrain := context.WithTimeout(context.WithoutCancel(ctx), runtimeShutdownTimeout)
		if drainErr := fl.Drain(drainCtx); drainErr != nil {
			log.Warn("runtimes did not drain in time, they will be killed", "error", drainErr)
		}
		cancelDrain()
	}
	// 4. Stop observing: one last look, one last write.
	stopFleet()
	fleetDone.Wait()
	select {
	case runErr := <-failed:
		err = errors.Join(err, runErr)
	default:
	}
	// 5. The deferred calls stop the workbench, close the orchestrator,
	// which kills what did not drain, and the store.
	if err == nil {
		log.Info("factory stopped")
	}
	return err
}

// issuerTimeout bounds the first read of the issuer's configuration.
const issuerTimeout = 10 * time.Second

// startAuth makes the service of authentication: oidc mode with an issuer,
// open mode without. An issuer that cannot be reached now is a warning, not
// a failure: it is tried again at the next sign-in.
func startAuth(ctx context.Context, opts options, db *store.SQLite, log *slog.Logger) (*auth.Service, error) {
	cfg := auth.Config{Store: db, Logger: log}
	if opts.oidcIssuer != "" {
		cfg.OIDC = &auth.OIDC{
			Issuer: opts.oidcIssuer, ClientID: opts.oidcClientID, ClientSecret: opts.oidcClientSecret,
			PublicURL: opts.publicURL, RolesClaim: opts.oidcRolesClaim, Groups: opts.oidcRoles, PayloadGroup: opts.oidcPayloadGroup,
		}
	}
	access, err := auth.New(cfg)
	if err != nil {
		return nil, err
	}
	if access.Mode() == auth.ModeOpen {
		log.Info("authentication: open mode, every request without a token is the user local with every role")
		return access, nil
	}
	log.Info("authentication: oidc mode", "issuer", opts.oidcIssuer, "public_url", opts.publicURL,
		"roles_claim", opts.oidcRolesClaim, "role_mappings", len(opts.oidcRoles), "payload_group", opts.oidcPayloadGroup != "")
	if len(opts.oidcRoles) == 0 {
		log.Warn("no --oidc-role is given: users who sign in have no role and can read nothing")
	}
	prepCtx, cancel := context.WithTimeout(ctx, issuerTimeout)
	defer cancel()
	if err := access.Prepare(prepCtx); err != nil {
		log.Warn("the issuer cannot be reached now; sign-ins try again", "issuer", opts.oidcIssuer, "error", err)
	}
	return access, nil
}

// startWorkbench starts the local workbench, or connects to the one at
// --workbench-url, and waits until it serves. stop ends it.
func startWorkbench(ctx context.Context, opts options, log *slog.Logger) (workbench.Workbench, func() error, error) {
	readyCtx, cancelReady := context.WithTimeout(ctx, workbenchStartTimeout)
	defer cancelReady()
	if opts.workbenchURL != "" {
		wb, err := workbench.NewRemote(opts.workbenchURL, opts.workbenchToken, 0)
		if err != nil {
			return nil, nil, err
		}
		if err := wb.WaitReady(readyCtx, 500*time.Millisecond); err != nil {
			wb.Close()
			return nil, nil, fmt.Errorf("the workbench at %s: %w", opts.workbenchURL, err)
		}
		log.Info("workbench reached", "url", opts.workbenchURL)
		return wb, func() error { wb.Close(); return nil }, nil
	}
	wb, err := workbench.NewLocal(workbench.LocalConfig{DifBin: opts.difBin, Dir: filepath.Join(opts.dataDir, "workbench"), Logger: log})
	if err != nil {
		return nil, nil, err
	}
	wbCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan error, 1)
	go func() { done <- wb.Run(wbCtx) }()
	stop := func() error {
		cancel()
		if err := <-done; err != nil {
			return fmt.Errorf("workbench: %w", err)
		}
		return nil
	}
	if err := wb.WaitReady(readyCtx); err != nil {
		return nil, nil, errors.Join(err, stop())
	}
	return wb, stop, nil
}

// seedFleet creates the integrations of --seed that do not exist, running.
// A seed that does not validate stops the start, with its diagnostics.
func seedFleet(ctx context.Context, fl *fleet.Fleet, ds *design.Service, seeds []seed, log *slog.Logger) error {
	for _, s := range seeds {
		if _, err := fl.Get(s.id); err == nil {
			log.Info("seed skipped, the integration exists", "integration", s.id)
			continue
		} else if !errors.Is(err, fleet.ErrNotFound) {
			return fmt.Errorf("seed %s: %w", s.id, err)
		}
		source, err := readSeed(s.path)
		if err != nil {
			return fmt.Errorf("seed %s: %w", s.id, err)
		}
		_, err = ds.Create(ctx, design.NewIntegration{ID: s.id, Name: s.id, Source: source, Running: true})
		var invalid *design.InvalidError
		if errors.As(err, &invalid) {
			return &seedError{id: s.id, path: s.path, validation: invalid.Validation}
		}
		if err != nil {
			return fmt.Errorf("seed %s: %w", s.id, err)
		}
	}
	return nil
}

// readSeed reads a DIL file, which may be as large as a document sent to the
// API and no larger.
func readSeed(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSeedBytes+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	if len(data) > maxSeedBytes {
		return "", fmt.Errorf("%s is larger than 512 KiB", path)
	}
	if len(data) == 0 {
		return "", fmt.Errorf("%s is empty", path)
	}
	return string(data), nil
}
