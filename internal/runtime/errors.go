package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// MaxErrors is the most failures one /errors request asks for.
const MaxErrors = 200

// ErrorRecord is one failure a runtime recorded, as its monitor's /errors
// gives it (see testdata/errors-*.json, recorded from a real dif). The texts
// come from the runtime and the systems it calls: they are data, never read.
type ErrorRecord struct {
	Time          time.Time `json:"time"`
	Flow          string    `json:"flow"`
	Group         string    `json:"group"`
	Step          string    `json:"step"`  // "" when no step failed
	Class         string    `json:"class"` // the Go type of the error, such as *net.OpError
	Error         string    `json:"error"` // at most 500 characters, as DIF cuts it
	Handler       string    `json:"handler"`
	Attempts      int       `json:"attempts"`
	Outcome       string    `json:"outcome"` // failed or handled
	MessageID     string    `json:"messageId"`
	CorrelationID string    `json:"correlationId"`
}

// Errors reads the most recent failures of the runtime at baseURL, oldest
// first: of one flow when flow is not empty, at most last (1 to MaxErrors; 0
// leaves the runtime's default).
func (c *Client) Errors(ctx context.Context, baseURL, flow string, last int) ([]ErrorRecord, error) {
	query := url.Values{}
	if flow != "" {
		query.Set("flow", flow)
	}
	if last > 0 {
		query.Set("last", strconv.Itoa(min(last, MaxErrors)))
	}
	path := "/errors"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	body, err := c.get(ctx, baseURL, path, http.StatusOK)
	if err != nil {
		return nil, err
	}
	var records []ErrorRecord
	if err := json.Unmarshal(body, &records); err != nil {
		return nil, fmt.Errorf("errors: decode: %w", err)
	}
	if records == nil {
		records = []ErrorRecord{}
	}
	return records, nil
}
