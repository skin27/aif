package workbench

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/skin27/aif/internal/runtime"
)

// Remote is a workbench that runs elsewhere, such as a sidecar of the
// Factory's pod: an MCP endpoint at a URL, with its bearer token. The
// Factory does not start or stop it.
type Remote struct {
	*MCP
	client *runtime.MCPClient
	probe  *runtime.MCPClient
}

// NewRemote returns the workbench at url (such as http://127.0.0.1:8090/mcp)
// with token. callTimeout bounds one call; zero is 60s, as for a local one.
func NewRemote(url, token string, callTimeout time.Duration) (*Remote, error) {
	if url == "" || token == "" {
		return nil, errors.New("workbench: a remote workbench needs its URL and token")
	}
	if callTimeout <= 0 {
		callTimeout = 60 * time.Second
	}
	client := runtime.NewMCPClient(runtime.MCPConfig{Timeout: callTimeout})
	client.SetEndpoint(url, token)
	probe := runtime.NewMCPClient(runtime.MCPConfig{Timeout: 5 * time.Second, MaxConcurrent: 1})
	probe.SetEndpoint(url, token)
	return &Remote{MCP: NewMCP(client), client: client, probe: probe}, nil
}

// WaitReady waits until the workbench answers, asking every interval, and
// fails with the last reason when ctx is done first.
func (r *Remote) WaitReady(ctx context.Context, interval time.Duration) error {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		err := r.probe.Discover(ctx)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("workbench: not serving: %w (%w)", err, ctx.Err())
		case <-tick.C:
		}
	}
}

// Close drops the idle connections.
func (r *Remote) Close() {
	r.client.Close()
	r.probe.Close()
}
