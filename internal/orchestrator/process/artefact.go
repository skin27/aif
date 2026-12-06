package process

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/skin27/aif/internal/orchestrator"
)

// Extension chooses the file extension of a DIL document from its content;
// see orchestrator.Extension.
func Extension(source string) string { return orchestrator.Extension(source) }

// writeArtefact puts the document of a version at
// <dir>/v<N>/integration.<ext> and returns the absolute path. A version is
// immutable, so a file that is already there with the same content is left
// alone; anything else is replaced through a rename, never written in place.
func writeArtefact(dir string, version int, source string) (string, error) {
	versionDir := filepath.Join(dir, fmt.Sprintf("v%d", version))
	if err := os.MkdirAll(versionDir, 0o750); err != nil {
		return "", fmt.Errorf("create version directory: %w", err)
	}
	path, err := filepath.Abs(filepath.Join(versionDir, "integration"+Extension(source)))
	if err != nil {
		return "", fmt.Errorf("resolve document path: %w", err)
	}
	if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, []byte(source)) {
		return path, nil
	}
	tmp, err := os.CreateTemp(versionDir, ".integration-*.tmp")
	if err != nil {
		return "", fmt.Errorf("write document: %w", err)
	}
	_, werr := tmp.WriteString(source)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name()) // best effort: the write error is the one to report
		return "", fmt.Errorf("write document: %w", werr)
	}
	return path, nil
}
