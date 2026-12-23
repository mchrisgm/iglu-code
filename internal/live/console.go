package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/mchrisgm/iglu-code/internal/platformlog"
)

const (
	// DeltaEvery is how often an open console is sent what changed.
	DeltaEvery = 2 * time.Second
	// HiddenEvery is the same for a hidden tab (spec §19.5).
	HiddenEvery = 15 * time.Second
	// MaxPerUser caps the consoles one person has open at once.
	MaxPerUser = 10
	// MaxTotal caps everyone's consoles together.
	MaxTotal = 100
	// MaxOwnTotal caps everyone's views of their own igloos together, so a
	// flood of them cannot take the server down.
	MaxOwnTotal = 2000
	// recheckEvery is how often a console checks its viewer may still watch.
	recheckEvery = time.Minute
	// heartbeatEvery keeps proxies from closing a quiet connection.
	heartbeatEvery = 30 * time.Second
	// MaxLogLines caps the lines of one log source sent at a tick: 200 a
	// second at DeltaEvery (spec §19.5). Beyond it the newest are sent and
	// the rest counted as skipped.
	MaxLogLines = 400
)

// Topics a console may subscribe to now, each log topic also for one igloo
// as logs:<source>:<igloo id>. The alerts topic is their counts, in the
// header and on each igloo; what is raised is in the events.
var topics = []string{"igloos", "host", "events", "alerts", "activity", "logs:platform", "logs:audit", "logs:egress", "logs:provisioning", "logs:data", "logs:edge"}

// DefaultTopics are what a console gets before it asks for any.
var DefaultTopics = []string{"igloos", "host", "events", "alerts"}

// OwnerTopics are an owner's live view's topics, and its default: their
// igloos' stats, and the events of igloos and sites. Job logs arrive with jobs.
var OwnerTopics = []string{"igloos", "events", "activity"}

// ParseTopics checks a console's topics.
func ParseTopics(asked []string) ([]string, error) { return ParseTopicsIn(topics, asked) }

