package auth

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// The codes of the Problems of this package.
const (
	CodeUnauthenticated = "unauthenticated"
	CodeForbidden       = "forbidden"
)

// Require serves h only to a request whose identity has the role want: one
// that is not authenticated (or carries a token that is not valid) gets 401
// with `code: unauthenticated`, one without the role 403 with `code:
// forbidden` and a detail that names the role. The identity is put in the
// request's context by Service.Middleware; a request without one is not
// authenticated. Require(None, h) is h.
//
// Every route of the API goes through it, those of every package: it is the
// one place a role is checked.
func Require(want Role, h http.Handler) http.Handler {
	if want == None {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := FromContext(r.Context())
		if !id.Authenticated() {
			Unauthenticated(w, id.BadToken)
			return
		}
		if !id.Role.Includes(want) {
			Forbidden(w, "needs the role "+string(want), "")
			return
		}
		h.ServeHTTP(w, r)
	})
}

// RequirePayloads is Require, and serves h only to a request that has
// access to payloads too: one with the role but without that access gets 403
// with `code: forbidden` and "needs access to payloads". It is the check of
// every operation with `x-aif-payloads: true`; a handler that needs it only
// for some requests asks Identity.HasPayloads and answers with
// ForbidPayloads.
func RequirePayloads(want Role, h http.Handler) http.Handler {
	return Require(want, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, _ := FromContext(r.Context()); !id.HasPayloads() {
			ForbidPayloads(w)
			return
		}
		h.ServeHTTP(w, r)
	}))
}

// RequirePayloadsFunc is RequirePayloads for a handler function.
func RequirePayloadsFunc(want Role, h http.HandlerFunc) http.HandlerFunc {
	return RequirePayloads(want, h).ServeHTTP
}

// ForbidPayloads answers 403 with `code: forbidden`: the request lacks
// access to payloads.
func ForbidPayloads(w http.ResponseWriter) {
	Forbidden(w, PayloadsDetail, "")
}

// PayloadsDetail is the detail of a 403 for a request without access to
// payloads.
const PayloadsDetail = "needs access to payloads"

// RequireFunc is Require for a handler function.
func RequireFunc(want Role, h http.HandlerFunc) http.HandlerFunc {
	return Require(want, h).ServeHTTP
}

// Unauthenticated answers 401 with `code: unauthenticated` and the header
// WWW-Authenticate of the contract; badToken says that the request carried
// a token that is not valid.
func Unauthenticated(w http.ResponseWriter, badToken bool) {
	challenge := `Bearer realm="aif"`
	detail := "sign in, or send a personal access token as Authorization: Bearer <token>"
	if badToken {
		challenge += `, error="invalid_token"`
		detail = "the token is not valid: it is unknown, expired or deleted"
	}
	w.Header().Set("WWW-Authenticate", challenge)
	WriteProblem(w, http.StatusUnauthorized, detail, CodeUnauthenticated, "")
}

// Forbidden answers 403 with `code: forbidden`: detail names the role that
// is needed or the rule that refuses, field the field of the request it is
// about, if any.
func Forbidden(w http.ResponseWriter, detail, field string) {
	WriteProblem(w, http.StatusForbidden, detail, CodeForbidden, field)
}

// problem is the Problem of api/openapi.yaml, with the fields this package
// fills in.
type problem struct {
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
	Field  string `json:"field,omitempty"`
	Code   string `json:"code,omitempty"`
}

// WriteProblem answers with a Problem.
func WriteProblem(w http.ResponseWriter, status int, detail, code, field string) {
	body, err := json.Marshal(problem{Title: http.StatusText(status), Status: status, Detail: detail, Code: code, Field: field})
	if err != nil {
		// A Problem of strings always encodes.
		body = []byte(`{"title":"Internal Server Error","status":500}`)
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	if _, err := w.Write(append(body, '\n')); err != nil {
		slog.Debug("problem not written", "error", err)
	}
}
