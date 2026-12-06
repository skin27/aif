package api

import (
	"net"
	"net/http"
	"strings"
	"time"
)

// guard is the rule of slice 1 that keeps other sites out, kept beside the
// authentication of slice 6, and bounds every answer. The API changes what
// runs, and in open mode it has no login, so:
//
//   - a request must name a loopback host, unless remote access was allowed.
//     A web page elsewhere can point a name of its own at 127.0.0.1; its
//     requests then carry that name, and are refused here;
//   - a request that changes something must not come from a page of another
//     origin. Browsers say so in Sec-Fetch-Site and Origin; clients that are
//     not browsers send neither and pass.
//
// Both refusals are a 403 Problem, which the contract does not list: a
// client that follows the contract never sees one.
func (s *server) guard(next http.Handler) http.Handler {
	crossOrigin := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout)); err != nil {
			s.log.Debug("no write deadline", "error", err)
		}
		if !s.cfg.AllowRemote && !loopbackHost(r.Host) {
			s.problem(w, http.StatusForbidden, "the Factory only answers requests to a loopback host; start it with --allow-remote to lift that")
			return
		}
		if err := crossOrigin.Check(r); err != nil {
			s.problem(w, http.StatusForbidden, "a request from another origin cannot change anything")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hostGuard is the first rule of guard alone, for /mcp: that endpoint
// refuses every request with an Origin itself, with a Problem of the
// contract, and its clients are not browsers.
func (s *server) hostGuard(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.AllowRemote && !loopbackHost(r.Host) {
			s.problem(w, http.StatusForbidden, "the Factory only answers requests to a loopback host; start it with --allow-remote to lift that")
			return
		}
		next(w, r)
	})
}

// loopbackHost reports whether the Host of a request names this machine
// itself: localhost, a name under .localhost, or a loopback address.
func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
