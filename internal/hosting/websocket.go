package hosting

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// watched is an open WebSocket through the edge, closed as soon as its
// viewer no longer qualifies.
type watched struct {
	conn net.Conn
	key  string
	site pgtype.UUID
}

// hijacker hands the proxy the connection for a WebSocket and keeps it on
// the edge's list until it closes.
type hijacker struct {
	*recorder
	edge *Edge
	key  string
	site pgtype.UUID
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
	w := &watched{conn: conn, key: h.key, site: h.site}
	h.edge.mu.Lock()
	if h.edge.conns == nil {
		h.edge.conns = map[*watched]struct{}{}
	}
	h.edge.conns[w] = struct{}{}
	h.edge.mu.Unlock()
	return &closing{Conn: conn, done: func() {
		h.edge.mu.Lock()
		delete(h.edge.conns, w)
		h.edge.mu.Unlock()
	}}, rw, nil
}

// closing takes a connection off the list when it closes.
type closing struct {
	net.Conn
	done func()
}

func (c *closing) Close() error {
	c.done()
	return c.Conn.Close()
}

// recheckConns closes every open WebSocket whose cookie no longer lets its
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
		slog.InfoContext(ctx, "a site's WebSocket closed: its viewer or site no longer qualifies", "event", "hosting.socket_closed", "site_id", w.site.String())
		_ = w.conn.Close() // the proxy's copy loop ends and removes it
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
