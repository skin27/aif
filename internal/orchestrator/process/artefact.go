package process

import (
	"bytes"
	"encoding/json"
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
	path, err := versionFile(dir, version, "integration"+Extension(source))
	if err != nil {
		return "", err
	}
	if err := writeOnce(path, []byte(source)); err != nil {
		return "", fmt.Errorf("write document: %w", err)
	}
	return path, nil
}

// serviceConfig is the runtime's service.json: its document, the grants of
// DIF's sandbox, and its channels: the directory of its channel journal and
// message history, and the history as the trace profile says. The monitor
// listener, the log format and the drain budget are given as flags.
type serviceConfig struct {
	Files       []string                     `json:"files"`
	Permissions map[string][]string          `json:"permissions"`
	Channels    *orchestrator.ChannelsConfig `json:"channels,omitempty"`
}

// renderConfig renders the service.json of a runtime of the document at
// path, granted grants and nothing more, with its channels (nil: none).
func renderConfig(path string, grants []orchestrator.Grant, channels *orchestrator.ChannelsConfig) ([]byte, error) {
	raw, err := json.MarshalIndent(serviceConfig{Files: []string{path}, Permissions: orchestrator.Permissions(grants), Channels: channels}, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("render service.json: %w", err)
	}
	return append(raw, '\n'), nil
}

// writeConfig puts the service.json of a version next to its document, at
// <dir>/v<N>/service.json, and returns its absolute path. It holds the trace
// profile too, so that it is written again when the profile changes.
func writeConfig(dir string, version int, document string, grants []orchestrator.Grant, channels *orchestrator.ChannelsConfig) (string, error) {
	path, err := versionFile(dir, version, "service.json")
	if err != nil {
		return "", err
	}
	raw, err := renderConfig(document, grants, channels)
	if err != nil {
		return "", err
	}
	if err := writeOnce(path, raw); err != nil {
		return "", fmt.Errorf("write service.json: %w", err)
	}
	return path, nil
}

// versionFile is the absolute path of a file of a version, whose directory
// it makes.
func versionFile(dir string, version int, name string) (string, error) {
	versionDir := filepath.Join(dir, fmt.Sprintf("v%d", version))
	if err := os.MkdirAll(versionDir, 0o750); err != nil {
		return "", fmt.Errorf("create version directory: %w", err)
	}
	path, err := filepath.Abs(filepath.Join(versionDir, name))
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", name, err)
	}
	return path, nil
}

// writeOnce writes content to path, unless the file holds it already;
// through a rename, never in place.
func writeOnce(path string, content []byte) error {
	if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, content) {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".write-*.tmp")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(content)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp.Name(), path)
	}
	if werr != nil {
		_ = os.Remove(tmp.Name()) // best effort: the write error is the one to report
		return werr
	}
	return nil
}
