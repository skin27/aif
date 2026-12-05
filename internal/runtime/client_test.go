package runtime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../api/fixtures/dif-status-timer.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func newClient(t *testing.T, timeout time.Duration) *Client {
	t.Helper()
	c := NewClient(timeout)
	t.Cleanup(c.Close)
	return c
}

func TestStatusDecodesTheFixture(t *testing.T) {
	body := fixture(t)
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	st, err := newClient(t, time.Second).Status(context.Background(), srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Ready || !st.Started || st.Stopping || st.Active != 0 || st.Queued != 0 {
		t.Errorf("status = %+v", st)
	}
	if len(st.Flows) != 1 {
		t.Fatalf("flows = %+v", st.Flows)
	}
	f := st.Flows[0]
	if f.ID != "timer" || f.State != "started" || f.Source != "ready" || f.Completed != 1 || f.Failed != 0 ||
		f.InFlight != 0 || f.DurationNanos != 549800 || f.MaxDurationNanos != 549800 || f.LastDurationNanos != 549800 {
		t.Errorf("flow = %+v", f)
	}
	wantSince := time.Date(2026, 12, 5, 20, 9, 59, 112844200, time.UTC)
	if !f.Since.Equal(wantSince) {
		t.Errorf("since = %v, want %v", f.Since, wantSince)
	}
	wantLast := time.Date(2026, 12, 5, 20, 10, 4, 114237400, time.UTC)
	if !f.LastCompleted.Equal(wantLast) {
		t.Errorf("lastCompleted = %v, want %v", f.LastCompleted, wantLast)
	}
	if !f.LastFailed.IsZero() {
		t.Errorf("lastFailed = %v, want the zero time", f.LastFailed)
	}
}

func TestStatusErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		check   func(t *testing.T, err error)
	}{
		{
			name:    "an unexpected status code",
			handler: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
			check: func(t *testing.T, err error) {
				var se *StatusCodeError
				if !errors.As(err, &se) || se.Code != http.StatusInternalServerError || se.Path != "/status" {
					t.Errorf("error = %v, want a StatusCodeError of 500 on /status", err)
				}
			},
		},
		{
			name:    "a body that is not JSON",
			handler: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<html>")) },
			check: func(t *testing.T, err error) {
				if err == nil || !strings.Contains(err.Error(), "decode") {
					t.Errorf("error = %v", err)
				}
			},
		},
		{
			name: "an answer above the limit",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"flows":[`))
				_, _ = w.Write([]byte(strings.Repeat(" ", maxStatusBytes)))
				_, _ = w.Write([]byte(`]}`))
			},
			check: func(t *testing.T, err error) {
				if err == nil || !strings.Contains(err.Error(), "exceeds") {
					t.Errorf("error = %v", err)
				}
			},
		},
		{
			name: "a redirect is not followed",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/status" {
					http.Redirect(w, r, "/elsewhere", http.StatusFound)
					return
				}
				_, _ = w.Write([]byte(`{"ready":true}`))
			},
			check: func(t *testing.T, err error) {
				var se *StatusCodeError
				if !errors.As(err, &se) || se.Code != http.StatusFound {
					t.Errorf("error = %v, want a StatusCodeError of 302", err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serve(t, tt.handler)
			_, err := newClient(t, 5*time.Second).Status(context.Background(), srv.URL)
			tt.check(t, err)
		})
	}
}

func TestReady(t *testing.T) {
	tests := []struct {
		name    string
		code    int
		want    bool
		wantErr bool
	}{
		{"ready", http.StatusOK, true, false},
		{"not ready", http.StatusServiceUnavailable, false, false},
		{"something else", http.StatusNotFound, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/readyz" {
					w.WriteHeader(http.StatusTeapot)
					return
				}
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte("ok"))
			})
			got, err := newClient(t, time.Second).Ready(context.Background(), srv.URL)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("Ready = %v, %v; want %v, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestAHangingRuntimeIsCutOff(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	t.Run("by the client's timeout", func(t *testing.T) {
		start := time.Now()
		_, err := newClient(t, 100*time.Millisecond).Status(context.Background(), srv.URL)
		if err == nil {
			t.Fatal("no error")
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("took %v", took)
		}
	})
	t.Run("by the context", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := newClient(t, time.Minute).Status(ctx, srv.URL)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("error = %v, want DeadlineExceeded", err)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("took %v", took)
		}
	})
}

func TestErrorTextNamesNoURL(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens there now
	_, err := newClient(t, time.Second).Status(context.Background(), url)
	if err == nil {
		t.Fatal("no error")
	}
	text := err.Error()
	if strings.Contains(text, url) || strings.Contains(text, "Get ") || strings.Contains(text, "GET ") {
		t.Errorf("error %q names the method or URL", text)
	}
	if !strings.HasPrefix(text, "/status: ") {
		t.Errorf("error %q does not name the path", text)
	}
}
