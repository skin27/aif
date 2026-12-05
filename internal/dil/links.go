package dil

// FallbackLinks derives the message paths between the flows of a graph from
// the graph itself, for a document that parses but does not validate, which
// the workbench does not describe:
//
//   - a step that is not a source, with the URI queue:N or topic:N, sends to
//     every flow whose source has the same URI;
//   - a flowlink step with the option targetFlowId: F sends to the flow F.
//
// The kind of a path is the scheme of the step's URI. For a document that
// validates, this gives the paths the workbench describes for queues,
// topics and flow links; it knows no other channel.
func FallbackLinks(g *Graph) []FlowLink {
	sources := make(map[string][]string) // source URI -> flow ids
	ids := make(map[string]bool)
	for _, f := range g.Flows {
		ids[f.ID] = true
		if src := f.Step(f.Source); src != nil && f.Source != "" {
			sources[src.URI] = append(sources[src.URI], f.ID)
		}
	}
	out := []FlowLink{}
	for _, f := range g.Flows {
		for _, s := range f.Steps {
			if s.Kind == KindSource {
				continue
			}
			switch s.Function {
			case "queue", "topic":
				for _, to := range sources[s.URI] {
					out = append(out, FlowLink{From: f.ID, Step: s.ID, To: to, Kind: s.Function})
				}
			case "flowlink":
				if to, ok := scalarString(s.Options.Get("targetFlowId")); ok && ids[to] {
					out = append(out, FlowLink{From: f.ID, Step: s.ID, To: to, Kind: s.Function})
				}
			}
		}
	}
	return out
}
