// Package workspace serves igloos' workspaces on their own origin (spec §20):
// the ticket handshake from Open on the main origin, the workspace host's
// cookie, and the proxy to the igloo's code-server.
package workspace

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

const (
	ticketLife  = 30 * time.Second
	sessionLife = 8 * time.Hour
	// recheck is how often a workspace cookie is checked again against the
	// session store and the igloo.
	recheck = 5 * time.Minute
	// socketRecheck is shorter: an open shell must not outlive a quarantine.
	socketRecheck = 30 * time.Second
	authPath      = "/__iglu/auth"
)

// ErrNotFound covers an igloo that does not exist, is not the caller's, or
// is not running: the workspace answers 404 for all of them (spec §20).
var ErrNotFound = errors.New("workspace: no such running igloo")

// ErrNoOrigin means Iglu was started with neither a workspace domain nor
// path workspaces, so there is nowhere safe to open a workspace.
var ErrNoOrigin = errors.New("workspace: no workspace origin is set")

// Sessions checks again that a main-origin session lasts.
type Sessions interface {
	SessionByKey(ctx context.Context, key []byte) (identity.Session, error)
}

// Config says where workspaces live.
type Config struct {
	// Domain is IGLU_WORKSPACE_DOMAIN: each igloo is https://<short id>.<Domain>/.
	Domain string
	// PathMode serves workspaces at /w/<short id>/ on the main origin
	// (IGLU_ALLOW_PATH_WORKSPACES=1, for development and mock mode only).
	PathMode bool
	// BaseURL is the main origin, such as https://iglu.firm.example.
	BaseURL string
}

// Service mints tickets and serves the workspace host.
type Service struct {
	pool     *pgxpool.Pool
	sessions Sessions
	cfg      Config
	// Upstream is the handler a request for a running igloo's app goes to:
	// the proxy to the app's port, or the mock workspace.
	Upstream func(ig store.Igloo, app string) http.Handler
	// Record writes an audit event: app sessions starting and ending
	// (spec §12.15). Nil records nothing.
	Record func(ctx context.Context, e audit.Event) error
	// ClientIP is the address a request comes from. Nil knows none.
	ClientIP func(ctx context.Context) netip.Addr
	// Supports says whether support staff may open the workspace of an igloo
	// that is not theirs now (spec §20). Nil means nobody may.
	Supports func(ctx context.Context, session identity.Session, igloo pgtype.UUID) (bool, error)
	// Hosting says whether a person may host, which previewing ports needs
	// (spec §20, hosting.enabled). Nil means nobody may.
	Hosting func(ctx context.Context, userID string) bool
	// CheckFile holds a file an app sends its owner's browser to the download
	// rules, when the igloo's downloads are on (spec §16.1). Nil checks nothing.
	CheckFile func(ctx context.Context, owner, name string, body io.Reader) (downloads.Passed, error)
	Now       func() time.Time
	mu        sync.Mutex
	known     map[string]*visit // by cookie hash
	swept     time.Time         // when known was last swept
	// liveRecheck is how often an open WebSocket is checked again, so signing
	// out or halting the igloo closes the socket within that time.
	liveRecheck time.Duration
	active      map[pgtype.UUID]time.Time // when each igloo's activity was last written
	sockets     map[*watched]OpenSession  // open WebSockets, for the live console
	changed     workers.Bell              // rung by Recheck
}

// OpenSession is a person's browser session in an igloo's app, since its
// earliest open WebSocket (spec §19.5). The person is the igloo's owner, or
// support staff looking into it.
type OpenSession struct {
	IglooID, App, UserID, User string
	Since                      time.Time
}

// OpenSessions lists the browser sessions open on this instance.
// shortcut: one entry per igloo, app and person, so two tabs on the same app read as
// one session; tell tabs apart if the console ever needs to kill one.
func (s *Service) OpenSessions() []OpenSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	first := map[[3]string]OpenSession{}
	for _, o := range s.sockets {
		k := [3]string{o.IglooID, o.App, o.UserID}
		if f, ok := first[k]; !ok || o.Since.Before(f.Since) {
			first[k] = o
		}
	}
	out := make([]OpenSession, 0, len(first))
	for _, o := range first {
		out = append(out, o)
	}
	return out
}

// opened records an open WebSocket and returns what forgets it.
func (s *Service) opened(c *watched, o OpenSession) func() {
	s.mu.Lock()
	s.sockets[c] = o
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.sockets, c)
		s.mu.Unlock()
	}
}

// visit is a workspace cookie checked within the last recheck interval.
type visit struct {
	userID, iglooID pgtype.UUID
	user            string // their name
	support         bool   // the igloo is not theirs
	app             string
	checked         time.Time
}

// ErrNoApp means the igloo does not run the app asked for.
var ErrNoApp = errors.New("workspace: the igloo does not run that app")

// desktopApp is a Windows igloo's only app (spec §12.18). It has no host.
const desktopApp = "desktop"

// hostLabels name each app's host after the igloo's short id: code-server
// keeps the igloo's own host, the others add --<label> (spec §12.15).
var hostLabels = map[string]string{"vscode": "", "jupyterlab": "jupyter", "rstudio": "rstudio", "terminal": "terminal"}

// site is an app's host label (or, in path mode, its path segment).
func site(short, app string) string {
	if l := hostLabels[app]; l != "" {
		return short + "--" + l
	}
	return short
}

// parseSite splits a host label into the igloo's short id and its app.
func parseSite(label string) (short, app string, ok bool) {
	short, l, two := strings.Cut(label, "--")
	if !shortID.MatchString(short) {
		return "", "", false
	}
	for a, want := range hostLabels {
		if two && l == want && want != "" || !two && want == "" {
			return short, a, true
		}
	}
	return "", "", false
}

