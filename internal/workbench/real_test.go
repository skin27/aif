package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/runtime"
)

// startReal runs a Local on the dif of AIF_DIF_BIN, or skips the test.
func startReal(t *testing.T) *Local {
	t.Helper()
	bin := os.Getenv("AIF_DIF_BIN")
	if bin == "" {
		t.Skip("AIF_DIF_BIN is not set: no real workbench")
	}
	l, err := NewLocal(LocalConfig{DifBin: bin, Dir: filepath.Join(t.TempDir(), "workbench"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run: %v", err)
		}
	})
	waitReady(t, l)
	return l
}

// recordedResult returns the result of a recorded answer.
func recordedResult(t *testing.T, name string) (structured json.RawMessage, isError bool, text string) {
	t.Helper()
	var answer struct {
		Result struct {
			StructuredContent json.RawMessage `json:"structuredContent"`
			IsError           bool            `json:"isError"`
			Content           []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(readFile(t, fixtures, "dif-mcp", name)), &answer); err != nil {
		t.Fatal(err)
	}
	return answer.Result.StructuredContent, answer.Result.IsError, answer.Result.Content[0].Text
}

func equalJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return bytes.Equal(ja, jb)
}

// TestRealWorkbenchAnswersAsRecorded: a real workbench answers the calls of
// the recordings as they were recorded.
func TestRealWorkbenchAnswersAsRecorded(t *testing.T) {
	l := startReal(t)
	ctx := context.Background()
	orders := ordersSource(t)
	bad := readFile(t, fixtures, "orders-bad-options.dil")
	canonical, err := runtimeCanonical(t)
	if err != nil {
		t.Fatal(err)
	}
	calls := []struct {
		fixture string
		tool    string
		args    map[string]any
	}{
		{"validate-orders.json", "dif_validate", map[string]any{"source": orders}},
		{"validate-orders-bad-options.json", "dif_validate", map[string]any{"source": bad}},
		{"describe-orders.json", "dif_describe", map[string]any{"source": orders}},
		{"describe-orders-bad-options.json", "dif_describe", map[string]any{"source": bad}},
		{"convert-orders-to-json.json", "dif_convert", map[string]any{"source": orders, "to": "json"}},
		{"convert-orders-json-to-dil.json", "dif_convert", map[string]any{"source": canonical, "to": "dil"}},
		{"catalog-list.json", "dif_catalog_list", map[string]any{}},
	}
	for _, name := range []string{"content", "flowlink", "log", "queue", "setbody", "setheader", "timer"} {
		calls = append(calls, struct {
			fixture string
			tool    string
			args    map[string]any
		}{"catalog-get-" + name + ".json", "dif_catalog_get", map[string]any{"name": name}})
	}
	for _, c := range calls {
		t.Run(c.fixture, func(t *testing.T) {
			want, wantError, wantText := recordedResult(t, c.fixture)
			got, err := l.client.CallTool(ctx, c.tool, c.args)
			var te *runtime.ToolError
			switch {
			case wantError:
				if !errors.As(err, &te) || te.Message != wantText {
					t.Errorf("err = %v, want the tool error %q", err, wantText)
				}
			case err != nil:
				t.Fatal(err)
			case !equalJSON(got, want):
				t.Errorf("answer differs from the recording\ngot:  %.2000s\nwant: %.2000s", got, want)
			}
		})
	}
}

func runtimeCanonical(t *testing.T) (string, error) {
	t.Helper()
	raw, _, _ := recordedResult(t, "convert-orders-to-json.json")
	var c struct {
		Content string `json:"content"`
	}
	err := json.Unmarshal(raw, &c)
	return c.Content, err
}

// TestRealEditChangesOneLine: an edit of one option, printed by DIF,
// changes exactly one line of the canonical text, and the edited JSON is
// still canonical: converting its text back gives the same bytes.
func TestRealEditChangesOneLine(t *testing.T) {
	l := startReal(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	canonical, err := runtimeCanonical(t)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := dil.Decode([]byte(canonical))
	if err != nil {
		t.Fatal(err)
	}
	original := readFile(t, fixtures, "orders-canonical.dil")
	edits := map[string]dil.Edit{
		"number":     {Op: dil.OpSetOption, Flow: "intake", Step: "tick", Option: "period", Value: []byte("500")},
		"string":     {Op: dil.OpSetOption, Flow: "review", Step: "approve", Option: "value", Value: dil.StringLiteral(`no "way" <&>`)},
		"new option": {Op: dil.OpSetOption, Flow: "fulfil", Step: "done", Option: "level", Value: dil.StringLiteral("loud")},
		"removed":    {Op: dil.OpRemoveOption, Flow: "fulfil", Step: "done", Option: "showHeaders"},
		"line separators": {Op: dil.OpSetOption, Flow: "review", Step: "approve", Option: "value",
			Value: dil.StringLiteral("a\u2028b\u2029\x01\\\"")},
		"line breaks and controls": {Op: dil.OpSetOption, Flow: "review", Step: "approve", Option: "value",
			Value: dil.StringLiteral("a\u2028b\x01\b\f\n\r\t\x1b\x7f\\\"")},
	}
	multiline := map[string]bool{"line breaks and controls": true}
	for name, e := range edits {
		t.Run(name, func(t *testing.T) {
			edited, err := dil.Apply(doc, []dil.Edit{e})
			if err != nil {
				t.Fatal(err)
			}
			json1 := dil.Encode(edited)
			text, err := l.Convert(ctx, string(json1), "dil")
			if err != nil {
				t.Fatal(err)
			}
			json2, err := l.Convert(ctx, text, "json")
			if err != nil {
				t.Fatal(err)
			}
			if json2 != string(json1) {
				t.Errorf("the edited JSON is not canonical:\n%s\nDIF's:\n%s", json1, json2)
			}
			if multiline[name] {
				return // DIF prints a value with line breaks over several lines
			}
			a, b := strings.Split(original, "\n"), strings.Split(text, "\n")
			if len(a) != len(b) {
				t.Fatalf("the edit changed the number of lines:\n%s", text)
			}
			changed := 0
			for i := range a {
				if a[i] != b[i] {
					changed++
					t.Logf("%q -> %q", a[i], b[i])
				}
			}
			if changed != 1 {
				t.Errorf("%d lines changed, want 1", changed)
			}
		})
	}
}
