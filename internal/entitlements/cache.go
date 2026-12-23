package entitlements

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// channel is where the triggers of migration 00019 announce changes.
const channel = "iglu_entitlements"

// changes is where the triggers of migration 00902 announce what is not an
// entitlement, and where servers wake each other's workers.
const changes = "iglu_changes"

// maxAge bounds how long an entry lives even when no notice arrives, in case
// one is lost between a dropped connection and the next LISTEN.
const maxAge = 5 * time.Minute

type entry struct {
	fields map[string]Field
	until  time.Time
}

// cache keeps entitlements per person while a listener hears every change.
// Without one (not started, or reconnecting) it keeps nothing, so a value is
// never staler than the database.
type cache struct {
	mu      sync.Mutex
	live    bool
	gen     uint64 // goes up at every flush
	entries map[string]entry
}

func (c *cache) listening() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.live
}

func (c *cache) get(person string, now time.Time) (map[string]Field, uint64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[person]
	return e.fields, c.gen, ok && c.live && now.Before(e.until)
}

// put keeps a result unless the cache was flushed since gen was read: the
// result may predate the change that flushed it.
func (c *cache) put(person string, gen uint64, e entry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live && c.gen == gen {
		c.entries[person] = e
	}
}

func (c *cache) flush(live bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.live, c.entries = live, map[string]entry{}
	c.gen++
}

// Run listens for changes until ctx is cancelled, dropping every cached
// entitlement at each one; entitlements are cached only while it listens.
// A lost connection is retried with growing waits.
func (s *Service) Run(ctx context.Context) {
	wait := time.Second
	for ctx.Err() == nil {
		err := s.listen(ctx)
		s.cache.flush(false)
		if s.Listening != nil {
			s.Listening(false)
		}
		if ctx.Err() != nil {
			return
		}
		slog.ErrorContext(ctx, "entitlements: lost the change listener; not caching until it is back", "event", "entitlements.listener_lost", "error", err.Error())
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, time.Minute)
	}
}

func (s *Service) listen(ctx context.Context) error {
	conn, err := pgx.ConnectConfig(ctx, s.pool.Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	if _, err := conn.Exec(ctx, "LISTEN "+channel+"; LISTEN "+changes); err != nil {
		return err
	}
	if s.Listening != nil {
		s.Listening(true)
	}
	n := &pgconn.Notification{Channel: channel} // whatever changed before it listened
	for {
		if n.Payload == "" || n.Payload == "settings" {
			// Set on another server, a value must be here before anything is worked out from it.
			if err := s.settings.Load(ctx); err != nil {
				return err
			}
		}
		if n.Channel == channel {
			s.cache.flush(true)
		}
		if s.Changed != nil {
			s.Changed(n.Payload)
		}
		if n, err = conn.WaitForNotification(ctx); err != nil {
			return err
		}
	}
}