// ParseTopicsIn checks topics against those allowed.
func ParseTopicsIn(allowed, asked []string) ([]string, error) {
	out := make([]string, 0, len(asked))
	for _, t := range asked {
		if source, igloo := LogTopic(t); !slices.Contains(allowed, source) || source != t && !canonical(igloo) {
			return nil, fmt.Errorf("unknown or unavailable topic %q; topics are %s", t, strings.Join(allowed, ", "))
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out, nil
}

// LogTopic splits a log topic for one igloo, logs:<source>:<igloo id>, into
// the source's topic and the id; any other topic has no id.
func LogTopic(topic string) (source, igloo string) {
	if parts := strings.SplitN(topic, ":", 3); len(parts) == 3 && parts[0] == "logs" {
		return parts[0] + ":" + parts[1], parts[2]
	}
	return topic, ""
}

// canonical reports an igloo id written as log lines write it.
func canonical(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id
}

// Event is something that happened, for the events feed: an igloo that went
// from one status to another (Kind status), a site that did (Kind site), or
// an audited action (Kind action) on the object of type Target.
type Event struct {
	At    time.Time `json:"at"`
	Igloo string    `json:"igloo,omitempty"`
	Name  string    `json:"name"`
	Kind  string    `json:"kind"`
	From  string    `json:"from,omitempty"`
	To    string    `json:"to,omitempty"`
	// Action, Detail, Target and ID are an action's: Detail is the word that
	// completes it, such as approved.
	Action string `json:"action,omitempty"`
	Detail string `json:"detail,omitempty"`
	Target string `json:"target,omitempty"`
	ID     string `json:"id,omitempty"`
}

// Events are the changes of igloos' and sites' states from prev to next.
func Events(prev, next Snapshot) []Event {
	was, sites := make(map[string]string, len(prev.Igloos)), map[string]string{}
	for _, ig := range prev.Igloos {
		was[ig.ID] = ig.Status
		for _, s := range ig.Sites {
			sites[s.ID] = s.State
		}
	}
	var out []Event
	for _, ig := range next.Igloos {
		if from, ok := was[ig.ID]; ok && from != ig.Status {
			out = append(out, Event{At: next.SampledAt, Igloo: ig.ID, Name: ig.Name, Kind: "status", From: from, To: ig.Status})
		}
		for _, s := range ig.Sites {
			if from, ok := sites[s.ID]; ok && from != s.State {
				out = append(out, Event{At: next.SampledAt, Igloo: ig.ID, Name: s.Name, Kind: "site", From: from, To: s.State})
			}
		}
	}
	return out
}

// LogSource is one live log source.
type LogSource interface {
	// Last is the number of the newest line; a console starts after it.
	Last(ctx context.Context) (int64, error)
	// Since returns up to max lines after the line numbered after, the
	// number to ask after next, and how many lines it left out.
	Since(ctx context.Context, after int64, max int) ([]platformlog.Line, int64, int, error)
}

// LogBatch is the lines of one log source sent at a tick.
type LogBatch struct {
	Topic   string             `json:"topic"`
	Lines   []platformlog.Line `json:"lines"`
	Skipped int                `json:"skipped,omitempty"`
}

// Control is what a console asks for while open.
type Control struct {
	Topics []string // nil leaves them as they are
	Hidden *bool    // nil leaves it as it is
}

// ErrLost is returned when the viewer may no longer watch: signed out, or
// their role no longer gives them ops.live.view.
var ErrLost = errors.New("live: the viewer may no longer watch")

// Console streams one open console: a snapshot, then what changed every
// DeltaEvery (HiddenEvery while hidden), plus events.
type Console struct {
	Sampler *Sampler
	// Reach is whose igloos the viewer sees, asked at the start and every
	// minute; ErrLost ends the console.
	Reach func(ctx context.Context) (Reach, error)
	// Logs is the log source behind a topic, nil when the viewer may not
	// read it; asked once a topic is subscribed to, and again after each
	// Reach. A nil Logs has none.
	Logs func(ctx context.Context, topic string) (LogSource, error)
	// Send writes one message: its type and its data.
	Send   func(ctx context.Context, kind string, data any) error
	Topics []string
	Hidden bool
	// Every, HiddenOften and Recheck override DeltaEvery, HiddenEvery and
	// the minute between checks of the viewer (tests).
	Every, HiddenOften, Recheck time.Duration
	// Feed reads the audited actions of the events feed after a cursor, as
	// Sampler.Feed does; nil sends none, as for an owner's own view.
	Feed func(ctx context.Context, reach Reach, after int64) ([]Event, int64, error)
	// Changed gives a channel that closes when the viewer's reach may have
	// changed, so it is asked for at once; nil waits for the next Recheck.
	Changed func() <-chan struct{}
	// Done ends the console when the server stops.
	Done <-chan struct{}
	// Activity reads the viewer's own actions after a cursor, for the
	// "activity" topic that completes tutorial steps (spec §29.3); asked
	// with -1 it gives only the cursor to start from. Nil sends none.
	Activity func(ctx context.Context, after int64) ([]any, int64, error)
}

// Run streams until ctx ends, the viewer is lost, Done closes or a send
// fails.
func (c Console) Run(ctx context.Context, control <-chan Control) error {
	c.Every, c.HiddenOften = cmp.Or(c.Every, DeltaEvery), cmp.Or(c.HiddenOften, HiddenEvery)
	if c.Topics == nil {
		c.Topics = DefaultTopics
	}
	if c.Changed == nil {
		c.Changed = func() <-chan struct{} { return nil }
	}
	changed := c.Changed() // before Reach, so a change meanwhile is not missed
	reach, err := c.Reach(ctx)
	if err != nil {
		return err
	}
	again := func() (err error) {
		reach, err = c.Reach(ctx)
		return err
	}
	logs := &logTail{sources: map[string]LogSource{}, cursors: map[string]int64{}, refused: map[string]bool{}}
	prev, err := c.Sampler.For(ctx, reach)
	if err != nil {
		if err := c.unavailable(ctx); err != nil {
			return err
		}
	} else if err := c.Send(ctx, "snapshot", prev); err != nil {
		return err
	}
	var acted int64
	if c.Activity != nil {
		if _, acted, err = c.Activity(ctx, -1); err != nil {
			return err
		}
	}
	var fed int64
	if c.Feed != nil {
		if _, fed, err = c.Feed(ctx, reach, -1); err != nil {
			return err
		}
	}
	sent := time.Now()
	interval := func() time.Duration {
		if c.Hidden {
			return c.HiddenOften
		}
		return c.Every
	}
	tick := time.NewTicker(interval())
	defer tick.Stop()
	recheck := time.NewTicker(cmp.Or(c.Recheck, recheckEvery))
	defer recheck.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.Done:
			return nil
		case ctl, ok := <-control:
			if !ok {
				return nil
			}
			if ctl.Topics != nil {
				c.Topics = ctl.Topics
			}
			if ctl.Hidden != nil && *ctl.Hidden != c.Hidden {
				c.Hidden = *ctl.Hidden
				tick.Reset(interval())
			}
		case <-changed:
			changed = c.Changed()
			if err := again(); err != nil {
				return err
			}
			clear(logs.sources)
		case <-recheck.C:
			if err := again(); err != nil {
				return err
			}
			clear(logs.sources)
		case <-tick.C:
			if sentLogs, err := logs.send(ctx, c); err != nil {
				return err
			} else if sentLogs {
				sent = time.Now()
			}
			next, err := c.Sampler.For(ctx, reach)
			if err != nil {
				if err := c.unavailable(ctx); err != nil {
					return err
				}
				continue
			}
			if prev.SampledAt.IsZero() { // the first sample failed: start again
				if err := c.Send(ctx, "snapshot", next); err != nil {
					return err
				}
				prev, sent = next, time.Now()
				continue
			}
			// Comparing encodes every igloo twice, and samples come less often
			// than ticks. A changed reach waits for the next sample in prev.
			sampled := !next.SampledAt.Equal(prev.SampledAt)
			if sampled {
				if d := c.filter(Diff(prev, next)); !d.Empty() {
					if err := c.Send(ctx, "delta", d); err != nil {
						return err
					}
					sent = time.Now()
				}
			}
			if slices.Contains(c.Topics, "events") {
				var events []Event
				if sampled {
					events = Events(prev, next)
				}
				if c.Feed != nil {
					var acts []Event
					if acts, fed, err = c.Feed(ctx, reach, fed); err != nil {
						return err
					}
					events = append(events, acts...)
				}
				for _, e := range events {
					if err := c.Send(ctx, "event", e); err != nil {
						return err
					}
					sent = time.Now()
				}
			}
			if sampled {
				prev = next
			}
			if c.Activity != nil && slices.Contains(c.Topics, "activity") {
				var items []any
				if items, acted, err = c.Activity(ctx, acted); err != nil {
					return err
				}
				for _, a := range items {
					if err := c.Send(ctx, "activity", a); err != nil {
						return err
					}
					sent = time.Now()
				}
			}
			if time.Since(sent) >= heartbeatEvery {
				if err := c.Send(ctx, "heartbeat", map[string]time.Time{"sampledAt": prev.SampledAt}); err != nil {
					return err
				}
				sent = time.Now()
			}
		}
	}
}

