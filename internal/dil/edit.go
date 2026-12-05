package dil

import (
	"encoding/json"
	"errors"
	"fmt"
)

// The operations of an Edit.
const (
	OpSetOption    = "setOption"
	OpRemoveOption = "removeOption"
)

// Edit is one change of an option of a step.
type Edit struct {
	Op     string
	Flow   string
	Step   string
	Option string
	// Value is the JSON literal of the new value of a setOption, written as
	// DIF writes it (see StringLiteral for a string).
	Value json.RawMessage
}

// ErrTarget is wrapped by the error of an edit that names a flow or step
// the document does not have.
var ErrTarget = errors.New("no such target")

// Apply applies edits to a canonical document, in order, and returns the
// result. All apply or none: doc itself is never changed. An option that is
// set keeps its place among the step's options; a new one goes last, so
// that DIF's printer, which writes options in their order, changes one line
// for it.
func Apply(doc *Node, edits []Edit) (*Node, error) {
	out := doc.Clone()
	flows, err := flowNodes(out)
	if err != nil {
		return nil, err
	}
	for i, e := range edits {
		step, err := findStep(flows, e.Flow, e.Step)
		if err != nil {
			return nil, fmt.Errorf("edit %d: %w", i+1, err)
		}
		switch e.Op {
		case OpSetOption:
			if !json.Valid(e.Value) {
				return nil, fmt.Errorf("edit %d: the value is not a JSON literal", i+1)
			}
			if err := setOption(step, e.Option, e.Value); err != nil {
				return nil, fmt.Errorf("edit %d: %w", i+1, err)
			}
		case OpRemoveOption:
			if err := removeOption(step, e.Option); err != nil {
				return nil, fmt.Errorf("edit %d: %w", i+1, err)
			}
		default:
			return nil, fmt.Errorf("edit %d: unknown operation %q", i+1, e.Op)
		}
	}
	return out, nil
}

func findStep(flows []*Node, flowID, stepID string) (*Node, error) {
	for _, fn := range flows {
		if id, _ := text(fn, "id"); id != flowID {
			continue
		}
		steps, err := collection(fn, "steps", "step")
		if err != nil {
			return nil, err
		}
		for _, s := range steps {
			if id, _ := text(s, "id"); id == stepID {
				return s, nil
			}
		}
		return nil, fmt.Errorf("%w: flow %s has no step %s", ErrTarget, flowID, stepID)
	}
	return nil, fmt.Errorf("%w: there is no flow %s", ErrTarget, flowID)
}

func setOption(step *Node, name string, value json.RawMessage) error {
	opts := step.Get("options")
	if opts == nil {
		opts = &Node{Kind: KindObject, Members: []Member{}}
		// Where DIF writes options: after the uri.
		at := len(step.Members)
		if i := step.index("uri"); i >= 0 {
			at = i + 1
		}
		m := Member{Key: "options", RawKey: StringLiteral("options"), Value: opts}
		step.Members = append(step.Members[:at], append([]Member{m}, step.Members[at:]...)...)
	}
	if opts.Kind != KindObject {
		return fmt.Errorf("%w: options is not an object", ErrShape)
	}
	literal := newScalar(append([]byte(nil), value...))
	if i := opts.index(name); i >= 0 {
		opts.Members[i].Value = literal
		return nil
	}
	opts.Members = append(opts.Members, Member{Key: name, RawKey: StringLiteral(name), Value: literal})
	return nil
}

func removeOption(step *Node, name string) error {
	i := step.index("options")
	if i < 0 {
		return nil
	}
	opts := step.Members[i].Value
	if opts.Kind != KindObject {
		return fmt.Errorf("%w: options is not an object", ErrShape)
	}
	j := opts.index(name)
	if j < 0 {
		return nil
	}
	opts.Members = append(opts.Members[:j], opts.Members[j+1:]...)
	if len(opts.Members) == 0 {
		// DIF writes no options object for a step without options.
		step.Members = append(step.Members[:i], step.Members[i+1:]...)
	}
	return nil
}
