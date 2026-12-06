package dil

import (
	"strings"
	"unicode"
)

// byteOrderMark is the mark a UTF-8 text may start with.
const byteOrderMark = string(rune(0xFEFF))

// IsText reports whether a document is DIL text, as DIF tells an inline
// document's format from its content: JSON starts with a brace and XML with
// an angle bracket; YAML starts, after blank and comment lines, with a
// document marker, a %YAML directive or the dil key; the rest is DIL text.
// DIF reads what is not DIL text either as JSON; such a document does not
// parse whichever way it is taken.
func IsText(source string) bool {
	s := strings.TrimLeftFunc(strings.TrimPrefix(source, byteOrderMark), unicode.IsSpace)
	if s == "" || strings.HasPrefix(s, "{") || strings.HasPrefix(s, "<") {
		return false
	}
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for _, marker := range []string{"---", "%YAML", "dil:"} {
			if line == marker || strings.HasPrefix(line, marker+" ") || strings.HasPrefix(line, marker+"\t") {
				return false
			}
		}
		return true
	}
	return true
}
