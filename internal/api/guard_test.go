package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/store"
)

func TestLoopbackHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{"127.0.0.1:8080", true},
		{"127.0.0.1", true},
		{"127.0.0.2:80", true},
		{"[::1]:8080", true},
		{"[::1]", true},
		{"localhost", true},
		{"LOCALHOST:8080", true},
		{"localhost.:8080", true},
		{"app.localhost:5173", true},
		{"example.com", false},
		{"localhost.example.com", false},
		{"10.0.0.1:8080", false},
		{"0.0.0.0:8080", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := loopbackHost(tt.host); got != tt.want {
			t.Errorf("loopbackHost(%q) = %v, want %v", tt.host, got, tt.want)
		}
	}
}

func TestGuardRefusesARemoteHost(t *testing.T) {
	for _, allow := range []bool{false, true} {
		h := newTestHandler(t, newFakeFleet(billingDetail()), func(c *Config) {
			c.AllowRemote = allow
			if allow {
				// Slice 6: remote access only with authentication.
				c.Auth = oidcService(t)
			}
		})
		req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
		req.Host = "evil.example.com"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if allow {
			wantJSON(t, rec, http.StatusOK)
		} else {
			wantProblem(t, rec, http.StatusForbidden)
		}
	}
}

// oidcService is a service of oidc mode whose issuer is never reached.
func oidcService(t *testing.T) *auth.Service {
	t.Helper()
	db, err := store.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "aif.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	a, err := auth.New(auth.Config{Store: db, Logger: discard, OIDC: &auth.OIDC{Issuer: "http://127.0.0.1:1", ClientID: "c", PublicURL: "http://127.0.0.1:2"}})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestOpenModeRefusesRemoteAccess(t *testing.T) {
	ff := newFakeFleet()
	for _, a := range []*auth.Service{nil, mustOpen(t)} {
		if _, err := NewHandler(Config{Fleet: ff, Design: &fakeDesign{fleet: ff}, Hub: NewHub(HubConfig{Logger: discard}), UI: http.NotFoundHandler(),
			Auth: a, AllowRemote: true, Logger: discard}); err == nil {
			t.Error("open mode with remote access")
		}
	}
}

func mustOpen(t *testing.T) *auth.Service {
	t.Helper()
	a, err := auth.New(auth.Config{Logger: discard})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestGuardRefusesACrossOriginChange(t *testing.T) {
	tests := []struct {
		name   string
		header []string
		status int
	}{
		{"no browser headers", nil, http.StatusAccepted},
		{"same origin", []string{"Sec-Fetch-Site", "same-origin"}, http.StatusAccepted},
		{"typed by the user", []string{"Sec-Fetch-Site", "none"}, http.StatusAccepted},
		{"cross site", []string{"Sec-Fetch-Site", "cross-site"}, http.StatusForbidden},
		{"same site, other origin", []string{"Sec-Fetch-Site", "same-site"}, http.StatusForbidden},
		{"other origin without Sec-Fetch-Site", []string{"Origin", "https://evil.example.com"}, http.StatusForbidden},
		{"matching origin without Sec-Fetch-Site", []string{"Origin", "http://127.0.0.1:8080"}, http.StatusAccepted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ff := newFakeFleet(billingDetail())
			h := newTestHandler(t, ff, nil)
			rec := do(t, h, http.MethodPost, "/api/integrations/billing/play", "", tt.header...)
			if tt.status == http.StatusForbidden {
				wantProblem(t, rec, http.StatusForbidden)
				if len(ff.played) != 0 {
					t.Error("the fleet was asked to play")
				}
				return
			}
			wantJSON(t, rec, tt.status)
		})
	}
}

func TestGuardLetsACrossOriginReadPass(t *testing.T) {
	h := newTestHandler(t, newFakeFleet(), nil)
	wantJSON(t, do(t, h, http.MethodGet, "/api/health", "", "Sec-Fetch-Site", "cross-site"), http.StatusOK)
}
