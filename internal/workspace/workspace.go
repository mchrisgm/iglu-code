// Package workspace serves igloos' workspaces on their own origin (spec §20):
// the ticket handshake from Open on the main origin, the workspace host's
// cookie, and the proxy to the igloo's code-server.
package workspace

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	ticketLife  = 30 * time.Second
	sessionLife = 8 * time.Hour
	// recheck is how often a workspace cookie is checked again against the
	// session store and the igloo.
	recheck  = 5 * time.Minute
	authPath = "/__iglu/auth"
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
	// Upstream is the handler a request for a running igloo goes to: the
	// proxy to its code-server, or the mock workspace.
	Upstream func(ig store.Igloo) http.Handler
	// Hosting says whether a person may host, which previewing ports needs
	// (spec §20, hosting.enabled). Nil means nobody may.
	Hosting func(ctx context.Context, userID string) bool
	Now     func() time.Time
	mu      sync.Mutex
	known   map[string]*visit // by cookie hash
	swept   time.Time         // when known was last swept
	// liveRecheck is how often an open WebSocket's cookie is checked again,
	// so signing out also closes the socket within that time.
	liveRecheck time.Duration
	active      map[pgtype.UUID]time.Time // when each igloo's activity was last written
}

// visit is a workspace cookie checked within the last recheck interval.
type visit struct {
	userID, iglooID pgtype.UUID
	checked         time.Time
}

// New returns a Service proxying to each igloo's code-server.
func New(pool *pgxpool.Pool, sessions Sessions, cfg Config) *Service {
	s := &Service{pool: pool, sessions: sessions, cfg: cfg, Now: time.Now, known: map[string]*visit{}, liveRecheck: recheck, active: map[pgtype.UUID]time.Time{}}
	s.Upstream = CodeServer
	return s
}

var shortID = regexp.MustCompile(`^[a-z2-7]{12}$`)

// Open mints a one-time ticket for the session's own running igloo and
// returns the workspace address that takes it (spec §20).
func (s *Service) Open(ctx context.Context, session identity.Session, iglooID, userAgent string) (string, error) {
	if s.cfg.Domain == "" && !s.cfg.PathMode {
		return "", ErrNoOrigin
	}
	var id pgtype.UUID
	if err := id.Scan(iglooID); err != nil {
		return "", ErrNotFound
	}
	q := store.New(s.pool)
	ig, err := q.IglooByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (ig.OwnerID.String() != session.UserID || ig.Status != "running") {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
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
		Hash: sum, UserID: ig.OwnerID, SessionHash: session.Key, IglooID: ig.ID, AgentHash: agent[:], ExpiresAt: at(now.Add(ticketLife)),
	}); err != nil {
		return "", err
	}
	return s.origin(ig.ShortID.String) + s.prefix(ig.ShortID.String) + authPath + "?ticket=" + url.QueryEscape(ticket), nil
}

// origin is the scheme and host a workspace is served from.
func (s *Service) origin(short string) string {
	if s.cfg.Domain != "" {
		return "https://" + short + "." + s.cfg.Domain
	}
	return s.cfg.BaseURL
}

func (s *Service) prefix(short string) string {
	if s.cfg.Domain != "" {
		return ""
	}
	return "/w/" + short
}

func (s *Service) cookieName(short string) string {
	if s.cfg.Domain != "" {
		return "__Host-iglu-ws"
	}
	return "__Host-iglu-ws-" + short // path mode shares one origin among igloos
}

// Route says whether r is for a workspace, and which: its short id and the
// path within it.
func (s *Service) Route(r *http.Request) (short, rest string, ok bool) {
	if s.cfg.Domain != "" {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		label, found := strings.CutSuffix(strings.ToLower(host), "."+s.cfg.Domain)
		if found && shortID.MatchString(label) {
			return label, r.URL.Path, true
		}
		return "", "", false
	}
	if s.cfg.PathMode {
		if after, found := strings.CutPrefix(r.URL.Path, "/w/"); found {
			short, rest, _ = strings.Cut(after, "/")
			if shortID.MatchString(short) {
				return short, "/" + rest, true
			}
		}
	}
	return "", "", false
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
