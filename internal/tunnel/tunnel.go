// Package tunnel carries TCP connections from a person's own computer into
// their igloos (spec §24.7). The iglu command holds one WebSocket; every
// connection is a stream on it. Each tunnel is checked when it opens and
// every few seconds after, so quarantine, an emergency stop, a lost sign-in
// or a changed policy ends what is open, and not only what comes next.
package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/cliapi"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// Every is how often open tunnels are checked and their bytes saved.
	Every = 5 * time.Second
	// policyEvery is how often the owner's policies are read for them again.
	policyEvery = 30 * time.Second
	// lostAfter is when a tunnel nobody reports on counts as closed. It is
	// also how long tunnels last while the checks fail.
	lostAfter = time.Minute
	// mostTunnels is how many ports and sites one command may have open.
	mostTunnels = 100
	// mostCommands is how many commands one person may have connected, and
	// allCommands how many everyone may on one server. The same limits hold
	// for SSH connections and for desktops, each counted apart.
	mostCommands, allCommands = 20, 1000
)

// The reasons a tunnel closed, in the audit log and the tunnels table.
const (
	Finished   = "finished"    // the command ended or lost its connection
	SignedOut  = "signed_out"  // the CLI token ended
	Stopping   = "stopping"    // this server is stopping
	NotAllowed = "not_allowed" // the owner's policies changed
	Unchecked  = "unchecked"   // the checks failed for too long
	// Unreachable is an SSH connection that never reached its igloo.
	Unreachable = "unreachable"
	// Changed is a desktop whose copying, files or recording the policies set
	// otherwise now: they are fixed when it opens. NotRecorded is one that
	// must be recorded and was not, and TooMuch one that filled its drive.
	Changed     = "settings_changed"
	NotRecorded = "not_recorded"
	TooMuch     = "drive_full"
	// OwnerLeft is a guest's view of a desktop that its owner closed.
	OwnerLeft = "owner_left"
	// The others come from the TunnelsToCut and CloseLostTunnels queries:
	// killed, not_owner, quarantined, emergency_stop, site_closed and
	// server_stopped.
	killed = "killed"
)

// The kinds of connection held here, as in the tunnels table: a port or a site
// of the iglu command, one through the SSH gateway (spec §26.3), and a desktop in
// the browser (spec §12.18).
const (
	KindTunnel  = "tunnel"
	KindSSH     = "ssh"
	KindDesktop = "desktop"
)

// Object is what the audit log calls t: the first word of its actions, such
// as tunnel.close, and the type of their target.
func (t Tunnel) Object() string {
	switch t.Kind {
	case KindSSH:
		return "ssh_session"
	case KindDesktop:
		return "desktop_session"
	}
	return "tunnel"
}

// Details are a tunnel's facts for the audit log: what it reached and, once
// it closed, why and how many bytes it carried (spec §21).
func (t Tunnel) Details() map[string]any {
	d := map[string]any{"igloo_id": t.IglooID}
	if t.KeyID != "" {
		d["ssh_key_id"] = t.KeyID
	}
	if t.Port > 0 {
		d["port"] = t.Port
	}
	if t.SiteID != "" {
		d["site_id"] = t.SiteID
	}
	if t.Reason != "" {
		d["reason"], d["bytes_in"], d["bytes_out"] = t.Reason, t.BytesIn, t.BytesOut
	}
	return d
}

// Caller is who opened the WebSocket, and with which sign-in.
type Caller struct{ UserID, TokenID string }

// Tunnel is one connection of any kind that is open, or was.
type Tunnel struct {
	ID, IglooID, UserID string
	Kind                string
	// KeyID is the registered key an SSH connection came with, and empty for
	// the others. Only the command's tunnels have a Port or a SiteID.
	KeyID string
	// SiteID is set for a hosted site, and Port 0 for one without an app.
	SiteID            string
	Port              int
	BytesIn, BytesOut int64
	// Reason says why it closed.
	Reason string
}

// Service holds the tunnels open on this server.
type Service struct {
	Hosting *hosting.Service
	// Dial connects to a port on a running igloo's loopback.
	Dial func(ctx context.Context, ig store.Igloo, port int) (agentapi.Stream, error)
	// Upstream answers for a site of a running igloo, as at the hosting edge;
	// nil is hosting.Proxy.
	Upstream func(site store.Site, ig store.Igloo) http.Handler
	// Lost hears of a tunnel whose server stopped without closing it.
	Lost func(ctx context.Context, t Tunnel)
	Now  func() time.Time

	pool     *pgxpool.Pool
	seats    live.Seats
	sshSeats live.Seats
	desktops live.Seats
	mu       sync.Mutex
	commands map[*command]struct{}
	checked  time.Time   // the last pass that worked
	policies time.Time   // the last pass that read policies
	changed  atomic.Bool // set by Recheck
}

