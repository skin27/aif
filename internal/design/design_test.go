package design

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/workbench"
)

func sameJSON(t *testing.T, got any, want []byte) bool {
	t.Helper()
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var g, w any
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(g, w)
}

func TestCreateDerivesVersionOne(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	ctx := context.Background()
	v, err := r.s.Version(ctx, "orders", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !sameJSON(t, v.Graph, []byte(readFile(t, fixtures, "factory-graph-orders.json"))) {
		raw, _ := json.Marshal(v.Graph)
		t.Errorf("graph of version 1 is not the golden graph:\n%s", raw)
	}
	if v.Source != r.orders() || v.Canonical != r.canonicalText() || v.FlowCount != 4 || !v.Deployed || v.Author != "human" {
		t.Errorf("version 1 = %+v", v)
	}
	if entry := r.fleet.entries["orders/1"]; !reflect.DeepEqual(entry, []string{"intake"}) {
		t.Errorf("entry flows given to the fleet = %v", entry)
	}
	list, err := r.s.Versions(ctx, "orders")
	if err != nil || len(list) != 1 || list[0].Number != 1 || list[0].FlowCount != 4 || !list[0].Deployed || len(list[0].SHA256) != 64 {
		t.Errorf("versions = %+v, %v", list, err)
	}
	if _, err := r.s.Version(ctx, "orders", 2); !errors.Is(err, ErrNotFound) {
		t.Errorf("version 2 = %v", err)
	}
	if _, err := r.s.Versions(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("versions of unknown = %v", err)
	}
	if _, err := r.s.Create(ctx, NewIntegration{ID: "orders", Name: "again", Source: r.orders()}); !errors.Is(err, fleet.ErrExists) {
		t.Errorf("create again = %v", err)
	}
}

func TestCreateRefusesInvalidDocuments(t *testing.T) {
	r := newRig(t)
	_, err := r.s.Create(context.Background(), NewIntegration{ID: "bad", Name: "Bad", Source: readFile(t, fixtures, "orders-bad-options.dil")})
	var invalid *InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %v, want InvalidError", err)
	}
	want := readFile(t, fixtures, "factory-validation-orders-bad-options.json")
	invalid.Validation.CheckedAt = invalid.Validation.CheckedAt.UTC()
	var w Validation
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	invalid.Validation.CheckedAt = w.CheckedAt
	if !reflect.DeepEqual(invalid.Validation, w) {
		t.Errorf("validation = %+v\nwant %+v", invalid.Validation, w)
	}
	if _, err := r.fleet.Get("bad"); err == nil {
		t.Error("an invalid document was created")
	}

	r.fake.Fail(http.StatusServiceUnavailable)
	if _, err := r.s.Create(context.Background(), NewIntegration{ID: "x", Name: "X", Source: r.orders()}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("without a workbench: %v", err)
	}
}

var timeZero = time.Time{}

func TestValidationOf(t *testing.T) {
	many := make([]workbench.Diagnostic, 250)
	for i := range many {
		many[i] = workbench.Diagnostic{Severity: "error", Code: "x", Message: "m"}
	}
	tests := []struct {
		name   string
		in     workbench.Validation
		parsed bool
		valid  bool
		error  string
		diags  int
	}{
		{"valid", workbench.Validation{Valid: true}, true, true, "", 0},
		{"no diagnostic says why", workbench.Validation{Valid: false, Error: "inline.dil: no flow\nat all"}, true, false, "inline.dil: no flow at all", 0},
		{"a diagnostic says why", workbench.Validation{Valid: false, Error: "x", Diagnostics: []workbench.Diagnostic{{Severity: "error"}}}, true, false, "", 1},
		{"a warning only", workbench.Validation{Valid: true, Diagnostics: []workbench.Diagnostic{{Severity: "warning"}}}, true, true, "", 1},
		{"valid yet an error", workbench.Validation{Valid: true, Diagnostics: []workbench.Diagnostic{{Severity: "error"}}}, true, false, "", 1},
		{"does not parse", workbench.Validation{Valid: true}, false, false, "the document does not parse", 0},
		{"too many", workbench.Validation{Valid: false, Diagnostics: many}, true, false, "", MaxDiagnostics},
	}
	for _, tt := range tests {
		v := validationOf(tt.in, tt.parsed, timeZero)
		if v.Valid != tt.valid || v.Error != tt.error || len(v.Diagnostics) != tt.diags {
			t.Errorf("%s: %+v", tt.name, v)
		}
	}
}

