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
// needs, its x-aif-role.
type operation struct {
	method string
	path   string
	role   auth.Role
}

// contractOperations reads every operation of the contract with its role.
// The contract is YAML; its layout is regular enough to be read by line: a
// path at two spaces, a method at four, x-aif-role at six.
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
	var out []operation
	path, method := "", ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "components:") {
			break
		}
		switch {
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
			method = ""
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
// x-aif-role says, so that no route is forgotten.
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

	params := strings.NewReplacer("{id}", "orders", "{version}", "1", "{sessionId}", "cs-x", "{changeId}", "cr-x",
		"{tokenId}", "tok-x", "{name}", "setbody")
	// The routes of slice 5 are in the contract before they are served; the
	// package that serves them removes this list.
	notYetServed := map[string]bool{
		"PUT /api/integrations/{id}/tracing":                           true,
		"GET /api/integrations/{id}/traces":                            true,
		"GET /api/integrations/{id}/traces/{traceId}":                  true,
		"GET /api/integrations/{id}/traces/{traceId}/states/{stateId}": true,
		"POST /api/integrations/{id}/traces/{traceId}/replay":          true,
		"GET /api/integrations/{id}/trace-events":                      true,
		"POST /api/integrations/{id}/sandbox-runs":                     true,
		"POST /api/chat/sessions/{sessionId}/shares":                   true,
	}
	checked := 0
	for _, op := range contractOperations(t) {
		name := op.method + " " + op.path
		if notYetServed[name] {
			continue
		}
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
	}
	if checked < 35 {
		t.Errorf("checked %d operations", checked)
	}
}
