package hosting

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/homeports"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/ownpage"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Sessions checks again that a main-origin session lasts, and hears when its
// person does something.
type Sessions interface {
	SessionByKey(ctx context.Context, key []byte) (identity.Session, error)
	Used(ctx context.Context, key []byte) error
}

// Edge is Iglu's edge router for hosted sites (spec §24.1): Host header to
// site, viewer check, ticket handshake, the site's state, then the proxy
// with its header rules and access log. It listens on the LAN only.
type Edge struct {
	Sites    *Service
	Sessions Sessions
	// BaseURL is Iglu's main origin, where viewers sign in.
	BaseURL string
	// Upstream proxies to a live site in its running igloo. Nil uses Proxy.
	Upstream func(site store.Site, ig store.Igloo) http.Handler
	// Wake starts a sleeping site's igloo, within capacity and budget.
	Wake func(ctx context.Context, site store.Site) error
	// Log, if set, writes each request a site answered to the live console's
	// Edge source (RequestLog).
	Log func(site store.Site, r Request)
	Now func() time.Time

	mu     sync.Mutex
	routes *routes
	known  map[string]*seen // by cookie hash
	conns  map[*watched]struct{}
}

// routes is the in-memory route table, rebuilt on every change.
type routes struct {
	gen       int64
	built     time.Time
	zone      string
	short     bool
	byName    map[string]store.Site
	redirects map[string]string
}

// seen is a site cookie checked within the re-check interval.
type seen struct {
	site, user pgtype.UUID
	session    []byte
	inspect    bool
	allowed    bool
	gen        int64
	checked    time.Time
	updated    time.Time // the site as it was checked
	used       time.Time // when its holder's session last heard of them; Edge.mu guards it
}

// rebuildEvery catches a change whose notice was lost.
const rebuildEvery = 15 * time.Second

// burst is how long changes may go on, as when the directory is synced,
// before open connections are checked once for all of them.
const burst = 250 * time.Millisecond

// table returns the route table, rebuilt if a change happened since.
func (e *Edge) table(ctx context.Context) (*routes, error) {
	gen, now := e.Sites.generation.Load(), e.now()
	e.mu.Lock()
	t := e.routes
	e.mu.Unlock()
	if t != nil && t.gen == gen && now.Sub(t.built) < rebuildEvery {
		return t, nil
	}
	q := store.New(e.Sites.pool)
	sites, err := q.LiveSites(ctx)
	if err != nil {
		return t, err
	}
	redirects, err := q.Redirects(ctx, at(now))
	if err != nil {
		return t, err
	}
	n := &routes{gen: gen, built: now, zone: e.Sites.zone(), byName: map[string]store.Site{}, redirects: map[string]string{}}
	_ = e.Sites.Settings.Decode("hosting.short_names", &n.short) // off when unreadable
	for _, s := range sites {
		n.byName[s.Name] = s
	}
	for _, r := range redirects {
		n.redirects[r.Name] = r.Target
	}
	e.mu.Lock()
	changed := e.routes == nil || e.routes.gen != gen
	e.routes = n
	e.mu.Unlock()
	if changed {
		go e.recheckConns(context.WithoutCancel(ctx))
	}
	return n, nil
}

