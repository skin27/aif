package trace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// What a runtime's monitor listener serves of its message history (DIF's
// plan "messages over HTTP and a cursor on /history"):
//
//   - GET /history?status=...&last=N: the last transitions that match, a
//     JSON array; text errors. No token.
//   - GET /history?after=<cursor>&limit=N: a page forward from a cursor,
//     with next and more; JSON errors, 410 with oldest. No token.
//   - GET /inspect/timeline?exec=|message=&limit=N: the transitions of the
//     executions, in log order. The inspect token.
//   - GET /inspect/states/{id}?parent=true: the message at a state, masked
//     and capped. The inspect token.
//   - POST /replay: DIF's replay. The replay token.

// The statuses of DIF's history that end an execution, by the TraceStatus
// they are.
var endStatuses = map[string]string{
	"exchange.completed":       "completed",
	"exchange.handled":         "handled",
	"exchange.failed":          "failed",
	"exchange.rolled_back":     "rolled_back",
	"exchange.rollback_failed": "rollback_failed",
}

// endStatusList are the statuses that end an execution, in a fixed order.
var endStatusList = []string{"exchange.completed", "exchange.handled", "exchange.failed", "exchange.rolled_back", "exchange.rollback_failed"}

// statusReplayed is the status of the first state of an execution a replay
// started.
const statusReplayed = "replayed"

// difTransition is a transition as DIF's history answers it, without what
// it changed (never asked for).
type difTransition struct {
	ID            string    `json:"id"`
	Parent        string    `json:"parent"`
	Joins         []string  `json:"joins"`
	Exec          string    `json:"exec"`
	MessageID     string    `json:"messageId"`
	Flow          string    `json:"flow"`
	Version       string    `json:"version"`
	Step          string    `json:"step"`
	Kind          string    `json:"kind"`
	Scheme        string    `json:"scheme"`
	Link          int       `json:"link"`
	Status        string    `json:"status"`
	Time          time.Time `json:"time"`
	DurationNanos int64     `json:"durationNanos"`
	Error         string    `json:"error"`
	Detached      bool      `json:"detached"`
	Next          string    `json:"next"`
}

// end reports whether the transition ends its execution.
func (t difTransition) end() bool { _, ok := endStatuses[t.Status]; return ok }

// difPage is a page of /history?after=.
type difPage struct {
	Transitions []difTransition `json:"transitions"`
	Next        string          `json:"next"`
	More        bool            `json:"more"`
}

// difTimeline is the answer of /inspect/timeline.
type difTimeline struct {
	Transitions []difTransition `json:"transitions"`
	Truncated   bool            `json:"truncated"`
}

// difMessage is a message as /inspect/states answers it.
type difMessage struct {
	Headers    map[string]json.RawMessage `json:"headers"`
	Body       json.RawMessage            `json:"body"`
	BodyType   string                     `json:"bodyType"`
	Masked     []string                   `json:"masked"`
	Incomplete []string                   `json:"incomplete"`
	Truncated  []ValueCut                 `json:"truncated"`
}

// difSide is the parent of a state as /inspect/states answers it.
type difSide struct {
	State      string         `json:"state"`
	Transition *difTransition `json:"transition"`
	Message    *difMessage    `json:"message"`
	Error      string         `json:"error"`
}

// difState is the answer of /inspect/states/{id}.
type difState struct {
	State      string        `json:"state"`
	Transition difTransition `json:"transition"`
	Message    difMessage    `json:"message"`
	Parent     *difSide      `json:"parent"`
}

// difReplayRequest is DIF's replay request, for one state.
type difReplayRequest struct {
	MessageID string            `json:"messageId,omitempty"`
	Status    string            `json:"status,omitempty"`
	State     string            `json:"state"`
	From      string            `json:"from,omitempty"`
	After     bool              `json:"after,omitempty"`
	DryRun    bool              `json:"dryRun,omitempty"`
	Set       map[string]string `json:"set,omitempty"`
	Unset     []string          `json:"unset,omitempty"`
	Body      *string           `json:"body,omitempty"`
	TimeoutMS int               `json:"timeoutMs,omitempty"`
}

