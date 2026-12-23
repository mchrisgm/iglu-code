package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// collabRelay stands between the igloo's editors and the collaboration
// server (spec §12.19). Each person's editor has a port of its own, and the
// relay adds who they are: the token that Iglu signed for them never reaches
// an editor, nor does the room's. The guests' editors can only join the room
// that the owner's opened.
type collabRelay struct {
	server *url.URL
	via    *http.Transport
	listen func(port int) (net.Listener, error)

	mu   sync.Mutex
	room string         // the owner's
	open int            // connections of the owner's editor to it
	on   map[int]func() // what closes each port
}

func newCollabRelay(server, proxyFile string) (*collabRelay, error) {
	u, err := url.Parse(server)
	if err != nil {
		return nil, err
	}
	return &collabRelay{server: u, on: map[int]func(){}, listen: loopback,
		via: &http.Transport{DialContext: throughProxy(proxyFile), TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: time.Minute}}, nil
}

// throughProxy dials through the igloo's proxy with CONNECT, for http and
// https alike, or straight where the igloo has none.
func throughProxy(file string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		proxy := ""
		for _, line := range readEnv(file) {
			if v, ok := strings.CutPrefix(line, "https_proxy="); ok {
				proxy = strings.Trim(v, `"'`)
			}
		}
		if proxy == "" {
			return d.DialContext(ctx, network, addr)
		}
		u, err := url.Parse(proxy)
		if err != nil {
			return nil, err
		}
		conn, err := d.DialContext(ctx, network, u.Host)
		if err != nil {
			return nil, err
		}
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		_, err = fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", addr, addr)
		var res *http.Response
		in := bufio.NewReader(conn)
		if err == nil {
			res, err = http.ReadResponse(in, nil)
		}
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode != http.StatusOK {
				err = fmt.Errorf("the proxy answered %s", res.Status)
			}
		}
		if err == nil && in.Buffered() > 0 {
			err = errors.New("the collaboration server spoke first")
		}
		if err != nil {
			_ = conn.Close()
			return nil, err
		}
		return conn, conn.SetDeadline(time.Time{})
	}
}

func loopback(port int) (net.Listener, error) {
	return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

// serve opens port on the loopback for one person's editor.
func (c *collabRelay) serve(port int, token string, owner bool) error {
	ln, err := c.listen(port)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background()) // ends a WebSocket, which Close does not
	hs := &http.Server{Handler: c.handler(token, owner), ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	c.mu.Lock()
	// Close does not know the listener before Serve has begun, so it is closed too.
	c.on[port] = func() { cancel(); _ = hs.Close(); _ = ln.Close() }
	c.mu.Unlock()
	go func() {
		if err := hs.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("an editor's way to the collaboration server stopped", "error", err.Error())
		}
	}()
	return nil
}

// drop closes a person's port and what goes through it.
func (c *collabRelay) drop(port int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	end := c.on[port]
	delete(c.on, port)
	c.mu.Unlock()
	if end != nil {
		end()
	}
}

func (c *collabRelay) close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	on := c.on
	c.on = map[int]func(){}
	c.mu.Unlock()
	for _, end := range on {
		end()
	}
	c.via.CloseIdleConnections()
}

const (
	jwtHeader = "X-Oct-Jwt"
	// placeholder is what editors have for a sign-in and a room of their own.
	placeholder = "iglu"
)

// handler is the part of the Open Collaboration server's API (0.3) that its
// editors use, with the sign-in answered here.
func (c *collabRelay) handler(user string, owner bool) http.Handler {
	// The server's room tokens, by what this person's editor has in their place.
	// They hold the role they were made for, so they end with the port.
	known := map[string]string{}
	proxy := &httputil.ReverseProxy{
		Transport: c.via,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(c.server)
			for _, h := range []string{"Origin", "Cookie", "Authorization"} {
				r.Out.Header.Del(h)
			}
			token := user
			c.mu.Lock()
			if t := known[r.In.Header.Get(jwtHeader)]; t != "" {
				token = t
			}
			if strings.HasPrefix(r.In.URL.Path, "/api/session/join/") {
				r.Out.URL.Path = strings.TrimSuffix(c.server.Path, "/") + "/api/session/join/" + url.PathEscape(c.room)
			}
			c.mu.Unlock()
			r.Out.Header.Set(jwtHeader, token)
		},
		ModifyResponse: func(res *http.Response) error { return c.hide(res, owner, known) },
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.WarnContext(r.Context(), "the collaboration server was not reached", "event", "agent.collab_unreachable", "error", err.Error())
			http.Error(w, "The collaboration server can't be reached.", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		room, open := c.room, c.open > 0
		c.mu.Unlock()
		p := r.URL.Path
		switch {
		case p == "/api/login/initial":
			answer(w, map[string]any{"pollToken": placeholder, "auth": map[string]any{"loginPageUrl": "", "providers": []string{}}})
		case strings.HasPrefix(p, "/api/login/poll/"):
			answer(w, map[string]any{"loginToken": placeholder})
		case p == "/api/session/create" && !owner:
			http.Error(w, "Only the igloo's owner can share it.", http.StatusForbidden)
		case p == "/iglu/room" && room != "" && open: // asked by room.js
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(p, "/api/session/join/") && (owner || room == "" || !open):
			http.Error(w, "The owner has not opened VS Code yet.", http.StatusNotFound)
		case p == "/api/session/create", strings.HasPrefix(p, "/api/session/join/"), strings.HasPrefix(p, "/api/session/poll/"),
			p == "/api/login/validate", p == "/api/meta", strings.HasPrefix(p, "/socket.io"), strings.HasPrefix(p, "/websocket"):
			if owner && r.Header.Get("Upgrade") != "" { // for as long as the owner's editor is in the room
				c.count(1)
				defer c.count(-1)
			}
			proxy.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func (c *collabRelay) count(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.open += n
}

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// hide keeps the room's token and name here and gives the editor others.
func (c *collabRelay) hide(res *http.Response, owner bool, known map[string]string) error {
	if res.StatusCode != http.StatusOK || !strings.Contains(res.Request.URL.Path, "/api/session/") {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err = errors.Join(err, res.Body.Close()); err != nil {
		return err
	}
	var body map[string]any
	if json.Unmarshal(raw, &body) == nil {
		if token, ok := body["roomToken"].(string); ok && token != "" {
			stand := rand.Text()
			c.mu.Lock()
			room, _ := body["roomId"].(string)
			if owner && room != "" {
				c.room = room
			}
			if owner && room != "" || len(known) >= 100 { // an earlier room's are worth nothing
				clear(known)
			}
			known[stand] = token
			c.mu.Unlock()
			body["roomToken"] = stand
		}
		if _, ok := body["roomId"]; ok {
			body["roomId"] = placeholder
		}
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	res.Body, res.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	res.Header.Set("Content-Length", strconv.Itoa(len(raw)))
	res.Header.Del("Etag")
	return nil
}
