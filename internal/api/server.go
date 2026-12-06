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

	"github.com/skin27/aif/internal/auth"
	"github.com/skin27/aif/internal/design"
	"github.com/skin27/aif/internal/dil"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
	"github.com/skin27/aif/internal/workbench"
)

// Fleet is what the routes need of the fleet.
type Fleet interface {
	List() []fleet.Summary
	Get(id string) (fleet.Detail, error)
	Play(ctx context.Context, id string) (fleet.Summary, error)
	Stop(ctx context.Context, id string) (fleet.Summary, error)
	Stats(ctx context.Context, id, flow string, minutes int) ([]store.Bucket, error)
	Scale(ctx context.Context, id string, replicas int) (fleet.Summary, error)
	// ConfigureScaling sets the scaling bounds and, when not nil, the
	// autoscaling of an integration.
	ConfigureScaling(ctx context.Context, id string, minReplicas, maxReplicas int, autoscale *fleet.AutoscaleSettings) (fleet.Summary, error)
}

// Design is what the routes need of the Design mode: everything on DIL
// documents, which needs the workbench.
type Design interface {
	Create(ctx context.Context, n design.NewIntegration) (fleet.Detail, error)
	Versions(ctx context.Context, id string) ([]design.Version, error)
	Version(ctx context.Context, id string, number int) (design.Version, error)
	Draft(ctx context.Context, id string) (design.Draft, error)
	PutDraft(ctx context.Context, id, source string, base *int) (design.Draft, error)
	EditDraft(ctx context.Context, id string, base *int, edits []dil.Edit) (design.Draft, error)
	DiscardDraft(ctx context.Context, id string) error
	SaveDraft(ctx context.Context, id, message string) (design.Version, error)
	Deploy(ctx context.Context, id string, number int) (fleet.Summary, error)
	Diff(ctx context.Context, id, from, to string) (design.Diff, error)
	Notes(ctx context.Context, id string) ([]design.Note, error)
	PutNote(ctx context.Context, id, flow, step, markdown string) (design.Note, error)
	DeleteNote(ctx context.Context, id, flow, step string) error
	Catalog(ctx context.Context) ([]workbench.CatalogItem, error)
	CatalogEntry(ctx context.Context, name string) (workbench.CatalogEntry, error)
}

// Config holds what the handler is made of. Fleet, Design, Hub and UI are
// required.
type Config struct {
	Fleet  Fleet
	Design Design
	Hub    *Hub
	// Assistant and Changes serve the routes of slice 3; without them those
	// routes answer that the assistant is not available.
	Assistant Assistant
	Changes   Changes
	// Sentinel serves /api/sentinel; without it those routes answer 503.
	Sentinel Sentinel
	// Traces serves the routes of trace mode and the shares of payloads;
	// without it they answer 503.
	Traces Traces
	// UI serves every path that is not under /api/, /auth/ or /mcp.
	UI http.Handler
	// Auth authenticates requests and keeps sessions and tokens; nil is
	// open mode without tokens.
	Auth *auth.Service
	// MCP serves /mcp, the Factory's MCP endpoint; nil leaves it out.
	MCP http.Handler
	// Version is what /api/health reports.
	Version string
	// AllowRemote lifts the rule that a request must name a loopback host.
	// Without authentication that rule is what keeps a web page on another
	// site from reaching the API through a name that resolves to this
	// machine.
	AllowRemote bool
	// PingInterval is how often an event stream gets a ping event.
	// Default 15s.
	PingInterval time.Duration
	// WriteTimeout bounds the writing of one answer, and of one event on a
	// stream. Default 30s.
	WriteTimeout time.Duration
	// SlowWriteTimeout bounds the answer of a route that waits for the
	// workbench, which can take minutes for a large document. Default 5m.
	SlowWriteTimeout time.Duration
	Logger           *slog.Logger // default slog.Default()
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
	maxSourceBytes  = design.MaxSourceBytes
	maxBodyBytes    = 6*maxSourceBytes + 64<<10
	maxNameRunes    = 100
	maxMessageRunes = 500
)

// MaxBodyBytes is the largest request body, which /mcp takes too.
const MaxBodyBytes = maxBodyBytes

