package workspace

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ServeHTTP serves a workspace request that Route accepted.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	short, app, rest, ok := s.Route(r)
	if !ok {
		s.page(w, http.StatusNotFound, notFound, nil)
		return
	}
	h := w.Header()
	// code-server's own CSP is left as it is; this one only forbids framing.
	h.Add("Content-Security-Policy", "frame-ancestors 'none'")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if s.cfg.Domain != "" {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
	if rest == authPath {
		s.exchange(w, r, short, app)
		return
	}
	ig, v, key, ok := s.visitor(r, short, app)
	if !ok {
		s.page(w, http.StatusNotFound, notFound, nil)
		return
	}
	if v.support {
		ig.SettingsJson = nil // no download setting: the owner's files stay in their igloo
	}
	if ig.Status != "running" || ig.Ip == nil || ig.NetworkCutAt.Valid {
		s.page(w, http.StatusServiceUnavailable, notRunning, s.about(ig))
		return
	}
	if !slices.Contains(AppsOf(ig), app) {
		s.page(w, http.StatusNotFound, notFound, nil)
		return
	}
	if isUpgrade(r) && r.Header.Get("Origin") != s.origin(site(short, app)) {
		http.Error(w, "This connection must come from the workspace's own page.", http.StatusForbidden)
		return
	}
	if why := s.refusal(r.Context(), ig, v.support, app, rest, r.URL.Query()); why != "" {
		s.page(w, http.StatusForbidden, blocked, map[string]string{"Why": why})
		return
	}
	switch {
	case isUpgrade(r):
		// A WebSocket counts once someone sends more than heartbeats on it.
		ctx := context.WithoutCancel(r.Context())
		w = hijackWatch{ResponseWriter: w, active: func() { s.touch(ctx, ig) }, still: func() bool {
			return s.stillOpen(ctx, key)
		}, every: s.liveRecheck, changed: s.changed.Heard, open: func(c *watched) func() {
			return s.opened(c, OpenSession{IglooID: ig.ID.String(), App: app, UserID: v.userID.String(), User: v.user, Since: s.Now()})
		}}
	case !polls(rest):
		s.touch(r.Context(), ig)
	}
	if !isUpgrade(r) {
		// An answer can stream for hours, so it is re-checked like a socket.
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		check := context.WithoutCancel(ctx)
		go keepChecking(ctx.Done(), s.liveRecheck, s.changed.Heard, func() bool { return s.stillOpen(check, key) }, cancel)
		r = r.WithContext(ctx)
		w = &kept{ResponseWriter: w, own: h.Clone()}
	}
	r.URL.Path, r.URL.RawPath = rest, ""
	s.Upstream(ig, app).ServeHTTP(w, r)
}

// kept puts Iglu's own headers back on the real answer when the app answered
// 1xx first: the reverse proxy clears every header after an early answer.
type kept struct {
	http.ResponseWriter
	own   http.Header
	early bool
}

func (k *kept) WriteHeader(code int) {
	switch {
	case code < http.StatusOK:
		k.early = true
	case k.early:
		k.early = false
		for name, v := range k.own {
			k.Header()[name] = append(slices.Clone(v), k.Header()[name]...)
		}
	}
	k.ResponseWriter.WriteHeader(code)
}

// Unwrap lets the reverse proxy flush through kept.
func (k *kept) Unwrap() http.ResponseWriter { return k.ResponseWriter }

