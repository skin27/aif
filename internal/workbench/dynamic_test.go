package workbench

import (
	"context"
	"testing"
)

// dynamicSource is a document whose HTTPS call takes its host from a header:
// DIF knows the target only per message.
const dynamicSource = `flow dynamic {
  timer:dynamic(period: 60000) as tick
    -> setheader(name: "host", language: "constant", value: "api.example.com") as pick
    -> "https://${header.host}/rates"(httpMethod: "GET") as fetch
    -> log as done
}
`

// TestRealWorkbenchMarksDynamicTargets: dif_validate reports a target known
// only per message with its placeholders and marks it dynamic, which is how
// the Factory tells what the sandbox cannot grant; a target it knows is not
// marked.
func TestRealWorkbenchMarksDynamicTargets(t *testing.T) {
	l := startReal(t)
	v, err := l.Validate(context.Background(), dynamicSource)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Valid {
		t.Fatalf("not valid: %+v", v)
	}
	var dynamic, fixed int
	for _, c := range v.Capabilities {
		switch {
		case c.Kind == "net.connect" && c.Target == "${header.host}:443" && c.Dynamic && c.Step == "fetch":
			dynamic++
		case !c.Dynamic:
			fixed++
		default:
			t.Errorf("a dynamic capability = %+v", c)
		}
	}
	if dynamic != 1 || fixed != 2 {
		t.Errorf("capabilities = %+v", v.Capabilities)
	}
}
