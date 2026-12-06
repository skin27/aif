package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
)

// problemOf checks that an answer is a Problem of the status and returns
// it. Its title and keys are the caller's to check.
func problemOf(t *testing.T, rec *httptest.ResponseRecorder, status int) map[string]any {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q", ct)
	}
	wantNoStore(t, rec)
	m := decodeObject(t, rec)
	if m["status"] != float64(status) || m["title"] == "" {
		t.Errorf("problem = %v", m)
	}
	return m
}

// newDesignHandler returns a handler whose Design is fd.
func newDesignHandler(t *testing.T, fd *fakeDesign) http.Handler {
	t.Helper()
	ff := newFakeFleet(ordersDetail())
	fd.fleet = ff
	return newTestHandler(t, ff, func(c *Config) { c.Design = fd })
}

func TestDesignRoutesRefuseBadRequests(t *testing.T) {
	big := strings.Repeat("x", maxSourceBytes+1)
	tests := []struct {
		name, method, path, body string
		status                   int
	}{
		{"draft without source", http.MethodPut, "/api/integrations/orders/draft", `{}`, http.StatusBadRequest},
		{"draft with empty source", http.MethodPut, "/api/integrations/orders/draft", `{"source":""}`, http.StatusBadRequest},
		{"draft source too large", http.MethodPut, "/api/integrations/orders/draft", `{"source":"` + big + `"}`, http.StatusRequestEntityTooLarge},
		{"draft base 0", http.MethodPut, "/api/integrations/orders/draft", `{"source":"x","baseVersion":0}`, http.StatusBadRequest},
		{"draft unknown field", http.MethodPut, "/api/integrations/orders/draft", `{"source":"x","Source":"y"}`, http.StatusBadRequest},
		{"edits missing", http.MethodPost, "/api/integrations/orders/draft/edits", `{}`, http.StatusBadRequest},
		{"edits empty", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[]}`, http.StatusBadRequest},
		{"edits too many", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[` + strings.TrimSuffix(strings.Repeat(`{"op":"removeOption","flow":"f","step":"s","option":"o"},`, 101), ",") + `]}`, http.StatusBadRequest},
		{"edit unknown op", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[{"op":"rename","flow":"f","step":"s","option":"o"}]}`, http.StatusBadRequest},
		{"edit without op", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[{"flow":"f","step":"s","option":"o"}]}`, http.StatusBadRequest},
		{"edit without value", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[{"op":"setOption","flow":"f","step":"s","option":"o"}]}`, http.StatusBadRequest},
		{"edit with a list value", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[{"op":"setOption","flow":"f","step":"s","option":"o","value":[1]}]}`, http.StatusBadRequest},
		{"edit with a null value", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[{"op":"setOption","flow":"f","step":"s","option":"o","value":null}]}`, http.StatusBadRequest},
		{"remove with a value", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[{"op":"removeOption","flow":"f","step":"s","option":"o","value":1}]}`, http.StatusBadRequest},
		{"edit with an empty step", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[{"op":"removeOption","flow":"f","step":"","option":"o"}]}`, http.StatusBadRequest},
		{"edit key in another case", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[{"op":"removeOption","Flow":"f","step":"s","option":"o"}]}`, http.StatusBadRequest},
		{"edit not an object", http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[3]}`, http.StatusBadRequest},
		{"edits base 0", http.MethodPost, "/api/integrations/orders/draft/edits", `{"baseVersion":0,"edits":[{"op":"removeOption","flow":"f","step":"s","option":"o"}]}`, http.StatusBadRequest},
		{"save without a body", http.MethodPost, "/api/integrations/orders/draft/save", ``, http.StatusBadRequest},
		{"save with a long message", http.MethodPost, "/api/integrations/orders/draft/save", `{"message":"` + strings.Repeat("é", 501) + `"}`, http.StatusBadRequest},
		{"deploy without version", http.MethodPost, "/api/integrations/orders/deploy", `{}`, http.StatusBadRequest},
		{"deploy version 0", http.MethodPost, "/api/integrations/orders/deploy", `{"version":0}`, http.StatusBadRequest},
		{"deploy version a string", http.MethodPost, "/api/integrations/orders/deploy", `{"version":"2"}`, http.StatusBadRequest},
		{"diff without from", http.MethodGet, "/api/integrations/orders/diff?to=1", ``, http.StatusBadRequest},
		{"diff from 0", http.MethodGet, "/api/integrations/orders/diff?from=0&to=1", ``, http.StatusBadRequest},
		{"diff twice", http.MethodGet, "/api/integrations/orders/diff?from=1&from=2&to=1", ``, http.StatusBadRequest},
		{"diff of a word", http.MethodGet, "/api/integrations/orders/diff?from=latest&to=1", ``, http.StatusBadRequest},
		{"note without target", http.MethodPut, "/api/integrations/orders/notes", `{"markdown":"x"}`, http.StatusBadRequest},
		{"note step without flow", http.MethodPut, "/api/integrations/orders/notes", `{"target":{"step":"s"},"markdown":"x"}`, http.StatusBadRequest},
		{"note empty flow", http.MethodPut, "/api/integrations/orders/notes", `{"target":{"flow":""},"markdown":"x"}`, http.StatusBadRequest},
		{"note target key", http.MethodPut, "/api/integrations/orders/notes", `{"target":{"Flow":"f"},"markdown":"x"}`, http.StatusBadRequest},
		{"note empty", http.MethodPut, "/api/integrations/orders/notes", `{"target":{},"markdown":""}`, http.StatusBadRequest},
		{"note too long", http.MethodPut, "/api/integrations/orders/notes", `{"target":{},"markdown":"` + strings.Repeat("é", design.MaxNoteRunes+1) + `"}`, http.StatusBadRequest},
		{"delete note step without flow", http.MethodDelete, "/api/integrations/orders/notes?step=s", ``, http.StatusBadRequest},
		{"delete note flow twice", http.MethodDelete, "/api/integrations/orders/notes?flow=a&flow=b", ``, http.StatusBadRequest},
		{"stats of an empty flow", http.MethodGet, "/api/integrations/orders/stats?flow=", ``, http.StatusBadRequest},
		{"version not a number", http.MethodGet, "/api/integrations/orders/versions/two", ``, http.StatusNotFound},
		{"version 0", http.MethodGet, "/api/integrations/orders/versions/0", ``, http.StatusNotFound},
		{"version 01", http.MethodGet, "/api/integrations/orders/versions/01", ``, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fd := &fakeDesign{}
			h := newDesignHandler(t, fd)
			wantProblem(t, do(t, h, tt.method, tt.path, tt.body), tt.status)
			if calls := fd.called(); len(calls) != 0 {
				t.Errorf("design was asked: %v", calls)
			}
		})
	}
}

func TestEditsAreReadAsWritten(t *testing.T) {
	fd := &fakeDesign{}
	h := newDesignHandler(t, fd)
	body := `{"baseVersion":2,"edits":[
		{"op":"setOption","flow":"intake","step":"tick","option":"period","value":500},
		{"op":"setOption","flow":"intake","step":"tick","option":"name","value":"a < b"},
		{"op":"setOption","flow":"intake","step":"tick","option":"on","value":true},
		{"op":"setOption","flow":"intake","step":"tick","option":"rate","value":-1.5e3},
		{"op":"removeOption","flow":"intake","step":"tick","option":"old"}]}`
	wantJSON(t, do(t, h, http.MethodPost, "/api/integrations/orders/draft/edits", body), http.StatusOK)
	want := []dil.Edit{
		{Op: dil.OpSetOption, Flow: "intake", Step: "tick", Option: "period", Value: json.RawMessage("500")},
		{Op: dil.OpSetOption, Flow: "intake", Step: "tick", Option: "name", Value: json.RawMessage(`"a < b"`)},
		{Op: dil.OpSetOption, Flow: "intake", Step: "tick", Option: "on", Value: json.RawMessage("true")},
		{Op: dil.OpSetOption, Flow: "intake", Step: "tick", Option: "rate", Value: json.RawMessage("-1.5e3")},
		{Op: dil.OpRemoveOption, Flow: "intake", Step: "tick", Option: "old"},
	}
	if !reflect.DeepEqual(fd.edits, want) || fd.base == nil || *fd.base != 2 {
		t.Errorf("edits = %+v, base %v", fd.edits, fd.base)
	}
}

func TestDesignErrorsAreAnswered(t *testing.T) {
	invalid := &design.InvalidError{Validation: design.Validation{Diagnostics: []design.Diagnostic{
		{Severity: "error", Code: "unknown-option", Message: "log: unknown option level", Flow: "fulfil", Step: "done", Option: "level", Line: 29, Col: 28, Length: 5},
		{Severity: "warning", Code: "w", Message: "no place"},
	}}}
	tests := []struct {
		name   string
		err    error
		status int
		title  string
		check  func(t *testing.T, m map[string]any)
	}{
		{"not found", fmt.Errorf("x: %w", &design.NotFoundError{What: "integration orders has no draft"}), http.StatusNotFound, "Not Found",
			func(t *testing.T, m map[string]any) {
				if m["detail"] != "integration orders has no draft" {
					t.Errorf("detail = %v", m["detail"])
				}
			}},
		{"invalid", invalid, http.StatusUnprocessableEntity, "Unprocessable Entity",
			func(t *testing.T, m map[string]any) {
				diags, _ := m["diagnostics"].([]any)
				if len(diags) != 2 {
					t.Fatalf("diagnostics = %v", m["diagnostics"])
				}
				d := diags[0].(map[string]any)
				wantKeys(t, "diagnostic", d, "severity", "code", "message", "flow", "step", "option", "line", "col", "length")
				wantKeys(t, "diagnostic without place", diags[1].(map[string]any), "severity", "code", "message")
			}},
		{"refused", &design.RefusedError{Op: "an edit names what the draft does not have", Detail: "flow intake has no step x"}, http.StatusUnprocessableEntity, "Unprocessable Entity",
			func(t *testing.T, m map[string]any) {
				if !strings.Contains(m["detail"].(string), "no step x") {
					t.Errorf("detail = %v", m["detail"])
				}
				if _, ok := m["diagnostics"]; ok {
					t.Error("a refused edit has diagnostics")
				}
			}},
		{"no draft", &design.NotFoundError{What: "integration orders has no draft", Code: design.CodeNoDraft}, http.StatusNotFound, "Not Found", nil},
		{"stale", &design.ConflictError{Title: design.TitleStale, Code: design.CodeStale, Detail: "d"}, http.StatusConflict, design.TitleStale, nil},
		{"unchanged", &design.ConflictError{Title: design.TitleUnchanged, Code: design.CodeNoChange, Detail: "d"}, http.StatusConflict, design.TitleUnchanged, nil},
		{"unparsed", &design.ConflictError{Title: design.TitleUnparsed, Detail: "d"}, http.StatusConflict, design.TitleUnparsed, nil},
		{"unavailable", fmt.Errorf("validate: %w", design.ErrUnavailable), http.StatusServiceUnavailable, "Service Unavailable", nil},
		{"timeout", fmt.Errorf("validate: %w", design.ErrTimeout), http.StatusServiceUnavailable, "Service Unavailable",
			func(t *testing.T, m map[string]any) {
				if !strings.Contains(m["detail"].(string), "took too long") {
					t.Errorf("detail = %v", m["detail"])
				}
			}},
		{"too large", fmt.Errorf("convert: %w", design.ErrTooLarge), http.StatusRequestEntityTooLarge, "Request Entity Too Large", nil},
		{"internal", errors.New("disk on fire at /secret/path"), http.StatusInternalServerError, "Internal Server Error",
			func(t *testing.T, m map[string]any) {
				if strings.Contains(fmt.Sprint(m), "secret") {
					t.Errorf("the problem leaks the error: %v", m)
				}
			}},
	}
	routes := []struct{ method, path, body string }{
		{http.MethodGet, "/api/integrations/orders/versions", ""},
		{http.MethodGet, "/api/integrations/orders/versions/1", ""},
		{http.MethodGet, "/api/integrations/orders/draft", ""},
		{http.MethodPut, "/api/integrations/orders/draft", `{"source":"x"}`},
		{http.MethodDelete, "/api/integrations/orders/draft", ""},
		{http.MethodPost, "/api/integrations/orders/draft/edits", `{"edits":[{"op":"removeOption","flow":"f","step":"s","option":"o"}]}`},
		{http.MethodPost, "/api/integrations/orders/draft/save", `{}`},
		{http.MethodPost, "/api/integrations/orders/deploy", `{"version":2}`},
		{http.MethodGet, "/api/integrations/orders/diff?from=1&to=draft", ""},
		{http.MethodGet, "/api/integrations/orders/notes", ""},
		{http.MethodPut, "/api/integrations/orders/notes", `{"target":{"flow":"f","step":"s"},"markdown":"x"}`},
		{http.MethodDelete, "/api/integrations/orders/notes?flow=f&step=s", ""},
		{http.MethodGet, "/api/catalog", ""},
		{http.MethodGet, "/api/catalog/setbody", ""},
		{http.MethodPost, "/api/integrations", `{"name":"New","source":"x"}`},
	}
	codes := map[string]string{
		"no draft": "no-draft", "invalid": "invalid-document", "stale": "stale-base", "unchanged": "no-change",
		"unavailable": "workbench-unavailable", "timeout": "workbench-timeout",
	}
	for _, tt := range tests {
		for _, route := range routes {
			t.Run(tt.name+" "+route.method+" "+route.path, func(t *testing.T) {
				fd := &fakeDesign{err: tt.err}
				h := newDesignHandler(t, fd)
				rec := do(t, h, route.method, route.path, route.body)
				m := problemOf(t, rec, tt.status)
				if m["title"] != tt.title {
					t.Errorf("title = %v, want %s", m["title"], tt.title)
				}
				if code, _ := m["code"].(string); code != codes[tt.name] {
					t.Errorf("code = %q, want %q", code, codes[tt.name])
				}
				if tt.check != nil {
					tt.check(t, m)
				}
			})
		}
	}
}

func TestDesignRoutesAnswer(t *testing.T) {
	fd := &fakeDesign{}
	h := newDesignHandler(t, fd)
	if rec := do(t, h, http.MethodDelete, "/api/integrations/orders/draft", ""); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("discard: %d %q", rec.Code, rec.Body.String())
	}
	if rec := do(t, h, http.MethodDelete, "/api/integrations/orders/notes?flow=intake", ""); rec.Code != http.StatusNoContent {
		t.Errorf("delete note: %d", rec.Code)
	}
	rec := do(t, h, http.MethodPost, "/api/integrations/orders/draft/save", `{"message":"faster"}`)
	wantJSON(t, rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); loc != "/api/integrations/orders/versions/2" {
		t.Errorf("Location = %q", loc)
	}
	wantJSON(t, do(t, h, http.MethodPost, "/api/integrations/orders/deploy", `{"version":2}`), http.StatusAccepted)
	m := wantJSON(t, do(t, h, http.MethodPut, "/api/integrations/orders/notes", `{"target":{"flow":"intake"},"markdown":"hi"}`), http.StatusOK)
	wantKeys(t, "note", m, "target", "markdown", "author", "by", "updatedAt")
	wantKeys(t, "note target", m["target"].(map[string]any), "flow")
	m = wantJSON(t, do(t, h, http.MethodGet, "/api/integrations/orders/diff?from=draft&to=12", ""), http.StatusOK)
	if m["from"] != "draft" || m["to"] != "12" {
		t.Errorf("diff = %v", m)
	}
	wantJSON(t, do(t, h, http.MethodGet, "/api/integrations/orders/stats?flow=intake", ""), http.StatusOK)
	if got := fd.fleet.stats; len(got) != 1 || got[0].flow != "intake" {
		t.Errorf("stats calls = %v", got)
	}
	for _, path := range []string{"/api/integrations/orders/draft/edits", "/api/integrations/orders/draft/save", "/api/integrations/orders/deploy"} {
		rec := do(t, h, http.MethodGet, path, "")
		wantProblem(t, rec, http.StatusMethodNotAllowed)
		if rec.Header().Get("Allow") != "POST" {
			t.Errorf("%s: Allow = %q", path, rec.Header().Get("Allow"))
		}
	}
	if allow := do(t, h, http.MethodPost, "/api/integrations/orders/draft", "").Header().Get("Allow"); allow != "DELETE, GET, PUT" {
		t.Errorf("draft Allow = %q", allow)
	}
}
