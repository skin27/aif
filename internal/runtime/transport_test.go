package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// countingTransport counts the requests it carries and adds a header, as
// the Kubernetes API server's transport adds its credentials.
type countingTransport struct {
	n atomic.Int32
}

func (c *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.n.Add(1)
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer cluster")
	return http.DefaultTransport.RoundTrip(req)
}

// A client with a transport of the orchestrator's reaches a monitor port
// through it, at a base URL with a path, as the API server's pod proxy is.
func TestClientWithATransport(t *testing.T) {
	var path, auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path.Store(r.URL.Path)
		auth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ready":true,"flows":[]}`))
	}))
	defer srv.Close()
	transport := &countingTransport{}
	c := NewClientWith(time.Second, transport)
	defer c.Close()
	base := srv.URL + "/api/v1/namespaces/aif/pods/aif-orders-x:9090/proxy"
	st, err := c.Status(context.Background(), base)
	if err != nil || !st.Ready {
		t.Fatalf("status = %+v, %v", st, err)
	}
	if transport.n.Load() != 1 || auth.Load() != "Bearer cluster" || !strings.HasSuffix(path.Load().(string), ":9090/proxy/status") {
		t.Errorf("requests %d, path %v, auth %v", transport.n.Load(), path.Load(), auth.Load())
	}
}