// NewHandler returns the handler of the Factory: the API under /api/ and the
// UI everywhere else.
func NewHandler(cfg Config) (http.Handler, error) {
	if cfg.Fleet == nil || cfg.Design == nil || cfg.Hub == nil || cfg.UI == nil {
		return nil, errors.New("api: fleet, design, hub and UI are required")
	}
	if cfg.PingInterval <= 0 {
		cfg.PingInterval = 15 * time.Second
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = 30 * time.Second
	}
	if cfg.SlowWriteTimeout <= 0 {
		cfg.SlowWriteTimeout = 5 * time.Minute
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Auth == nil {
		// Without a service of its own the Factory is in open mode, without
		// tokens: every request is the user local with every role.
		open, err := auth.New(auth.Config{Logger: cfg.Logger})
		if err != nil {
			return nil, err
		}
		cfg.Auth = open
	}
	if cfg.AllowRemote && cfg.Auth.Mode() == auth.ModeOpen {
		return nil, errors.New("api: remote access needs authentication: open mode answers on loopback only")
	}
	s := &server{cfg: cfg, log: cfg.Logger}

	// Each operation names the least role it needs, as its x-aif-role in
	// api/openapi.yaml; auth.Require answers 401 and 403.
	viewer := func(h http.HandlerFunc) http.HandlerFunc { return auth.RequireFunc(auth.Viewer, h) }
	operator := func(h http.HandlerFunc) http.HandlerFunc { return auth.RequireFunc(auth.Operator, h) }
	approver := func(h http.HandlerFunc) http.HandlerFunc { return auth.RequireFunc(auth.Approver, h) }

	api := http.NewServeMux()
	api.Handle("/api/health", s.methods(map[string]http.HandlerFunc{http.MethodGet: s.getHealth}))
	api.Handle("/api/session", s.methods(map[string]http.HandlerFunc{http.MethodGet: s.getSessionInfo}))
	api.Handle("/api/integrations", s.methods(map[string]http.HandlerFunc{
		http.MethodGet:  viewer(s.listIntegrations),
		http.MethodPost: operator(s.slow(s.createIntegration)),
	}))
	api.Handle("/api/integrations/{id}", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.getIntegration)}))
	api.Handle("/api/integrations/{id}/play", s.methods(map[string]http.HandlerFunc{http.MethodPost: operator(s.playIntegration)}))
	api.Handle("/api/integrations/{id}/stop", s.methods(map[string]http.HandlerFunc{http.MethodPost: operator(s.stopIntegration)}))
	api.Handle("/api/integrations/{id}/stats", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.getStats)}))
	api.Handle("/api/integrations/{id}/scale", s.methods(map[string]http.HandlerFunc{http.MethodPost: operator(s.scaleIntegration)}))
	api.Handle("/api/integrations/{id}/scaling", s.methods(map[string]http.HandlerFunc{http.MethodPut: operator(s.setScaling)}))
	api.Handle("/api/integrations/{id}/versions", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.slow(s.listVersions))}))
	api.Handle("/api/integrations/{id}/versions/{version}", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.slow(s.getVersion))}))
	api.Handle("/api/integrations/{id}/draft", s.methods(map[string]http.HandlerFunc{
		http.MethodGet:    viewer(s.slow(s.getDraft)),
		http.MethodPut:    operator(s.slow(s.putDraft)),
		http.MethodDelete: operator(s.discardDraft),
	}))
	api.Handle("/api/integrations/{id}/draft/edits", s.methods(map[string]http.HandlerFunc{http.MethodPost: operator(s.slow(s.editDraft))}))
	api.Handle("/api/integrations/{id}/draft/save", s.methods(map[string]http.HandlerFunc{http.MethodPost: operator(s.slow(s.saveDraft))}))
	api.Handle("/api/integrations/{id}/deploy", s.methods(map[string]http.HandlerFunc{http.MethodPost: operator(s.slow(s.deployVersion))}))
	api.Handle("/api/integrations/{id}/diff", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.slow(s.getDiff))}))
	api.Handle("/api/integrations/{id}/notes", s.methods(map[string]http.HandlerFunc{
		http.MethodGet:    viewer(s.listNotes),
		http.MethodPut:    operator(s.putNote),
		http.MethodDelete: operator(s.deleteNote),
	}))
	api.Handle("/api/catalog", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.slow(s.listCatalog))}))
	api.Handle("/api/catalog/{name}", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.slow(s.getCatalogEntry))}))
	api.Handle("/api/events", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.streamEvents)}))
	api.Handle("/api/tokens", s.methods(map[string]http.HandlerFunc{
		http.MethodGet:  viewer(s.listTokens),
		http.MethodPost: viewer(s.createToken),
	}))
	api.Handle("/api/tokens/{tokenId}", s.methods(map[string]http.HandlerFunc{http.MethodDelete: viewer(s.deleteToken)}))
	if cfg.Assistant != nil && cfg.Changes != nil {
		api.Handle("/api/assistant", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.getAssistant)}))
		api.Handle("/api/chat/sessions", s.methods(map[string]http.HandlerFunc{
			http.MethodGet:  viewer(s.listSessions),
			http.MethodPost: operator(s.createSession),
		}))
		api.Handle("/api/chat/sessions/{sessionId}", s.methods(map[string]http.HandlerFunc{
			http.MethodGet:    viewer(s.getSession),
			http.MethodDelete: operator(s.deleteSession),
		}))
		api.Handle("/api/chat/sessions/{sessionId}/messages", s.methods(map[string]http.HandlerFunc{http.MethodPost: operator(s.sendMessage)}))
		api.Handle("/api/chat/sessions/{sessionId}/shares", s.methods(map[string]http.HandlerFunc{
			http.MethodPost: auth.RequirePayloadsFunc(auth.Operator, s.sharePayload),
		}))
		api.Handle("/api/changes", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.listChanges)}))
		api.Handle("/api/changes/{changeId}", s.methods(map[string]http.HandlerFunc{http.MethodGet: viewer(s.getChange)}))
		api.Handle("/api/changes/{changeId}/approve", s.methods(map[string]http.HandlerFunc{http.MethodPost: approver(s.slow(s.approveChange))}))
		api.Handle("/api/changes/{changeId}/reject", s.methods(map[string]http.HandlerFunc{http.MethodPost: operator(s.rejectChange)}))
	} else {
		api.HandleFunc("/api/assistant", viewer(func(w http.ResponseWriter, _ *http.Request) {
			s.ok(w, http.StatusOK, assistantStatus{Available: false, Reason: "the Factory runs without the assistant"})
		}))
		for _, path := range []string{"/api/chat/", "/api/changes"} {
			api.HandleFunc(path, viewer(func(w http.ResponseWriter, _ *http.Request) {
				s.problem(w, http.StatusServiceUnavailable, "the Factory runs without the assistant")
			}))
		}
	}
	s.sentinelRoutes(api)
	s.traceRoutes(api)
	api.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		s.problem(w, http.StatusNotFound, "the API has no such route")
	})

	signin := http.NewServeMux()
	signin.Handle("/auth/login", s.methods(map[string]http.HandlerFunc{http.MethodGet: s.login}))
	signin.Handle("/auth/callback", s.methods(map[string]http.HandlerFunc{http.MethodGet: s.loginCallback}))
	signin.Handle("/auth/logout", s.methods(map[string]http.HandlerFunc{http.MethodPost: s.logout}))
	signin.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		s.problem(w, http.StatusNotFound, "there is no such route")
	})

	root := http.NewServeMux()
	root.Handle("/api/", s.guard(cfg.Auth.Middleware(api)))
	root.Handle("/auth/", s.guard(cfg.Auth.Middleware(signin)))
	if cfg.MCP != nil {
		root.Handle("/mcp", s.hostGuard(s.slow(cfg.MCP.ServeHTTP)))
	}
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

// slow gives a route that waits for the workbench the time it may take
// before its answer is written.
func (s *server) slow(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.cfg.SlowWriteTimeout)); err != nil {
			s.log.Debug("no write deadline", "error", err)
		}
		h(w, r)
	}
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
