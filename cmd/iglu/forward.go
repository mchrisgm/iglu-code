package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// listen takes a port on this computer's own loopback, never a network
// address: the app behind it is for its owner alone.
func listen(ctx context.Context, port int, instead string) (*net.TCPListener, error) {
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		if e, ok := errors.AsType[*net.OpError](err); ok {
			err = e.Err
		}
		return nil, fmt.Errorf("port %d on this computer cannot be used (%w). %s", port, err, instead)
	}
	return ln.(*net.TCPListener), nil
}

// notes prints what happens to a running tunnel, and nothing twice in a row.
type notes struct {
	mu   sync.Mutex
	to   io.Writer
	last string
}

func (n *notes) say(text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if text != n.last {
		n.last = text
		_, _ = fmt.Fprintf(n.to, "%s  %s\n", time.Now().Format(time.TimeOnly), text)
	}
}

// ports reads PORT[:LOCALPORT].
func ports(given string) (remote, local int, ok bool) {
	r, l, two := strings.Cut(given, ":")
	if !two {
		l = r
	}
	remote, err := strconv.Atoi(r)
	local, err2 := strconv.Atoi(l)
	return remote, local, err == nil && err2 == nil && remote > 0 && remote < 1<<16 && local >= 0 && local < 1<<16
}

func (a *app) forward(ctx context.Context, args []string) error {
	how := errUsage("forward IGLOO PORT[:LOCALPORT]")
	if len(args) != 2 {
		return how
	}
	remote, local, ok := ports(args[1])
	if !ok {
		return how
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	acc, err := c.account(ctx)
	if err != nil {
		return err
	}
	ig, err := acc.igloo(args[0])
	if err != nil {
		return err
	}
	ln, err := listen(ctx, local, fmt.Sprintf("Choose another, such as iglu forward %s %d:%d", ig.Name, remote, 10000+remote%50000))
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	n := &notes{to: a.err}
	l := newLink(c, n.say)
	go func() { stop(l.run(ctx)) }()
	path := portPath(ig.ID, remote)
	if err := l.check(ctx, path); err != nil {
		return cause(ctx, err)
	}
	if err := a.say("http://localhost:%d is port %d in %s. Press Ctrl+C to stop.", ln.Addr().(*net.TCPAddr).Port, remote, ig.Name); err != nil {
		return err
	}
	defer context.AfterFunc(ctx, func() { _ = ln.Close() })()
	for {
		conn, err := ln.AcceptTCP()
		if err != nil {
			return cause(ctx, err)
		}
		go func() {
			far, err := l.open(ctx, path)
			if err != nil {
				_ = conn.SetLinger(0)
				_ = conn.Close()
				if final(err) {
					stop(err)
				} else if ctx.Err() == nil {
					n.say(err.Error())
				}
				return
			}
			carry(conn, far)
		}()
	}
}

// cause is what stopped a tunnel: Ctrl+C is no failure.
func cause(ctx context.Context, err error) error {
	switch why := context.Cause(ctx); {
	case why == nil:
		return err
	case errors.Is(why, context.Canceled):
		return nil
	default:
		return why
	}
}

// final is a refusal that will not change while the command runs.
func final(err error) bool {
	r, ok := errors.AsType[*refused](err)
	return ok && slices.Contains([]string{"killed", "not_found", "port_not_allowed"}, r.Code)
}

func (a *app) up(ctx context.Context, args []string) error {
	flags := a.flags("up")
	port := flags.Int("port", 0, "the port on this computer (default 7700, or what your Iglu server says)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 || *port < 0 || *port >= 1<<16 {
		return errUsage("up [--port N]")
	}
	c, err := a.client()
	if err != nil {
		return err
	}
	acc, err := c.account(ctx)
	if err != nil {
		return err
	}
	if *port == 0 {
		*port = acc.LocalPort
	}
	instead := "Choose another with iglu up --port N"
	if *port < 1024 {
		instead = "Without --port, iglu uses one that needs no special rights"
	}
	ln, err := listen(ctx, *port, instead)
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	n := &notes{to: a.err}
	l := newLink(c, n.say)
	go func() { stop(l.run(ctx)) }()

	rows := [][]string{}
	for _, ig := range acc.Igloos {
		for _, s := range ig.Sites {
			note := siteState(s, ig)
			rows = append(rows, []string{"http://" + localHost(s.Name, *port), note})
		}
	}
	if len(rows) == 0 {
		if err := a.say("You host no sites yet. Ones you add in an igloo's Hosting tab open at http://%s", localHost("NAME", *port)); err != nil {
			return err
		}
	} else if err := a.table(nil, rows); err != nil {
		return err
	}
	if err := a.say("Press Ctrl+C to stop."); err != nil {
		return err
	}
	srv := &http.Server{Handler: newRouter(c, l, acc, n.say), ReadHeaderTimeout: requestWait, ErrorLog: quiet}
	defer context.AfterFunc(ctx, func() { _ = srv.Close() })()
	return cause(ctx, srv.Serve(ln))
}

// siteState says what a site does now, or why no tunnel reaches it.
func siteState(s site, ig igloo) string {
	switch {
	case !ig.Forward.Allowed:
		return ig.Forward.Reason
	case s.Type != "static_snapshot" && ig.Status != "running":
		return ig.Name + " is " + ig.Status
	}
	return s.State
}

// localHost is where a site opens on this computer. Browsers take every
// *.localhost name for the computer itself (RFC 6761).
func localHost(name string, port int) string {
	if port == 80 {
		return name + ".localhost"
	}
	return name + ".localhost:" + strconv.Itoa(port)
}

// router answers for the person's sites by the name in the request.
type router struct {
	c     *client
	proxy *httputil.ReverseProxy

	mu    sync.Mutex
	sites map[string]string // id by name
	read  time.Time
}

func newRouter(c *client, l *link, acc account, say func(string)) *router {
	r := &router{c: c}
	r.keep(acc)
	r.proxy = &httputil.ReverseProxy{
		ErrorLog: quiet,
		Transport: &http.Transport{
			DisableCompression: true, MaxIdleConnsPerHost: 16, IdleConnTimeout: 30 * time.Second,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				id, _, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				// The connection outlives the request that made it.
				far, err := l.open(context.WithoutCancel(ctx), sitePath(id))
				if err != nil {
					return nil, err
				}
				return streamConn{far}, nil
			},
		},
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(&url.URL{Scheme: "http", Host: p.In.Context().Value(siteKey{}).(string)})
			p.Out.Host = p.In.Host
		},
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			if req.Context().Err() == nil {
				say(err.Error())
			}
			http.Error(w, "iglu: "+err.Error(), http.StatusBadGateway)
		},
	}
	return r
}

