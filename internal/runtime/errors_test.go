package runtime

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The fixtures testdata/errors-*.json are /errors of a real dif (commit
// 7a8e705) running testdata/failing.dil, whose every message fails at the
// step check:
//
//	dif run --file failing.dil --monitor-address 127.0.0.1:PORT
//	GET /errors?last=3, /errors?flow=charge&last=2, /errors?flow=nosuch
func TestErrorsDecodesTheFixtures(t *testing.T) {
	answers := map[string]string{
		"last=3":             "errors-charge-last3.json",
		"flow=charge&last=2": "errors-charge-flow-last2.json",
		"flow=nosuch":        "errors-none.json",
	}
	var asked []string
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/errors" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		asked = append(asked, r.URL.RawQuery)
		name, ok := answers[r.URL.RawQuery]
		if !ok {
			http.Error(w, "unexpected query", http.StatusBadRequest)
			return
		}
		body, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	c := newClient(t, time.Second)

	all, err := c.Errors(context.Background(), srv.URL, "", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("records = %+v", all)
	}
	r := all[0]
	if r.Flow != "charge" || r.Step != "check" || r.Class != "*errors.errorString" || r.Outcome != "failed" ||
		r.Attempts != 1 || r.Error != "body is not valid: /: missing required property currency" ||
		r.MessageID == "" || r.CorrelationID == "" || r.Time.IsZero() {
		t.Errorf("record = %+v", r)
	}
	if !all[0].Time.Before(all[2].Time) {
		t.Error("the records are not oldest first")
	}

	two, err := c.Errors(context.Background(), srv.URL, "charge", 2)
	if err != nil || len(two) != 2 {
		t.Fatalf("flow charge: %v %+v", err, two)
	}
	none, err := c.Errors(context.Background(), srv.URL, "nosuch", 0)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("no records: %v %#v", err, none)
	}
	if len(asked) != 3 {
		t.Errorf("asked %v", asked)
	}
}

func TestErrorsCapsLastAndReportsAStatus(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("last") != "200" {
			http.Error(w, "last", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	})
	c := newClient(t, time.Second)
	if _, err := c.Errors(context.Background(), srv.URL, "", 5000); err != nil {
		t.Fatal(err)
	}
	down := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	if _, err := c.Errors(context.Background(), down.URL, "", 1); err == nil {
		t.Error("a 503 is no error")
	}
}
