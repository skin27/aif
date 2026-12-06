package workbench

import (
	"context"
	"errors"
	"testing"

	"github.com/skin27/aif/internal/runtimetest"
)

func TestValidateReportsCapabilities(t *testing.T) {
	w, _ := newFake(t)
	v, err := w.Validate(context.Background(), readFile(t, fixtures, "reach.dil"))
	if err != nil || !v.Valid {
		t.Fatalf("validate reach: %+v, %v", v, err)
	}
	want := []Capability{
		{Flow: "fetch-rates", Step: "get-rates", Kind: "net.connect", Target: "api.example.com:443"},
		{Flow: "fetch-rates", Step: "get-rates", Kind: "fs.read", Target: "security/outbound-truststore.p12"},
		{Flow: "fetch-rates", Step: "get-rates", Kind: "env", Target: "DIF_TRUSTSTORE_PASSWORD"},
		{Flow: "fetch-rates", Step: "store", Kind: "fs.write", Target: "out/rates"},
	}
	if len(v.Capabilities) != len(want) {
		t.Fatalf("capabilities = %+v", v.Capabilities)
	}
	for i := range want {
		if v.Capabilities[i] != want[i] {
			t.Errorf("capability %d = %+v, want %+v", i, v.Capabilities[i], want[i])
		}
	}
	orders, err := w.Validate(context.Background(), ordersSource(t))
	if err != nil || len(orders.Capabilities) != 0 {
		t.Errorf("orders has capabilities: %+v, %v", orders.Capabilities, err)
	}
}

func TestTestAndTraceDecodeTheRecordings(t *testing.T) {
	w, fake := newFake(t)
	ctx := context.Background()
	for _, c := range []struct {
		fixture, source string
		passed, failed  int
	}{
		{"test-pass.json", "passing", 2, 0},
		{"test-fail.json", "failing", 1, 1},
	} {
		structured, err := runtimetest.Structured(fixtures, c.fixture)
		if err != nil {
			t.Fatal(err)
		}
		fake.Answer("dif_test", c.source, "", structured)
		r, err := w.Test(ctx, c.source)
		if err != nil {
			t.Fatal(err)
		}
		if r.Total != 2 || r.Passed != c.passed || r.Failed != c.failed || len(r.Results) != 2 {
			t.Errorf("%s: %+v", c.fixture, r)
		}
		if c.failed == 1 {
			f := r.Results[0]
			if f.Name != "checkout asks for the total" || f.Flow != "checkout" || f.Passed || len(f.Failures) != 1 {
				t.Errorf("failed result: %+v", f)
			}
		}
	}

	structured, err := runtimetest.Structured(fixtures, "trace-orders-price.json")
	if err != nil {
		t.Fatal(err)
	}
	fake.Answer("dif_trace", ordersSource(t), "", structured)
	body := `{"amount":42}`
	tr, err := w.Trace(ctx, TraceRequest{Source: ordersSource(t), Flow: "price", Body: &body})
	if err != nil {
		t.Fatal(err)
	}
	if tr.Flow != "price" || tr.Status != "ok" || len(tr.Trail) != 2 || tr.Output.Body != `{"total":42}` ||
		len(tr.Steps) != 1 || tr.Steps[0].StepID != "total" || tr.Steps[0].BodyBefore != body {
		t.Errorf("trace = %+v", tr)
	}
	calls := fake.Calls()
	last := calls[len(calls)-1]
	if last.Tool != "dif_trace" || last.Args["flow"] != "price" || last.Args["body"] != body {
		t.Errorf("trace call = %+v", last)
	}

	fake.Answer("dif_test", "broken", "", runtimetest.ToolFailure("the document does not parse"))
	var te *ToolError
	if _, err := w.Test(ctx, "broken"); !errors.As(err, &te) {
		t.Errorf("a refused test is %v, want a ToolError", err)
	}
}