// New returns the service over pool.
func New(pool *pgxpool.Pool) *Service {
	seats := func() live.Seats { return live.Seats{PerUser: mostCommands, Total: allCommands} }
	return &Service{pool: pool, Now: time.Now, commands: map[*command]struct{}{}, seats: seats(), sshSeats: seats(), desktops: seats()}
}

// command is one iglu command's WebSocket.
type command struct {
	s      *Service
	caller Caller
	token  pgtype.UUID
	ctx    context.Context
	end    context.CancelCauseFunc
	record func(ctx context.Context, opened bool, t Tunnel)

	mu     sync.Mutex // held while a tunnel opens, so that one target opens once
	open   map[string]*held
	killed map[string]bool // the targets this run may not open again
}

// held is an open tunnel.
type held struct {
	Tunnel
	id      pgtype.UUID
	igloo   pgtype.UUID
	joined  pgtype.UUID // the desktop that this one is a view of
	in, out atomic.Int64
	saved   int64 // in and out when last asked whether it was used
	ctx     context.Context
	cancel  context.CancelFunc
	once    sync.Once
	why     string
	ports   openPorts // the ports an SSH connection forwards now
	// check asks whether the policies still allow it: a refusal ends it, and so
	// does an ended with its reason.
	check func(ctx context.Context) error
	// worked is set by a desktop whose person did something: its picture moves
	// by itself.
	worked atomic.Bool
}

// used says whether someone was at work through h since it was last asked. Only
// the pass asks.
func (h *held) used(now int64) bool {
	if h.Kind == KindDesktop {
		return h.worked.Swap(false)
	}
	moved := now > h.saved
	h.saved = now
	return moved
}

func (h *held) now() Tunnel {
	t := h.Tunnel
	t.BytesIn, t.BytesOut = h.in.Load(), h.out.Load()
	return t
}

type ended string

func (e ended) Error() string { return "tunnel: " + string(e) }

// Join holds a place for one more of a person's commands until leave is
// called, or returns live.ErrTooMany.
func (s *Service) Join(user string) (leave func(), err error) { return s.seats.Take(user) }

// Serve answers one command over its WebSocket until either side ends. record
// is told of each tunnel that opens and closes; it outlives ctx.
func (s *Service) Serve(ctx context.Context, caller Caller, ws *websocket.Conn, done <-chan struct{}, record func(ctx context.Context, opened bool, t Tunnel)) error {
	c := &command{s: s, caller: caller, record: record, open: map[string]*held{}, killed: map[string]bool{}}
	if err := c.token.Scan(caller.TokenID); err != nil {
		return fmt.Errorf("tunnel: %w", err)
	}
	c.ctx, c.end = context.WithCancelCause(ctx)
	defer c.end(ended(Finished))
	s.mu.Lock()
	s.commands[c] = struct{}{}
	s.mu.Unlock()
	defer s.leave(c)

	// The connection closes after its tunnels do, with the reason in words.
	conn, hangUp := context.WithCancel(ctx)
	defer hangUp()
	context.AfterFunc(c.ctx, func() {
		defer hangUp()
		switch c.why() {
		case SignedOut:
			_ = ws.Close(cliapi.SignInEnded, "This sign-in has ended. Run iglu login.")
		case Stopping:
			_ = ws.Close(websocket.StatusServiceRestart, "Iglu is restarting.")
		default:
			_ = ws.Close(websocket.StatusNormalClosure, "")
		}
	})
	go func() {
		select {
		case <-done:
			c.end(ended(Stopping))
		case <-c.ctx.Done():
		}
	}()
	cliapi.ServeTunnel(conn, websocket.NetConn(conn, ws, websocket.MessageBinary), c.routes())
	return nil
}

func (s *Service) leave(c *command) {
	s.mu.Lock()
	delete(s.commands, c)
	s.mu.Unlock()
	c.end(ended(Finished))
	why := c.why()
	c.mu.Lock() // no tunnel is opening any more
	defer c.mu.Unlock()
	for _, h := range c.open {
		c.close(h, why)
	}
}

