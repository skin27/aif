package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"unicode/utf8"

	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
)

func (s *server) listVersions(w http.ResponseWriter, r *http.Request) {
	versions, err := s.cfg.Design.Versions(r.Context(), r.PathValue("id"))
	if err != nil {
		s.designError(w, r, err)
		return
	}
	out := versionList{Versions: make([]versionSummary, 0, len(versions))}
	for _, v := range versions {
		out.Versions = append(out.Versions, versionSummaryView(v))
	}
	s.ok(w, http.StatusOK, out)
}

func (s *server) getVersion(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("version")
	number, err := strconv.Atoi(raw)
	if err != nil || number < 1 || raw != strconv.Itoa(number) {
		s.problem(w, http.StatusNotFound, "there is no version "+strconv.Quote(raw))
		return
	}
	v, err := s.cfg.Design.Version(r.Context(), r.PathValue("id"), number)
	if err != nil {
		s.designError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, versionDetailView(v))
}

func (s *server) getDraft(w http.ResponseWriter, r *http.Request) {
	d, err := s.cfg.Design.Draft(r.Context(), r.PathValue("id"))
	if err != nil {
		s.designError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, draftView(d))
}

// baseVersion checks the optional baseVersion of a request.
func baseVersion(v *int) (status int, detail string) {
	if v != nil && *v < 1 {
		return http.StatusBadRequest, "baseVersion must be a version number, from 1"
	}
	return 0, ""
}

func (s *server) putDraft(w http.ResponseWriter, r *http.Request) {
	var req putDraft
	if status, detail := decodeBody(w, r, &req, "baseVersion", "source"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	switch {
	case req.Source == nil || *req.Source == "":
		s.problem(w, http.StatusBadRequest, "source is required")
		return
	case len(*req.Source) > maxSourceBytes:
		s.problem(w, http.StatusRequestEntityTooLarge, "source is larger than 512 KiB")
		return
	}
	if status, detail := baseVersion(req.BaseVersion); status != 0 {
		s.problem(w, status, detail)
		return
	}
	d, err := s.cfg.Design.PutDraft(r.Context(), r.PathValue("id"), *req.Source, req.BaseVersion)
	if err != nil {
		s.designError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, draftView(d))
}

func (s *server) discardDraft(w http.ResponseWriter, r *http.Request) {
	if err := s.cfg.Design.DiscardDraft(r.Context(), r.PathValue("id")); err != nil {
		s.designError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) editDraft(w http.ResponseWriter, r *http.Request) {
	var req editRequest
	if status, detail := decodeBody(w, r, &req, "baseVersion", "edits"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	if status, detail := baseVersion(req.BaseVersion); status != 0 {
		s.problem(w, status, detail)
		return
	}
	switch {
	case req.Edits == nil:
		s.problem(w, http.StatusBadRequest, "edits is required")
		return
	case len(req.Edits) == 0:
		s.problem(w, http.StatusBadRequest, "edits must hold at least one edit")
		return
	case len(req.Edits) > design.MaxEdits:
		s.problem(w, http.StatusBadRequest, "edits may hold at most 100 edits")
		return
	}
	edits := make([]dil.Edit, 0, len(req.Edits))
	for i, raw := range req.Edits {
		e, detail := readEdit(raw)
		if detail != "" {
			s.problem(w, http.StatusBadRequest, "edit "+strconv.Itoa(i+1)+": "+detail)
			return
		}
		edits = append(edits, e)
	}
	d, err := s.cfg.Design.EditDraft(r.Context(), r.PathValue("id"), req.BaseVersion, edits)
	if err != nil {
		s.designError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, draftView(d))
}

// readEdit reads one Edit of the contract, or says what is wrong with it.
func readEdit(raw json.RawMessage) (dil.Edit, string) {
	var head struct {
		Op *string `json:"op"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return dil.Edit{}, "must be a JSON object"
	}
	fields := []string{"op", "flow", "step", "option"}
	switch {
	case head.Op == nil:
		return dil.Edit{}, "op is required"
	case *head.Op == dil.OpSetOption:
		fields = append(fields, "value")
	case *head.Op == dil.OpRemoveOption:
	default:
		return dil.Edit{}, "op must be setOption or removeOption"
	}
	var e edit
	if status, detail := decodeExact(raw, "it", &e, fields...); status != 0 {
		return dil.Edit{}, detail
	}
	out := dil.Edit{Op: *e.Op}
	for _, f := range []struct {
		name string
		v    *string
		dst  *string
	}{{"flow", e.Flow, &out.Flow}, {"step", e.Step, &out.Step}, {"option", e.Option, &out.Option}} {
		if f.v == nil || *f.v == "" {
			return dil.Edit{}, f.name + " is required"
		}
		*f.dst = *f.v
	}
	if out.Op == dil.OpSetOption {
		value, detail := scalarLiteral(e.Value)
		if detail != "" {
			return dil.Edit{}, detail
		}
		out.Value = value
	}
	return out, ""
}

// scalarLiteral checks that a value is a string, number or boolean and
// returns its literal as DIF writes it.
func scalarLiteral(raw json.RawMessage) (json.RawMessage, string) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, "value is required"
	}
	switch raw[0] {
	case '"':
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return nil, "value is not a string"
		}
		return dil.StringLiteral(text), ""
	case 't', 'f':
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, "value is not a boolean"
		}
		return json.RawMessage(strconv.FormatBool(b)), ""
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		var n json.Number
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, "value is not a number"
		}
		return json.RawMessage(n.String()), ""
	default:
		return nil, "value must be a string, a number or a boolean"
	}
}

func (s *server) saveDraft(w http.ResponseWriter, r *http.Request) {
	var req saveDraft
	if status, detail := decodeBody(w, r, &req, "message"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	message := ""
	if req.Message != nil {
		message = *req.Message
	}
	if utf8.RuneCountInString(message) > maxMessageRunes {
		s.problem(w, http.StatusBadRequest, "message is longer than 500 characters")
		return
	}
	v, err := s.cfg.Design.SaveDraft(r.Context(), r.PathValue("id"), message)
	if err != nil {
		s.designError(w, r, err)
		return
	}
	w.Header().Set("Location", "/api/integrations/"+r.PathValue("id")+"/versions/"+strconv.Itoa(v.Number))
	s.ok(w, http.StatusCreated, versionDetailView(v))
}

func (s *server) deployVersion(w http.ResponseWriter, r *http.Request) {
	var req deployRequest
	if status, detail := decodeBody(w, r, &req, "version"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	if req.Version == nil || *req.Version < 1 {
		s.problem(w, http.StatusBadRequest, "version is required: a version number, from 1")
		return
	}
	summary, err := s.cfg.Design.Deploy(r.Context(), r.PathValue("id"), *req.Version)
	if err != nil {
		s.designError(w, r, err)
		return
	}
	s.ok(w, http.StatusAccepted, summaryView(summary))
}

// revisionPattern is the Revision of the contract.
var revisionPattern = regexp.MustCompile(`^([1-9][0-9]*|draft)$`)

func (s *server) getDiff(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	revs := make([]string, 2)
	for i, name := range []string{"from", "to"} {
		values := query[name]
		if len(values) != 1 || !revisionPattern.MatchString(values[0]) || len(values[0]) > 10 {
			s.problem(w, http.StatusBadRequest, name+" is required, once: a version number or draft")
			return
		}
		revs[i] = values[0]
	}
	d, err := s.cfg.Design.Diff(r.Context(), r.PathValue("id"), revs[0], revs[1])
	if err != nil {
		s.designError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, diffView(d))
}