// logTail follows a console's log topics from where each was subscribed.
type logTail struct {
	sources map[string]LogSource // as Logs answered, nil when refused
	cursors map[string]int64
	refused map[string]bool
}

func (t *logTail) source(ctx context.Context, c Console, topic string) (LogSource, error) {
	src, asked := t.sources[topic]
	if asked || c.Logs == nil {
		return src, nil
	}
	src, err := c.Logs(ctx, topic)
	if err != nil {
		return nil, err
	}
	t.sources[topic] = src
	return src, nil
}

// send sends each subscribed source's new lines, and says whether it sent
// anything. A topic the viewer may not read is refused once, by message.
func (t *logTail) send(ctx context.Context, c Console) (bool, error) {
	sent := false
	for topic := range t.sources { // unsubscribed: start afresh if asked again
		if !slices.Contains(c.Topics, topic) {
			delete(t.sources, topic)
			delete(t.cursors, topic)
			delete(t.refused, topic)
		}
	}
	for _, topic := range c.Topics {
		if !strings.HasPrefix(topic, "logs:") {
			continue
		}
		src, err := t.source(ctx, c, topic)
		if err != nil {
			return sent, err
		}
		if src == nil {
			if !t.refused[topic] {
				t.refused[topic] = true
				sent = true
				if err := c.Send(ctx, "error", map[string]string{"error": "forbidden", "topic": topic, "message": "Your role does not let you read these logs."}); err != nil {
					return sent, err
				}
			}
			continue
		}
		delete(t.refused, topic)
		cursor, ok := t.cursors[topic]
		if !ok {
			last, err := src.Last(ctx)
			if err != nil {
				continue // ask again at the next tick
			}
			t.cursors[topic] = last
			continue
		}
		lines, last, skipped, err := src.Since(ctx, cursor, MaxLogLines)
		if err != nil {
			continue // read again at the next tick
		}
		t.cursors[topic] = last
		if len(lines) > 0 || skipped > 0 {
			sent = true
			if err := c.Send(ctx, "log", LogBatch{Topic: topic, Lines: lines, Skipped: skipped}); err != nil {
				return sent, err
			}
		}
	}
	return sent, nil
}

