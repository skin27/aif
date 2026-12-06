package trace

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/skin27/aif/internal/fleet"
)

// The kinds of an Event of the live stream.
const (
	EventAppended = "trace.appended"
	EventGap      = "trace.gap"
)

// The reasons of a gap.
const (
	GapExpired  = "expired"
	GapReplaced = "replaced"
	GapBehind   = "behind"
)

// Gap says that executions of an instance were not seen: TraceGap.
type Gap struct {
	Instance string `json:"instance"`
	Reason   string `json:"reason"`
}

// Event is one event of the live stream: an execution that ended, or a gap.
type Event struct {
	Kind    string
	Summary *Summary
	Gap     *Gap
}

// subscriptionBuffer is how many events may wait for one stream; a stream
// that falls further behind is ended, as /api/events ends a slow client.
const subscriptionBuffer = 256

// Subscription is one open live stream of an integration.
type Subscription struct {
	events chan Event
	filter Filter
	f      *follower
	s      *Service

	once sync.Once
}

// Events is the channel of the stream's events. It is closed when the
// stream ends: closed by its owner, too slow, the integration gone, or the
// router closed.
func (sub *Subscription) Events() <-chan Event { return sub.events }

// Close ends the stream. When it was the last stream of its integration,
// the router stops following its instances.
func (sub *Subscription) Close() { sub.s.unsubscribe(sub) }

// matches reports whether an execution passes the stream's filters.
func (sub *Subscription) matches(sum Summary) bool {
	f := sub.filter
	switch {
	case f.Flow != "" && sum.Flow != f.Flow:
		return false
	case f.Status != "" && sum.Status != f.Status:
		return false
	case f.Step != "" && !sum.steps[f.Step] && !strings.HasSuffix(sum.FailedAt, "/"+f.Step):
		return false
	}
	return true
}

// follower follows the message history of every instance of one
// integration while at least one stream of it is open.
type follower struct {
	integration string
	cancel      context.CancelFunc
	done        chan struct{}

	// subs is guarded by the Service's lock.
	subs map[*Subscription]struct{}
}

// cursor is where the follower is in one instance's history.
type cursor struct {
	next    string
	version int
	// gone is when the instance was last missed from the fleet; zero while
	// it is there.
	gone time.Time
	// replayed are the executions whose first state was replayed, and
	// steps the steps of each execution, until it ends.
	replayed map[string]bool
	steps    map[string]map[string]bool
}

// maxOpenExecutions bounds what a cursor keeps of executions that did not
// end yet.
const maxOpenExecutions = 10_000

// The bounds of one look at an instance: how many pages of how many
// transitions. An instance that has more is skipped ahead to its end, with
// a gap behind.
const (
	maxPagesPerTick = 20
	pageSize        = historyMax
)

// keepCursor is how long the cursor of an instance that went is kept: an
// instance that comes back under its name (a runtime that restarted, with
// its history) goes on from it.
const keepCursor = 10 * time.Minute

// Subscribe opens a live stream of an integration: from now on, every
// execution of it that ends and passes the filters, and the gaps. The
// router follows the integration's instances from the first stream on, and
// stops when the last closes.
func (s *Service) Subscribe(integration string, f Filter) (*Subscription, error) {
	if _, err := s.cfg.Fleet.Get(integration); err != nil {
		return nil, s.fleetError(integration, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, unavailable("the Factory is stopping")
	}
	fl := s.followers[integration]
	if fl == nil {
		ctx, cancel := context.WithCancel(context.Background())
		fl = &follower{integration: integration, cancel: cancel, done: make(chan struct{}), subs: map[*Subscription]struct{}{}}
		s.followers[integration] = fl
		go func() {
			defer close(fl.done)
			s.follow(ctx, fl)
		}()
	}
	sub := &Subscription{events: make(chan Event, subscriptionBuffer), filter: f, f: fl, s: s}
	fl.subs[sub] = struct{}{}
	return sub, nil
}

// unsubscribe removes a stream, and its follower when it was the last.
func (s *Service) unsubscribe(sub *Subscription) {
	sub.once.Do(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(sub.f.subs, sub)
		close(sub.events)
		if len(sub.f.subs) == 0 && s.followers[sub.f.integration] == sub.f {
			delete(s.followers, sub.f.integration)
			sub.f.cancel()
		}
	})
}

// Following reports whether the router follows the instances of an
// integration now, for tests.
func (s *Service) Following(integration string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.followers[integration]
	return ok
}

// Close ends every stream and stops following; it waits until no follower
// runs.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	var subs []*Subscription
	var followers []*follower
	for _, fl := range s.followers {
		followers = append(followers, fl)
		for sub := range fl.subs {
			subs = append(subs, sub)
		}
	}
	s.mu.Unlock()
	for _, sub := range subs {
		sub.Close()
	}
	for _, fl := range followers {
		fl.cancel()
		<-fl.done
	}
}

// deliver sends an event to every stream of the follower that wants it. A
// stream that cannot take it is ended.
func (s *Service) deliver(fl *follower, ev Event) {
	s.mu.Lock()
	var slow []*Subscription
	for sub := range fl.subs {
		if ev.Summary != nil && !sub.matches(*ev.Summary) {
			continue
		}
		select {
		case sub.events <- ev:
		default:
			slow = append(slow, sub)
		}
	}
	s.mu.Unlock()
	for _, sub := range slow {
		sub.Close()
	}
}

