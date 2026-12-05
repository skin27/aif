// Package api serves api/openapi.yaml: the REST routes, the event stream
// and, for everything that is not under /api/, the web UI. The contract file
// is the specification; this package adds nothing to it and leaves nothing
// out.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
)

// Fleet is what the routes need of the fleet.
type Fleet interface {
	List() []fleet.Summary
	Get(id string) (fleet.Detail, error)
	Create(ctx context.Context, n fleet.NewIntegration) (fleet.Detail, error)
	Play(ctx context.Context, id string) (fleet.Summary, error)
	Stop(ctx context.Context, id string) (fleet.Summary, error)
	Stats(ctx context.Context, id string, minutes int) ([]store.Bucket, error)
}

// Config holds what the handler is made of. Fleet, Hub and UI are required.
type Config struct {
	Fleet Fleet
	Hub   *Hub
	// UI serves every path that is not under /api/.
	UI http.Handler
	// Version is what /api/health reports.
	Version string
	// AllowRemote lifts the rule that a request must name a loopback host.
	// Without authentication that rule is what keeps a web page on another
	// site from reaching the API through a name that resolves to this
	// machine.
	AllowRemote bool
	// PingInterval is how often an idle event stream gets a comment line.
	// Default 15s.
	PingInterval time.Duration
	// WriteTimeout bounds the writing of one answer, and of one event on a
	// stream. Default 30s.
	WriteTimeout time.Duration
	Logger       *slog.Logger // default slog.Default()
}

type server struct {
	cfg Config
	log *slog.Logger
}

// maxSourceBytes is the largest DIL document, counted after decoding, and
// maxBodyBytes the largest request body: the document as a JSON string, in
// which escaping can make one byte six (\u0000), with room for the other
// fields.
const (
	maxSourceBytes = 4 << 20
	maxBodyBytes   = 6*maxSourceBytes + 64<<10
	maxNameRunes   = 100
)

// NewHandler returns the handler of the Factory: the API under /api/ and the
// UI everywhere else.
func NewHandler(cfg Config) (http.Handler, error) {
	if cfg.Fleet == nil || cfg.Hub == nil || cfg.UI == nil {
		return nil, errors.New("api: fleet, hub and UI are required")
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = 15 * time.Second
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = 30 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	s := &server{cfg: cfg, log: cfg.Logger}

	api := http.NewServeMux()
	api.Handle("/api/health", s.methods(map[string]http.HandlerFunc{http.MethodGet: s.getHealth}))
	api.Handle("/api/integrations", s.methods(map[string]http.HandlerFunc{
		http.MethodGet:  s.listIntegrations,
		http.MethodPost: s.createIntegration,
	}))
	api.Handle("/api/integrations/{id}", s.methods(map[string]http.HandlerFunc{http.MethodGet: s.getIntegration}))
	api.Handle("/api/integrations/{id}/play", s.methods(map[string]http.HandlerFunc{http.MethodPost: s.playIntegration}))
	api.Handle("/api/integrations/{id}/stop", s.methods(map[string]http.HandlerFunc{http.MethodPost: s.stopIntegration}))
	api.Handle("/api/integrations/{id}/stats", s.methods(map[string]http.HandlerFunc{http.MethodGet: s.getStats}))
	api.Handle("/api/events", s.methods(map[string]http.HandlerFunc{http.MethodGet: s.streamEvents}))
	api.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		s.problem(w, http.StatusNotFound, "the API has no such route")
	})

	root := http.NewServeMux()
	root.Handle("/api/", s.guard(api))
	root.Handle("/", cfg.UI)
	return noStore(root), nil
}

// methods serves one path: the handler of the request's method, or a 405
// Problem that names the methods there are.
func (s *server) methods(byMethod map[string]http.HandlerFunc) http.Handler {
	allowed := make([]string, 0, len(byMethod))
	for m := range byMethod {
		allowed = append(allowed, m)
	}
	sort.Strings(allowed)
	allow := strings.Join(allowed, ", ")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, ok := byMethod[r.Method]
		if !ok {
			w.Header().Set("Allow", allow)
			s.problem(w, http.StatusMethodNotAllowed, "this route takes "+allow)
			return
		}
		h(w, r)
	})
}

// noStore puts `Cache-Control: no-store` on every answer, of the API and of
// the UI alike.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func (s *server) getHealth(w http.ResponseWriter, _ *http.Request) {
	s.ok(w, http.StatusOK, health{Status: "ok", Version: s.cfg.Version})
}
