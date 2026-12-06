package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/health":
			w.WriteHeader(http.StatusOK)
		case "/moved":
			http.Redirect(w, r, "/api/health", http.StatusFound)
		case "/slow":
			select {
			case <-time.After(5 * time.Second):
			case <-r.Context().Done():
			}
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{srv.URL + "/api/health"}, exitOK},
		{[]string{srv.URL + "/down"}, exitFailure},
		{[]string{srv.URL + "/moved"}, exitFailure},
		{[]string{"--timeout", "200ms", srv.URL + "/slow"}, exitFailure},
		{[]string{"http://127.0.0.1:1/api/health"}, exitFailure},
		{[]string{}, exitUsage},
		{[]string{"a", "b"}, exitUsage},
		{[]string{"127.0.0.1:8080/api/health"}, exitUsage},
		{[]string{"--timeout", "0s", srv.URL}, exitUsage},
	} {
		start := time.Now()
		if got := probe(ctx, tc.args, io.Discard); got != tc.want {
			t.Errorf("probe %v = %d, want %d", tc.args, got, tc.want)
		}
		if time.Since(start) > 3*time.Second {
			t.Errorf("probe %v took %v", tc.args, time.Since(start))
		}
	}
	if got := run(ctx, []string{"probe", srv.URL + "/api/health"}, nil, io.Discard, io.Discard); got != exitOK {
		t.Errorf("aif probe = %d", got)
	}
}

// A client secret file that is not there is a public client's.
func TestAMissingClientSecretFileIsAPublicClient(t *testing.T) {
	o, err := parseServe([]string{"--oidc-issuer", "https://id.example", "--oidc-client-id", "c", "--public-url", "https://aif.example"},
		env(map[string]string{"AIF_OIDC_CLIENT_SECRET_FILE": filepath.Join(t.TempDir(), "none")}), io.Discard)
	if err != nil || o.oidcClientSecret != "" {
		t.Errorf("options = %+v, %v", o, err)
	}
	_, err = parseServe([]string{"--oidc-issuer", "https://id.example", "--oidc-client-id", "c", "--public-url", "https://aif.example"},
		env(map[string]string{"AIF_OIDC_CLIENT_SECRET_FILE": t.TempDir()}), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "AIF_OIDC_CLIENT_SECRET_FILE") {
		t.Errorf("a directory as the secret's file: %v", err)
	}
}
