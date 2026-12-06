//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type graphLink struct {
	From, Step, To, Kind string
}

type graph struct {
	Flows []struct {
		ID    string `json:"id"`
		Entry bool   `json:"entry"`
		Steps []struct {
			ID      string         `json:"id"`
			Options map[string]any `json:"options"`
		} `json:"steps"`
	} `json:"flows"`
	Links []graphLink `json:"links"`
}

type diagnostic struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	Flow     string `json:"flow"`
	Step     string `json:"step"`
	Option   string `json:"option"`
}

type draft struct {
	BaseVersion int    `json:"baseVersion"`
	Source      string `json:"source"`
	Validation  struct {
		Valid       bool         `json:"valid"`
		Diagnostics []diagnostic `json:"diagnostics"`
	} `json:"validation"`
	Graph   *graph `json:"graph"`
	Changes *struct {
		Steps []struct {
			Flow    string   `json:"flow"`
			Step    string   `json:"step"`
			Change  string   `json:"change"`
			Options []string `json:"options"`
		} `json:"steps"`
	} `json:"changes"`
}

type flowView struct {
	ID       string   `json:"id"`
	Entry    bool     `json:"entry"`
	Counters counters `json:"counters"`
}

type detail struct {
	summary
	Flows     []flowView `json:"flows"`
	Instances []struct {
		ID        string `json:"id"`
		StartedAt string `json:"startedAt"`
	} `json:"instances"`
}