// AppsOf are the apps the igloo's agent was last asked to run, its default
// first: igloos.apps_json, or code-server before the first push.
func AppsOf(ig store.Igloo) []string {
	if ig.WorkspaceKind == entitlements.KindWindowsVM {
		return []string{desktopApp}
	}
	var rec struct {
		Apps []string `json:"apps"`
	}
	if json.Unmarshal(ig.AppsJson, &rec) != nil || len(rec.Apps) == 0 {
		return []string{"vscode"}
	}
	return rec.Apps
}

// New returns a Service proxying to each igloo's apps.
func New(pool *pgxpool.Pool, sessions Sessions, cfg Config) *Service {
	s := &Service{pool: pool, sessions: sessions, cfg: cfg, Now: time.Now, known: map[string]*visit{}, liveRecheck: socketRecheck, active: map[pgtype.UUID]time.Time{}, sockets: map[*watched]OpenSession{}}
	s.Upstream = s.proxy
	return s
}

var shortID = regexp.MustCompile(`^[a-z2-7]{12}$`)

// Opens says whether session's person may use ig's workspace: their own, or
// one they have support access to.
func (s *Service) Opens(ctx context.Context, session identity.Session, ig store.Igloo) (bool, error) {
	if ig.OwnerID.String() == session.UserID {
		return true, nil
	}
	if s.Supports == nil {
		return false, nil
	}
	return s.Supports(ctx, session, ig.ID)
}

// Open mints a one-time ticket for a running igloo of the session's own, or
// one it has support access to, and returns the workspace address that takes it (spec §20): app's host, or
// the igloo's default app's when app is empty (spec §12.15).
func (s *Service) Open(ctx context.Context, session identity.Session, iglooID, userAgent, app string) (string, error) {
	var id pgtype.UUID
	if err := id.Scan(iglooID); err != nil {
		return "", ErrNotFound
	}
	q := store.New(s.pool)
	ig, err := q.IglooByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && ig.Status != "running" {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if may, err := s.Opens(ctx, session, ig); err != nil {
		return "", err
	} else if !may {
		return "", ErrNotFound
	}
	var user pgtype.UUID
	if err := user.Scan(session.UserID); err != nil {
		return "", ErrNotFound
	}
	apps := AppsOf(ig)
	if app == "" {
		app = apps[0]
	}
	if !slices.Contains(apps, app) {
		return "", ErrNoApp
	}
	if app == desktopApp { // Iglu's own page: a picture, with nothing of the igloo running in it
		return s.cfg.BaseURL + "/desktop/" + ig.ID.String(), nil
	}
	if s.cfg.Domain == "" && !s.cfg.PathMode {
		return "", ErrNoOrigin
	}
	ticket, sum, err := secret()
	if err != nil {
		return "", err
	}
	now := s.Now()
	if err := q.DeleteExpiredWorkspaceTickets(ctx, at(now)); err != nil {
		return "", err
	}
	agent := sha256.Sum256([]byte(userAgent))
	if err := q.InsertWorkspaceTicket(ctx, store.InsertWorkspaceTicketParams{
		Hash: sum, UserID: user, SessionHash: session.Key, IglooID: ig.ID, AgentHash: agent[:], ExpiresAt: at(now.Add(ticketLife)), App: app,
	}); err != nil {
		return "", err
	}
	at := site(ig.ShortID.String, app)
	return s.origin(at) + s.prefix(at) + authPath + "?ticket=" + url.QueryEscape(ticket), nil
}

// Preview opens the igloo's code-server at its proxy for port, so the owner
// sees a server before naming it (spec §24.6). The workspace still refuses
// the proxy to an owner without hosting.
func (s *Service) Preview(ctx context.Context, session identity.Session, iglooID, userAgent string, port int) (string, error) {
	link, err := s.Open(ctx, session, iglooID, userAgent, "vscode")
	if err != nil {
		return "", err
	}
	return link + "&next=" + url.QueryEscape(previewPath(port)), nil
}

func previewPath(port int) string { return "/proxy/" + strconv.Itoa(port) + "/" }

// origin is the scheme and host an app's site is served from.
func (s *Service) origin(at string) string {
	if s.cfg.Domain != "" {
		return "https://" + at + "." + s.cfg.Domain
	}
	return s.cfg.BaseURL
}

func (s *Service) prefix(at string) string {
	if s.cfg.Domain != "" {
		return ""
	}
	return "/w/" + at
}

func (s *Service) cookieName(at string) string {
	if s.cfg.Domain != "" {
		return "__Host-iglu-ws"
	}
	return "__Host-iglu-ws-" + at // path mode shares one origin among igloos and apps
}

// Route says whether r is for a workspace, and which: the igloo's short id,
// the app and the path within it.
func (s *Service) Route(r *http.Request) (short, app, rest string, ok bool) {
	if s.cfg.Domain != "" {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if label, found := strings.CutSuffix(strings.ToLower(host), "."+s.cfg.Domain); found {
			if short, app, ok = parseSite(label); ok {
				return short, app, r.URL.Path, true
			}
		}
		return "", "", "", false
	}
	if s.cfg.PathMode {
		if after, found := strings.CutPrefix(r.URL.Path, "/w/"); found {
			label, rest, _ := strings.Cut(after, "/")
			if short, app, ok = parseSite(label); ok {
				return short, app, "/" + rest, true
			}
		}
	}
	return "", "", "", false
}

// secret returns a new random token and the SHA-256 kept in its place.
func secret() (token string, sum []byte, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("workspace: random: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	h := sha256.Sum256([]byte(token))
	return token, h[:], nil
}

func hashOf(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
