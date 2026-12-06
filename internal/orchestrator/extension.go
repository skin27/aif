package orchestrator

import (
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
