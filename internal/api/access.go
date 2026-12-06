package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/skin27/aif/internal/auth"
)

// The bounds of a new token.
const maxTokenNameRunes = 100

// caller is the identity of a request, which the middleware put there.
func caller(r *http.Request) auth.Identity {
	id, _ := auth.FromContext(r.Context())
	return id
}

func (s *server) getSessionInfo(w http.ResponseWriter, r *http.Request) {
	s.ok(w, http.StatusOK, sessionInfoView(s.cfg.Auth.Mode(), caller(r)))
}

// login sends a browser to the issuer. In open mode there is nothing to
// sign in to: 404.
func (s *server) login(w http.ResponseWriter, r *http.Request) {
	location, cookie, err := s.cfg.Auth.BeginLogin(r.Context(), r.URL.Query().Get("redirect"))
	switch {
	case errors.Is(err, auth.ErrNotOIDC):
		s.problem(w, http.StatusNotFound, "the Factory runs in open mode: nobody signs in")
		return
	case err != nil:
		s.log.Warn("sign-in not started: the issuer cannot be reached", "error", err)
		s.problem(w, http.StatusServiceUnavailable, "the issuer cannot be reached; try again shortly")
		return
	}
	http.SetCookie(w, cookie)
	redirect(w, location)
}

// loginCallback ends a sign-in, and sends the browser on: to the path of the
// sign-in with a session, or to /?authError=<word> without one.
func (s *server) loginCallback(w http.ResponseWriter, r *http.Request) {
	done, err := s.cfg.Auth.FinishLogin(r.Context(), r)
	switch {
	case errors.Is(err, auth.ErrNotOIDC):
		s.problem(w, http.StatusNotFound, "the Factory runs in open mode: nobody signs in")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	http.SetCookie(w, s.cfg.Auth.ClearLoginCookie())
	if done.Session != nil {
		http.SetCookie(w, done.Session)
	}
	redirect(w, done.Redirect)
}

// redirect answers 302 to a location as it is: http.Redirect would clean a
// path, and a location of the sign-in was checked already.
func redirect(w http.ResponseWriter, location string) {
	w.Header().Set("Location", location)
	w.WriteHeader(http.StatusFound)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	clear, err := s.cfg.Auth.Logout(r)
	if err != nil {
		// The session still counts: saying it ended would be a lie.
		s.log.Error("a session was not ended", "error", err)
		s.problem(w, http.StatusServiceUnavailable, "the session could not be ended; try again")
		return
	}
	if clear {
		http.SetCookie(w, s.cfg.Auth.ClearSessionCookie())
	}
	w.WriteHeader(http.StatusNoContent)
}

// whose reads the filter `user` of a list: the caller's own when absent,
// every user's (all, for `*`), or a user's id. Another user's, or everyone's,
// is an admin's only: anyone else gets 403. The id of a caller is never
// empty; if it were, it would be nobody's list, never everyone's.
func (s *server) whose(w http.ResponseWriter, r *http.Request, what string) (userID string, all, ok bool) {
	id := caller(r)
	if id.User.ID == "" {
		auth.Forbidden(w, "the request is no user's", "")
		return "", false, false
	}
	values, given := r.URL.Query()["user"]
	if !given {
		return id.User.ID, false, true
	}
	if len(values) != 1 || values[0] == "" {
		s.problem(w, http.StatusBadRequest, "user must be given once: a user id, or *")
		return "", false, false
	}
	want := values[0]
	if want == id.User.ID {
		return want, false, true
	}
	if !id.Has(auth.Admin) {
		auth.Forbidden(w, "only an admin reads "+what+" of another user, or of every user", "user")
		return "", false, false
	}
	if want == "*" {
		return "", true, true
	}
	return want, false, true
}

func (s *server) listTokens(w http.ResponseWriter, r *http.Request) {
	userID, all, ok := s.whose(w, r, "the tokens")
	if !ok {
		return
	}
	var list []auth.Token
	var err error
	if all {
		list, err = s.cfg.Auth.AllTokens(r.Context())
	} else {
		list, err = s.cfg.Auth.Tokens(r.Context(), userID)
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	out := tokenList{Tokens: make([]tokenView, 0, len(list))}
	for _, t := range list {
		out.Tokens = append(out.Tokens, tokenViewOf(t))
	}
	s.ok(w, http.StatusOK, out)
}

func (s *server) createToken(w http.ResponseWriter, r *http.Request) {
	id := caller(r)
	if id.ByToken() {
		auth.Forbidden(w, "a new token needs a signed-in session, not a token: a token cannot make tokens that outlive it", "")
		return
	}
	if !s.cfg.Auth.HasTokens() {
		s.problem(w, http.StatusServiceUnavailable, "the Factory runs without personal access tokens")
		return
	}
	var req struct {
		Name          *string   `json:"name"`
		Roles         *[]string `json:"roles"`
		ExpiresInDays *int      `json:"expiresInDays"`
	}
	if status, detail := decodeBody(w, r, &req, "name", "roles", "expiresInDays"); status != 0 {
		s.problem(w, status, detail)
		return
	}
	switch {
	case req.Name == nil || *req.Name == "":
		s.problemAbout(w, http.StatusBadRequest, "", "name is required", "name", "")
		return
	case utf8.RuneCountInString(*req.Name) > maxTokenNameRunes:
		s.problemAbout(w, http.StatusBadRequest, "", "name is longer than 100 characters", "name", "")
		return
	case req.Roles == nil || len(*req.Roles) == 0:
		s.problemAbout(w, http.StatusBadRequest, "", "roles is required: at least one of viewer, operator, approver, admin", "roles", "")
		return
	case req.ExpiresInDays == nil || *req.ExpiresInDays < 1 || *req.ExpiresInDays > auth.MaxTokenDays:
		s.problemAbout(w, http.StatusBadRequest, "", "expiresInDays is required: 1 to 365", "expiresInDays", "")
		return
	}
	roles := make([]auth.Role, 0, len(*req.Roles))
	for _, raw := range *req.Roles {
		role := auth.Role(raw)
		if !role.Valid() {
			s.problemAbout(w, http.StatusBadRequest, "", strconv.Quote(raw)+" is not a role: viewer, operator, approver or admin", "roles", "")
			return
		}
		if slices.Contains(roles, role) {
			s.problemAbout(w, http.StatusBadRequest, "", "roles names "+raw+" twice", "roles", "")
			return
		}
		roles = append(roles, role)
	}
	t, value, err := s.cfg.Auth.CreateToken(r.Context(), id, *req.Name, roles, *req.ExpiresInDays)
	var roleErr *auth.RoleError
	switch {
	case errors.As(err, &roleErr):
		auth.Forbidden(w, "a token gets roles its maker has; you do not have the role "+string(roleErr.Role), "roles")
		return
	case errors.Is(err, auth.ErrNeedsSession):
		auth.Forbidden(w, err.Error(), "")
		return
	case errors.Is(err, auth.ErrTokenLimit):
		s.problem(w, http.StatusConflict, err.Error()+"; delete one first")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	s.ok(w, http.StatusCreated, createdToken{tokenView: tokenViewOf(t), Token: value})
}

func (s *server) deleteToken(w http.ResponseWriter, r *http.Request) {
	id := caller(r)
	tokenID := r.PathValue("tokenId")
	missing := func() { s.problem(w, http.StatusNotFound, "there is no token "+strconv.Quote(tokenID)) }
	t, err := s.cfg.Auth.TokenByID(r.Context(), tokenID)
	switch {
	case errors.Is(err, auth.ErrTokenNotFound):
		missing()
		return
	case err != nil:
		s.internal(w, r, err)
		return
	case t.User.ID != id.User.ID && !id.Has(auth.Admin):
		// Another user's token is not there for anyone but an admin.
		missing()
		return
	}
	if err := s.cfg.Auth.DeleteToken(r.Context(), tokenID); err != nil {
		if errors.Is(err, auth.ErrTokenNotFound) {
			missing()
			return
		}
		s.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