type siteKey struct{}

func (r *router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	host := strings.ToLower(req.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	name, ok := strings.CutSuffix(strings.TrimSuffix(host, "."), ".localhost")
	switch {
	case !ok || name == "":
		// A name of someone else's that points here would let their pages in.
		http.Error(w, "iglu: open one of your sites, such as http://myapp.localhost. iglu sites lists them.", http.StatusMisdirectedRequest)
		return
	case foreign(req):
		http.Error(w, "iglu: another website may not use your sites on this computer.", http.StatusForbidden)
		return
	}
	id, err := r.site(req.Context(), name)
	if err != nil {
		http.Error(w, "iglu: "+err.Error(), http.StatusBadGateway)
		return
	}
	if id == "" {
		http.Error(w, fmt.Sprintf("iglu: you have no site called %q. iglu sites lists yours.", name), http.StatusNotFound)
		return
	}
	r.proxy.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), siteKey{}, id)))
}

// foreign is a request that a page of another website made. There is no
// sign-in on this computer's own addresses, so without this every website the
// person visits could read and use their sites here. A link to one still works.
func foreign(req *http.Request) bool {
	from, origin := req.Header.Get("Sec-Fetch-Site"), req.Header.Get("Origin")
	switch {
	case from == "same-origin" || from == "none" || origin == "http://"+req.Host:
		return false
	case from == "" && origin == "":
		return false // a tool on this computer, not a page
	}
	return req.Method != http.MethodGet || req.Header.Get("Sec-Fetch-Mode") != "navigate" || req.Header.Get("Sec-Fetch-Dest") != "document"
}

// site finds a site's id by name, and asks Iglu when the list is old: sites
// come and go while iglu up runs.
func (r *router) site(ctx context.Context, name string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.sites[name]
	if age := time.Since(r.read); ok && age < time.Minute || age < 3*time.Second {
		return id, nil
	}
	acc, err := r.c.account(ctx)
	if err != nil {
		if ok { // the tunnel itself says what is wrong
			return id, nil
		}
		return "", err
	}
	r.keep(acc)
	return r.sites[name], nil
}

func (r *router) keep(acc account) {
	r.sites, r.read = map[string]string{}, time.Now()
	for _, ig := range acc.Igloos {
		for _, s := range ig.Sites {
			r.sites[s.Name] = s.ID
		}
	}
}
