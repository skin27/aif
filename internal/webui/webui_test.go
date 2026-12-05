package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func get(t *testing.T, h http.Handler, method, target string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, "http://127.0.0.1"+target, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Result()
}

func body(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPlaceholder(t *testing.T) {
	h, closeUI, err := Handler("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeUI() })

	for _, path := range []string{"/", "/index.html", "/i/orders", "/some/deep/route?x=1"} {
		t.Run(path, func(t *testing.T) {
			resp := get(t, h, http.MethodGet, path)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
				t.Errorf("content type = %q", ct)
			}
			if b := body(t, resp); !strings.Contains(b, "not built into this binary") {
				t.Errorf("body is not the placeholder: %q", b)
			}
		})
	}

	resp := get(t, h, http.MethodHead, "/")
	if resp.StatusCode != http.StatusOK {
		t.Errorf("HEAD status = %d", resp.StatusCode)
	}
	if b := body(t, resp); b != "" {
		t.Errorf("HEAD has a body: %q", b)
	}
}

func webDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "build")
	files := map[string]string{
		"index.html":       "<html>the app</html>",
		"assets/app.js":    "console.log('app')",
		"assets/style.css": "body{}",
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A file next to the web directory, which must never be served.
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestWebDir(t *testing.T) {
	h, closeUI, err := Handler(webDir(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeUI() })

	tests := []struct {
		path     string
		wantBody string
		wantType string
	}{
		{"/", "<html>the app</html>", "text/html"},
		{"/index.html", "<html>the app</html>", "text/html"},
		{"/assets/app.js", "console.log('app')", "text/javascript"},
		{"/assets/style.css", "body{}", "text/css"},
		{"/i/orders/f/intake", "<html>the app</html>", "text/html"},
		{"/assets", "<html>the app</html>", "text/html"}, // a directory is no file
		{"/assets/missing.js", "<html>the app</html>", "text/html"},
		{"/../secret.txt", "<html>the app</html>", "text/html"},
		{"/assets/../../secret.txt", "<html>the app</html>", "text/html"},
		{"/%2e%2e/secret.txt", "<html>the app</html>", "text/html"},
		{"/..%2fsecret.txt", "<html>the app</html>", "text/html"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			resp := get(t, h, http.MethodGet, tt.path)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			b := body(t, resp)
			if b != tt.wantBody {
				t.Errorf("body = %q, want %q", b, tt.wantBody)
			}
			if strings.Contains(b, "secret") {
				t.Errorf("served a file outside the web directory")
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, tt.wantType) {
				t.Errorf("content type = %q, want %s", ct, tt.wantType)
			}
		})
	}
}

func TestWebDirWithoutIndexIsRefused(t *testing.T) {
	tests := []struct {
		name string
		dir  func(t *testing.T) string
	}{
		{"empty", func(t *testing.T) string { return t.TempDir() }},
		{"missing", func(t *testing.T) string { return filepath.Join(t.TempDir(), "nope") }},
		{"index is a directory", func(t *testing.T) string {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "index.html"), 0o750); err != nil {
				t.Fatal(err)
			}
			return dir
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := Handler(tt.dir(t)); err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestOnlyGetAndHead(t *testing.T) {
	h, closeUI, err := Handler("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeUI() })
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		resp := get(t, h, method, "/")
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s: status = %d, want 405", method, resp.StatusCode)
		}
		if allow := resp.Header.Get("Allow"); allow != "GET, HEAD" {
			t.Errorf("%s: Allow = %q", method, allow)
		}
	}
}
