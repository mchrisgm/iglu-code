package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/cliapi"
)

// The addresses a tunnel reaches, as internal/cliapi has them.
func portPath(iglooID string, port int) string {
	return fmt.Sprintf("/igloos/%s/ports/%d", iglooID, port)
}
func sitePath(id string) string { return "/sites/" + id }

// link is one connection to Iglu that carries many into igloos. It is made
// again whenever it breaks.
type link struct {
	c *client
	// say tells the person what happens to it.
	say func(string)

	mu   sync.Mutex
	conn *http.ClientConn // nil while there is none
	up   chan struct{}    // closed once there is one
}

func newLink(c *client, say func(string)) *link {
	return &link{c: c, say: say, up: make(chan struct{})}
}

func (l *link) set(conn *http.ClientConn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conn = conn
	close(l.up)
}

// down forgets conn, if it is still the link's: run does when it finds that
// it broke, and ask does when it finds that first.
func (l *link) down(conn *http.ClientConn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.conn == conn {
		l.conn, l.up = nil, make(chan struct{})
	}
}

// retry is the longest wait between two tries to connect, and the shortest
// time a connection must have lasted for the next wait to be short.
const retry = 30 * time.Second

// run keeps the link up until ctx ends, which is no error, or until trying
// again is of no use. The first connection must work.
func (l *link) run(ctx context.Context) error {
	wait, stale, first := time.Second, "", true
	for {
		token, err := l.c.token(ctx, spare, stale)
		var conn *watched
		if err == nil {
			conn, err = l.connect(ctx, token)
		}
		r, isRefusal := errors.AsType[*refused](err)
		switch {
		case ctx.Err() != nil:
			return nil
		case isRefusal && r.status == http.StatusUnauthorized && stale != token:
			stale = token // renew it once
			continue
		case err != nil && (first || errors.Is(err, errEnded) || isRefusal && r.status < 500 && r.status != http.StatusTooManyRequests):
			return err
		case err == nil:
			if !first {
				l.say("Connected to Iglu again.")
			}
			first = false
			since := time.Now()
			if stale = l.keep(ctx, conn, token); ctx.Err() != nil {
				return nil
			}
			l.say("Lost the connection to Iglu. Connecting again…")
			if time.Since(since) > retry {
				wait = time.Second
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait/2 + rand.N(wait/2)): //nolint:gosec // spreads the tries after a server restarts; no secret
		}
		wait = min(2*wait, retry)
	}
}

// connect opens the WebSocket and HTTP/2 on it.
func (l *link) connect(ctx context.Context, token string) (*watched, error) {
	dial, cancel := context.WithTimeout(ctx, requestWait)
	defer cancel()
	hc := l.c.app.http()
	hc.Timeout = 0                                                                                                                                                             // the connection stays
	ws, resp, err := websocket.Dial(dial, l.c.server+cliapi.TunnelPath, &websocket.DialOptions{HTTPClient: hc, HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}}) //nolint:bodyclose // the library keeps the answer in memory
	if err != nil {
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			return nil, refusal(l.c.server, resp)
		}
		return nil, unreachable(l.c.server, err)
	}
	w := &watched{Conn: websocket.NetConn(context.WithoutCancel(ctx), ws, websocket.MessageBinary), ended: make(chan struct{})}
	conn, err := cliapi.OpenTunnel(dial, w)
	if err != nil {
		_ = ws.CloseNow()
		return nil, unreachable(l.c.server, err)
	}
	w.http = conn
	return w, nil
}

// watched is the connection under a link. ended closes when it breaks, and
// why then says how.
type watched struct {
	net.Conn
	http  *http.ClientConn
	once  sync.Once
	ended chan struct{}
	why   error
}

func (w *watched) Read(p []byte) (int, error) {
	n, err := w.Conn.Read(p)
	if err != nil {
		w.once.Do(func() {
			w.why = err
			close(w.ended)
		})
	}
	return n, err
}

// keep lends conn out until it breaks or ctx ends. It renews the sign-in well
// before it runs out, since Iglu closes a tunnel whose sign-in has. It returns
// token when Iglu no longer takes it.
func (l *link) keep(ctx context.Context, conn *watched, token string) (stale string) {
	l.set(conn.http)
	defer l.down(conn.http)
	defer func() { _ = conn.Close() }()
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ""
		case <-conn.ended:
			if websocket.CloseStatus(conn.why) == cliapi.SignInEnded {
				return token
			}
			return ""
		case <-tick.C:
			// A failure is tried again next minute, and shows at the latest
			// when Iglu closes the connection.
			if fresh, err := l.c.token(ctx, time.Hour, ""); err == nil {
				token = fresh
			}
		}
	}
}

// reach is how long a new connection waits for the link to come back.
const reach = 20 * time.Second

// ask sends one request over the link, once more if the link broke under it.
func (l *link) ask(ctx context.Context, method, path string, body func() io.Reader) (*http.Response, error) {
	wait, cancel := context.WithTimeout(ctx, reach)
	defer cancel()
	for try := 0; ; try++ {
		l.mu.Lock()
		conn, up := l.conn, l.up
		l.mu.Unlock()
		if conn == nil {
			select {
			case <-up:
				continue
			case <-wait.Done():
				return nil, errors.New("there is no connection to Iglu now")
			}
		}
		req, err := http.NewRequestWithContext(ctx, method, "http://iglu"+path, body())
		if err != nil {
			return nil, err
		}
		resp, err := conn.RoundTrip(req)
		if err != nil {
			if ctx.Err() == nil && try == 0 && conn.Err() != nil {
				l.down(conn)
				continue
			}
			return nil, fmt.Errorf("the connection to Iglu failed: %w", err)
		}
		if resp.StatusCode >= 300 {
			defer func() { _ = resp.Body.Close() }()
			return nil, refusal(l.c.server, resp)
		}
		return resp, nil
	}
}

// check asks Iglu whether path may be reached.
func (l *link) check(ctx context.Context, path string) error {
	resp, err := l.ask(ctx, http.MethodPut, path, func() io.Reader { return http.NoBody })
	if err == nil {
		_ = resp.Body.Close()
	}
	return err
}

// open makes one TCP connection to path, for as long as ctx lasts.
func (l *link) open(ctx context.Context, path string) (agentapi.Stream, error) {
	var w *io.PipeWriter
	resp, err := l.ask(ctx, http.MethodPost, path, func() io.Reader { //nolint:bodyclose // the stream closes it
		var r *io.PipeReader
		r, w = io.Pipe()
		return r
	})
	if err != nil {
		if w != nil {
			_ = w.Close()
		}
		return nil, err
	}
	return agentapi.NewStream(resp.Body, w), nil
}

// carry passes bytes between a local connection and one in an igloo until
// either ends.
func carry(local *net.TCPConn, far agentapi.Stream) {
	go func() {
		if _, err := io.Copy(far, local); err != nil {
			_ = far.Close()
			return
		}
		_ = far.CloseWrite()
	}()
	if _, err := io.Copy(local, far); err != nil {
		_ = local.SetLinger(0) // the app here sees a broken connection, not an end
	}
	_ = local.Close()
	_ = far.Close()
}