// endAll ends every stream of a follower, such as when its integration is
// gone.
func (s *Service) endAll(fl *follower) {
	s.mu.Lock()
	subs := make([]*Subscription, 0, len(fl.subs))
	for sub := range fl.subs {
		subs = append(subs, sub)
	}
	s.mu.Unlock()
	for _, sub := range subs {
		sub.Close()
	}
}

// wantsSteps reports whether a stream of the follower filters by step: the
// follower then reads every transition, not only the ends.
func (s *Service) wantsSteps(fl *follower) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sub := range fl.subs {
		if sub.filter.Step != "" {
			return true
		}
	}
	return false
}

// follow is the follower's loop: it looks at every instance at once, then
// every FollowInterval, until ctx is done. Every instance is followed from
// its end, so that nothing before the stream opened is sent: those there at
// the start, and a new one that appears later, with a gap replaced (what it
// ended before it was first seen is not sent). An instance that goes keeps
// its cursor for keepCursor: when it comes back under its name (a runtime
// restarted with its history) it goes on from there, and when its history
// does not know the cursor any more, the gap says so and it goes on from
// its end. Nothing old is sent again.
func (s *Service) follow(ctx context.Context, fl *follower) {
	cursors := map[string]*cursor{}
	first := true
	tick := time.NewTicker(s.cfg.FollowInterval)
	defer tick.Stop()
	for {
		monitors, err := s.cfg.Fleet.Monitors(fl.integration)
		if err != nil {
			s.endAll(fl)
			return
		}
		now := s.now()
		seen := map[string]bool{}
		var live []fleet.Monitor
		for _, m := range monitors {
			seen[m.Instance] = true
			c := cursors[m.Instance]
			switch {
			case c == nil:
				c = &cursor{next: "end", replayed: map[string]bool{}, steps: map[string]map[string]bool{}}
				cursors[m.Instance] = c
				if !first {
					s.deliver(fl, Event{Kind: EventGap, Gap: &Gap{Instance: m.Instance, Reason: GapReplaced}})
				}
			case !c.gone.IsZero():
				c.gone = time.Time{} // back: on from where it was
			}
			c.version = m.Version
			live = append(live, m)
		}
		for instance, c := range cursors {
			switch {
			case seen[instance]:
			case c.gone.IsZero():
				c.gone = now
			case now.Sub(c.gone) > keepCursor:
				delete(cursors, instance)
			}
		}
		first = false
		steps := s.wantsSteps(fl)
		var wg sync.WaitGroup
		for _, m := range live {
			c := cursors[m.Instance]
			wg.Go(func() { s.followInstance(ctx, fl, m, c, steps) })
		}
		wg.Wait()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// followInstance reads what an instance's history appended since its
// cursor, and sends the executions that ended.
func (s *Service) followInstance(ctx context.Context, fl *follower, m fleet.Monitor, c *cursor, steps bool) {
	for range s.pagesPerTick {
		if ctx.Err() != nil {
			return
		}
		q := url.Values{"after": {c.next}, "limit": {itoa(s.pageSize)}}
		if !steps {
			q.Set("status", strings.Join(endStatusList, ",")+","+statusReplayed)
		}
		callCtx, cancel := context.WithTimeout(ctx, s.cfg.ListTimeout)
		var page difPage
		err := s.client.get(callCtx, m.URL, "/history", q, "", &page)
		cancel()
		if err != nil {
			d, ok := asDIF(err)
			switch {
			case ok && d.Status == http.StatusGone && d.Oldest != "":
				// The history dropped what was not read yet: on from its
				// end, so that a stream is never flooded with the past.
				s.deliver(fl, Event{Kind: EventGap, Gap: &Gap{Instance: m.Instance, Reason: GapExpired}})
				c.next = "end"
				continue
			case ok && d.Status == http.StatusBadRequest && d.Code == "unknown-cursor":
				// Another history: the instance was replaced under its name.
				s.deliver(fl, Event{Kind: EventGap, Gap: &Gap{Instance: m.Instance, Reason: GapReplaced}})
				c.next = "end"
				continue
			}
			s.log.Debug("an instance's history was not read", "integration", fl.integration, "instance", m.Instance, "error", err)
			return
		}
		for _, t := range page.Transitions {
			s.take(fl, m, c, t)
		}
		if page.Next != "" {
			c.next = page.Next
		}
		if !page.More {
			return
		}
	}
	// More pages than one look reads: the stream cannot keep up with what
	// the instance records. It skips to the end, and says so.
	s.deliver(fl, Event{Kind: EventGap, Gap: &Gap{Instance: m.Instance, Reason: GapBehind}})
	c.next = "end"
}

// take takes in one transition of an instance's history.
func (s *Service) take(fl *follower, m fleet.Monitor, c *cursor, t difTransition) {
	if len(c.replayed) > maxOpenExecutions || len(c.steps) > maxOpenExecutions {
		// Executions that never end (an interrupted run) are forgotten.
		clear(c.replayed)
		clear(c.steps)
	}
	if t.Status == statusReplayed {
		c.replayed[t.Exec] = true
	}
	if !t.end() {
		if t.Step != "" {
			if c.steps[t.Exec] == nil {
				c.steps[t.Exec] = map[string]bool{}
			}
			c.steps[t.Exec][t.Step] = true
		}
		return
	}
	sum := s.summaryOf(fl.integration, fleet.Monitor{Instance: m.Instance, Version: c.version}, t)
	sum.Replayed = c.replayed[t.Exec]
	sum.steps = c.steps[t.Exec]
	delete(c.replayed, t.Exec)
	delete(c.steps, t.Exec)
	s.deliver(fl, Event{Kind: EventAppended, Summary: &sum})
}
