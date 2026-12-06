package design

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/orchestrator"
	"github.com/skin27/aif/internal/runtime"
	"github.com/skin27/aif/internal/runtimetest"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/workbench"
)

// recordingOrchestrator records the specs it is given and runs nothing.
type recordingOrchestrator struct {
	events chan orchestrator.Event

	mu    sync.Mutex
	specs []orchestrator.Spec
}

func (o *recordingOrchestrator) Apply(_ context.Context, s orchestrator.Spec) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.specs = append(o.specs, s)
	return nil
}

func (o *recordingOrchestrator) Events() <-chan orchestrator.Event { return o.events }
func (o *recordingOrchestrator) Close(context.Context) error       { return nil }

func (o *recordingOrchestrator) last(id string) (orchestrator.Spec, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := len(o.specs) - 1; i >= 0; i-- {
		if o.specs[i].IntegrationID == id {
			return o.specs[i], true
		}
	}
	return orchestrator.Spec{}, false
}

type noStatus struct{}

func (noStatus) Status(context.Context, string) (runtime.Status, error) { return runtime.Status{}, nil }

type noSink struct{}

func (noSink) Publish(fleet.Summary) {}

// The workbench cannot be reached when the Factory starts, so the manifest
// of a version from before slice 6 that runs is not known, and it runs
// granted nothing. Once the workbench is back, the manifest is derived
// without anyone reading the version, and the integration runs with its
// grants.
func TestManifestDerivedOnceTheWorkbenchIsBack(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "aif.db")
	fake := runtimetest.NewMCP(testToken, fixtures)
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	client := runtime.NewMCPClient(runtime.MCPConfig{Timeout: 5 * time.Second})
	t.Cleanup(client.Close)
	client.SetEndpoint(srv.URL+"/mcp", testToken)
	wb := workbench.NewMCP(client)
	logger := slog.New(slog.DiscardHandler)

	// Before the restart: orders, running, its manifest not kept (as a
	// version of slice 5 would be).
	db, err := store.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	fake.Answer("dif_validate", readFile(t, fixtures, "..", "..", "examples", "orders.dil"), "",
		map[string]any{"valid": true, "diagnostics": []any{}, "capabilities": []workbench.Capability{fixedCap}})
	setup := &fakeFleet{details: map[string]fleet.Detail{}, entries: map[string][]string{}, db: db}
	ds, err := New(Config{Store: db, Workbench: wb, Fleet: setup, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	a, err := ds.analyse(ctx, readFile(t, fixtures, "..", "..", "examples", "orders.dil"))
	if err != nil {
		t.Fatal(err)
	}
	old := a.derived
	old.Capabilities, old.HasCapabilities = nil, false
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	if err := db.CreateIntegration(ctx, store.Integration{ID: "orders", Name: "Orders", Desired: store.DesiredRunning, Replicas: 1, Version: 1,
		CreatedAt: at, UpdatedAt: at}, store.NewVersion{Source: readFile(t, fixtures, "..", "..", "examples", "orders.dil"), Derived: &old}); err != nil {
		t.Fatal(err)
	}

	// The start, without a workbench.
	fake.Fail(http.StatusServiceUnavailable)
	orch := &recordingOrchestrator{events: make(chan orchestrator.Event)}
	fl, err := fleet.New(fleet.Config{Store: db, Orchestrator: orch, Client: noStatus{}, Sink: noSink{}, Logger: logger,
		PollInterval: 50 * time.Millisecond, PollTimeout: 30 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ds, err = New(Config{Store: db, Workbench: wb, Fleet: fl, Logger: logger, RetryInterval: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err := ds.Prime(ctx); err != nil {
		t.Fatal(err)
	}
	if err := fl.Load(ctx); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { _ = fl.Run(runCtx) })
	wg.Go(func() { ds.Run(runCtx) })
	t.Cleanup(func() {
		cancel()
		wg.Wait()
	})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if s, ok := orch.last("orders"); ok {
			if len(s.Grants) != 0 || s.Replicas != 1 {
				t.Fatalf("without a manifest: %+v", s)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing applied")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// The workbench is back.
	fake.Fail(0)
	want := []orchestrator.Grant{{Kind: fixedCap.Kind, Target: fixedCap.Target}}
	deadline = time.Now().Add(10 * time.Second)
	for {
		if s, ok := orch.last("orders"); ok && reflect.DeepEqual(s.Grants, want) && s.Replicas == 1 {
			break
		}
		if time.Now().After(deadline) {
			s, _ := orch.last("orders")
			t.Fatalf("not applied with its grants: %+v", s)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if d, _ := fl.Get("orders"); !reflect.DeepEqual(d.Grants, want) {
		t.Errorf("grants of the detail = %+v", d.Grants)
	}
	if v, _ := db.Version(ctx, "orders", 1); !v.Derived.HasCapabilities {
		t.Error("the manifest was not kept")
	}
}