func (c Console) unavailable(ctx context.Context) error {
	return c.Send(ctx, "error", map[string]string{"error": "statistics_unavailable", "message": "The live statistics cannot be read right now. Trying again in a few seconds."})
}

// filter keeps the parts of a delta the console subscribed to.
func (c Console) filter(d Delta) Delta {
	igloos, host, alerts := slices.Contains(c.Topics, "igloos"), slices.Contains(c.Topics, "host"), slices.Contains(c.Topics, "alerts")
	if !igloos {
		d.Added, d.Removed = nil, nil
	}
	changed := map[string]map[string]any{}
	for id, fields := range d.Igloos {
		if kept := keep(fields, igloos, alerts); len(kept) > 0 {
			changed[id] = kept
		}
	}
	d.Igloos, d.Header = changed, keep(d.Header, host, alerts)
	return d
}

// keep is the fields of an igloo or the header that are about alerts, the
// rest of them, or both.
func keep[T any](fields map[string]T, rest, alerts bool) map[string]T {
	out := map[string]T{}
	for name, v := range fields {
		if about := name == "alerts" || name == "alertSeverity"; about && alerts || !about && rest {
			out[name] = v
		}
	}
	return out
}

// ErrTooMany is returned when the viewer, or everyone, has too many
// consoles open.
var ErrTooMany = errors.New("live: too many consoles open")

// Seats counts open consoles against MaxPerUser and MaxTotal. Owners' views
// of their own igloos have their own Seats, so neither can use up the
// other's (spec §19.5: 100 consoles, not 100 open igloo pages).
type Seats struct {
	mu      sync.Mutex
	total   int
	perUser map[string]int
	// PerUser and Total override the limits.
	PerUser, Total int
	// Open follows how many are held, for the metrics; nil follows nothing.
	Open prometheus.Gauge
}

// Take holds a seat for user until the returned func is called.
func (s *Seats) Take(user string) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	perUser, total := cmp.Or(s.PerUser, MaxPerUser), cmp.Or(s.Total, MaxTotal)
	if s.total >= total || s.perUser[user] >= perUser {
		return nil, ErrTooMany
	}
	if s.perUser == nil {
		s.perUser = map[string]int{}
	}
	s.total++
	s.perUser[user]++
	if s.Open != nil {
		s.Open.Inc()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.total--
			if s.Open != nil {
				s.Open.Dec()
			}
			if s.perUser[user]--; s.perUser[user] == 0 {
				delete(s.perUser, user)
			}
		})
	}, nil
}
