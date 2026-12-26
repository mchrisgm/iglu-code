package hosting

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	ticketLife  = 30 * time.Second
	sessionLife = 8 * time.Hour
	// recheck is how often the edge checks a viewer again (spec §24.6).
	recheck  = 5 * time.Minute
	authPath = "/__iglu/auth"
	// cookieName is the site host's cookie: host-only, so no other site
	// and not Iglu's own origin can read it.
	cookieName = "__Host-iglu-site"
)

// Inspect is an admin opening a site with their hosting.inspect right
// rather than as a viewer (spec §24.8).
type Inspect struct {
	Reason string
	// Security flags a security investigation: the owner is not told.
	Security bool
}

// Open mints a one-time ticket for someone signed in on the main origin and
// returns the site address that takes it (spec §24.6, steps 1–2). Someone
// the site is not shared with gets ErrNotFound, as from the edge.
func (s *Service) Open(ctx context.Context, by audit.Actor, sessionKey []byte, userAgent, name, next string, inspect *Inspect) (string, error) {
	q := store.New(s.pool)
	site, err := q.SiteByName(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if inspect == nil {
		ok, err := s.MayView(ctx, site, by.UserID)
		if err != nil {
			return "", err
		}
		if !ok {
			s.blocked(ctx, site.OwnerID.String(), by.UserID)
			return "", ErrNotFound
		}
	}
	var user pgtype.UUID
	if user.Scan(by.UserID) != nil {
		return "", ErrNotFound
	}
	ticket, sum, err := secret()
	if err != nil {
		return "", err
	}
	now := s.Now()
	if err := q.DeleteExpiredSiteTickets(ctx, at(now)); err != nil {
		return "", err
	}
	agent := sha256.Sum256([]byte(userAgent))
	var reason pgtype.Text
	if inspect != nil {
		reason = pgtype.Text{String: inspect.Reason, Valid: true}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.InsertSiteTicket(ctx, store.InsertSiteTicketParams{Hash: sum, SiteID: site.ID, UserID: user, SessionHash: sessionKey,
			AgentHash: agent[:], Inspect: reason, Next: safeNext(next), ExpiresAt: at(now.Add(ticketLife))}); err != nil {
			return err
		}
		if inspect == nil {
			return nil
		}
		return s.record(ctx, tx, by, "site.inspect", site, map[string]any{"reason": inspect.Reason, "security_investigation": inspect.Security})
	})
	if err != nil {
		return "", err
	}
	if inspect != nil && !inspect.Security {
		s.tell(ctx, site.OwnerID.String(), Notice{Kind: NoticeInspect, Title: by.Display + " opened " + site.Name + " as an administrator", Body: inspect.Reason, Link: sitePage(site.ID.String())})
	}
	origin := s.origin(site.Name, s.zone())
	if s.Ports != nil {
		if origin, err = s.Ports.Site(ctx, site.ID); err != nil {
			return "", err
		}
	}
	return origin + authPath + "?ticket=" + url.QueryEscape(ticket), nil
}

// safeNext keeps a path on the site after the handshake: a path, never
// another host.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n") || len(next) > 2048 {
		return "/"
	}
	return next
}

// secret returns a new random token and the SHA-256 kept in its place.
func secret() (token string, sum []byte, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("hosting: random: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	return token, hashOf(token), nil
}

func hashOf(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}
