package hosting

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/ownpage"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// watched is an open WebSocket, or a request still being answered, closed as
// soon as its viewer no longer qualifies.
type watched struct {
	close func()
	key   string
	site  pgtype.UUID
}

// watch keeps a connection on the edge's list until the returned func is
// called.
func (e *Edge) watch(key string, site pgtype.UUID, closeIt func()) (forget func()) {
	w := &watched{close: closeIt, key: key, site: site}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.conns == nil {
		e.conns = map[*watched]struct{}{}
	}
	e.conns[w] = struct{}{}
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		delete(e.conns, w)
	}
}

// hijacker hands the proxy the connection for a WebSocket and keeps it on
// the edge's list until it closes.
type hijacker struct {
	*recorder
	edge *Edge
	key  string
	site pgtype.UUID
	used func()
}

func (h *hijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := h.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hosting: the connection cannot be taken over")
	}
	h.status = http.StatusSwitchingProtocols
	conn, rw, err := hj.Hijack()
	if err != nil {
		return nil, nil, err
	}
	forget := h.edge.watch(h.key, h.site, func() { _ = conn.Close() })
	return &closing{Conn: conn, done: forget, sent: &h.sent, used: h.used}, rw, nil
}

// closing takes a connection off the list when it closes, counts what is sent
// over it, and hears what the viewer sends.
type closing struct {
	net.Conn
	done func()
	sent *atomic.Int64

	frames ownpage.Frames
	used   func()
}

func (c *closing) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 && c.frames.Feed(b[:n]) {
		c.used()
	}
	return n, err
}

func (c *closing) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.sent.Add(int64(n))
	return n, err
}

func (c *closing) Close() error {
	c.done()
	return c.Conn.Close()
}

// recheckConns closes every open WebSocket and unfinished answer whose cookie no longer lets its
// holder open the site, or whose site no longer serves, checking each again
// now.
func (e *Edge) recheckConns(ctx context.Context) {
	e.mu.Lock()
	open := make([]*watched, 0, len(e.conns))
	for w := range e.conns {
		open = append(open, w)
	}
	var gen int64
	if e.routes != nil {
		gen = e.routes.gen
	}
	e.mu.Unlock()
	for _, w := range open {
		v, err := e.check(ctx, []byte(w.key), gen)
		if err == nil && v.allowed && v.site == w.site && e.serving(ctx, w.site) {
			continue
		}
		slog.InfoContext(ctx, "a site's connection closed: its viewer or site no longer qualifies", "event", "hosting.socket_closed", "site_id", w.site.String())
		w.close() // the proxy's copy loop ends
		e.mu.Lock()
		delete(e.conns, w)
		delete(e.known, w.key)
		e.mu.Unlock()
	}
}

// serving says whether a site's open sockets may stay: it is not stopped and
// its igloo is neither quarantined nor cut off (spec §15.2). Not "running":
// an autosave or patching holds a running igloo in another status, and a
// stopped one ends its own connections. Unknown is no.
func (e *Edge) serving(ctx context.Context, id pgtype.UUID) bool {
	q := store.New(e.Sites.pool)
	site, err := q.SiteByID(ctx, id)
	if err != nil || site.EndedAt.Valid || site.State == "paused" || site.State == "suspended" {
		return false
	}
	ig, err := q.IglooByID(ctx, site.IglooID)
	return err == nil && ig.Status != "quarantined" && !ig.NetworkCutAt.Valid
}

func jsonList(raw []byte, into *[]string) error { return json.Unmarshal(raw, into) }
