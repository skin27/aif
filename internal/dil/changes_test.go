package dil

import (
	"reflect"
	"testing"
)

func ordersGraph(t *testing.T, edits ...Edit) *Graph {
	t.Helper()
	doc := mustDecode(t, ordersCanonical(t))
	if len(edits) > 0 {
		var err error
		if doc, err = Apply(doc, edits); err != nil {
			t.Fatal(err)
		}
	}
	g, err := Derive(doc, recordedCatalog(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestCompare(t *testing.T) {
	base := ordersGraph(t)
	empty := Changes{FlowsAdded: []string{}, FlowsRemoved: []string{}, FlowsChanged: []string{}, Steps: []StepChange{}}

	t.Run("same", func(t *testing.T) {
		if got := Compare(base, ordersGraph(t)); !reflect.DeepEqual(got, empty) {
			t.Errorf("changes = %+v", got)
		}
	})
	t.Run("one option", func(t *testing.T) {
		edited := ordersGraph(t, Edit{Op: OpSetOption, Flow: "intake", Step: "tick", Option: "period", Value: []byte("500")})
		want := empty
		want.FlowsChanged = []string{"intake"}
		want.Steps = []StepChange{{Flow: "intake", Step: "tick", Change: ChangeChanged, Options: []string{"period"}}}
		if got := Compare(base, edited); !reflect.DeepEqual(got, want) {
			t.Errorf("changes = %+v, want %+v", got, want)
		}
	})
	t.Run("options set and removed", func(t *testing.T) {
		edited := ordersGraph(t,
			Edit{Op: OpRemoveOption, Flow: "fulfil", Step: "done", Option: "showHeaders"},
			Edit{Op: OpSetOption, Flow: "fulfil", Step: "done", Option: "level", Value: StringLiteral("loud")},
			Edit{Op: OpSetOption, Flow: "price", Step: "in", Option: "flowId", Value: StringLiteral("price")},
		)
		got := Compare(base, edited)
		want := []StepChange{
			{Flow: "fulfil", Step: "done", Change: ChangeChanged, Options: []string{"level", "showHeaders"}},
			{Flow: "price", Step: "in", Change: ChangeChanged, Options: []string{"flowId"}},
		}
		if !reflect.DeepEqual(got.Steps, want) || !reflect.DeepEqual(got.FlowsChanged, []string{"fulfil", "price"}) {
			t.Errorf("changes = %+v", got)
		}
	})
	t.Run("flows and steps added and removed", func(t *testing.T) {
		b := ordersGraph(t)
		b.Flows = b.Flows[1:] // intake goes
		b.Flows = append(b.Flows, Flow{ID: "audit", Steps: []Step{{ID: "in"}}})
		fulfil := b.Flow("fulfil")
		fulfil.Steps = append(fulfil.Steps[:1], fulfil.Steps[2:]...) // ask-price goes
		fulfil.Steps[0].Links = []StepLink{{Target: "done", Kind: LinkNext}}
		fulfil.Steps = append(fulfil.Steps, Step{ID: "extra", Kind: KindSink, Options: Options{}})
		got := Compare(base, b)
		want := Changes{
			FlowsAdded:   []string{"audit"},
			FlowsRemoved: []string{"intake"},
			FlowsChanged: []string{"fulfil"},
			Steps: []StepChange{
				{Flow: "fulfil", Step: "next", Change: ChangeChanged, Other: true},
				{Flow: "fulfil", Step: "extra", Change: ChangeAdded},
				{Flow: "fulfil", Step: "ask-price", Change: ChangeRemoved},
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("changes = %+v\nwant %+v", got, want)
		}
	})
	t.Run("flow name and options", func(t *testing.T) {
		b := ordersGraph(t)
		b.Flows[1].Name = "Other"
		opts := Options{{Name: "concurrency", Value: []byte("2")}}
		b.Flows[2].Options = &opts
		got := Compare(base, b)
		if !reflect.DeepEqual(got.FlowsChanged, []string{"review", "fulfil"}) || len(got.Steps) != 0 {
			t.Errorf("changes = %+v", got)
		}
	})
}
