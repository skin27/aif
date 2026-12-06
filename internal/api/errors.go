package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/fleet"
)

// The codes of a Problem that the API decides itself.
const (
	codeInvalidDocument      = "invalid-document"
	codeWorkbenchUnavailable = "workbench-unavailable"
	codeWorkbenchTimeout     = "workbench-timeout"
	codeSingleton            = "singleton"
	codeOutOfBounds          = "out-of-bounds"
)

// problemWith answers with a Problem whose title is not the status text, or
// that carries a code or diagnostics.
func (s *server) problemWith(w http.ResponseWriter, status int, title, detail, code string, diagnostics []diagnostic) {
	if title == "" {
		title = http.StatusText(status)
	}
	s.writeJSON(w, status, "application/problem+json", problem{Title: title, Status: status, Detail: detail, Code: code, Diagnostics: diagnostics})
}

// problemAbout answers with a Problem about one field of the request, with
// a code or none.
func (s *server) problemAbout(w http.ResponseWriter, status int, title, detail, field, code string) {
	if title == "" {
		title = http.StatusText(status)
	}
	s.writeJSON(w, status, "application/problem+json", problem{Title: title, Status: status, Detail: detail, Field: field, Code: code})
}

// designError answers for an error of the Design mode:
//
//   - 404 for an integration, version, draft or step that does not exist;
//   - 422 with the diagnostics for a document that does not pass, and for
//     an edit that names what the draft does not have;
//   - 409, titled with the reason, for a change the state refuses;
//   - 413 for a document larger than the workbench takes;
//   - 503 when the workbench cannot be reached, or took too long;
//   - 500 for the rest, which the log explains.
func (s *server) designError(w http.ResponseWriter, r *http.Request, err error) {
	var (
		missing  *design.NotFoundError
		invalid  *design.InvalidError
		conflict *design.ConflictError
		refused  *design.RefusedError
	)
	switch {
	case errors.As(err, &missing):
		s.problemWith(w, http.StatusNotFound, "", missing.What, missing.Code, nil)
	case errors.Is(err, fleet.ErrNotFound):
		s.problem(w, http.StatusNotFound, "there is no integration "+strconv.Quote(r.PathValue("id")))
	case errors.As(err, &invalid):
		s.problemWith(w, http.StatusUnprocessableEntity, "", invalidDetail(invalid.Validation), codeInvalidDocument, diagnosticViews(invalid.Validation.Diagnostics))
	case errors.As(err, &refused):
		detail := refused.Op
		if refused.Detail != "" {
			detail += ": " + refused.Detail
		}
		s.problem(w, http.StatusUnprocessableEntity, detail)
	case errors.As(err, &conflict):
		s.problemWith(w, http.StatusConflict, conflict.Title, conflict.Detail, conflict.Code, nil)
	case errors.Is(err, design.ErrTooLarge):
		s.problem(w, http.StatusRequestEntityTooLarge, "the document is too large: it may be at most 512 KiB")
	case errors.Is(err, design.ErrTimeout):
		s.problemWith(w, http.StatusServiceUnavailable, "", "the workbench, which reads DIL documents, took too long with this document; a smaller one may pass", codeWorkbenchTimeout, nil)
	case errors.Is(err, design.ErrUnavailable):
		s.problemWith(w, http.StatusServiceUnavailable, "", "the workbench, which reads DIL documents, cannot be reached now; try again shortly", codeWorkbenchUnavailable, nil)
	default:
		s.internal(w, r, err)
	}
}

// invalidDetail says why a document is refused, when no diagnostic does.
func invalidDetail(v design.Validation) string {
	if v.Error != "" {
		return "the document does not pass validation: " + v.Error
	}
	return "the document does not pass validation; the diagnostics say why"
}
