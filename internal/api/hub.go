package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/skin27/aif/internal/agent"
	"github.com/skin27/aif/internal/auth"
	changereq "github.com/skin27/aif/internal/changes"
	"github.com/skin27/aif/internal/fleet"
	"github.com/skin27/aif/internal/store"
)

// HubConfig configures a Hub. A zero value selects its default.
type HubConfig struct {
	// Interval is the least time between two deltas. Default 1s.
	Interval time.Duration
	// Buffer is how many events may wait for one client. A client that
	// falls further behind is disconnected. Default 16.
	Buffer int
	Logger *slog.Logger     // default slog.Default()
	Now    func() time.Time // default time.Now
}

// Hub is the source of the event stream. It keeps the latest summary of
// every integration, which the fleet publishes into it, gives every new
// client a snapshot of them and after that deltas: at most one per Interval,
// holding the summaries that changed since the last.
//
// The snapshot of a client and its place in the stream are taken under one
// lock, so a client never gets a delta that is older than its snapshot.
type Hub struct {
	cfg  HubConfig
	wake chan struct{}

	mu      sync.Mutex
	latest  map[string]fleet.Summary
	dirty   map[string]struct{}
	clients map[*client]struct{}
	closed  bool
}

// client is one open event stream. events is closed by the hub: when the
// client is too slow and when the hub shuts down.
type client struct {
	events chan []byte
	// userID is the user who opened the stream, and admin whether they read
	// every user's conversations.
	userID string
	admin  bool
	// payloads: the client has access to payloads.
	payloads bool
}

// reads reports whether the client may read a conversation: its user's
// own, a run of the sentinel, and for an admin every conversation.
func (c *client) reads(s agent.Session) bool {
	return c.admin || s.Kind == store.SessionSentinel || s.Owner.ID == c.userID
}

var (
	_ fleet.Sink             = (*Hub)(nil)
	_ changereq.Publisher    = (*Hub)(nil)
	_ agent.SessionPublisher = (*Hub)(nil)
)

// NewHub returns a Hub. Run must be started for deltas to flow.
func NewHub(cfg HubConfig) *Hub {
	if cfg.Interval <= 0 {
		cfg.Interval = time.Second
	}
	if cfg.Buffer <= 0 {
		cfg.Buffer = 16
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Hub{
		cfg:     cfg,
		wake:    make(chan struct{}, 1),
		latest:  make(map[string]fleet.Summary),
		dirty:   make(map[string]struct{}),
		clients: make(map[*client]struct{}),
	}
}

// Publish implements fleet.Sink. It never blocks.
func (h *Hub) Publish(s fleet.Summary) {
	h.mu.Lock()
	h.latest[s.ID] = s
	h.dirty[s.ID] = struct{}{}
	h.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

// Run sends deltas until ctx is done, then ends every stream. The owner
// starts it in a goroutine and waits for it.
func (h *Hub) Run(ctx context.Context) {
	defer h.shutdown()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.wake:
		}
		if wait := h.cfg.Interval - time.Since(last); wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		h.flush()
		last = time.Now()
	}
}

// flush sends one delta with every summary that changed since the last one.
func (h *Hub) flush() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.dirty) == 0 {
		return
	}
	changed := make([]fleet.Summary, 0, len(h.dirty))
	for id := range h.dirty {
		changed = append(changed, h.latest[id])
	}
	clear(h.dirty)
	if len(h.clients) == 0 {
		return
	}
	fleet.SortSummaries(changed)
	frame, err := eventFrame("fleet.delta", fleetDelta{
		At:      utc(h.cfg.Now()),
		Changed: summaryViews(changed),
		Removed: []string{},
	})
	if err != nil {
		h.cfg.Logger.Error("delta not encoded", "error", err)
		return
	}
	for c := range h.clients {
		select {
		case c.events <- frame:
		default:
			// It reconnects and gets a snapshot, which is cheaper for
			// everyone than a queue that grows.
			h.cfg.Logger.Warn("event stream client too slow, disconnected")
			h.drop(c)
		}
	}
}

// PublishChange implements changereq.Publisher: a change.updated event goes to
// every open stream at once. It never blocks.
func (h *Hub) PublishChange(c changereq.Change) {
	// A reader without access to payloads reads the values a replay sets
	// as ***.
	h.broadcastTo("change.updated", changeViewOf(c, false, true), func(cl *client) bool { return cl.payloads })
	h.broadcastTo("change.updated", changeViewOf(c, false, false), func(cl *client) bool { return !cl.payloads })
}

// PublishSession implements agent.SessionPublisher: a chat.updated event
// goes at once to every open stream whose user may read the conversation.
// It never blocks.
func (h *Hub) PublishSession(s agent.Session, deleted bool) {
	view := sessionView(s)
	view.Deleted = deleted
	h.broadcastTo("chat.updated", view, func(c *client) bool { return c.reads(s) })
}

// broadcast sends an event to every open stream at once; a client too slow
// to take it is disconnected.
func (h *Hub) broadcast(event string, data any) {
	h.broadcastTo(event, data, nil)
}

// broadcastTo sends an event at once to every open stream that to selects
// (every stream for nil).
func (h *Hub) broadcastTo(event string, data any, to func(*client) bool) {
	frame, err := eventFrame(event, data)
	if err != nil {
		h.cfg.Logger.Error("event not encoded", "event", event, "error", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for cl := range h.clients {
		if to != nil && !to(cl) {
			continue
		}
		select {
		case cl.events <- frame:
		default:
			h.cfg.Logger.Warn("event stream client too slow, disconnected")
			h.drop(cl)
		}
	}
}

// subscribe adds a client of open mode's user, who reads everything.
func (h *Hub) subscribe() (*client, bool) {
	return h.subscribeAs(auth.Identity{User: auth.Local, Role: auth.Admin, Via: auth.ViaOpen})
}

// subscribeAs adds a client of a user whose first event is the snapshot. It
// returns false when the hub has shut down.
func (h *Hub) subscribeAs(id auth.Identity) (*client, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, false
	}
	all := make([]fleet.Summary, 0, len(h.latest))
	for _, s := range h.latest {
		all = append(all, s)
	}
	fleet.SortSummaries(all)
	frame, err := eventFrame("fleet.snapshot", fleetSnapshot{At: utc(h.cfg.Now()), Integrations: summaryViews(all)})
	if err != nil {
		h.cfg.Logger.Error("snapshot not encoded", "error", err)
		return nil, false
	}
	c := &client{events: make(chan []byte, h.cfg.Buffer), userID: id.User.ID, admin: id.Has(auth.Admin), payloads: id.HasPayloads()}
	c.events <- frame
	h.clients[c] = struct{}{}
	return c, true
}

// unsubscribe removes a client whose stream ended.
func (h *Hub) unsubscribe(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drop(c)
}

// drop removes a client and closes its channel, once. The caller holds mu.
func (h *Hub) drop(c *client) {
	if _, ok := h.clients[c]; ok {
		delete(h.clients, c)
		close(c.events)
	}
}

func (h *Hub) shutdown() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for c := range h.clients {
		h.drop(c)
	}
}

// eventFrame renders one server-sent event. JSON has no raw line break, so
// the data is one line.
func eventFrame(event string, data any) ([]byte, error) {
	body, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.Grow(len(event) + len(body) + 16)
	b.WriteString("event: ")
	b.WriteString(event)
	b.WriteString("\ndata: ")
	b.Write(body)
	b.WriteString("\n\n")
	return b.Bytes(), nil
}