// exchange burns a ticket from Open and gives the browser the workspace
// cookie for it (spec §20, step 3).
func (s *Service) exchange(w http.ResponseWriter, r *http.Request, short, app string) {
	ctx := r.Context()
	q := store.New(s.pool)
	now := s.Now()
	t, err := q.BurnWorkspaceTicket(ctx, store.BurnWorkspaceTicketParams{Hash: hashOf(r.URL.Query().Get("ticket")), Now: at(now)})
	if errors.Is(err, pgx.ErrNoRows) {
		s.page(w, http.StatusNotFound, notFound, nil)
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ig, err := q.IglooByID(ctx, t.IglooID)
	if err != nil || ig.ShortID.String != short || t.App != app || subtle.ConstantTimeCompare(t.AgentHash, hashOf(r.UserAgent())) != 1 {
		s.page(w, http.StatusNotFound, notFound, nil)
		return
	}
	if session, err := s.sessions.SessionByKey(ctx, t.SessionHash); err != nil || session.UserID != t.UserID.String() {
		s.page(w, http.StatusNotFound, notFound, nil)
		return
	}
	var ip string
	if s.ClientIP != nil {
		if a := s.ClientIP(ctx); a.IsValid() {
			ip = a.String()
		}
	}
	token, sum, err := secret()
	if err == nil {
		err = q.DeleteEndedWorkspaceSessions(ctx, at(now)) // the timer audits them
	}
	if err == nil {
		err = q.InsertWorkspaceSession(ctx, store.InsertWorkspaceSessionParams{
			Hash: sum, UserID: t.UserID, SessionHash: t.SessionHash, IglooID: t.IglooID, ExpiresAt: at(now.Add(sessionLife)), App: app,
			StartedAt: at(now), ClientIp: ip, UserAgent: strings.ToValidUTF8(r.UserAgent(), ""),
		})
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	details := map[string]any{"app": app, "until": now.Add(sessionLife)}
	if t.UserID != ig.OwnerID {
		details["support"] = true
	}
	s.record(ctx, audit.Event{Actor: audit.Actor{UserID: t.UserID.String(), IP: ip, UserAgent: r.UserAgent()}, Action: "igloo.app.session_start", TargetType: "igloo",
		TargetID: ig.ID.String(), Outcome: audit.Success, Details: details})
	at := site(short, app)
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(at), Value: token, Path: "/", MaxAge: int(sessionLife.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	next := "/"
	// Only a port preview's proxy path, never an address elsewhere.
	if n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(r.URL.Query().Get("next"), "/proxy/"), "/")); err == nil && n >= 1 && n <= 65535 &&
		r.URL.Query().Get("next") == previewPath(n) && app == "vscode" {
		next = previewPath(n)
	}
	http.Redirect(w, r, s.prefix(at)+next, http.StatusSeeOther)
}

// EndSessions ends the app sessions that expired, whose igloo stopped or
// whose support access is over, and audits every session that ended since the last run (spec §12.13, §12.15).
// It runs on a timer.
func (s *Service) EndSessions(ctx context.Context) error {
	return errors.Join(store.New(s.pool).DeleteEndedWorkspaceSessions(ctx, at(s.Now())), s.auditEnds(ctx))
}

// SignedOut ends the app sessions of the sign-in kept under key and audits
// them at once. A failure is logged: signing out goes on.
func (s *Service) SignedOut(ctx context.Context, key []byte) {
	if err := errors.Join(store.New(s.pool).DeleteSignInWorkspaceSessions(ctx, key), s.auditEnds(ctx)); err != nil {
		slog.ErrorContext(ctx, "app sessions were not ended at sign-out", "event", "workspace.end_failed", "error", err.Error())
	}
}

// auditEnds audits the ends the database kept. When one cannot be audited,
// all stay for the next run.
func (s *Service) auditEnds(ctx context.Context) error {
	if s.Record == nil {
		return nil
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		ends, err := store.New(tx).TakeWorkspaceSessionEnds(ctx)
		for _, e := range ends {
			ended := e.EndedAt.Time
			if e.Reason == "" {
				e.Reason = "sign_out"
				if !e.ExpiresAt.Time.After(s.Now()) {
					e.Reason, ended = "expired", e.ExpiresAt.Time
				}
			}
			err = errors.Join(err, s.Record(store.WithTx(ctx, tx), audit.Event{Actor: audit.Actor{UserID: e.UserID.String(), IP: e.ClientIp, UserAgent: e.UserAgent}, Action: "igloo.app.session_end", TargetType: "igloo",
				TargetID: e.IglooID.String(), Outcome: audit.Success, Details: map[string]any{"app": e.App, "started": e.StartedAt.Time, "duration_seconds": int(ended.Sub(e.StartedAt.Time).Seconds()), "reason": e.Reason}}))
		}
		return err
	})
}

// record audits what already happened, so a failure is only logged.
func (s *Service) record(ctx context.Context, e audit.Event) {
	if s.Record == nil {
		return
	}
	if err := s.Record(ctx, e); err != nil {
		slog.ErrorContext(ctx, "a workspace app session was not audited", "event", "workspace.audit_failed", "error", err.Error())
	}
}

