// Package runtime is the HTTP client of the monitor port of a DIF runtime.
// It reads; a runtime's monitor port takes no commands from the Factory.
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxStatusBytes bounds what one /status answer may hold.
const maxStatusBytes = 4 << 20

// Status is what a runtime answers on /status, as far as the Factory uses
// it. See api/README.md for what a real runtime sends.
type Status struct {
	Ready    bool   `json:"ready"`
	Started  bool   `json:"started"`
	Stopping bool   `json:"stopping"`
	Active   int64  `json:"active"`
	Queued   int64  `json:"queued"`
	Flows    []Flow `json:"flows"`
	// History is the state of its message history; nil when it keeps none.
	History *HistoryStatus `json:"history,omitempty"`
}

// HistoryStatus is the history object of /status: how large the message
// history is and how far back it goes. Oldest is zero when it does not say.
type HistoryStatus struct {
	Segments int       `json:"segments"`
	Bytes    int64     `json:"bytes"`
	Records  int64     `json:"records"`
	Dropped  int64     `json:"dropped"`
	Failed   bool      `json:"failed"`
	Oldest   time.Time `json:"oldest"`
}

// Flow is one flow of a Status. The counts are per runtime process and start
// at zero with it. A time that never was is the zero time.
type Flow struct {
	ID                string    `json:"ID"`
	Group             string    `json:"group"`
	State             string    `json:"State"`
	Since             time.Time `json:"Since"`
	Completed         int64     `json:"Completed"`
	Failed            int64     `json:"Failed"`
	Source            string    `json:"Source"`
	InFlight          int64     `json:"InFlight"`
	DurationNanos     int64     `json:"DurationNanos"`
	LastCompleted     time.Time `json:"LastCompleted"`
	LastFailed        time.Time `json:"LastFailed"`
	MaxDurationNanos  int64     `json:"MaxDurationNanos"`
	LastDurationNanos int64     `json:"LastDurationNanos"`
}

// Client reads monitor ports. One Client serves every runtime; it is safe
// for concurrent use.
type Client struct {
	http *http.Client
}

// NewClient returns a Client. timeout bounds one whole request and is the
// upper limit for calls whose context has no earlier deadline.
func NewClient(timeout time.Duration) *Client { return NewClientWith(timeout, nil) }

// NewClientWith returns a Client that reaches monitor ports through
// transport, such as the Kubernetes API server's, whose pod proxy the
// monitor URLs then name; nil is a transport of its own that reaches them
// directly.
func NewClientWith(timeout time.Duration, transport http.RoundTripper) *Client {
	if transport == nil {
		transport = &http.Transport{
			Proxy:                 nil, // a monitor port is reached directly, never through a proxy
			DialContext:           (&net.Dialer{Timeout: timeout}).DialContext,
			ResponseHeaderTimeout: timeout,
			MaxIdleConnsPerHost:   2,
			IdleConnTimeout:       30 * time.Second,
		}
	}
	return &Client{http: &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse // a monitor port does not redirect
		},
	}}
}

// Close drops the idle connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// Status reads /status of the runtime at baseURL.
func (c *Client) Status(ctx context.Context, baseURL string) (Status, error) {
	body, err := c.get(ctx, baseURL, "/status", http.StatusOK)
	if err != nil {
		return Status{}, err
	}
	var st Status
	if err := json.Unmarshal(body, &st); err != nil {
		return Status{}, fmt.Errorf("status: decode: %w", err)
	}
	return st, nil
}

// Ready reports whether /readyz of the runtime at baseURL answers 200. A
// runtime that answers 503 is not ready and no error.
func (c *Client) Ready(ctx context.Context, baseURL string) (bool, error) {
	if _, err := c.get(ctx, baseURL, "/readyz", http.StatusOK); err != nil {
		var se *StatusCodeError
		if errors.As(err, &se) && se.Code == http.StatusServiceUnavailable {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// StatusCodeError is an answer with an HTTP status the client did not expect.
type StatusCodeError struct {
	Path string
	Code int
}

func (e *StatusCodeError) Error() string {
	return fmt.Sprintf("%s answered HTTP %d", e.Path, e.Code)
}

func (c *Client) get(ctx context.Context, baseURL, path string, want int) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+path, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, unwrapURLError(err))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxStatusBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%s: read: %w", path, err)
	}
	if len(body) > maxStatusBytes {
		return nil, fmt.Errorf("%s: answer exceeds %d bytes", path, maxStatusBytes)
	}
	if resp.StatusCode != want {
		return nil, &StatusCodeError{Path: path, Code: resp.StatusCode}
	}
	return body, nil
}

// unwrapURLError drops the method and URL that net/http puts in front of a
// transport error: callers name the runtime themselves, and the text ends up
// in a reason a person reads.
func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