// difReplayItem is an item of DIF's replay report.
type difReplayItem struct {
	MessageID string   `json:"messageId"`
	Flow      string   `json:"flow"`
	Step      string   `json:"step"`
	After     bool     `json:"after"`
	State     string   `json:"state"`
	Warnings  []string `json:"warnings"`
	Skipped   string   `json:"skipped"`
	Outcome   string   `json:"outcome"`
	Error     string   `json:"error"`
	NewState  string   `json:"newState"`
	Steps     int      `json:"steps"`
}

// difReplayReport is DIF's replay report.
type difReplayReport struct {
	DryRun bool            `json:"dryRun"`
	Items  []difReplayItem `json:"items"`
}

// difError is a failed answer of a runtime: its status, the code of its
// JSON error (or "" for a text error), its detail, and for an expired
// cursor where to continue.
type difError struct {
	Status int
	Code   string
	Detail string
	Oldest string
}

func (e *difError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("the runtime answered %d %s: %s", e.Status, e.Code, e.Detail)
	}
	return fmt.Sprintf("the runtime answered %d: %s", e.Status, e.Detail)
}

// maxAnswerBytes bounds an answer of a runtime: a state with its parent
// holds at most 8 MiB of values, a timeline of 1,000 transitions about
// 400 KiB.
const maxAnswerBytes = 16 << 20

// maxDetailRunes bounds what of a runtime's error text is kept.
const maxDetailRunes = 300

// client asks the monitor listeners of runtimes.
type client struct {
	http *http.Client
}

// get asks a runtime and decodes its JSON answer into out. token is "" for
// a route without one.
func (c *client) get(ctx context.Context, base, path string, q url.Values, token string, out any) error {
	u := strings.TrimRight(base, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return c.do(ctx, http.MethodGet, u, token, nil, out)
}

// post sends JSON to a runtime and decodes its JSON answer into out.
func (c *client) post(ctx context.Context, base, path, token string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, strings.TrimRight(base, "/")+path, token, body, out)
}

func (c *client) do(ctx context.Context, method, u, token string, body []byte, out any) error {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxAnswerBytes {
		return fmt.Errorf("the runtime's answer is larger than %d bytes", maxAnswerBytes)
	}
	if resp.StatusCode/100 != 2 {
		return errorOf(resp.StatusCode, raw)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("the runtime's answer is not what DIF answers: %w", err)
	}
	return nil
}

// errorOf reads a failed answer: DIF's JSON error, or its text.
func errorOf(status int, raw []byte) *difError {
	e := &difError{Status: status}
	var j struct {
		Error  string `json:"error"`
		Detail string `json:"detail"`
		Oldest string `json:"oldest"`
	}
	if json.Unmarshal(raw, &j) == nil && j.Error != "" {
		e.Code, e.Detail, e.Oldest = j.Error, j.Detail, j.Oldest
	} else {
		e.Detail = strings.TrimSpace(string(raw))
	}
	e.Detail = cutRunes(oneLine(e.Detail), maxDetailRunes)
	return e
}

// asDIF returns the runtime's error in err, if it is one.
func asDIF(err error) (*difError, bool) {
	var d *difError
	ok := errors.As(err, &d)
	return d, ok
}

// timedOut reports whether err is a deadline that passed, of the request or
// of the runtime's own scan (504).
func timedOut(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne interface{ Timeout() bool }
	if errors.As(err, &ne) && ne.Timeout() {
		return true
	}
	d, ok := asDIF(err)
	return ok && d.Status == http.StatusGatewayTimeout
}

// oneLine makes text one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// cutRunes shortens s to at most n characters.
func cutRunes(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// itoa is strconv.Itoa.
func itoa(n int) string { return strconv.Itoa(n) }
