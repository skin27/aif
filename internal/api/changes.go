package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/skin27/aif/internal/auth"
	changereq "github.com/skin27/aif/internal/changes"
)

var changeStatuses = []string{changereq.StatusPending, changereq.StatusExecuted, changereq.StatusFailed, changereq.StatusRejected, changereq.StatusStale}

func (s *server) listChanges(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	var status, integration string
	if values, given := query["status"]; given {
		if len(values) != 1 || !slices.Contains(changeStatuses, values[0]) {
			s.problem(w, http.StatusBadRequest, "status must be one of pending, executed, failed, rejected or stale")
			return
		}
		status = values[0]
	}
	if values, given := query["integration"]; given {
		if len(values) != 1 || !ValidID(values[0]) {
			s.problem(w, http.StatusBadRequest, "integration must be one integration id")
			return
		}
		integration = values[0]
	}
	list, err := s.cfg.Changes.List(r.Context(), status, integration)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := changeRequestList{Changes: make([]changeRequest, 0, len(list))}
	payloads := caller(r).HasPayloads()
	for _, c := range list {
		out.Changes = append(out.Changes, changeViewOf(c, false, payloads))
	}
	s.ok(w, http.StatusOK, out)
}

func (s *server) getChange(w http.ResponseWriter, r *http.Request) {
	c, err := s.cfg.Changes.Get(r.Context(), r.PathValue("changeId"))
	if err != nil {
		s.changeError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, changeView(c, caller(r).HasPayloads()))
}

func (s *server) approveChange(w http.ResponseWriter, r *http.Request) {
	if caller(r).ByToken() {
		auth.Forbidden(w, decisionNeedsSession, "")
		return
	}
	var req struct {
		PayloadHash *string `json:"payloadHash"`
	}
	if status, detail := decodeBody(w, r, &req, "payloadHash"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	if req.PayloadHash == nil || *req.PayloadHash == "" {
		s.problem(w, http.StatusBadRequest, "payloadHash is required: the hash of the change request as it was shown")
		return
	}
	c, err := s.cfg.Changes.Approve(r.Context(), r.PathValue("changeId"), *req.PayloadHash)
	if err != nil {
		s.changeError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, changeView(c, caller(r).HasPayloads()))
}

// decisionNeedsSession is why a decision by a token is refused.
const decisionNeedsSession = "a decision needs a signed-in session, not a token: an agent that holds a token cannot decide what it proposed"

// mayReject reports whether the caller may reject a change request: an
// approver any; an operator one proposed by the assistant in a conversation
// of their own, which withdraws it.
func mayReject(id auth.Identity, c changereq.Change) bool {
	if id.Has(auth.Approver) {
		return true
	}
	return c.RequestedBy.Kind == changereq.ByAssistant && c.RequestedBy.User.ID == id.User.ID
}

func (s *server) rejectChange(w http.ResponseWriter, r *http.Request) {
	id := caller(r)
	if id.ByToken() {
		auth.Forbidden(w, decisionNeedsSession, "")
		return
	}
	if !id.Has(auth.Approver) {
		c, err := s.cfg.Changes.Get(r.Context(), r.PathValue("changeId"))
		if err != nil {
			s.changeError(w, r, err)
			return
		}
		if !mayReject(id, c) {
			auth.Forbidden(w, "needs the role approver: an operator withdraws only what the assistant proposed in a conversation of their own", "")
			return
		}
	}
	var req struct {
		Reason *string `json:"reason"`
	}
	// The body is optional.
	if r.ContentLength != 0 {
		if status, detail := decodeBody(w, r, &req, "reason"); status != 0 && detail != "the body is empty" {
			s.problem(w, status, detail)
			return
		}
	}
	reason := ""
	if req.Reason != nil {
		reason = *req.Reason
	}
	if utf8.RuneCountInString(reason) > changereq.MaxReasonRunes {
		s.problem(w, http.StatusBadRequest, "reason is longer than 500 characters")
		return
	}
	c, err := s.cfg.Changes.Reject(r.Context(), r.PathValue("changeId"), reason)
	if err != nil {
		s.changeError(w, r, err)
		return
	}
	s.ok(w, http.StatusOK, changeView(c, caller(r).HasPayloads()))
}

// changeError answers for an error of the change requests.
func (s *server) changeError(w http.ResponseWriter, r *http.Request, err error) {
	var conflict *changereq.ConflictError
	switch {
	case errors.As(err, &conflict):
		s.problemWith(w, http.StatusConflict, conflict.Title, conflict.Detail, "", nil)
	case errors.Is(err, changereq.ErrNeedsPayloads):
		auth.Forbidden(w, auth.PayloadsDetail+": the replay sets or removes headers, which the approver sees", "")
	case errors.Is(err, changereq.ErrNotFound):
		s.problem(w, http.StatusNotFound, "there is no change request "+strconv.Quote(r.PathValue("changeId")))
	default:
		s.internal(w, r, err)
	}
}