func TestEditSaveDeploy(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	ctx := context.Background()
	edited := r.teach(periodEdit, periodOld, periodNew, nil)

	d, err := r.s.EditDraft(ctx, "orders", nil, periodEdit)
	if err != nil {
		t.Fatal(err)
	}
	wantChanges := &dil.Changes{
		FlowsAdded: []string{}, FlowsRemoved: []string{}, FlowsChanged: []string{"intake"},
		Steps: []dil.StepChange{{Flow: "intake", Step: "tick", Change: dil.ChangeChanged, Options: []string{"period"}}},
	}
	if d.BaseVersion != 1 || d.Source != edited || !d.Validation.Valid || d.Graph == nil || !reflect.DeepEqual(d.Changes, wantChanges) {
		t.Errorf("draft = %+v, changes %+v", d, d.Changes)
	}
	if got := d.Graph.Flow("intake").Step("tick").Options.Get("period"); string(got) != "500" {
		t.Errorf("period in the graph = %s", got)
	}
	if !r.fleet.details["orders"].HasDraft {
		t.Error("the fleet does not know of the draft")
	}

	diff, err := r.s.Diff(ctx, "orders", "1", "draft")
	if err != nil {
		t.Fatal(err)
	}
	if diff.Added != 1 || diff.Removed != 1 || !reflect.DeepEqual(diff.Changes, wantChanges) {
		t.Errorf("diff: added %d removed %d changes %+v", diff.Added, diff.Removed, diff.Changes)
	}

	v, err := r.s.SaveDraft(ctx, "orders", "faster")
	if err != nil {
		t.Fatal(err)
	}
	if v.Number != 2 || v.Message != "faster" || v.Deployed || v.Source != edited || v.Canonical != edited || v.Graph == nil {
		t.Errorf("version 2 = %+v", v)
	}
	if det := r.fleet.details["orders"]; det.LatestVersion != 2 || det.HasDraft {
		t.Errorf("fleet after save = %+v", det.Summary)
	}
	if _, err := r.s.Draft(ctx, "orders"); !errors.Is(err, ErrNotFound) {
		t.Errorf("draft after save = %v", err)
	}
	var conflict *ConflictError
	if _, err := r.s.SaveDraft(ctx, "orders", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("save without a draft = %v", err)
	}

	s, err := r.s.Deploy(ctx, "orders", 2)
	if err != nil || s.Version != 2 || !reflect.DeepEqual(r.fleet.deployed, []int{2}) {
		t.Errorf("deploy = %+v, %v (deployed %v)", s, err, r.fleet.deployed)
	}
	if _, err := r.s.Deploy(ctx, "orders", 2); err != nil || len(r.fleet.deployed) != 1 {
		t.Errorf("deploying the deployed version did something: %v %v", err, r.fleet.deployed)
	}
	if _, err := r.s.Deploy(ctx, "orders", 9); !errors.Is(err, ErrNotFound) {
		t.Errorf("deploy of an unknown version = %v", err)
	}

	// A draft based on version 1 is stale now; one that reads as version
	// 2 does is unchanged.
	one := 1
	if _, err := r.s.PutDraft(ctx, "orders", r.orders(), &one); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.SaveDraft(ctx, "orders", ""); !errors.As(err, &conflict) || conflict.Title != TitleStale {
		t.Errorf("save of a stale draft = %v", err)
	}
	if err := r.s.DiscardDraft(ctx, "orders"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.PutDraft(ctx, "orders", edited, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.SaveDraft(ctx, "orders", ""); !errors.As(err, &conflict) || conflict.Title != TitleUnchanged {
		t.Errorf("save of an unchanged draft = %v", err)
	}
}

func TestInvalidEditIsKeptButNotSaved(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	ctx := context.Background()
	edit := []dil.Edit{{Op: dil.OpSetOption, Flow: "fulfil", Step: "done", Option: "level", Value: dil.StringLiteral("loud")}}
	r.teach(edit, `log(showBody: true, showHeaders: false) as done`, `log(showBody: true, showHeaders: false, level: "loud") as done`,
		[]workbench.Diagnostic{{Flow: "fulfil", Step: "done", Severity: "error", Code: "unknown-option", Message: "log: unknown option level", Line: 24, Col: 50, Length: 5, Option: "level"}})
	d, err := r.s.EditDraft(ctx, "orders", nil, edit)
	if err != nil {
		t.Fatal(err)
	}
	if d.Validation.Valid || len(d.Validation.Diagnostics) != 1 || d.Validation.Diagnostics[0].Step != "done" || d.Graph == nil {
		t.Fatalf("draft = %+v", d)
	}
	// The links of an invalid draft are derived from it: the same four.
	if len(d.Graph.Links) != 4 {
		t.Errorf("links of the invalid draft = %+v", d.Graph.Links)
	}
	var invalid *InvalidError
	if _, err := r.s.SaveDraft(ctx, "orders", ""); !errors.As(err, &invalid) || len(invalid.Validation.Diagnostics) != 1 {
		t.Errorf("save of an invalid draft = %v", err)
	}
	if _, err := r.s.Draft(ctx, "orders"); err != nil {
		t.Errorf("the invalid draft is gone: %v", err)
	}
}

func TestEditRefusals(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	ctx := context.Background()
	var refused *RefusedError
	_, err := r.s.EditDraft(ctx, "orders", nil, []dil.Edit{{Op: dil.OpSetOption, Flow: "intake", Step: "nosuch", Option: "x", Value: []byte("1")}})
	if !errors.As(err, &refused) || refused.Detail == "" {
		t.Errorf("edit of an unknown step = %v", err)
	}
	if _, err := r.s.Draft(ctx, "orders"); !errors.Is(err, ErrNotFound) {
		t.Error("a refused edit made a draft")
	}
	two := 2
	if _, err := r.s.EditDraft(ctx, "orders", &two, periodEdit); !errors.Is(err, ErrNotFound) {
		t.Errorf("edit based on an unknown version = %v", err)
	}
	if _, err := r.s.EditDraft(ctx, "nope", nil, periodEdit); !errors.Is(err, ErrNotFound) {
		t.Errorf("edit of an unknown integration = %v", err)
	}

	// A draft that does not parse has nothing to edit.
	garbage := "flow broken { timer:t as a -> {"
	var syntax any
	if err := json.Unmarshal(r.recorded("validate-orders-syntax-error.json"), &syntax); err != nil {
		t.Fatal(err)
	}
	r.fake.Answer("dif_validate", garbage, "", syntax)
	d, err := r.s.PutDraft(ctx, "orders", garbage, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Validation.Valid || d.Graph != nil || d.Changes != nil || d.Source != garbage {
		t.Errorf("unparsed draft = %+v", d)
	}
	var conflict *ConflictError
	if _, err := r.s.EditDraft(ctx, "orders", nil, periodEdit); !errors.As(err, &conflict) || conflict.Title != TitleUnparsed {
		t.Errorf("edit of an unparsed draft = %v", err)
	}
	diff, err := r.s.Diff(ctx, "orders", "1", "draft")
	if err != nil || diff.Changes != nil || diff.Added != 1 {
		t.Errorf("diff with an unparsed draft = %+v, %v", diff, err)
	}
}

func TestDraftsSurviveARestart(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	ctx := context.Background()
	r.teach(periodEdit, periodOld, periodNew, nil)
	before, err := r.s.EditDraft(ctx, "orders", nil, periodEdit)
	if err != nil {
		t.Fatal(err)
	}
	r.reopen()
	after, err := r.s.Draft(ctx, "orders")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("draft changed across a restart:\n%+v\n%+v", before, after)
	}
}

func TestDiffRevisions(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	ctx := context.Background()
	d, err := r.s.Diff(ctx, "orders", "1", "1")
	if err != nil || d.Added != 0 || d.Removed != 0 || len(d.Lines) != 30 || d.Changes == nil || len(d.Changes.Steps) != 0 {
		t.Errorf("diff of a version with itself = %+v, %v", d, err)
	}
	for _, rev := range []string{"draft", "2", "0", "x"} {
		if _, err := r.s.Diff(ctx, "orders", rev, "1"); !errors.Is(err, ErrNotFound) {
			t.Errorf("diff from %s = %v", rev, err)
		}
	}
}

func TestLazyDerivationOfSlice1Versions(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	in := store.Integration{ID: "old", Name: "Old", Desired: store.DesiredRunning, Replicas: 1, Version: 1}
	if err := r.db.CreateIntegration(ctx, in, store.NewVersion{Source: r.orders()}); err != nil {
		t.Fatal(err)
	}
	r.fleet.details["old"] = fleet.Detail{Summary: fleet.Summary{ID: "old", Version: 1, LatestVersion: 1}}

	if err := r.s.Prime(ctx); err != nil {
		t.Fatal(err)
	}
	if entry := r.fleet.entries["old/1"]; !reflect.DeepEqual(entry, []string{"intake"}) {
		t.Errorf("entry flows after prime = %v", entry)
	}
	calls := len(r.fake.Calls())
	v, err := r.s.Version(ctx, "old", 1)
	if err != nil || v.Canonical != r.canonicalText() || len(v.Graph.Flows) != 4 {
		t.Errorf("version = %+v, %v", v, err)
	}
	if len(r.fake.Calls()) != calls {
		t.Error("a derived version was derived again")
	}
}

func TestDeployRefusesAnInvalidVersion(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	ctx := context.Background()
	if _, err := r.db.AddVersion(ctx, "orders", 1, store.NewVersion{Source: readFile(t, fixtures, "orders-bad-options.dil")}); err != nil {
		t.Fatal(err)
	}
	var invalid *InvalidError
	if _, err := r.s.Deploy(ctx, "orders", 2); !errors.As(err, &invalid) || len(invalid.Validation.Diagnostics) != 2 {
		t.Errorf("deploy of an invalid version = %v", err)
	}
	if len(r.fleet.deployed) != 0 {
		t.Error("an invalid version was deployed")
	}
	r.fake.Fail(http.StatusServiceUnavailable)
	if _, err := r.s.Deploy(ctx, "orders", 2); !errors.Is(err, ErrUnavailable) {
		t.Errorf("deploy without a workbench = %v", err)
	}
}

func TestNotes(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	ctx := context.Background()
	n, err := r.s.PutNote(ctx, "orders", "intake", "tick", "every **second**")
	if err != nil || n.Author != "human" || n.UpdatedAt.IsZero() {
		t.Fatalf("put = %+v, %v", n, err)
	}
	if _, err := r.s.PutNote(ctx, "orders", "", "", "the integration"); err != nil {
		t.Fatal(err)
	}
	notes, err := r.s.Notes(ctx, "orders")
	if err != nil || len(notes) != 2 || notes[0].Flow != "" || notes[1].Markdown != "every **second**" {
		t.Errorf("notes = %+v, %v", notes, err)
	}
	if err := r.s.DeleteNote(ctx, "orders", "intake", "tick"); err != nil {
		t.Fatal(err)
	}
	if notes, _ = r.s.Notes(ctx, "orders"); len(notes) != 1 {
		t.Errorf("after delete = %+v", notes)
	}
	if _, err := r.s.PutNote(ctx, "orders", "", "tick", "x"); err == nil {
		t.Error("a step without its flow was taken")
	}
	if _, err := r.s.Notes(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("notes of unknown = %v", err)
	}
}

func TestCatalog(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	list, err := r.s.Catalog(ctx)
	if err != nil || len(list) != 139 {
		t.Fatalf("catalog = %d, %v", len(list), err)
	}
	for i := 1; i < len(list); i++ {
		a, b := list[i-1], list[i]
		if a.Name > b.Name || (a.Name == b.Name && a.Kind >= b.Kind) {
			t.Errorf("not sorted at %d: %s/%s, %s/%s", i, a.Name, a.Kind, b.Name, b.Kind)
		}
	}
	entry, err := r.s.CatalogEntry(ctx, "queue")
	if err != nil || entry.Name != "queue" || len(entry.Steps) != 2 {
		t.Errorf("queue = %+v, %v", entry, err)
	}
	if _, err := r.s.CatalogEntry(ctx, "nosuch"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown step = %v", err)
	}
}

func TestOneChangeAtATime(t *testing.T) {
	r := newRig(t)
	r.createOrders()
	unlock, err := r.s.lock(context.Background(), "orders")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.s.PutDraft(ctx, "orders", r.orders(), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("a second change did not wait: %v", err)
	}
	unlock()
	if _, err := r.s.PutDraft(context.Background(), "orders", r.orders(), nil); err != nil {
		t.Errorf("after the first change: %v", err)
	}
}