// TestDesignDemo is the demo of slice 2: orders.dil seeded, its graph, an
// edit of an option as a draft with its diff, an invalid option that cannot
// be saved, version 2 saved and deployed while running, notes and the
// catalog.
func TestDesignDemo(t *testing.T) {
	orders, err := filepath.Abs(filepath.Join("..", "examples", "orders.dil"))
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	f := startFactory(t, data, "--seed", "orders="+orders)
	ev := f.events()

	// The graph: four flows, four links between them.
	var v1 struct {
		Graph graph `json:"graph"`
	}
	f.do(http.MethodGet, "/api/integrations/orders/versions/1", nil, http.StatusOK, &v1)
	if len(v1.Graph.Flows) != 4 || len(v1.Graph.Links) != 4 {
		t.Fatalf("graph of version 1: %d flows, %d links", len(v1.Graph.Flows), len(v1.Graph.Links))
	}
	ev.await("orders", "running", 20*time.Second, func(s summary) bool { return s.State == "running" })

	// An edit of one option: a draft with one changed step and one changed
	// line.
	var d draft
	f.do(http.MethodPost, "/api/integrations/orders/draft/edits", map[string]any{
		"edits": []map[string]any{{"op": "setOption", "flow": "intake", "step": "tick", "option": "period", "value": 500}},
	}, http.StatusOK, &d)
	if !d.Validation.Valid || d.Changes == nil || len(d.Changes.Steps) != 1 {
		t.Fatalf("draft after the edit: %+v", d)
	}
	if c := d.Changes.Steps[0]; c.Flow != "intake" || c.Step != "tick" || c.Change != "changed" || len(c.Options) != 1 || c.Options[0] != "period" {
		t.Errorf("change: %+v", c)
	}
	var diff struct {
		Added   int `json:"added"`
		Removed int `json:"removed"`
	}
	f.do(http.MethodGet, "/api/integrations/orders/diff?from=1&to=draft", nil, http.StatusOK, &diff)
	if diff.Added != 1 || diff.Removed != 1 {
		t.Errorf("diff: %+v, want one line changed", diff)
	}
	ev.await("orders", "hasDraft", 10*time.Second, func(s summary) bool { return s.HasDraft })

	// An option the step does not have: an invalid draft with a diagnostic
	// on that step, which cannot be saved.
	f.do(http.MethodPost, "/api/integrations/orders/draft/edits", map[string]any{
		"edits": []map[string]any{{"op": "setOption", "flow": "fulfil", "step": "done", "option": "level", "value": "loud"}},
	}, http.StatusOK, &d)
	if d.Validation.Valid || len(d.Validation.Diagnostics) == 0 {
		t.Fatalf("draft with an unknown option: %+v", d.Validation)
	}
	if diag := d.Validation.Diagnostics[0]; diag.Flow != "fulfil" || diag.Step != "done" || diag.Severity != "error" {
		t.Errorf("diagnostic: %+v", diag)
	}
	f.do(http.MethodPost, "/api/integrations/orders/draft/save", map[string]any{}, http.StatusUnprocessableEntity, nil)

	// Without it, the draft saves as version 2.
	f.do(http.MethodPost, "/api/integrations/orders/draft/edits", map[string]any{
		"edits": []map[string]any{{"op": "removeOption", "flow": "fulfil", "step": "done", "option": "level"}},
	}, http.StatusOK, &d)
	if !d.Validation.Valid {
		t.Fatalf("draft without the unknown option: %+v", d.Validation)
	}
	var v2 struct {
		Number int    `json:"number"`
		Source string `json:"source"`
	}
	f.do(http.MethodPost, "/api/integrations/orders/draft/save", map[string]any{"message": "twice as fast"}, http.StatusCreated, &v2)
	if v2.Number != 2 {
		t.Fatalf("saved as version %d", v2.Number)
	}
	ev.await("orders", "latest version 2 without a draft", 10*time.Second, func(s summary) bool { return s.LatestVersion == 2 && !s.HasDraft })

	// Deploy version 2 while it runs: starting, then running version 2,
	// counting on.
	before := f.get("orders")
	deployed := time.Now()
	var s summary
	f.do(http.MethodPost, "/api/integrations/orders/deploy", map[string]any{"version": 2}, http.StatusAccepted, &s)
	if s.Version != 2 || s.State != "starting" {
		t.Errorf("deploy answered %+v, want version 2 starting", s)
	}
	running := ev.await("orders", "running version 2", 30*time.Second, func(s summary) bool { return s.State == "running" && s.Version == 2 })
	if running.Counters.Processed < before.Counters.Processed {
		t.Errorf("processed went down across the deploy: %d, then %d", before.Counters.Processed, running.Counters.Processed)
	}
	file := filepath.Join(data, "runtimes", "i-orders", "v2", "integration.dil")
	raw, err := os.ReadFile(file)
	if err != nil || string(raw) != v2.Source {
		t.Errorf("the runtime's file of version 2: %v", err)
	}
	if pids := f.runtimes(); len(pids) != 1 {
		t.Errorf("runtime processes after the deploy: %v, want one", pids)
	}
	var det detail
	f.do(http.MethodGet, "/api/integrations/orders", nil, http.StatusOK, &det)
	if len(det.Instances) != 1 {
		t.Fatalf("instances: %+v", det.Instances)
	}
	if started, err := time.Parse(time.RFC3339Nano, det.Instances[0].StartedAt); err != nil || started.Before(deployed.Add(-time.Second)) {
		t.Errorf("the instance started at %s, before the deploy at %s", det.Instances[0].StartedAt, deployed.UTC().Format(time.RFC3339Nano))
	}
	ev.await("orders", "processed to rise on version 2", 15*time.Second, func(s summary) bool {
		return s.Counters.Processed > running.Counters.Processed+2
	})

	// It counts intake's messages only, not those of the flows they cross.
	f.do(http.MethodGet, "/api/integrations/orders", nil, http.StatusOK, &det)
	var entry, all int64
	for _, fl := range det.Flows {
		all += fl.Counters.Processed
		if fl.Entry {
			if fl.ID != "intake" {
				t.Errorf("entry flow %s", fl.ID)
			}
			entry += fl.Counters.Processed
		}
	}
	t.Logf("processed %d; intake %d; all flows %d", det.Counters.Processed, entry, all)
	if det.Counters.Processed != entry || all <= entry {
		t.Errorf("processed %d, the entry flow %d, all flows %d", det.Counters.Processed, entry, all)
	}

	// Notes round trip.
	f.do(http.MethodPut, "/api/integrations/orders/notes", map[string]any{
		"target": map[string]string{"flow": "intake", "step": "tick"}, "markdown": "twice a **second**",
	}, http.StatusOK, nil)
	var notes struct {
		Notes []struct {
			Target   map[string]string `json:"target"`
			Markdown string            `json:"markdown"`
			Author   string            `json:"author"`
		} `json:"notes"`
	}
	f.do(http.MethodGet, "/api/integrations/orders/notes", nil, http.StatusOK, &notes)
	if len(notes.Notes) != 1 || notes.Notes[0].Markdown != "twice a **second**" || notes.Notes[0].Target["step"] != "tick" || notes.Notes[0].Author != "human" {
		t.Errorf("notes: %+v", notes)
	}
	f.do(http.MethodDelete, "/api/integrations/orders/notes?flow=intake&step=tick", nil, http.StatusNoContent, nil)
	f.do(http.MethodGet, "/api/integrations/orders/notes", nil, http.StatusOK, &notes)
	if len(notes.Notes) != 0 {
		t.Errorf("notes after delete: %+v", notes)
	}

	// The catalog lists setbody.
	var catalog struct {
		Steps []struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"steps"`
	}
	f.do(http.MethodGet, "/api/catalog", nil, http.StatusOK, &catalog)
	found := false
	for _, st := range catalog.Steps {
		found = found || (st.Name == "setbody" && st.Kind == "action")
	}
	if !found {
		t.Errorf("the catalog of %d steps has no setbody", len(catalog.Steps))
	}

	ev.check()
	f.stop()
}
