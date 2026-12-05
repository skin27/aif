package process

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// Extension chooses the file extension of a DIL document from its content,
// because a runtime picks the format of a file from its extension: JSON
// starts with a brace and XML with an angle bracket; YAML starts, after any
// comment lines, with a document marker, a %YAML directive or the dil key;
// everything else is DIL text.
func Extension(source string) string {
	s := strings.TrimLeftFunc(strings.TrimPrefix(source, "\uFEFF"), unicode.IsSpace)
	switch {
	case strings.HasPrefix(s, "{"):
		return ".json"
	case strings.HasPrefix(s, "<"):
		return ".xml"
	}
	for strings.HasPrefix(s, "#") {
		_, rest, _ := strings.Cut(s, "\n")
		s = strings.TrimLeftFunc(rest, unicode.IsSpace)
	}
	for _, prefix := range []string{"---", "%YAML", "dil:"} {
		if strings.HasPrefix(s, prefix) {
			return ".yaml"
		}
	}
	return ".dil"
}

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