func (e *Edge) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// ServeHTTP serves one request on the edge listener.
func (e *Edge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := e.table(ctx)
	if t == nil {
		slog.ErrorContext(ctx, "the edge has no routes", "event", "hosting.routes_failed", "error", err.Error())
		render(w, http.StatusServiceUnavailable, pageNotFound, e.data(r, ""))
		return
	}
	name, ok := strings.CutSuffix(hostOf(r), "."+t.zone)
	if e.Sites.Ports != nil {
		at, _ := homeports.At(ctx)
		name, ok = at.Site, at.Site != ""
	} else if t.zone == "" || strings.Contains(name, ".") {
		ok = false
	}
	if !ok {
		render(w, http.StatusNotFound, pageNotFound, e.data(r, ""))
		return
	}
	if to, moved := t.redirects[name]; moved {
		//nolint:gosec // G710: the host is a name from the route table in the web zone; only the path is the request's
		http.Redirect(w, r, e.Sites.origin(to, t.zone)+r.URL.RequestURI(), http.StatusMovedPermanently)
		return
	}
	site, ok := t.byName[name]
	if !ok {
		render(w, http.StatusNotFound, pageNotFound, e.data(r, ""))
		return
	}
	if !e.Sites.Plain && e.Sites.Ports == nil {
		w.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
	if r.URL.Path == authPath {
		e.exchange(w, r, site)
		return
	}
	v, key, ok := e.visitor(r, site, t.gen)
	if !ok {
		if ownpage.Upgrades(r) || r.Method != http.MethodGet && r.Method != http.MethodHead {
			render(w, http.StatusNotFound, pageNotFound, e.data(r, ""))
			return
		}
		// Sign in on Iglu's origin, which sends the viewer back with a ticket.
		q := url.Values{"name": {name}, "next": {r.URL.RequestURI()}}
		http.Redirect(w, r, e.iglu(ctx)+"/sites/open?"+q.Encode(), http.StatusFound)
		return
	}
	if !v.allowed {
		render(w, http.StatusNotFound, pageNotFound, e.data(r, ""))
		return
	}
	e.serve(w, r, site, v, key)
}

// Owns says whether r is for a site: its host is a name in the web zone.
// The main listener hands such requests to the edge, as it does workspaces.
func (e *Edge) Owns(r *http.Request) bool {
	zone := e.Sites.zone()
	return zone != "" && e.Sites.Ports == nil && strings.HasSuffix(hostOf(r), "."+zone)
}

// ShortNames serves the optional plain-HTTP listener for short names
// (spec §2, §24.4): a bare name goes at once to its full HTTPS name, so TLS
// and the cookie stay on the full name. Nothing else is served there.
func (e *Edge) ShortNames() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := hostOf(r)
		t, err := e.table(r.Context())
		if t == nil || t.zone == "" || !t.short || strings.Contains(host, ".") || !nameShape.MatchString(host) {
			if t == nil {
				slog.ErrorContext(r.Context(), "the edge has no routes", "event", "hosting.routes_failed", "error", err.Error())
			}
			render(w, http.StatusNotFound, pageNotFound, e.data(r, ""))
			return
		}
		//nolint:gosec // G710: the host matched nameShape (one DNS label) and goes under the web zone
		http.Redirect(w, r, e.Sites.origin(host, t.zone)+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
}

func hostOf(r *http.Request) string {
	host := strings.ToLower(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host
}

// serve answers a viewer the site lets in: its state's page, or the site.
func (e *Edge) serve(w http.ResponseWriter, r *http.Request, site store.Site, v *seen, key string) {
	ctx := r.Context()
	data := e.data(r, site.Name)
	switch site.State {
	case "paused":
		render(w, http.StatusServiceUnavailable, pagePaused, data)
		return
	case "suspended":
		render(w, http.StatusServiceUnavailable, pageSuspended, data)
		return
	case "expired", "revoked":
		render(w, http.StatusGone, pageEnded, data)
		return
	}
	if site.Type == "static_snapshot" {
		if !site.LiveVersion.Valid || e.Sites.Keys == nil {
			render(w, http.StatusServiceUnavailable, pageStarting, data)
			return
		}
		e.proxy(w, r, site, v, key, e.Sites.Snapshot(site))
		return
	}
	ig, err := store.New(e.Sites.pool).IglooByID(ctx, site.IglooID)
	if err != nil {
		slog.ErrorContext(ctx, "a site's igloo could not be read", "event", "hosting.igloo_failed", "site_id", site.ID.String(), "error", err.Error())
		render(w, http.StatusBadGateway, pageDown, data)
		return
	}
	if ig.Status != "running" || ig.Ip == nil || ig.NetworkCutAt.Valid {
		if site.WakeOnRequest && e.Wake != nil && !ig.NetworkCutAt.Valid && (ig.Status == "stopped" || ig.Status == "saved" || ig.Status == "starting") {
			if ig.Status != "starting" {
				if err := e.Wake(ctx, site); err != nil {
					slog.WarnContext(ctx, "a site's igloo could not be woken", "event", "hosting.wake_failed", "site_id", site.ID.String(), "error", err.Error())
					render(w, http.StatusServiceUnavailable, pageAsleep, data)
					return
				}
				e.Sites.waking(ctx, site)
			}
			render(w, http.StatusServiceUnavailable, pageWaking, data)
			return
		}
		render(w, http.StatusServiceUnavailable, pageAsleep, data)
		return
	}
	if site.State == "down" {
		render(w, http.StatusBadGateway, pageDown, data)
		return
	}
	up := e.Upstream
	if up == nil {
		up = Proxy
	}
	e.proxy(w, r, site, v, key, up(site, ig))
}

// proxy passes the request on with the edge's header rules and counts it.
func (e *Edge) proxy(w http.ResponseWriter, r *http.Request, site store.Site, v *seen, key string, next http.Handler) {
	ctx := r.Context()
	own := e.Sites.origin(site.Name, e.Sites.zone())
	if e.Sites.Ports != nil {
		own = homeports.Origin(r)
	}
	if !ownpage.Asks(r, own) {
		render(w, http.StatusForbidden, pageNotFound, e.data(r, ""))
		return
	}
	if r.Header.Get("Sec-Fetch-User") == "?1" || r.Method != http.MethodGet && r.Method != http.MethodHead {
		e.used(ctx, v)
	}
	start := e.now()
	h := w.Header()
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("X-Content-Type-Options", "nosniff")
	r.Header.Del("X-Iglu-Viewer")
	stripIgluCookies(r)
	if site.PassIdentity {
		if viewer, err := e.Sites.viewer(ctx, v.user.String()); err == nil {
			r.Header.Set("X-Iglu-Viewer", "upn="+url.QueryEscape(viewer.UPN)+"; name="+url.QueryEscape(viewer.Name))
		}
	}
	_, home := homeports.At(ctx)
	rec := &recorder{ResponseWriter: w, status: http.StatusOK, site: site, base: e.iglu(ctx), home: home, own: h.Clone()}
	var out http.ResponseWriter = rec
	if ownpage.Upgrades(r) {
		out = &hijacker{recorder: rec, edge: e, key: key, site: site.ID, used: func() { e.used(context.WithoutCancel(ctx), v) }}
	} else {
		// An answer can stream for hours, so it is re-checked like a socket.
		cut, cancel := context.WithCancel(ctx)
		defer cancel()
		defer e.watch(key, site.ID, cancel)()
		r = r.WithContext(cut)
	}
	// Deferred: a cut or abandoned answer ends in a panic (http.ErrAbortHandler).
	defer func() {
		metrics.SiteRequests.WithLabelValues(site.Exposure, strconv.Itoa(rec.status/100)+"xx").Inc()
		answered := Request{At: start, Method: r.Method, Path: truncate(r.URL.Path, 300), Status: rec.status,
			Ms: int(e.now().Sub(start).Milliseconds()), Viewer: v.user.String(), Bytes: rec.sent.Load()}
		e.Sites.Count(site.ID, v.user, answered)
		if e.Log != nil {
			e.Log(site, answered)
		}
	}()
	next.ServeHTTP(out, r)
}

// Proxy proxies to a live site in its igloo: the relay port for a live port,
// the static port for a live folder (spec §24.1).
func Proxy(site store.Site, ig store.Igloo) http.Handler {
	port := site.RelayPort.Int32
	if site.Type == "static_live" {
		port = site.StaticPort.Int32
	}
	target := &url.URL{Scheme: "http", Host: netip.AddrPortFrom(*ig.Ip, uint16(port)).String()} //nolint:gosec // 40000–41999 by the table's checks
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.SetXForwarded()
			pr.Out.Host = pr.In.Host
		},
		// A switched protocol's answer is written past the recorder, to the
		// hijacked connection.
		ModifyResponse: func(res *http.Response) error {
			if res.StatusCode == http.StatusSwitchingProtocols {
				_, home := homeports.At(res.Request.Context())
				clean(res.Header, home)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.WarnContext(r.Context(), "a site could not be reached", "event", "hosting.unreachable", "site_id", site.ID.String(), "error", err.Error())
			render(w, http.StatusBadGateway, pageDown, map[string]string{"Name": site.Name})
		},
	}
}

// stripIgluCookies drops Iglu's own cookies from a request before it
// reaches the site (spec §24.6), keeping the site's own.
func stripIgluCookies(r *http.Request) {
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	_, home := homeports.At(r.Context())
	for _, c := range cookies {
		if !strings.HasPrefix(c.Name, "__Host-iglu") && (!home || !homeports.Ours(c.Name)) {
			r.AddCookie(c)
		}
	}
}

// recorder applies the edge's response header rules and keeps the status.
type recorder struct {
	http.ResponseWriter
	status int
	wrote  bool
	site   store.Site
	base   string
	home   bool // the site is on a port of its own
	// own are the headers the edge set before the site answered. The reverse
	// proxy clears every header after an early (1xx) answer.
	own   http.Header
	early bool
	// sent counts the bytes of answers, for metering (spec §14.1). A
	// WebSocket's are counted by the proxy's own copy loop.
	sent atomic.Int64
}

func (rec *recorder) WriteHeader(code int) {
	if code < http.StatusOK && code != http.StatusSwitchingProtocols {
		// An early answer: no cookie goes with it, and the rules still wait
		// for the real one.
		clean(rec.Header(), rec.home)
		rec.Header().Del("Set-Cookie")
		rec.early = true
		rec.ResponseWriter.WriteHeader(code)
		return
	}
	if !rec.wrote {
		rec.wrote, rec.status = true, code
		if rec.early {
			for k, v := range rec.own {
				rec.Header()[k] = append(slices.Clone(v), rec.Header()[k]...)
			}
		}
		rules(rec.Header(), rec.site, rec.base, rec.home)
	}
	rec.ResponseWriter.WriteHeader(code)
}

func (rec *recorder) Write(b []byte) (int, error) {
	if !rec.wrote {
		rec.WriteHeader(http.StatusOK)
	}
	n, err := rec.ResponseWriter.Write(b)
	rec.sent.Add(int64(n))
	return n, err
}

// Unwrap lets http.ResponseController reach the connection's deadlines.
func (rec *recorder) Unwrap() http.ResponseWriter { return rec.ResponseWriter }

func (rec *recorder) Flush() {
	if f, ok := rec.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// clean drops what no answer of a site may carry (spec §24.6): Server,
// X-Powered-By, the end of the whole domain's cookies, and cookies that widen
// their scope or pose as Iglu's.
func clean(h http.Header, home bool) {
	if home {
		homeports.Clean(h)
	}
	h.Del("Server")
	h.Del("X-Powered-By")
	h.Del("Clear-Site-Data")
	if cookies := h.Values("Set-Cookie"); len(cookies) > 0 {
		h.Del("Set-Cookie")
		for _, line := range cookies {
			c, err := http.ParseSetCookie(line)
			if err != nil || strings.HasPrefix(c.Name, "__Host-iglu") {
				continue
			}
			c.Domain = ""
			if v := c.String(); v != "" {
				h.Add("Set-Cookie", v)
			}
		}
	}
}

// rules are the response header rules (spec §24.6): clean, then framing and,
// for static sites, a strict CSP.
func rules(h http.Header, site store.Site, base string, home bool) {
	clean(h, home)
	frame := "frame-ancestors 'none'"
	if site.AllowEmbed {
		frame = "frame-ancestors " + base
	}
	if site.Type == "live_port" {
		h.Add("Content-Security-Policy", frame)
		return
	}
	var extra []string
	_ = jsonList(site.CspSources, &extra) // written by this package
	src := strings.Join(append([]string{"'self'"}, extra...), " ")
	h.Set("Content-Security-Policy", "default-src "+src+"; img-src "+src+" data:; style-src "+src+" 'unsafe-inline'; "+
		"object-src 'none'; base-uri 'self'; form-action 'self'; "+frame)
}

// exchange burns a ticket from Open and gives the browser the site cookie
// (spec §24.6, step 2).
func (e *Edge) exchange(w http.ResponseWriter, r *http.Request, site store.Site) {
	ctx := r.Context()
	q := store.New(e.Sites.pool)
	now := e.now()
	t, err := q.BurnSiteTicket(ctx, store.BurnSiteTicketParams{Hash: hashOf(r.URL.Query().Get("ticket")), Now: at(now)})
	if err != nil || t.SiteID != site.ID || subtle.ConstantTimeCompare(t.AgentHash, hashOf(r.UserAgent())) != 1 {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			slog.ErrorContext(ctx, "a site ticket could not be read", "event", "hosting.ticket_failed", "error", err.Error())
		}
		render(w, http.StatusNotFound, pageNotFound, e.data(r, ""))
		return
	}
	if session, err := e.Sessions.SessionByKey(ctx, t.SessionHash); err != nil || session.UserID != t.UserID.String() {
		render(w, http.StatusNotFound, pageNotFound, e.data(r, ""))
		return
	}
	token, sum, err := secret()
	if err == nil {
		err = q.DeleteExpiredSiteSessions(ctx, at(now))
	}
	if err == nil {
		err = q.InsertSiteSession(ctx, store.InsertSiteSessionParams{Hash: sum, SiteID: site.ID, UserID: t.UserID, SessionHash: t.SessionHash,
			Inspect: t.Inspect.Valid, ExpiresAt: at(now.Add(sessionLife))})
	}
	if err != nil {
		slog.ErrorContext(ctx, "a site session could not be started", "event", "hosting.session_failed", "error", err.Error())
		render(w, http.StatusInternalServerError, pageDown, e.data(r, site.Name))
		return
	}
	if e.Sites.Ports != nil {
		homeports.Greet(w, r, site.ID.String())
	}
	http.SetCookie(w, &http.Cookie{Name: e.cookie(r), Value: token, Path: "/", MaxAge: int(sessionLife.Seconds()), //nolint:gosec // G124: only a home without HTTPS has a cookie that is not Secure (D-978)
		HttpOnly: true, Secure: e.Sites.Ports == nil || r.TLS != nil, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, safeNext(t.Next), http.StatusSeeOther)
}

// visitor returns what the request's cookie lets its holder do on site:
// checked against the session store and the site's audience at most every
// re-check interval, and again after any change to sites.
func (e *Edge) visitor(r *http.Request, site store.Site, gen int64) (*seen, string, bool) {
	c, err := r.Cookie(e.cookie(r))
	if err != nil {
		return nil, "", false
	}
	key := string(hashOf(c.Value))
	now := e.now()
	e.mu.Lock()
	v := e.known[key]
	e.mu.Unlock()
	// updated_at moves with every change of the site; gen needs its notice.
	// Only a newer site than the one checked counts: the route table can be the older.
	if v == nil || v.gen != gen || v.site == site.ID && site.UpdatedAt.Time.After(v.updated) || now.Sub(v.checked) >= recheck {
		if v, err = e.check(r.Context(), []byte(key), gen); err != nil {
			e.mu.Lock()
			delete(e.known, key)
			e.mu.Unlock()
			if !errors.Is(err, pgx.ErrNoRows) {
				slog.ErrorContext(r.Context(), "a site cookie could not be checked", "event", "hosting.cookie_check_failed", "error", err.Error())
			}
			return nil, "", false
		}
		e.mu.Lock()
		if e.known == nil {
			e.known = map[string]*seen{}
		}
		e.sweep(now)
		e.known[key] = v
		e.mu.Unlock()
	}
	if v.site != site.ID {
		return nil, "", false
	}
	return v, key, true
}

// used says, at most once a minute, that somebody works in a site with the
// session they opened it from (spec §4.1): they followed a link or typed an
// address, changed something, or sent more than heartbeats over a socket.
//
// shortcut: a page that sends such things by itself keeps the session too, up to its lifetime; tell its scripts from a person if a site's owner makes use of that.
func (e *Edge) used(ctx context.Context, v *seen) {
	now := e.now()
	e.mu.Lock()
	due := now.Sub(v.used) >= time.Minute
	if due {
		v.used = now
	}
	e.mu.Unlock()
	if !due {
		return
	}
	if err := e.Sessions.Used(ctx, v.session); err != nil {
		slog.ErrorContext(ctx, "a viewer's activity was not recorded", "event", "hosting.activity_failed", "error", err.Error())
	}
}

// check looks a site cookie up, asks the session store whether its session
// lasts and the site whether its holder may still open it.
func (e *Edge) check(ctx context.Context, key []byte, gen int64) (*seen, error) {
	q := store.New(e.Sites.pool)
	row, err := q.SiteSession(ctx, store.SiteSessionParams{Hash: key, Now: at(e.now())})
	if err != nil {
		return nil, err
	}
	session, err := e.Sessions.SessionByKey(ctx, row.SessionHash)
	if err != nil || session.UserID != row.UserID.String() {
		return nil, pgx.ErrNoRows
	}
	site, err := q.SiteByID(ctx, row.SiteID)
	if err != nil {
		return nil, err
	}
	allowed := row.Inspect && !site.EndedAt.Valid
	if !allowed && !site.EndedAt.Valid {
		if allowed, err = e.Sites.MayView(ctx, site, row.UserID.String()); err != nil {
			return nil, err
		}
		if !allowed {
			e.Sites.blocked(ctx, site.OwnerID.String(), row.UserID.String())
		}
	}
	return &seen{site: row.SiteID, user: row.UserID, session: row.SessionHash, inspect: row.Inspect, allowed: allowed, gen: gen, checked: e.now(), updated: site.UpdatedAt.Time}, nil
}

// sweep forgets cookies not checked within the re-check interval, at most
// once a minute. e.mu is held.
func (e *Edge) sweep(now time.Time) {
	for key, v := range e.known {
		if now.Sub(v.checked) >= recheck {
			delete(e.known, key)
		}
	}
}

func (e *Edge) data(r *http.Request, name string) map[string]string {
	return map[string]string{"Name": name, "Iglu": e.iglu(r.Context())}
}

// iglu is Iglu's main origin for the answer to a request.
func (e *Edge) iglu(ctx context.Context) string {
	if e.Sites.Ports != nil {
		return e.Sites.Ports.Iglu(ctx)
	}
	return e.BaseURL
}

// cookie is cookieName, or a port's own name for it.
func (e *Edge) cookie(r *http.Request) string {
	if e.Sites.Ports != nil {
		return homeports.Cookie(r, cookieName)
	}
	return cookieName
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// Run re-checks open WebSockets and unfinished answers every minute and at
// each Touch, so one whose viewer no longer
// qualifies closes (spec §24.6, step 3), until ctx ends.
func (e *Edge) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		changed := e.Sites.touched.Heard()
		select {
		case <-ctx.Done():
			return
		case <-changed: // the new table has the connections checked, once for a burst of changes
			select {
			case <-ctx.Done():
				return
			case <-time.After(burst):
			}
		case <-tick.C:
			e.recheckConns(ctx)
		}
		if _, err := e.table(ctx); err != nil {
			slog.ErrorContext(ctx, "the edge's routes could not be rebuilt", "event", "hosting.routes_failed", "error", err.Error())
		}
	}
}
