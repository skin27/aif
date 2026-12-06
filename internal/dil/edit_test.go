package dil

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// changedLines returns the lines of a that differ from b, for two texts of
// the same number of lines; ok is false when the counts differ.
func changedLines(a, b []byte) (lines []string, ok bool) {
	la, lb := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	if len(la) != len(lb) {
		return nil, false
	}
	for i := range la {
		if la[i] != lb[i] {
			lines = append(lines, lb[i])
		}
	}
	return lines, true
}

// TestEditChangesOneLine: an edit of one option changes exactly the line of
// that option in the canonical JSON, byte for byte; DIF's printer then
// changes one line of the text (see the test with a real workbench).
func TestEditChangesOneLine(t *testing.T) {
	canonical := ordersCanonical(t)
	doc := mustDecode(t, canonical)
	tests := []struct {
		name string
		edit Edit
		line string
	}{
		{"number", Edit{Op: OpSetOption, Flow: "intake", Step: "tick", Option: "period", Value: []byte("500")}, `                        "period": 500`},
		{"string", Edit{Op: OpSetOption, Flow: "review", Step: "approve", Option: "value", Value: StringLiteral("no <&> way")}, `                        "value": "no <&> way"`},
		{"boolean", Edit{Op: OpSetOption, Flow: "fulfil", Step: "done", Option: "showHeaders", Value: []byte("true")}, `                        "showHeaders": true`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			edited, err := Apply(doc, []Edit{tt.edit})
			if err != nil {
				t.Fatal(err)
			}
			lines, ok := changedLines(canonical, Encode(edited))
			if !ok || len(lines) != 1 || lines[0] != tt.line {
				t.Errorf("changed lines = %q (same count: %v), want [%q]", lines, ok, tt.line)
			}
		})
	}
	if !bytes.Equal(Encode(doc), canonical) {
		t.Error("Apply changed the document it was given")
	}
}

func TestEditAddsAndRemovesOptions(t *testing.T) {
	doc := mustDecode(t, ordersCanonical(t))
	// A new option goes last; a step without options gets them after uri.
	edited, err := Apply(doc, []Edit{
		{Op: OpSetOption, Flow: "intake", Step: "tick", Option: "delay", Value: []byte("10")},
		{Op: OpSetOption, Flow: "review", Step: "next", Option: "size", Value: []byte("5")},
	})
	if err != nil {
		t.Fatal(err)
	}
	g, err := Derive(edited, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := optionNames(g.Flow("intake").Step("tick").Options); got != "period,delay" {
		t.Errorf("options of tick = %s", got)
	}
	next := stepNodeOf(t, edited, "review", "next")
	if keys := memberKeys(next); keys != "id,type,uri,options,links" {
		t.Errorf("keys of next = %s", keys)
	}

	// Removing the only option removes the options object; removing one
	// that is not there changes nothing.
	removed, err := Apply(edited, []Edit{
		{Op: OpRemoveOption, Flow: "review", Step: "next", Option: "size"},
		{Op: OpRemoveOption, Flow: "intake", Step: "tick", Option: "nosuch"},
		{Op: OpRemoveOption, Flow: "intake", Step: "tick", Option: "delay"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(Encode(removed), Encode(doc)) {
		t.Errorf("set then removed is not the original:\n%s", Encode(removed))
	}
}

func TestEditAllOrNone(t *testing.T) {
	doc := mustDecode(t, ordersCanonical(t))
	before := Encode(doc)
	tests := map[string]Edit{
		"no flow":   {Op: OpSetOption, Flow: "nosuch", Step: "tick", Option: "period", Value: []byte("1")},
		"no step":   {Op: OpSetOption, Flow: "intake", Step: "nosuch", Option: "period", Value: []byte("1")},
		"no remove": {Op: OpRemoveOption, Flow: "intake", Step: "nosuch", Option: "period"},
	}
	for name, bad := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Apply(doc, []Edit{
				{Op: OpSetOption, Flow: "intake", Step: "tick", Option: "period", Value: []byte("2")},
				bad,
			})
			if !errors.Is(err, ErrTarget) {
				t.Errorf("err = %v, want ErrTarget", err)
			}
		})
	}
	if _, err := Apply(doc, []Edit{{Op: "rename", Flow: "intake", Step: "tick"}}); err == nil {
		t.Error("an unknown operation was applied")
	}
	if _, err := Apply(doc, []Edit{{Op: OpSetOption, Flow: "intake", Step: "tick", Option: "period", Value: []byte("{")}}); err == nil {
		t.Error("a value that is not JSON was applied")
	}
	if !bytes.Equal(Encode(doc), before) {
		t.Error("a failed Apply changed the document")
	}
}

func optionNames(o Options) string {
	names := make([]string, len(o))
	for i, opt := range o {
		names[i] = opt.Name
	}
	return strings.Join(names, ",")
}

func memberKeys(n *Node) string {
	keys := make([]string, len(n.Members))
	for i, m := range n.Members {
		keys[i] = m.Key
	}
	return strings.Join(keys, ",")
}

func stepNodeOf(t *testing.T, doc *Node, flow, step string) *Node {
	t.Helper()
	flows, err := flowNodes(doc)
	if err != nil {
		t.Fatal(err)
	}
	s, err := findStep(flows, flow, step)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
