//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type capabilityView struct {
	Flow   string `json:"flow"`
	Step   string `json:"step"`
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

// TestSandboxDemo is the sandbox of slice 6 on the process orchestrator and
// a real dif: a flow granted its capability runs in DIF's sandbox and does
// what it was granted; a version that needs a capability the sandbox cannot
// grant (a host known only per message) is listed as such, and refused by
// deploy and by Play with 422.
func TestSandboxDemo(t *testing.T) {
	writer, err := filepath.Abs(filepath.Join("testdata", "writer.dil"))
	if err != nil {
		t.Fatal(err)
	}
	dynamic, err := os.ReadFile(filepath.Join("testdata", "dynamic.dil"))
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	f := startFactory(t, data, "--seed", "writer="+writer)
	ev := f.events()
	ev.await("writer", "counting", 30*time.Second, func(s summary) bool { return s.State == "running" && s.Counters.Processed > 2 })

	var detail struct {
		Grants    []capabilityView `json:"grants"`
		Sandboxed bool             `json:"sandboxed"`
	}
	f.do(http.MethodGet, "/api/integrations/writer", nil, http.StatusOK, &detail)
	if !detail.Sandboxed || len(detail.Grants) != 1 || detail.Grants[0].Kind != "fs.write" || detail.Grants[0].Target != "out" || detail.Grants[0].Flow != "" {
		t.Errorf("detail: sandboxed %v, grants %+v", detail.Sandboxed, detail.Grants)
	}
	// The runtime does what it was granted: it writes files under out.
	out := filepath.Join(data, "runtimes", "i-writer", "work", "out")
	deadline := time.Now().Add(10 * time.Second)
	for {
		if entries, err := os.ReadDir(out); err == nil && len(entries) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the granted flow wrote nothing to %s", out)
		}
		time.Sleep(100 * time.Millisecond)
	}
	config, err := os.ReadFile(filepath.Join(data, "runtimes", "i-writer", "v1", "service.json"))
	if err != nil || !strings.Contains(string(config), `"fs.write": [`) {
		t.Errorf("service.json = %s, %v", config, err)
	}

	// A draft that needs what cannot be granted says so before a deploy.
	var d struct {
		Validation struct {
			Valid bool `json:"valid"`
		} `json:"validation"`
		Capabilities []capabilityView `json:"capabilities"`
		Ungrantable  []capabilityView `json:"ungrantable"`
	}
	f.do(http.MethodPut, "/api/integrations/writer/draft", map[string]any{"source": string(dynamic)}, http.StatusOK, &d)
	if !d.Validation.Valid || len(d.Ungrantable) != 1 || d.Ungrantable[0].Target != "${header.host}:443" || d.Ungrantable[0].Step != "fetch" {
		t.Fatalf("draft: valid %v, capabilities %+v, ungrantable %+v", d.Validation.Valid, d.Capabilities, d.Ungrantable)
	}
	f.do(http.MethodPost, "/api/integrations/writer/draft/save", map[string]any{"message": "a host per message"}, http.StatusCreated, nil)
	var v2 struct {
		Capabilities []capabilityView `json:"capabilities"`
		Ungrantable  []capabilityView `json:"ungrantable"`
	}
	f.do(http.MethodGet, "/api/integrations/writer/versions/2", nil, http.StatusOK, &v2)
	if len(v2.Capabilities) != 3 || len(v2.Ungrantable) != 1 {
		t.Errorf("version 2: capabilities %+v, ungrantable %+v", v2.Capabilities, v2.Ungrantable)
	}
	var problem struct {
		Code         string           `json:"code"`
		Detail       string           `json:"detail"`
		Capabilities []capabilityView `json:"capabilities"`
	}
	f.do(http.MethodPost, "/api/integrations/writer/deploy", map[string]any{"version": 2}, http.StatusUnprocessableEntity, &problem)
	if problem.Code != "ungrantable" || len(problem.Capabilities) != 1 || problem.Capabilities[0].Target != "${header.host}:443" ||
		!strings.Contains(problem.Detail, "${header.host}:443") {
		t.Errorf("deploy: %+v", problem)
	}
	if s := f.get("writer"); s.Version != 1 || s.State != "running" {
		t.Errorf("after the refused deploy: version %d, %s", s.Version, s.State)
	}

	// Created from such a document, it is created, and Play refuses it.
	f.do(http.MethodPost, "/api/integrations", map[string]any{"id": "dynamic", "name": "Dynamic", "source": string(dynamic)}, http.StatusCreated, nil)
	problem.Code, problem.Capabilities = "", nil
	f.do(http.MethodPost, "/api/integrations/dynamic/play", nil, http.StatusUnprocessableEntity, &problem)
	if problem.Code != "ungrantable" || len(problem.Capabilities) != 1 {
		t.Errorf("play: %+v", problem)
	}
	if s := f.get("dynamic"); s.DesiredState != "stopped" {
		t.Errorf("after the refused play: %s", s.DesiredState)
	}
	if pids := f.runtimes(); len(pids) != 1 {
		t.Errorf("runtime processes: %v, want the writer's only", pids)
	}
	ev.check()
	f.stop()
}
