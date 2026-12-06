package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/fleet"
)

func (s *server) listIntegrations(w http.ResponseWriter, _ *http.Request) {
	s.ok(w, http.StatusOK, integrationList{Integrations: summaryViews(s.cfg.Fleet.List())})
}

func (s *server) getIntegration(w http.ResponseWriter, r *http.Request) {
	detail, err := s.cfg.Fleet.Get(r.PathValue("id"))
	if err != nil {
		s.fleetError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, detailView(detail))
}

func (s *server) playIntegration(w http.ResponseWriter, r *http.Request) {
	summary, err := s.cfg.Fleet.Play(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fleetError(w, r, err)
		return
	}
	s.ok(w, http.StatusAccepted, summaryView(summary))
}

func (s *server) stopIntegration(w http.ResponseWriter, r *http.Request) {
	summary, err := s.cfg.Fleet.Stop(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fleetError(w, r, err)
		return
	}
	s.ok(w, http.StatusAccepted, summaryView(summary))
}

func (s *server) getStats(w http.ResponseWriter, r *http.Request) {
	minutes := 60
	if raw, given := r.URL.Query()["minutes"]; given {
		n, err := strconv.Atoi(raw[0])
		if err != nil || n < 1 || n > 1440 || len(raw) > 1 {
			s.problem(w, http.StatusBadRequest, "minutes must be one whole number from 1 to 1440")
			return
		}
		minutes = n
	}
	flow := ""
	if raw, given := r.URL.Query()["flow"]; given {
		if len(raw) > 1 || raw[0] == "" {
			s.problem(w, http.StatusBadRequest, "flow must be one flow id")
			return
		}
		flow = raw[0]
	}
	buckets, err := s.cfg.Fleet.Stats(r.Context(), r.PathValue("id"), flow, minutes)
	if err != nil {
		s.fleetError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, statsView(buckets))
}

func (s *server) createIntegration(w http.ResponseWriter, r *http.Request) {
	var req createIntegration
	if status, detail := decodeBody(w, r, &req, "id", "name", "source"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	switch {
	case req.Name == nil || strings.TrimSpace(*req.Name) == "":
		s.problem(w, http.StatusBadRequest, "name is required")
		return
	case utf8.RuneCountInString(*req.Name) > maxNameRunes:
		s.problem(w, http.StatusBadRequest, "name is longer than 100 characters")
		return
	case req.Source == nil || *req.Source == "":
		s.problem(w, http.StatusBadRequest, "source is required")
		return
	case len(*req.Source) > maxSourceBytes:
		s.problem(w, http.StatusRequestEntityTooLarge, "source is larger than 512 KiB")
		return
	}
	var id string
	if req.ID != nil {
		id = *req.ID
		if !ValidID(id) {
			s.problem(w, http.StatusBadRequest,
				"id must be lowercase letters, digits and hyphens, start with a letter, end with a letter or digit, and be at most 40 characters")
			return
		}
	} else if id = deriveID(*req.Name); id == "" {
		s.problem(w, http.StatusBadRequest, "no id can be derived from the name; give an id")
		return
	}

	detail, err := s.cfg.Design.Create(r.Context(), design.NewIntegration{ID: id, Name: *req.Name, Source: *req.Source})
	if errors.Is(err, fleet.ErrExists) {
		s.problem(w, http.StatusConflict, "an integration with the id "+id+" exists")
		return
	}
	if err != nil {
		s.designError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/integrations/"+id)
	s.ok(w, http.StatusCreated, detailView(detail))
}

// decodeBody reads the one JSON object a request body must hold into v. Its
// keys must be among fields, exactly: encoding/json matches keys without
// regard to case, the contract does not. It returns 0, or the status and
// detail of the Problem to answer with: 413 for a body that is too large,
// 400 for anything that is not exactly one JSON object of known fields.
func decodeBody(w http.ResponseWriter, r *http.Request, v any, fields ...string) (status int, detail string) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	var raw json.RawMessage
	err := dec.Decode(&raw)
	if err == nil {
		// One value and nothing after it.
		if _, err = dec.Token(); err == nil {
			return http.StatusBadRequest, "the body holds more than one JSON value"
		}
		if errors.Is(err, io.EOF) {
			err = nil
		}
	}
	if err != nil {
		return bodyError(err)
	}
	return decodeExact(raw, "the body", v, fields...)
}

// decodeExact reads one JSON object into v; its keys must be among fields,
// exactly. what names the object in the detail of a Problem.
func decodeExact(raw json.RawMessage, what string, v any, fields ...string) (status int, detail string) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil || object == nil {
		return http.StatusBadRequest, what + " must be a JSON object"
	}
	for _, key := range slices.Sorted(maps.Keys(object)) {
		if !slices.Contains(fields, key) {
			return http.StatusBadRequest, what + " has an unknown field " + strconv.Quote(key)
		}
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if err := strict.Decode(v); err != nil {
		return bodyError(err)
	}
	return 0, ""
}

// bodyError is the status and detail of the Problem for a body that cannot
// be decoded.
func bodyError(err error) (status int, detail string) {
	var tooLarge *http.MaxBytesError
	var syntax *json.SyntaxError
	var mistyped *json.UnmarshalTypeError
	switch {
	case errors.As(err, &tooLarge):
		return http.StatusRequestEntityTooLarge, "the body is too large: a source may be at most 512 KiB"
	case errors.Is(err, io.EOF):
		return http.StatusBadRequest, "the body is empty"
	case errors.As(err, &mistyped):
		if mistyped.Field == "" {
			return http.StatusBadRequest, "the body must be a JSON object"
		}
		return http.StatusBadRequest, "the field " + mistyped.Field + " has the wrong type"
	case errors.As(err, &syntax), errors.Is(err, io.ErrUnexpectedEOF):
		return http.StatusBadRequest, "the body is not valid JSON"
	case strings.HasPrefix(err.Error(), "json: unknown field "):
		// encoding/json has no type for this error; its text names the field.
		return http.StatusBadRequest, "the body has an " + strings.TrimPrefix(err.Error(), "json: ")
	default:
		return http.StatusBadRequest, "the body cannot be read as JSON"
	}
}

// fleetError answers for an error of the fleet: 404 for an integration that
// does not exist, 500 for the rest.
func (s *server) fleetError(w http.ResponseWriter, r *http.Request, err error) {
	if s.ungrantable(w, err) {
		return
	}
	if errors.Is(err, fleet.ErrNotFound) {
		s.problem(w, http.StatusNotFound, "there is no integration "+strconv.Quote(r.PathValue("id")))
		return
	}
	s.internal(w, r, err)
}