// visitor returns the igloo a workspace cookie lets its holder into, and
// who that is: its owner or support staff, through a workspace session whose
// main session still lasts, checked again every recheck interval. Support
// access is checked as often as a socket is.
func (s *Service) visitor(r *http.Request, short, app string) (store.Igloo, *visit, []byte, bool) {
	c, err := r.Cookie(s.cookieName(site(short, app)))
	if err != nil {
		return store.Igloo{}, nil, nil, false
	}
	ctx := r.Context()
	key := string(hashOf(c.Value))
	now := s.Now()
	s.mu.Lock()
	v := s.known[key]
	s.mu.Unlock()
	if v == nil || now.Sub(v.checked) >= recheck || v.support && now.Sub(v.checked) >= socketRecheck {
		if v, err = s.check(ctx, []byte(key)); err != nil {
			s.mu.Lock()
			delete(s.known, key)
			s.mu.Unlock()
			if !errors.Is(err, pgx.ErrNoRows) {
				slog.ErrorContext(ctx, "a workspace cookie could not be checked", "event", "workspace.cookie_check_failed", "error", err.Error())
			}
			return store.Igloo{}, nil, nil, false
		}
		s.mu.Lock()
		s.sweep(now)
		s.known[key] = v
		s.mu.Unlock()
	}
	ig, err := store.New(s.pool).IglooByShortID(ctx, pgtype.Text{String: short, Valid: true})
	if err != nil || ig.ID != v.iglooID || (ig.OwnerID != v.userID) != v.support || v.app != app {
		return store.Igloo{}, nil, nil, false
	}
	return ig, v, []byte(key), true
}

// sweep forgets cookies not checked within the re-check interval, at most
// once a minute, so the cache follows the cookies in use. It forgets too
// when an igloo last wrote its activity, once it may write again. s.mu is held.
func (s *Service) sweep(now time.Time) {
	if now.Sub(s.swept) < time.Minute {
		return
	}
	s.swept = now
	for key, v := range s.known {
		if now.Sub(v.checked) >= recheck {
			delete(s.known, key)
		}
	}
	for id, last := range s.active {
		if now.Sub(last) >= activeEvery {
			delete(s.active, id)
		}
	}
}

// Recheck checks everyone's cookie again: open connections now, others at
// their next request. Call it when somebody may have lost their access.
func (s *Service) Recheck() {
	s.mu.Lock()
	clear(s.known)
	s.mu.Unlock()
	s.changed.Ring()
}

// check looks a workspace cookie up, and asks whether the session it came
// from still lasts and its person may still use the igloo.
func (s *Service) check(ctx context.Context, key []byte) (*visit, error) {
	row, err := store.New(s.pool).WorkspaceSession(ctx, store.WorkspaceSessionParams{Hash: key, Now: at(s.Now())})
	if err != nil {
		return nil, err
	}
	session, err := s.sessions.SessionByKey(ctx, row.SessionHash)
	if err != nil || session.UserID != row.UserID.String() {
		return nil, pgx.ErrNoRows
	}
	ig, err := store.New(s.pool).IglooByID(ctx, row.IglooID)
	if err != nil {
		return nil, err
	}
	if may, err := s.opens(ctx, session, ig); err != nil {
		return nil, err
	} else if !may {
		return nil, pgx.ErrNoRows
	}
	return &visit{userID: row.UserID, user: session.DisplayName, support: ig.OwnerID != row.UserID, iglooID: row.IglooID, app: row.App, checked: s.Now()}, nil
}

// stillOpen says whether an open WebSocket may stay: its cookie still lets
// the browser in, and its igloo is neither quarantined nor cut off (spec
// §15.2). Not "running": an autosave, a clone or patching
// holds a running igloo in another status, and a stopped one ends its own
// connections.
func (s *Service) stillOpen(ctx context.Context, key []byte) bool {
	v, err := s.check(ctx, key)
	if err != nil {
		return false
	}
	ig, err := store.New(s.pool).IglooByID(ctx, v.iglooID)
	return err == nil && ig.Status != "quarantined" && !ig.NetworkCutAt.Valid
}

func isUpgrade(r *http.Request) bool {
	return r.Header.Get("Upgrade") != "" && lists(r.Header.Values("Connection"), "upgrade")
}

