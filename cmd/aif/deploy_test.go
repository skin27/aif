package main

import (
	"bytes"
	"context"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var updateGolden = flag.Bool("update", false, "write the golden renderings of the manifests again (needs kubectl)")

// render renders a kustomization with kubectl, or skips without kubectl.
func render(t *testing.T, dir string) []byte {
	t.Helper()
	kubectl, err := exec.LookPath("kubectl")
	if err != nil {
		t.Skip("no kubectl: the rendering is not checked against the golden file")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, kubectl, "kustomize", dir).Output()
	if err != nil {
		t.Fatalf("kubectl kustomize %s: %v", dir, err)
	}
	return bytes.ReplaceAll(out, []byte("\r\n"), []byte("\n"))
}

// deployment returns the YAML document of the Factory's Deployment.
func deployment(t *testing.T, rendered string) string {
	t.Helper()
	for _, doc := range strings.Split(rendered, "\n---\n") {
		if strings.Contains(doc, "kind: Deployment") && strings.Contains(doc, "name: aif-factory\n") {
			return doc
		}
	}
	t.Fatal("no Deployment aif-factory in the rendering")
	return ""
}

// checkOpenOverlay checks a rendering of deploy/kind/open: the Factory on
// loopback, without --allow-remote or an issuer, with exec probes.
func checkOpenOverlay(t *testing.T, rendered string) {
	t.Helper()
	d := deployment(t, rendered)
	for _, want := range []string{"- --addr=127.0.0.1:8080", "- --data=/data", "- --web-dir=/app/web"} {
		if !strings.Contains(d, want) {
			t.Errorf("the open overlay lacks %q", want)
		}
	}
	for _, refused := range []string{"--allow-remote", "0.0.0.0", "httpGet", "AIF_OIDC_ISSUER", "AIF_OIDC_CLIENT_ID", "AIF_PUBLIC_URL", "AIF_OIDC_CLIENT_SECRET_FILE", "--oidc-role"} {
		if strings.Contains(d, refused) {
			t.Errorf("the open overlay holds %q", refused)
		}
	}
	probe := "exec:\n            command:\n            - /app/aif\n            - probe\n            - http://127.0.0.1:8080/api/health"
	if n := strings.Count(d, probe); n != 3 {
		t.Errorf("the open overlay has %d exec probes of aif probe, want 3", n)
	}
	for _, p := range []string{"startupProbe:", "readinessProbe:", "livenessProbe:"} {
		if !strings.Contains(d, p) {
			t.Errorf("the open overlay lacks %s", p)
		}
	}
}

// TestTheKindOverlayRunsOpenOnLoopback checks the committed rendering of the
// overlay, and that kubectl renders it so today.
func TestTheKindOverlayRunsOpenOnLoopback(t *testing.T) {
	golden := filepath.Join("testdata", "kind-open.golden.yaml")
	raw, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	checkOpenOverlay(t, string(raw))
	got := render(t, filepath.Join("..", "..", "deploy", "kind", "open"))
	if *updateGolden {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	checkOpenOverlay(t, string(got))
	if !bytes.Equal(got, raw) {
		t.Errorf("kubectl renders deploy/kind/open otherwise than %s; check it, then run go test ./cmd/aif -run Overlay -update", golden)
	}
}

// TestTheBaseRunsInOIDCMode: deploy/k8s itself needs an issuer, whose
// configuration is optional so that the overlay renders and runs without.
func TestTheBaseRunsInOIDCMode(t *testing.T) {
	d := deployment(t, string(render(t, filepath.Join("..", "..", "deploy", "k8s"))))
	for _, want := range []string{"- --allow-remote", "- --addr=0.0.0.0:8080", "name: AIF_OIDC_ISSUER", "name: aif-oidc", "secretName: aif-oidc-client", "httpGet:"} {
		if !strings.Contains(d, want) {
			t.Errorf("the base lacks %q", want)
		}
	}
	if n := strings.Count(d, "optional: true"); n != 4 {
		t.Errorf("the base has %d optional references to the OIDC configuration, want 4", n)
	}
}

// TestTheOverlaysRunTheirImages: deploy/kind/open runs the released images,
// the same DIF for the workbench and the runtime pods; deploy/kind/dev runs
// it all on images built from source, and is open as well.
func TestTheOverlaysRunTheirImages(t *testing.T) {
	open := deployment(t, string(render(t, filepath.Join("..", "..", "deploy", "kind", "open"))))
	for _, want := range []string{"image: ghcr.io/skin27/aif:", "image: ghcr.io/skin27/dif:", "value: ghcr.io/skin27/dif:"} {
		if !strings.Contains(open, want) {
			t.Errorf("the open overlay lacks %q", want)
		}
	}
	if strings.Contains(open, ":dev") {
		t.Error("the open overlay runs an image built from source")
	}

	rendered := string(render(t, filepath.Join("..", "..", "deploy", "kind", "dev")))
	checkOpenOverlay(t, rendered)
	dev := deployment(t, rendered)
	for _, want := range []string{"image: aif:dev", "image: dif:dev", "name: AIF_RUNTIME_IMAGE\n          value: dif:dev"} {
		if !strings.Contains(dev, want) {
			t.Errorf("the dev overlay lacks %q", want)
		}
	}
	if strings.Contains(dev, "ghcr.io") {
		t.Error("the dev overlay runs a released image")
	}
}