// why says what ended the command.
func (c *command) why() string {
	if e, ok := errors.AsType[ended](context.Cause(c.ctx)); ok {
		return string(e)
	}
	return Finished // its request was cancelled
}

// close ends a tunnel and writes that it did. The caller holds c.mu.
func (c *command) close(h *held, why string) {
	h.once.Do(func() {
		h.why = why // before the cancel: an SSH connection reads it after
		h.cancel()
		h.gauge().Dec()
		t := h.now()
		t.Reason = why
		ctx := context.WithoutCancel(c.ctx)
		if _, err := store.New(c.s.pool).CloseTunnel(ctx, store.CloseTunnelParams{ID: h.id, Now: at(c.s.Now()), Reason: why, BytesIn: t.BytesIn, BytesOut: t.BytesOut}); err != nil {
			slog.ErrorContext(ctx, "a tunnel's end was not saved", "event", "tunnel.close_failed", "tunnel_id", t.ID, "error", err.Error())
		}
		c.record(ctx, false, t)
	})
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func (c *command) routes() http.Handler {
	mux := http.NewServeMux()
	port := func(r *http.Request) target {
		n, _ := strconv.Atoi(r.PathValue("port")) // 0 is no port that may be used
		return target{igloo: r.PathValue("igloo"), port: n}
	}
	site := func(r *http.Request) target { return target{site: r.PathValue("site")} }
	for pattern, to := range map[string]func(*http.Request) target{"/igloos/{igloo}/ports/{port}": port, "/sites/{site}": site} {
		mux.HandleFunc("PUT "+pattern, func(w http.ResponseWriter, r *http.Request) {
			if _, _, err := c.reach(r.Context(), to(r)); err != nil {
				refuse(w, r, err)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		})
		mux.HandleFunc("POST "+pattern, func(w http.ResponseWriter, r *http.Request) {
			h, dial, err := c.reach(r.Context(), to(r))
			if err != nil {
				refuse(w, r, err)
				return
			}
			up, err := dial(r.Context())
			if err != nil {
				refuse(w, r, err)
				return
			}
			defer context.AfterFunc(h.ctx, func() { _ = up.Close() })()
			agentapi.ServeStream(w, r, counted{up, h})
		})
	}
	return mux
}

// counted adds a stream's bytes to its tunnel.
type counted struct {
	agentapi.Stream
	h *held
}

func (c counted) Read(p []byte) (int, error) {
	n, err := c.Stream.Read(p)
	c.h.out.Add(int64(n))
	return n, err
}

func (c counted) Write(p []byte) (int, error) {
	n, err := c.Stream.Write(p)
	c.h.in.Add(int64(n))
	return n, err
}

type refusal struct {
	status int
	cliapi.Refusal
}

func refused(status int, code, format string, args ...any) error {
	return &refusal{status, cliapi.Refusal{Code: code, Message: fmt.Sprintf(format, args...)}}
}

func refuse(w http.ResponseWriter, r *http.Request, err error) {
	why, ok := errors.AsType[*refusal](err)
	if !ok {
		if r.Context().Err() == nil {
			slog.ErrorContext(r.Context(), "a tunnel could not be opened", "event", "tunnel.failed", "error", err.Error())
		}
		why = &refusal{http.StatusBadGateway, cliapi.Refusal{Code: "unreachable", Message: "Iglu could not reach the igloo. Try again."}}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(why.status)
	_ = json.NewEncoder(w).Encode(why.Refusal)
}

// target is what a stream asks for: a port of an igloo, or a site.
type target struct {
	igloo string
	port  int
	site  string
}

func (t target) key() string {
	if t.site != "" {
		return "site " + t.site
	}
	return "igloo " + t.igloo + " " + strconv.Itoa(t.port)
}

type dialer func(ctx context.Context) (agentapi.Stream, error)

// reach checks a target and returns its tunnel, opening it if this is the
// command's first use of it, with what connects to it.
func (c *command) reach(ctx context.Context, t target) (*held, dialer, error) {
	q := store.New(c.s.pool)
	var site store.Site
	igloo := t.igloo
	if t.site != "" {
		var id pgtype.UUID
		err := id.Scan(t.site)
		if err == nil {
			site, err = q.SiteByID(ctx, id)
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) && id.Valid {
			return nil, nil, err
		}
		if err != nil || site.EndedAt.Valid || site.OwnerID.String() != c.caller.UserID {
			return nil, nil, refused(http.StatusNotFound, "not_found", "You have no such site.")
		}
		if site.State == "paused" || site.State == "suspended" {
			return nil, nil, refused(http.StatusConflict, "site_closed", "%s is %s.", site.Name, site.State)
		}
		igloo = site.IglooID.String()
	}
	var id pgtype.UUID
	if id.Scan(igloo) != nil {
		return nil, nil, noIgloo
	}
	ig, err := q.IglooByID(ctx, id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, err
	}
	if err != nil || ig.OwnerID.String() != c.caller.UserID {
		return nil, nil, noIgloo
	}
	// One spelling of the ids, because the target's key holds them.
	if t.site == "" {
		t.igloo = ig.ID.String()
	} else {
		t.site = site.ID.String()
	}
	snapshot := site.Type == "static_snapshot"
	check := ready
	if snapshot { // Iglu answers for it itself, running or not
		check = quarantined
	}
	if err := check(ig); err != nil {
		return nil, nil, err
	}
	if snapshot && !site.LiveVersion.Valid {
		return nil, nil, refused(http.StatusConflict, "not_published", "%s is not published yet.", site.Name)
	}
	h, err := c.hold(ctx, q, t, ig, site)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case snapshot:
		return h, func(context.Context) (agentapi.Stream, error) { return agentapi.Pipe(c.s.Hosting.Snapshot(site)), nil }, nil
	case t.site != "":
		up := c.s.Upstream
		if up == nil {
			up = hosting.Proxy
		}
		return h, func(context.Context) (agentapi.Stream, error) { return agentapi.Pipe(up(site, ig)), nil }, nil
	}
	return h, func(ctx context.Context) (agentapi.Stream, error) {
		st, err := c.s.Dial(ctx, ig, t.port)
		if r, ok := errors.AsType[*agentapi.Refused](err); ok && r.Status == http.StatusNotFound {
			return nil, refused(http.StatusBadGateway, "nothing_listening", "Nothing answers on port %d in %s. Is your app running?", t.port, ig.Name)
		}
		return st, err
	}, nil
}

var noIgloo = refused(http.StatusNotFound, "not_found", "You have no such igloo.")

// hold returns the command's tunnel to t, opening it after checking the
// sign-in and the owner's policies when there is none yet.
func (c *command) hold(ctx context.Context, q *store.Queries, t target, ig store.Igloo, site store.Site) (*held, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h, ok := c.open[t.key()]; ok {
		return h, nil
	}
	if c.killed[t.key()] {
		return nil, refused(http.StatusForbidden, killed, "Iglu closed this tunnel. Run the command again if you still need it.")
	}
	if len(c.open) >= mostTunnels {
		return nil, refused(http.StatusTooManyRequests, "too_many_tunnels", "This command has %d tunnels open, which is the most.", mostTunnels)
	}
	live, err := q.LiveCLISignIns(ctx, store.LiveCLISignInsParams{Ids: []pgtype.UUID{c.token}, Now: at(c.s.Now())})
	if err != nil {
		return nil, err
	}
	if len(live) == 0 {
		c.end(ended(SignedOut))
	}
	if c.ctx.Err() != nil { // also: the command is closing, and closed its tunnels
		return nil, refused(http.StatusUnauthorized, "unauthenticated", "This sign-in has ended. Run iglu login.")
	}
	port := t.port
	if t.site != "" && site.Port.Valid {
		port = int(site.Port.Int32)
	}
	if err := c.s.allowed(ctx, ig.ID, port, t.site != "" && !site.Port.Valid); err != nil {
		return nil, err
	}
	if err := underStop(ctx, q, ig); err != nil {
		return nil, err
	}
	row := store.InsertTunnelParams{Kind: KindTunnel, UserID: ig.OwnerID, IglooID: ig.ID, TokenID: c.token, SiteID: site.ID, Now: at(c.s.Now())}
	if port > 0 {
		row.Port = pgtype.Int4{Int32: int32(port), Valid: true} //nolint:gosec // PortAllowed bounds it
	}
	id, err := q.InsertTunnel(ctx, row)
	if err != nil {
		return nil, err
	}
	h := &held{Tunnel: Tunnel{ID: id.String(), IglooID: ig.ID.String(), UserID: c.caller.UserID, Kind: KindTunnel, Port: port}, id: id, igloo: ig.ID}
	h.check = func(ctx context.Context) error { return c.s.allowed(ctx, h.igloo, port, port == 0) }
	if site.ID.Valid {
		h.SiteID = site.ID.String()
	}
	c.keep(t.key(), h)
	return h, nil
}

// keep adds an open tunnel to the command. The caller holds c.mu.
func (c *command) keep(key string, h *held) {
	h.ctx, h.cancel = context.WithCancel(c.ctx)
	c.open[key] = h
	h.gauge().Inc()
	c.record(context.WithoutCancel(c.ctx), true, h.now())
}

func (h *held) gauge() prometheus.Gauge {
	switch h.Kind {
	case KindSSH:
		return metrics.SSHSessionsActive
	case KindDesktop:
		return metrics.DesktopSessionsActive
	}
	return metrics.TunnelsActive
}

// quarantined, ready and underStop say why nobody may connect to an igloo now.
func quarantined(ig store.Igloo) error {
	if ig.Status == "quarantined" || string(ig.QuarantineJson) != "{}" {
		return refused(http.StatusForbidden, "quarantined", "%s is quarantined. Contact security.", ig.Name)
	}
	return nil
}

func ready(ig store.Igloo) error {
	switch err := quarantined(ig); {
	case err != nil:
		return err
	case ig.NetworkCutAt.Valid:
		return refused(http.StatusForbidden, "emergency_stop", "%s is cut off from the network by an emergency stop.", ig.Name)
	case ig.Status != "running" || ig.Ip == nil:
		return refused(http.StatusConflict, "not_running", "%s is not running (%s). Start it in Iglu, or run iglu start %s.", ig.Name, ig.Status, ig.Name)
	}
	return nil
}

func underStop(ctx context.Context, q *store.Queries, ig store.Igloo) error {
	stopped, err := q.IglooUnderStop(ctx, ig.ID)
	if err == nil && stopped {
		err = refused(http.StatusForbidden, "emergency_stop", "%s is under an emergency stop.", ig.Name)
	}
	return err
}

// allowed says whether the owner's policies and the igloo's settings let a
// tunnel reach port, or a site that has none (spec §24.7).
func (s *Service) allowed(ctx context.Context, igloo pgtype.UUID, port int, noPort bool) error {
	_, l, err := s.Hosting.Of(ctx, igloo)
	if err != nil {
		return err
	}
	if l.ForwardWhy != "" {
		return refused(http.StatusForbidden, "forward_not_allowed", "%s", l.ForwardWhy)
	}
	if noPort {
		return nil
	}
	return portAllowed(l, port)
}

func portAllowed(l hosting.Limits, port int) error {
	if l.PortAllowed(port) {
		return nil
	}
	if len(l.Ports) == 0 || !hosting.Hostable(port) {
		return refused(http.StatusForbidden, "port_not_allowed", "Port %d cannot be used for a tunnel.", port)
	}
	return refused(http.StatusForbidden, "port_not_allowed", "Port %d is not one your policies allow. Use one of %s.", port, strings.Join(l.Ports, ", "))
}

// Pass checks every tunnel open on this server and saves its bytes. Run it
// every Every.
func (s *Service) Pass(ctx context.Context) error {
	now := s.Now()
	err := s.pass(ctx, now)
	s.mu.Lock()
	if err == nil || s.checked.IsZero() {
		s.checked = now
	}
	blind := now.Sub(s.checked) > lostAfter
	s.mu.Unlock()
	if blind {
		for h, c := range s.open() {
			c.cut(h, Unchecked)
		}
	}
	return err
}

// open is every tunnel open on this server, with its command.
func (s *Service) open() map[*held]*command {
	all := map[*held]*command{}
	for _, c := range s.connected() {
		c.mu.Lock()
		for _, h := range c.open {
			all[h] = c
		}
		c.mu.Unlock()
	}
	return all
}

func (s *Service) connected() []*command {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*command, 0, len(s.commands))
	for c := range s.commands {
		out = append(out, c)
	}
	return out
}

// cut closes one tunnel of a command that goes on.
func (c *command) cut(h *held, why string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, o := range c.open {
		if o == h {
			delete(c.open, key)
			c.killed[key] = why == killed
		}
	}
	c.close(h, why)
}

func (s *Service) pass(ctx context.Context, now time.Time) error {
	q := store.New(s.pool)
	lost, err := q.CloseLostTunnels(ctx, at(now.Add(-lostAfter)))
	if err != nil {
		return fmt.Errorf("tunnel: close lost: %w", err)
	}
	for _, t := range lost {
		if s.Lost != nil {
			s.Lost(ctx, fromRow(t))
		}
	}
	if err := s.signIns(ctx, q, now); err != nil {
		return err
	}
	open := s.open()
	if len(open) == 0 {
		return nil
	}
	save, by := store.SaveTunnelsParams{Now: at(now)}, map[pgtype.UUID]*held{}
	var active []pgtype.UUID
	for h := range open {
		in, out := h.in.Load(), h.out.Load()
		save.Ids, save.BytesIn, save.BytesOut = append(save.Ids, h.id), append(save.BytesIn, in), append(save.BytesOut, out)
		by[h.id] = h
		if h.used(in + out) {
			active = append(active, h.igloo)
		}
	}
	if err := q.SaveTunnels(ctx, save); err != nil {
		return fmt.Errorf("tunnel: save: %w", err)
	}
	if len(active) > 0 {
		if err := q.MarkIgloosUsed(ctx, store.MarkIgloosUsedParams{Ids: active, Now: at(now), Before: at(now.Add(-time.Minute))}); err != nil {
			return fmt.Errorf("tunnel: activity: %w", err)
		}
	}
	cut, err := q.TunnelsToCut(ctx, store.TunnelsToCutParams{Ids: save.Ids, Now: at(now)})
	if err != nil {
		return fmt.Errorf("tunnel: check: %w", err)
	}
	for _, x := range cut {
		h := by[x.ID]
		open[h].cut(h, x.Why)
		delete(open, h)
	}
	if !s.changed.Swap(false) && now.Sub(s.policies) < policyEvery { // only this pass reads or writes policies
		return nil
	}
	s.policies = now
	for h, c := range open {
		err := h.check(ctx)
		if why, over := errors.AsType[ended](err); over {
			c.cut(h, string(why))
		} else if _, no := errors.AsType[*refusal](err); no {
			c.cut(h, NotAllowed)
		} else if err != nil {
			return fmt.Errorf("tunnel: policies: %w", err)
		}
	}
	return nil
}

// signIns hangs up on commands whose sign-in ended.
func (s *Service) signIns(ctx context.Context, q *store.Queries, now time.Time) error {
	commands := slices.DeleteFunc(s.connected(), func(c *command) bool { return !c.token.Valid }) // an SSH connection has none
	if len(commands) == 0 {
		return nil
	}
	ids := make([]pgtype.UUID, len(commands))
	for i, c := range commands {
		ids[i] = c.token
	}
	rows, err := q.LiveCLISignIns(ctx, store.LiveCLISignInsParams{Ids: ids, Now: at(now)})
	if err != nil {
		return fmt.Errorf("tunnel: sign-ins: %w", err)
	}
	live := map[pgtype.UUID]bool{}
	for _, id := range rows {
		live[id] = true
	}
	for _, c := range commands {
		if !live[c.token] {
			c.end(ended(SignedOut))
		}
	}
	return nil
}

func fromRow(t store.Tunnel) Tunnel {
	out := Tunnel{ID: t.ID.String(), IglooID: t.IglooID.String(), UserID: t.UserID.String(), Port: int(t.Port.Int32), BytesIn: t.BytesIn, BytesOut: t.BytesOut, Reason: t.CloseReason, Kind: t.Kind}
	if t.SiteID.Valid {
		out.SiteID = t.SiteID.String()
	}
	if t.SshKeyID.Valid {
		out.KeyID = t.SshKeyID.String()
	}
	return out
}

// Recheck has the next Pass read the owners' policies again whatever the
// time: something may have changed that a tunnel needs.
func (s *Service) Recheck() { s.changed.Store(true) }

// Kill asks the server that holds a tunnel to cut it, which takes at most
// Every. It returns false when the tunnel is closed already.
func (s *Service) Kill(ctx context.Context, id pgtype.UUID) (bool, error) {
	n, err := store.New(s.pool).KillTunnel(ctx, store.KillTunnelParams{ID: id, Now: at(s.Now())})
	return n > 0, err
}

// ByID is an open tunnel.
func (s *Service) ByID(ctx context.Context, id pgtype.UUID) (Tunnel, bool, error) {
	t, err := store.New(s.pool).OpenTunnel(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tunnel{}, false, nil
	}
	return fromRow(t), err == nil, err
}