// lists says whether a comma-separated header lists token.
func lists(values []string, token string) bool {
	for _, v := range values {
		for _, part := range bytes.Split([]byte(v), []byte(",")) {
			if bytes.EqualFold(bytes.TrimSpace(part), []byte(token)) {
				return true
			}
		}
	}
	return false
}

// proxy proxies to the igloo's app on its port, HTTP and WebSocket, without
// the browser's cookies or credentials (spec §20, §12.15).
func (s *Service) proxy(ig store.Igloo, app string) http.Handler {
	return s.proxyTo(&url.URL{Scheme: "http", Host: netip.AddrPortFrom(*ig.Ip, uint16(agentapi.AppPorts[app])).String()}, ig, app) //nolint:gosec // fixed ports below 8090
}

func (s *Service) proxyTo(target *url.URL, ig store.Igloo, app string) http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.SetXForwarded()
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("Range") // a file is checked whole, or its parts could slip past
			if app != "vscode" || strings.HasSuffix(strings.ToLower(pr.Out.URL.Path), "/vscode-remote-resource") {
				pr.Out.Header.Del("Accept-Encoding") // so it arrives as it is, not compressed
			}
		},
		ModifyResponse: func(res *http.Response) error {
			if !downloadsOn(ig) {
				if isAttachment(res.Header.Get("Content-Disposition")) {
					return errDownload("Downloading files is not part of your access.")
				}
				return nil
			}
			name, saved, ok := leaves(app, res)
			if !ok || s.CheckFile == nil {
				return nil
			}
			return s.checked(res, ig, app, name, saved)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if why, ok := errors.AsType[errDownload](err); ok {
				render(w, http.StatusForbidden, blocked, map[string]string{"Why": string(why)})
				return
			}
			slog.WarnContext(r.Context(), "a workspace could not be reached", "event", "workspace.unreachable", "igloo_id", ig.ID.String(), "error", err.Error())
			render(w, http.StatusBadGateway, unreachable, map[string]string{"Name": ig.Name})
		},
	}
}

// errDownload stops a download that the igloo's settings or its owner's
// download rules forbid, with the reason.
type errDownload string

func (e errDownload) Error() string { return "workspace: a download was refused: " + string(e) }

// checked holds an app's answer to the download rules that apply even when
// downloads are on (spec §16.1), and records it when the file is saved,
// refused or looks like it holds a secret, so none leaves silently.
func (s *Service) checked(res *http.Response, ig store.Igloo, app, name string, saved bool) error {
	ctx := res.Request.Context()
	passed, err := s.CheckFile(ctx, ig.OwnerID.String(), name, res.Body)
	if err != nil {
		return err
	}
	e := audit.Event{Actor: audit.Actor{UserID: ig.OwnerID.String()}, Action: "download.direct", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"app": app, "file": name, "bytes": passed.Size, "findings": passed.Findings}}
	if passed.Refused != "" {
		e.Outcome, e.Details = audit.Denied, map[string]any{"app": app, "file": name, "reason": passed.Refused}
	}
	if saved || passed.Refused != "" || passed.Findings > 0 {
		s.record(context.WithoutCancel(ctx), e)
	}
	if passed.Refused != "" {
		return errDownload(name + " cannot be downloaded: " + passed.Refused)
	}
	_ = res.Body.Close()
	res.Body, res.ContentLength = passed.Body, passed.Size
	res.Header.Set("Content-Length", strconv.FormatInt(passed.Size, 10))
	return nil
}

func (s *Service) about(ig store.Igloo) map[string]string {
	return map[string]string{"Name": ig.Name, "Status": ig.Status, "Dashboard": s.cfg.BaseURL + "/?igloo=" + ig.ID.String()}
}

func (s *Service) fail(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "the workspace host failed", "event", "workspace.failed", "error", err.Error())
	s.page(w, http.StatusInternalServerError, unreachable, map[string]string{"Name": "this igloo"})
}

func (s *Service) page(w http.ResponseWriter, status int, t *template.Template, data map[string]string) {
	if data == nil {
		data = map[string]string{}
	}
	data["Iglu"] = s.cfg.BaseURL
	render(w, status, t, data)
}

func render(w http.ResponseWriter, status int, t *template.Template, data any) {
	var body bytes.Buffer
	if err := t.Execute(&body, data); err != nil {
		http.Error(w, http.StatusText(status), status)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(body.Len()))
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}
