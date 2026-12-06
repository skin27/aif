package api

import (
	"bufio"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/skin27/aif/internal/auth"
)

// operation is one operation of api/openapi.yaml and the least role it
// needs, its x-aif-role; payloads says that it needs access to payloads
// too, its x-aif-payloads.
type operation struct {
	method   string
	path     string
	role     auth.Role
	payloads bool
}

// contractOperations reads every operation of the contract with its role.
// The contract is YAML; its layout is regular enough to be read by line: a
// path at two spaces, a method at four, x-aif-role at six, and
// x-aif-payloads, when there is one, on the line after it.
func contractOperations(t *testing.T) []operation {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pathLine := regexp.MustCompile(`^  (/[^:]*):\s*$`)
	methodLine := regexp.MustCompile(`^    (get|put|post|delete|patch):\s*$`)
	roleLine := regexp.MustCompile(`^      x-aif-role:\s*(\S+)\s*$`)
	payloadsLine := regexp.MustCompile(`^      x-aif-payloads:\s*true\s*$`)
	var out []operation
	path, method := "", ""
	afterRole := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "components:") {
			break
		}
		after := afterRole
		afterRole = false
		switch {
		case payloadsLine.MatchString(line) && after:
			out[len(out)-1].payloads = true
		case pathLine.MatchString(line):
			path, method = pathLine.FindStringSubmatch(line)[1], ""
		case methodLine.MatchString(line):
			method = strings.ToUpper(methodLine.FindStringSubmatch(line)[1])
		case roleLine.MatchString(line) && path != "" && method != "":
			role := roleLine.FindStringSubmatch(line)[1]
			if role == "none" {
				role = ""
			}
			out = append(out, operation{method: method, path: path, role: auth.Role(role)})
			method, afterRole = "", true
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(out) < 40 {
		t.Fatalf("read %d operations of the contract; its layout changed?", len(out))
	}
	return out
}

// peek sends a request and reads the body of an answer that is not 2xx
// only: a stream (/api/events) is left at its headers.
func (e *accessEnv) peek(t *testing.T, c *http.Client, token, method, path, body string) answer {
	t.Helper()
	req, err := http.NewRequest(method, e.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{}
	if c != nil {
		client.Jar = c.Jar
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := answer{status: resp.StatusCode, header: resp.Header}
	if resp.StatusCode >= 300 {
		out.body, _ = io.ReadAll(resp.Body)
	}
	return out
}

// lower is the role just below another, whose holder must be refused.
func lower(r auth.Role) auth.Role {
	list := r.List()
	if len(list) < 2 {
		return auth.None
	}
	return list[len(list)-2]
}

// TestEveryRouteNeedsItsRole: every operation of the contract answers 401
// without credentials and 403 to a user whose role is just too low, as its
// x-aif-role says, so that no route is forgotten; and every operation with
// x-aif-payloads answers 403 to a user with the role but without access to
// payloads, and passes that check with it.
func TestEveryRouteNeedsItsRole(t *testing.T) {
	env := newAccessEnv(t)
	browsers := map[auth.Role]*http.Client{}
	for _, r := range append([]auth.Role{auth.None}, auth.Roles...) {
		browsers[r] = env.signIn(t, "u-"+string(r)+"x", r).Client
	}
	// A token whose user lost every role since it was made.
	viewer := env.signIn(t, "u-demoted", auth.Viewer)
	_, demoted := env.token(t, viewer, `["viewer"]`, 30)
	env.signIn(t, "u-demoted", auth.None)
	_, viewerToken := env.token(t, env.signIn(t, "u-viewer-token", auth.Viewer), `["viewer"]`, 30)

	// With the role and access to payloads.
	withPayloads := map[auth.Role]*http.Client{}
	for _, r := range auth.Roles {
		withPayloads[r] = env.signInWithPayloads(t, "u-"+string(r)+"-payloads", r).Client
	}

	params := strings.NewReplacer("{id}", "orders", "{version}", "1", "{sessionId}", "cs-x", "{changeId}", "cr-x",
		"{tokenId}", "tok-x", "{name}", "setbody", "{traceId}", "t1.x", "{stateId}", "1.2.3")
	checked, payloads := 0, 0
	for _, op := range contractOperations(t) {
		name := op.method + " " + op.path
		path := params.Replace(op.path)
		body := ""
		if op.method == http.MethodPost || op.method == http.MethodPut {
			body = `{}`
		}
		if op.role == auth.None {
			if a := env.call(t, nil, "", op.method, path, body); a.status == http.StatusUnauthorized || a.status == http.StatusForbidden {
				t.Errorf("%s needs no credentials, but answers %d", name, a.status)
			}
			continue
		}
		checked++
		a := env.call(t, nil, "", op.method, path, body)
		if a.status != http.StatusUnauthorized || a.json(t)["code"] != "unauthenticated" || !strings.HasPrefix(a.header.Get("WWW-Authenticate"), `Bearer realm="aif"`) {
			t.Errorf("%s without credentials: %d %s", name, a.status, a.body)
		}
		var low answer
		if op.path == "/mcp" {
			low = env.call(t, nil, demoted, op.method, path, body)
		} else {
			low = env.call(t, browsers[lower(op.role)], "", op.method, path, body)
		}
		if low.status != http.StatusForbidden || low.json(t)["code"] != "forbidden" || !strings.Contains(low.json(t)["detail"].(string), string(op.role)) {
			t.Errorf("%s as %q: %d %s", name, lower(op.role), low.status, low.body)
		}
		// The exact role passes the role check, so that a route wrapped with a
		// higher role than its x-aif-role fails here. What follows may refuse
		// for its own reasons (no such thing, a bad body), but never with 401,
		// nor with a 403 about a role.
		var exact answer
		if op.path == "/mcp" {
			exact = env.peek(t, nil, viewerToken, op.method, path, body)
		} else {
			exact = env.peek(t, browsers[op.role], "", op.method, path, body)
		}
		if exact.status == http.StatusUnauthorized || (exact.status == http.StatusForbidden && strings.Contains(string(exact.body), "needs the role")) {
			t.Errorf("%s as %q: %d %s", name, op.role, exact.status, exact.body)
		}
		if !op.payloads {
			continue
		}
		// The role without access to payloads is refused; with it, the
		// check passes, whatever follows.
		payloads++
		if exact.status != http.StatusForbidden || !strings.Contains(string(exact.body), "needs access to payloads") ||
			!strings.Contains(string(exact.body), `"code":"forbidden"`) {
			t.Errorf("%s as %q without access to payloads: %d %s", name, op.role, exact.status, exact.body)
		}
		with := env.peek(t, withPayloads[op.role], "", op.method, path, body)
		if with.status == http.StatusUnauthorized || (with.status == http.StatusForbidden &&
			(strings.Contains(string(with.body), "needs the role") || strings.Contains(string(with.body), "needs access to payloads"))) {
			t.Errorf("%s as %q with access to payloads: %d %s", name, op.role, with.status, with.body)
		}
	}
	if checked < 40 {
		t.Errorf("checked %d operations", checked)
	}
	if payloads != 2 {
		t.Errorf("checked %d operations that need access to payloads, want the 2 of the contract", payloads)
	}
}
