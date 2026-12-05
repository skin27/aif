package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/skin27/aif/internal/design"
)

// seedError is a seed whose document does not pass validation. Its text,
// which serve's caller prints on stderr and never logs, holds the
// diagnostics, one per line.
type seedError struct {
	id         string
	path       string
	validation design.Validation
}

func (e *seedError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "seed %s: %s does not pass validation", e.id, e.path)
	if e.validation.Error != "" {
		fmt.Fprintf(&b, ": %s", e.validation.Error)
	}
	name := filepath.Base(e.path)
	for _, d := range e.validation.Diagnostics {
		b.WriteString("\n  ")
		b.WriteString(name)
		if d.Line > 0 {
			fmt.Fprintf(&b, ":%d", d.Line)
			if d.Col > 0 {
				fmt.Fprintf(&b, ":%d", d.Col)
			}
		}
		fmt.Fprintf(&b, ": %s %s: %s", d.Severity, d.Code, d.Message)
		var where []string
		for _, part := range [][2]string{{"flow", d.Flow}, {"step", d.Step}, {"option", d.Option}} {
			if part[1] != "" {
				where = append(where, part[0]+" "+part[1])
			}
		}
		if len(where) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(where, ", "))
		}
	}
	return b.String()
}
