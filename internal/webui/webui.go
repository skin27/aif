// Package webui serves the web UI: the files of a build directory, or a
// placeholder page when the binary was started without one. The UI is a
// single-page app, so a path that is no file answers its index.html.
package webui

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
)

//go:embed placeholder/index.html
var placeholder embed.FS

const indexFile = "index.html"

type handler struct {
	files fs.FS
}

// Handler returns the handler of the UI. dir is the directory of a built UI
// and must hold an index.html; with an empty dir the placeholder is served.
// The second value closes the directory.
func Handler(dir string) (http.Handler, func() error, error) {
	if dir == "" {
		files, err := fs.Sub(placeholder, "placeholder")
		if err != nil {
			return nil, nil, fmt.Errorf("placeholder page: %w", err)
		}
		return &handler{files: files}, func() error { return nil }, nil
	}
	// A root keeps every lookup inside the directory, symbolic links
	// included.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("web directory: %w", err)
	}
	files := root.FS()
	if info, err := fs.Stat(files, indexFile); err != nil || !info.Mode().IsRegular() {
		return nil, nil, errors.Join(fmt.Errorf("web directory %s has no %s", dir, indexFile), root.Close())
	}
	return &handler{files: files}, root.Close, nil
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "the UI is read with GET", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name != "" && name != indexFile && fs.ValidPath(name) {
		if info, err := fs.Stat(h.files, name); err == nil && info.Mode().IsRegular() {
			http.ServeFileFS(w, r, h.files, name)
			return
		}
	}
	h.serveIndex(w, r)
}

// serveIndex answers the page of the app, for its own path and for every
// path that is a route inside the app. Caching is the caller's to set: the
// Factory puts no-store on every answer.
func (h *handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	page, err := fs.ReadFile(h.files, indexFile)
	if err != nil {
		http.Error(w, "the UI cannot be read", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(page) // a client that went away is not an error to act on
}
