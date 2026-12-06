package design

import (
	"bytes"
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/workbench"
)

// realWorkbench runs the dif of AIF_DIF_BIN as a workbench, or skips.
func realWorkbench(t *testing.T) *workbench.Local {
	t.Helper()
	bin := os.Getenv("AIF_DIF_BIN")
	if bin == "" {
		t.Skip("AIF_DIF_BIN is not set: no real workbench")
	}
	l, err := workbench.NewLocal(workbench.LocalConfig{DifBin: bin, Dir: filepath.Join(t.TempDir(), "workbench"), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("workbench: %v", err)
		}
	})
	readyCtx, cancelReady := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelReady()
	if err := l.WaitReady(readyCtx); err != nil {
		t.Fatal(err)
	}
	return l
}

// TestRoundTripOverDIFExamples takes every DIL text and JSON document of
// DIF's examples that validates on its own, derives its graph, and decodes
// and encodes its canonical JSON with the ordered representation: the bytes
// must be DIF's. It needs AIF_DIF_BIN and AIF_DIF_REPO.
func TestRoundTripOverDIFExamples(t *testing.T) {
	repo := os.Getenv("AIF_DIF_REPO")
	if repo == "" {
		t.Skip("AIF_DIF_REPO is not set: no DIF examples")
	}
	l := realWorkbench(t)
	s := &Service{cfg: Config{Workbench: l, Now: time.Now}, log: slog.New(slog.DiscardHandler)}

	var files []string
	for _, dir := range []string{filepath.Join(repo, "testdata", "examples"), filepath.Join(repo, "steps", "impl", "examples")} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ext := filepath.Ext(path); !d.IsDir() && (ext == ".dil" || ext == ".json") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	tried, passed, skipped, nonScalar := 0, 0, 0, 0
	for _, path := range files {
		rel, _ := filepath.Rel(repo, path)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		ok := t.Run(filepath.ToSlash(rel), func(t *testing.T) {
			tried++
			a, err := s.analyse(ctx, string(raw))
			if err != nil {
				t.Fatal(err)
			}
			if !a.validation.Valid {
				skipped++
				t.Skipf("does not validate on its own: %s", firstProblem(a.validation))
			}
			if a.graph == nil || !a.derived.Parsed {
				t.Fatal("valid, yet no graph")
			}
			if hasNonScalarOption(a.graph) {
				nonScalar++
			}
			if a.derived.CanonicalJSON != "" {
				doc, err := dil.Decode([]byte(a.derived.CanonicalJSON))
				if err != nil {
					t.Fatal(err)
				}
				if got := dil.Encode(doc); !bytes.Equal(got, []byte(a.derived.CanonicalJSON)) {
					t.Errorf("decode and encode changed the canonical JSON:\n%s\nDIF's:\n%s", got, a.derived.CanonicalJSON)
				}
			}
		})
		cancel()
		if ok {
			passed++
		}
	}
	passed -= skipped
	t.Logf("round trip over DIF's examples: %d tried, %d passed, %d skipped (do not validate on their own), %d failed",
		tried, passed, skipped, tried-passed-skipped)
	t.Logf("%d of the documents that validate have an option that is a list or an object", nonScalar)
}

// hasNonScalarOption reports whether a step or flow of the graph has an
// option that is a list or an object, which the contract's Scalar is not.
func hasNonScalarOption(g *dil.Graph) bool {
	nonScalar := func(o dil.Options) bool {
		for _, opt := range o {
			if len(opt.Value) > 0 && (opt.Value[0] == '[' || opt.Value[0] == '{' || string(opt.Value) == "null") {
				return true
			}
		}
		return false
	}
	for _, f := range g.Flows {
		if f.Options != nil && nonScalar(*f.Options) {
			return true
		}
		for _, st := range f.Steps {
			if nonScalar(st.Options) {
				return true
			}
		}
	}
	return false
}

func firstProblem(v Validation) string {
	if v.Error != "" {
		return v.Error
	}
	for _, d := range v.Diagnostics {
		if d.Severity == "error" {
			return strings.TrimSpace(d.Code + ": " + d.Message)
		}
	}
	return "invalid"
}
