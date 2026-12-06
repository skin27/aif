package dil

import "testing"

func TestSingleton(t *testing.T) {
	flow := func(id, source, function string) Flow {
		return Flow{ID: id, Source: source, Steps: []Step{{ID: source, Kind: KindSource, Function: function}, {ID: "out", Kind: KindSink, Function: "log"}}}
	}
	tests := []struct {
		name      string
		graph     *Graph
		singleton bool
		reason    string
	}{
		{"no graph", nil, false, ""},
		{"listeners only", &Graph{Flows: []Flow{flow("api", "in", "https"), flow("rest", "r", "rest")}}, false, ""},
		{"internal sources", &Graph{Flows: []Flow{flow("a", "q", "queue"), flow("b", "l", "flowlink")}}, false, ""},
		{"a timer", &Graph{Flows: []Flow{flow("api", "in", "https"), flow("intake", "tick", "timer")}}, true, "flow intake, source tick (timer)"},
		{"the first in the document", &Graph{Flows: []Flow{flow("poll", "f", "sftp"), flow("tick", "t", "quartz")}}, true, "flow poll, source f (sftp)"},
		{"a flow without a source", &Graph{Flows: []Flow{{ID: "x", Steps: []Step{{ID: "t", Function: "timer"}}}}}, false, ""},
	}
	for _, fn := range []string{"timer", "quartz", "repeater", "counter", "file", "ftp", "ftps", "sftp", "smb", "imaps", "googledrive"} {
		tests = append(tests, struct {
			name      string
			graph     *Graph
			singleton bool
			reason    string
		}{fn, &Graph{Flows: []Flow{flow("f", "s", fn)}}, true, "flow f, source s (" + fn + ")"})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			singleton, reason := Singleton(tt.graph)
			if singleton != tt.singleton || reason != tt.reason {
				t.Errorf("Singleton = %v, %q; want %v, %q", singleton, reason, tt.singleton, tt.reason)
			}
		})
	}
}
