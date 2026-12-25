// Package identity knows who is signed in: users, the provider accounts they
// sign in with, and their server-side sessions (spec §4). Talking to Microsoft
// and GitHub belongs to the providers; this package starts from a profile a
// provider has already verified.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Provider names a sign-in provider.
type Provider string

// The providers of spec §4 and §34.
const (
	Microsoft Provider = "microsoft"
	GitHub    Provider = "github"
	// OIDC is the firm's own OpenID Connect provider.
	OIDC Provider = "oidc"
	// Home is the passcode of the one person of a home (extension spec §44).
	Home Provider = "home"
)

// ErrDenied means the provider vouched for the person but Iglu does not let
// them in: a person suspended the user, or the company sign-in no longer
// vouches for them and they came in with another provider.
var ErrDenied = errors.New("identity: sign-in denied")

// Linking and unlinking refuse with one of these.
var (
	// ErrIdentityTaken means the account already belongs to another user. An
	// account belongs to one user only (spec §4).
	ErrIdentityTaken = errors.New("identity: the account belongs to another user")
	// ErrProviderLinked means the user already has a different account of
	// that provider.
	ErrProviderLinked = errors.New("identity: another account of that provider is already linked")
	// ErrNotLinked means the user has no account of that provider.
	ErrNotLinked = errors.New("identity: no account of that provider is linked")
	// ErrLastIdentity means unlinking would leave the user no valid account
	// to sign in with.
	ErrLastIdentity = errors.New("identity: the last valid account cannot be unlinked")
)

// ErrNoSession means the token names no live session. It deliberately does not
// say whether the session expired, was signed out or never existed.
var ErrNoSession = errors.New("identity: no session")

// tokenBytes is the size of the random session token: 256 bits.
const tokenBytes = 32

// touchEvery bounds how often an active session writes its last-seen time, so
// a busy page costs one write a minute and not one per request.
const touchEvery = time.Minute

// Profile is what a provider has verified about the person signing in.
type Profile struct {
	Provider Provider
	// Subject is the provider's permanent id for the account: the Entra object
	// id, the numeric GitHub user id or OIDCSubject. Never a name, which can
	// be changed.
	Subject     string
	Login       string
	DisplayName string
	Email       string // may be empty; with OIDC it is one the provider verified
	// VerifiedEmails are the addresses the provider says the person has
	// verified (GitHub only; may be empty). Only invitations use them, and
	// only when an admin allows it (spec §4.2).
	VerifiedEmails []string
	// RefreshToken lets Iglu ask the provider for fresh tokens later. It is
	// a credential: stored sealed, never logged. Empty when the provider
	// issued none.
	RefreshToken string
	// Groups is every group the account holds at the provider right now.
	Groups []ExternalGroup
	// Directory is nil when the provider has no directory.
	Directory *Directory
	// AuthenticatedAt is when the person last entered their credentials at
	// the provider, which single sign-on can leave hours in the past. Zero
	// when the provider did not say.
	AuthenticatedAt time.Time

	// What only Test sign-in shows (spec §34.5). GroupsCut: the list of
	// groups looks shorter than the truth. RefreshLasts: how long the refresh
	// token does, zero when the provider did not say.
	GroupsCut    bool
	RefreshLasts time.Duration
}

// ExternalGroup is a group an account holds at its provider: an Entra
// security group or a GitHub team in one of the firm's organisations
// (spec §4). They feed group links (§5.1).
type ExternalGroup struct {
	// ID is the provider's permanent id: the Entra group's object id or the
	// numeric GitHub team id.
	ID string
	// Name is for display: "organisation/team-slug" for GitHub. Microsoft
	// gives ids only, so it is empty there.
	Name string
}

// Authenticator is one sign-in provider: it sends the browser away to sign in
// and turns what comes back into a verified profile.
type Authenticator interface {
	// AuthURL returns where to send the browser. The provider passes state
	// back unchanged on the callback. secret is random, known only to this
	// browser's sign-in and never put in an address; a provider derives its
	// PKCE verifier and nonce from it.
	AuthURL(state, secret string) string
	// Exchange verifies the code from the callback with the provider and
	// returns who signed in. secret is the one AuthURL was given.
	Exchange(ctx context.Context, code, secret string) (Profile, error)
}

// Reauthenticator is a provider that can make the person enter their
// credentials again instead of letting single sign-on answer (spec §4,
// step-up).
type Reauthenticator interface {
	// FreshAuthURL is AuthURL for a sign-in that must ask for credentials.
	FreshAuthURL(state, secret string) string
}

// ErrRevoked means the provider no longer vouches for an account: it was
// disabled or removed, its grant was withdrawn, or it left every allowed
// organisation. An outage or a misconfiguration is never ErrRevoked.
var ErrRevoked = errors.New("identity: the provider no longer vouches for the account")

// Refresher is a provider that can check an account again while the person
// is away, with the refresh token from their last sign-in (spec §4,
// "Offboarding and suspension").
type Refresher interface {
	// Refresh returns the account as the provider sees it now. A provider
	// may retire the old token the moment it is used, so the new
	// RefreshToken must be stored whenever it is not empty, even beside an
	// error. The error wraps ErrRevoked when the provider no longer vouches
	// for the account.
	Refresh(ctx context.Context, refreshToken string) (Refreshed, error)
}

// Refreshed is what a provider says about an account when asked again.
type Refreshed struct {
	// RefreshToken is the token to keep from now on.
	RefreshToken string
	// AccessToken, if the provider gives one, acts as the person at the
	// provider until AccessExpiry. It is kept in memory only.
	AccessToken  string
	AccessExpiry time.Time
	// Groups is every group the account holds; meaningful without an error.
	Groups []ExternalGroup
	// GroupsUnknown: the provider said nothing about groups this time, so
	// the stored ones stay (spec §34.2).
	GroupsUnknown bool
	// Subject, when set, is whose account the answer is about.
	Subject string
	// Directory is nil when the provider has no directory; meaningful
	// without an error.
	Directory *Directory
}

// Client is where a session was started from, shown on the Profile page.
type Client struct {
	IP        netip.Addr
	UserAgent string
}

// Session is a live session and the user it belongs to.
type Session struct {
	// Ref names the session in the audit log (spec §21): the first 8 bytes,
	// in hex, of the stored hash of its token. That tells sessions apart and is
	// useless for finding the token or the full hash.
	Ref string
	// Key is what the database keeps in place of the session's cookie token:
	// it identifies the session but cannot be used as its cookie.
	Key          []byte
	UserID       string
	DisplayName  string
	Email        string
	AuthProvider Provider
	// Company is true when AuthProvider is the company sign-in, as when the
	// session was read (spec §35.1). Admin rights and what a group's owner may
	// do count only there.
	Company bool
	// SignedInAt is when the session began.
	SignedInAt time.Time
	// AuthenticatedAt is when the person last entered their credentials at
	// the provider, which step-up checks compare against. Zero when the
	// provider did not say: such a session is never fresh.
	AuthenticatedAt time.Time
}

// Service signs people in and out and checks sessions. It is safe for
// concurrent use.
type Service struct {
	pool     *store.DB
	keys     *keyring.Keyring
	timeouts func() (lifetime, idle time.Duration)

	// ClientID, when set, gives the client ID Iglu has at a provider now. A
	// refresh token given to another one is not asked with.
	ClientID func(Provider) string

	// Limits, when set, gives the absolute lifetime and idle timeout of one
	// person's sessions, in place of timeouts. admin says whether roles count
	// in them, as Session.Admin does. The server uses it to hold admin
	// sessions to stricter limits (spec §4.1).
	Limits func(ctx context.Context, userID string, admin bool) (lifetime, idle time.Duration, err error)
	now    func() time.Time

	// Claim, when set, runs in the transaction that creates a new user, so
	// an invitation made before their first sign-in becomes theirs at once
	// or not at all (spec §4.2).
	Claim func(ctx context.Context, tx pgx.Tx, userID string, p Profile) error

	// Admit, when set, runs in the transaction of a sign-in before anything is
	// stored, and returns ErrDenied for somebody whom the SCIM directory keeps
	// out (extension spec §36.4, §36.6). userID is empty at a first sign-in.
	Admit func(ctx context.Context, tx pgx.Tx, p Profile, userID string) error

	// SignedIn, when set, hears of every OIDC account its provider has just
	// verified, at a sign-in or a link, once that is stored: the SCIM directory
	// finds the person's record by it (extension spec §36.3). Its failure stops
	// nobody, since the directory looks again every minute.
	SignedIn func(ctx context.Context, p Profile) error

	// KeepAdmins, when set, runs the unlinking of an account, and refuses it
	// when it leaves too few admins (spec §4.1).
	KeepAdmins func(ctx context.Context, tx pgx.Tx, change func() error) error

	// access holds this server's Microsoft access tokens, in memory only.
	// GitHub's are on the account's row, shared by every server.
	accessMu sync.Mutex
	access   map[string]Refreshed
}

// New returns a Service. keys seals provider tokens before they are stored
// (spec §4, "Secrets at rest"). timeouts returns the current absolute session
// lifetime and idle timeout; it is called on every sign-in and session check,
// so a changed setting applies at once.
func New(pool *pgxpool.Pool, keys *keyring.Keyring, timeouts func() (lifetime, idle time.Duration)) *Service {
	return &Service{pool: store.Route(pool), keys: keys, timeouts: timeouts, now: time.Now, access: map[string]Refreshed{}}
}

// SignIn records a verified sign-in and returns the token for the session
// cookie. An account seen for the first time gets a new user. Accounts are
// never matched to an existing user by e-mail, name or login (spec §4, §31).
func (s *Service) SignIn(ctx context.Context, p Profile, c Client) (string, error) {
	return s.SignInFrom(ctx, p, c, nil)
}

// SignInFrom is SignIn in a browser that has the live session whose Key is
// from. When that is the same person's, it goes on under the new cookie, and
// what they opened with it stays open.
func (s *Service) SignInFrom(ctx context.Context, p Profile, c Client, from []byte) (string, error) {
	if !complete(p) {
		return "", fmt.Errorf("identity: incomplete profile from provider %q", p.Provider)
	}
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("identity: random token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := s.now()
	lifetime, _ := s.timeouts()
	email := pgtype.Text{String: p.Email, Valid: p.Email != ""}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("identity: sign in: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	q := store.New(tx)

	var userID pgtype.UUID
	found, err := q.GetIdentity(ctx, store.GetIdentityParams{Provider: string(p.Provider), Subject: p.Subject})
	if s.Admit != nil && (err == nil || errors.Is(err, pgx.ErrNoRows)) {
		if no := s.Admit(ctx, tx, p, found.UserID.String()); errors.Is(no, ErrDenied) {
			return "", ErrDenied
		} else if no != nil {
			return "", fmt.Errorf("identity: sign in: %w", no)
		}
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		userID, err = q.CreateUser(ctx, store.CreateUserParams{DisplayName: p.DisplayName, Email: email, LastLoginAt: timestamp(now)})
		if err == nil {
			err = q.CreateIdentity(ctx, store.CreateIdentityParams{
				Provider: string(p.Provider), Subject: p.Subject, UserID: userID, Login: p.Login, LinkedAt: timestamp(now),
			})
			if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.Code == "23505" {
				// They signed in for the first time in another browser meanwhile.
				_ = tx.Rollback(ctx)
				return s.SignInFrom(ctx, p, c, from)
			}
		}
		if err == nil && s.Claim != nil {
			err = s.Claim(ctx, tx, userID.String(), p)
		}
	case err != nil:
	default:
		userID = found.UserID
		if err := readmit(ctx, q, p, found); err != nil {
			if errors.Is(err, ErrDenied) {
				return "", ErrDenied
			}
			return "", fmt.Errorf("identity: sign in: %w", err)
		}
		err = q.RecordLogin(ctx, store.RecordLoginParams{
			Login: p.Login, Provider: string(p.Provider), Subject: p.Subject,
			DisplayName: p.DisplayName, Email: email, At: timestamp(now), UserID: userID,
		})
	}
	if err == nil {
		err = s.remember(ctx, q, p)
	}
	if err != nil {
		return "", fmt.Errorf("identity: sign in: %w", err)
	}

	var ip *netip.Addr
	if c.IP.IsValid() {
		ip = &c.IP
	}
	session := store.CreateSessionParams{
		IDHash: hash(token), UserID: userID, AuthProvider: string(p.Provider), Ip: ip,
		UserAgent: c.UserAgent, CreatedAt: timestamp(now), ExpiresAt: timestamp(now.Add(lifetime)),
		// A provider's clock may run ahead; nobody authenticated in the future.
		AuthenticatedAt: pgtype.Timestamptz{Time: earlier(p.AuthenticatedAt, now), Valid: !p.AuthenticatedAt.IsZero()},
	}
	var renewed int64
	if from != nil {
		renewed, err = q.RenewSession(ctx, store.RenewSessionParams{Renews: from, UserID: userID, IDHash: session.IDHash, AuthProvider: session.AuthProvider,
			Ip: ip, UserAgent: c.UserAgent, CreatedAt: session.CreatedAt, ExpiresAt: session.ExpiresAt, AuthenticatedAt: session.AuthenticatedAt})
	}
	if err == nil && renewed == 0 {
		err = q.CreateSession(ctx, session)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return "", fmt.Errorf("identity: sign in: %w", err)
	}
	if !store.InTx(ctx) {
		s.TellDirectory(ctx, p)
	}
	return token, nil
}

// TellDirectory tells the firm's SCIM directory of an account that has just
// signed in or been linked. In a caller's transaction the caller does it, after
// the commit: whoever changes the directory locks it before any account.
func (s *Service) TellDirectory(ctx context.Context, p Profile) {
	if p.Provider != OIDC || s.SignedIn == nil {
		return
	}
	if err := s.SignedIn(ctx, p); err != nil {
		slog.ErrorContext(ctx, "the SCIM directory could not be asked about an account that has just signed in", "event", "identity.directory_failed", "error", err.Error())
	}
}

// Session returns the live session a cookie token names, or ErrNoSession, and
// counts as use of it. A session ends at its absolute lifetime, after the idle
// timeout, or when its user is suspended; an ended session is deleted.
func (s *Service) Session(ctx context.Context, token string) (Session, error) {
	session, seen, err := s.session(ctx, hash(token))
	if err == nil && s.now().Sub(seen) >= touchEvery {
		err = s.Used(ctx, session.Key)
	}
	return session, err
}

// Look is Session for what a page asks with nobody at it: it is no use.
func (s *Service) Look(ctx context.Context, token string) (Session, error) {
	session, _, err := s.session(ctx, hash(token))
	return session, err
}

// SessionByKey is Look for the session whose Key is id, or was before the
// person signed in again from it: the workspace host checks again, without
// the cookie, that the session it came from still lasts (spec §20). Never ask
// it with what a browser sent, whose old cookie is nobody's.
func (s *Service) SessionByKey(ctx context.Context, id []byte) (Session, error) {
	session, _, err := s.session(ctx, id)
	if !errors.Is(err, ErrNoSession) {
		return session, err
	}
	now, err := store.New(s.pool).RenewedSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrNoSession
	}
	if err != nil {
		return Session{}, fmt.Errorf("identity: renewed session: %w", err)
	}
	session, _, err = s.session(ctx, now)
	return session, err
}

// Used puts off the idle timeout of the session whose Key is id: its person
// did something where no request says so, as in an open workspace.
func (s *Service) Used(ctx context.Context, id []byte) error {
	q := store.New(s.pool)
	n, err := q.TouchSession(ctx, store.TouchSessionParams{IDHash: id, LastSeenAt: timestamp(s.now())})
	if err == nil && n == 0 { // renewed since, or ended
		if id, err = q.RenewedSession(ctx, id); err == nil {
			_, err = q.TouchSession(ctx, store.TouchSessionParams{IDHash: id, LastSeenAt: timestamp(s.now())})
		}
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("identity: session: %w", err)
	}
	return nil
}

// session reads the session whose Key is id, and when it was last used.
func (s *Service) session(ctx context.Context, id []byte) (Session, time.Time, error) {
	q := store.New(s.pool)
	row, err := q.GetSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, time.Time{}, ErrNoSession
	}
	if err != nil {
		return Session{}, time.Time{}, fmt.Errorf("identity: session: %w", err)
	}
	now := s.now()
	lifetime, idle, err := s.limits(ctx, row.UserID.String(), row.Company || Provider(row.AuthProvider) == BreakGlass)
	if err != nil {
		return Session{}, time.Time{}, err
	}
	if !now.Before(ends(row.CreatedAt.Time, row.ExpiresAt.Time, lifetime)) || now.Sub(row.LastSeenAt.Time) > idle || row.UserStatus != "active" {
		if err := q.DeleteSession(ctx, id); err != nil {
			return Session{}, time.Time{}, fmt.Errorf("identity: end session: %w", err)
		}
		return Session{}, time.Time{}, ErrNoSession
	}
	authenticated := row.AuthenticatedAt.Time // the zero time when the column is NULL
	if p := Provider(row.AuthProvider); p == BreakGlass || p == Home {
		// Neither can sign in again: break glass lasts only while the account is
		// on, and a device at home was told the passcode once (§44.1).
		authenticated = now
	}
	return Session{
		Ref:             hex.EncodeToString(id[:8]),
		Key:             id,
		UserID:          row.UserID.String(),
		DisplayName:     row.DisplayName,
		Email:           row.Email.String,
		AuthProvider:    Provider(row.AuthProvider),
		Company:         row.Company,
		SignedInAt:      row.CreatedAt.Time,
		AuthenticatedAt: authenticated,
	}, row.LastSeenAt.Time, nil
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// Company is the company sign-in: the one provider that says who works at the
// firm and whose accounts carry admin rights (spec §35.1).
func (s *Service) Company(ctx context.Context) (Provider, error) {
	return companyProvider(ctx, store.New(s.pool))
}

func companyProvider(ctx context.Context, q *store.Queries) (Provider, error) {
	p, err := q.CompanyProvider(ctx)
	if err != nil {
		return "", fmt.Errorf("identity: company sign-in: %w", err)
	}
	return Provider(p), nil
}

// AdminUntil is until when admin rights count for something that acts for a
// person who signed in at provider p at that time, as an AI assistant does: as
// long as they would in a session of that sign-in. It is the zero time when
// they do not count at all.
func (s *Service) AdminUntil(ctx context.Context, userID string, p Provider, at time.Time) (time.Time, error) {
	company, err := s.Company(ctx)
	if err != nil || p != company || at.IsZero() {
		return time.Time{}, err
	}
	lifetime, _, err := s.limits(ctx, userID, true)
	if err != nil {
		return time.Time{}, err
	}
	return at.Add(lifetime), nil
}

// limits returns the absolute lifetime and idle timeout that hold for one
// person's sessions, those in which roles count or the others.
func (s *Service) limits(ctx context.Context, userID string, admin bool) (lifetime, idle time.Duration, err error) {
	if s.Limits == nil {
		lifetime, idle = s.timeouts()
		return lifetime, idle, nil
	}
	if lifetime, idle, err = s.Limits(ctx, userID, admin); err != nil {
		return 0, 0, fmt.Errorf("identity: session limits: %w", err)
	}
	return lifetime, idle, nil
}

// ends is when a session reaches its absolute lifetime: the time stored at
// sign-in, or sooner if the lifetime that holds now is shorter than it was
// then, as when the person has since been given a role.
func ends(created, stored time.Time, lifetime time.Duration) time.Time {
	if limit := created.Add(lifetime); limit.Before(stored) {
		return limit
	}
	return stored
}

// SignOut ends the session a cookie token names. An unknown token is not an
// error: the person is signed out either way.
func (s *Service) SignOut(ctx context.Context, token string) error {
	if err := store.New(s.pool).DeleteSession(ctx, hash(token)); err != nil {
		return fmt.Errorf("identity: sign out: %w", err)
	}
	return nil
}

// Identity is one provider account linked to a user.
type Identity struct {
	Provider Provider
	// Subject is the provider's permanent id of the account; ListUsers leaves
	// it out.
	Subject string
	// Login is the account's current sign-in name, for display only.
	Login    string
	LinkedAt time.Time
	// Active is false once the account can no longer sign in.
	Active bool
}

func userUUID(userID string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return id, fmt.Errorf("identity: malformed user ID: %w", err)
	}
	return id, nil
}

func complete(p Profile) bool {
	return slices.Contains([]Provider{Microsoft, GitHub, OIDC, Home}, p.Provider) && p.Subject != "" && p.Login != "" && p.DisplayName != ""
}

// Identities lists the accounts linked to a user, oldest link first.
func (s *Service) Identities(ctx context.Context, userID string) ([]Identity, error) {
	id, err := userUUID(userID)
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).ListIdentities(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("identity: list identities: %w", err)
	}
	out := make([]Identity, len(rows))
	for i, row := range rows {
		out[i] = Identity{Provider: Provider(row.Provider), Subject: row.Subject, Login: row.Login, LinkedAt: row.LinkedAt.Time, Active: row.Status == "active"}
	}
	return out, nil
}

// Link adds a verified provider account to a user who is already signed in.
// This is the only way two accounts come to share a user: nothing is ever
// matched by e-mail, name or login (spec §4). Linking the account the user
// already holds only refreshes its login.
func (s *Service) Link(ctx context.Context, userID string, p Profile) error {
	if !complete(p) {
		return fmt.Errorf("identity: incomplete profile from provider %q", p.Provider)
	}
	id, err := userUUID(userID)
	if err != nil {
		return err
	}
	err = s.inTx(ctx, "link", func(q *store.Queries) error {
		if _, err := q.LockUser(ctx, id); err != nil {
			return err
		}
		found, err := q.GetIdentity(ctx, store.GetIdentityParams{Provider: string(p.Provider), Subject: p.Subject})
		switch {
		case err == nil && found.UserID != id:
			return ErrIdentityTaken
		case err == nil:
			if err := q.SetIdentityLogin(ctx, store.SetIdentityLoginParams{Provider: string(p.Provider), Subject: p.Subject, Login: p.Login}); err != nil {
				return err
			}
			// The provider has just verified the account again.
			if err := q.EnableIdentity(ctx, store.EnableIdentityParams{Provider: string(p.Provider), Subject: p.Subject}); err != nil {
				return err
			}
			return s.remember(ctx, q, p)
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		held, err := q.ListIdentities(ctx, id)
		if err != nil {
			return err
		}
		for _, h := range held {
			if h.Provider != string(p.Provider) {
				continue
			}
			// The account they had at the OIDC provider before this one
			// gives way (extension spec §34.6).
			if p.Provider != OIDC || h.Status == "active" || issuerOf(h.Subject) == issuerOf(p.Subject) {
				return ErrProviderLinked
			}
			if err := q.DeleteIdentity(ctx, store.DeleteIdentityParams{UserID: id, Provider: h.Provider}); err != nil {
				return err
			}
		}
		if err := q.CreateIdentity(ctx, store.CreateIdentityParams{
			Provider: string(p.Provider), Subject: p.Subject, UserID: id, Login: p.Login, LinkedAt: timestamp(s.now()),
		}); err != nil {
			return err
		}
		return s.remember(ctx, q, p)
	})
	if err == nil && !store.InTx(ctx) {
		s.TellDirectory(ctx, p)
	}
	return err
}

// Unlink removes a user's account of one provider and ends the sessions that
// signed in with it. It refuses when no other valid account would remain
// (spec §4), so nobody can lock themselves out, and asks KeepAdmins, since
// admin roles count only through an account at the company sign-in.
func (s *Service) Unlink(ctx context.Context, userID string, provider Provider) error {
	id, err := userUUID(userID)
	if err != nil {
		return err
	}
	remove := func(q *store.Queries) error {
		if _, err := q.LockUser(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotLinked // there is no such person
		} else if err != nil {
			return err
		}
		held, err := q.ListIdentities(ctx, id)
		if err != nil {
			return err
		}
		linked, another := false, false
		for _, h := range held {
			switch {
			case h.Provider == string(provider):
				linked = true
			case h.WayIn:
				another = true
			}
		}
		switch {
		case !linked:
			return ErrNotLinked
		case !another:
			return ErrLastIdentity
		}
		if err := q.DeleteIdentity(ctx, store.DeleteIdentityParams{UserID: id, Provider: string(provider)}); err != nil {
			return err
		}
		if provider == Microsoft { // the push link acts as this account
			if _, err := q.DeleteADOPushLink(ctx, id); err != nil {
				return err
			}
		}
		_, err = q.DeleteSessionsByProvider(ctx, store.DeleteSessionsByProviderParams{UserID: id, AuthProvider: string(provider)})
		return err
	}
	return s.within(ctx, "unlink", func(tx pgx.Tx) error {
		change := func() error { return remove(store.New(tx)) }
		if s.KeepAdmins == nil {
			return change()
		}
		return s.KeepAdmins(ctx, tx, change)
	})
}

// inTx runs fn in one transaction. The refusals above pass through as they
// are; anything else is wrapped with what was being done.
func (s *Service) inTx(ctx context.Context, doing string, fn func(q *store.Queries) error) error {
	return s.within(ctx, doing, func(tx pgx.Tx) error { return fn(store.New(tx)) })
}

func (s *Service) within(ctx context.Context, doing string, fn func(tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err == nil {
		defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
		if err = fn(tx); err == nil {
			err = tx.Commit(ctx)
		}
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrIdentityTaken), errors.Is(err, ErrProviderLinked), errors.Is(err, ErrNotLinked), errors.Is(err, ErrLastIdentity):
		return err
	}
	return fmt.Errorf("identity: %s: %w", doing, err)
}

// SessionInfo is one of a person's sessions as their Profile page lists it.
type SessionInfo struct {
	AuthProvider Provider
	// Client is where the session was signed in from. IP is the zero value
	// when none was recorded.
	Client       Client
	SignedInAt   time.Time
	LastActiveAt time.Time
	ExpiresAt    time.Time
	// Current marks the session asking.
	Current bool
}

// Sessions lists the live sessions of the person who holds the session a
// cookie token names: that one first, then the most recently active. An
// unknown token lists nothing.
func (s *Service) Sessions(ctx context.Context, token string) ([]SessionInfo, error) {
	now := s.now()
	_, idle := s.timeouts()
	rows, err := store.New(s.pool).ListSessions(ctx, store.ListSessionsParams{
		Current: hash(token), Now: timestamp(now), IdleSince: timestamp(now.Add(-idle)),
	})
	if err != nil {
		return nil, fmt.Errorf("identity: list sessions: %w", err)
	}
	out := make([]SessionInfo, 0, len(rows))
	ended := s.endedCheck()
	for _, row := range rows {
		// The query dropped what the general timeouts end; the limits of
		// this person and provider may be tighter.
		expires, gone, err := ended(ctx, row.UserID.String(), row.AuthProvider, row.CreatedAt.Time, row.LastSeenAt.Time, row.ExpiresAt.Time)
		if err != nil {
			return nil, err
		}
		if gone {
			continue
		}
		info := SessionInfo{
			AuthProvider: Provider(row.AuthProvider),
			Client:       Client{UserAgent: row.UserAgent},
			SignedInAt:   row.CreatedAt.Time,
			LastActiveAt: row.LastSeenAt.Time,
			ExpiresAt:    expires,
			Current:      row.Current,
		}
		if row.Ip != nil {
			info.Client.IP = *row.Ip
		}
		out = append(out, info)
	}
	return out, nil
}

// endedCheck returns a function that says when a stored session reaches its
// lifetime and whether it has already ended, by the limits that hold now for
// its person and provider. It asks for each pair's limits once.
func (s *Service) endedCheck() func(ctx context.Context, userID, provider string, created, lastSeen, stored time.Time) (time.Time, bool, error) {
	now := s.now()
	type limit struct{ lifetime, idle time.Duration }
	limits := map[string]limit{}
	var company Provider
	return func(ctx context.Context, userID, provider string, created, lastSeen, stored time.Time) (time.Time, bool, error) {
		key := userID + " " + provider
		l, ok := limits[key]
		if !ok {
			var err error
			if company == "" {
				if company, err = s.Company(ctx); err != nil {
					return time.Time{}, false, err
				}
			}
			p := Provider(provider)
			if l.lifetime, l.idle, err = s.limits(ctx, userID, p == company || p == BreakGlass); err != nil {
				return time.Time{}, false, err
			}
			limits[key] = l
		}
		expires := ends(created, stored, l.lifetime)
		return expires, !now.Before(expires) || now.Sub(lastSeen) > l.idle, nil
	}
}

// SignOutOthers ends every other session of the person who holds the session
// a cookie token names, and returns how many of them were still live: the
// number the person saw listed. Sessions that had ended but were not swept
// yet go too, uncounted. An unknown token ends nothing.
func (s *Service) SignOutOthers(ctx context.Context, token string) (int64, error) {
	rows, err := store.New(s.pool).DeleteOtherSessions(ctx, hash(token))
	if err != nil {
		return 0, fmt.Errorf("identity: sign out other sessions: %w", err)
	}
	var live int64
	ended := s.endedCheck()
	for _, row := range rows {
		_, gone, err := ended(ctx, row.UserID.String(), row.AuthProvider, row.CreatedAt.Time, row.LastSeenAt.Time, row.ExpiresAt.Time)
		if err != nil {
			// They are signed out; only the number is unknown.
			return 0, fmt.Errorf("identity: sign out other sessions: %w", err)
		}
		if !gone {
			live++
		}
	}
	return live, nil
}

// Sweep deletes sessions that have ended but were never used again, and
// returns how many. Session already refuses them; this keeps the table small.
func (s *Service) Sweep(ctx context.Context) (int64, error) {
	now := s.now()
	_, idle := s.timeouts()
	n, err := store.New(s.pool).DeleteExpiredSessions(ctx, store.DeleteExpiredSessionsParams{
		ExpiresAt: timestamp(now), LastSeenAt: timestamp(now.Add(-idle)),
	})
	if err != nil {
		return 0, fmt.Errorf("identity: sweep sessions: %w", err)
	}
	return n, nil
}

// hash is what the database stores in place of a session token. The token is
// 256 random bits, so a plain SHA-256 is enough: there is nothing to guess.
func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func timestamp(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

// Live is how many live sessions a person has and when one was last used.
type Live struct {
	Count        int
	LastActiveAt time.Time
}

// LiveSessions counts, for each of the people, their live sessions signed in
// with the provider. Someone with none is not in the answer.
func (s *Service) LiveSessions(ctx context.Context, provider Provider, userIDs []string) (map[string]Live, error) {
	ids := make([]pgtype.UUID, len(userIDs))
	for i, id := range userIDs {
		if err := ids[i].Scan(id); err != nil {
			return nil, fmt.Errorf("identity: live sessions: %w", err)
		}
	}
	now := s.now()
	_, idle := s.timeouts()
	rows, err := store.New(s.pool).ListProviderSessions(ctx, store.ListProviderSessionsParams{
		Provider: string(provider), UserIds: ids, Now: timestamp(now), IdleSince: timestamp(now.Add(-idle)),
	})
	if err != nil {
		return nil, fmt.Errorf("identity: live sessions: %w", err)
	}
	out := map[string]Live{}
	ended := s.endedCheck()
	for _, row := range rows {
		// As in Sessions: this person's limits may be tighter than the general ones.
		_, gone, err := ended(ctx, row.UserID.String(), row.AuthProvider, row.CreatedAt.Time, row.LastSeenAt.Time, row.ExpiresAt.Time)
		if err != nil {
			return nil, err
		}
		if gone {
			continue
		}
		live := out[row.UserID.String()]
		live.Count++
		if row.LastSeenAt.Time.After(live.LastActiveAt) {
			live.LastActiveAt = row.LastSeenAt.Time
		}
		out[row.UserID.String()] = live
	}
	return out, nil
}

// SignOutEverywhere ends every session of a person, in browsers and in the
// iglu command, and says whether there is such a person.
func (s *Service) SignOutEverywhere(ctx context.Context, userID string) (bool, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return false, nil // not an id, so nobody
	}
	q := store.New(s.pool)
	found, err := q.UserExists(ctx, id)
	if err != nil || !found {
		return false, err
	}
	if _, err := q.DeleteUserSessions(ctx, id); err != nil {
		return false, fmt.Errorf("identity: sign out everywhere: %w", err)
	}
	if _, err := q.RevokeCLITokensOf(ctx, store.RevokeCLITokensOfParams{UserID: id, Now: timestamp(s.now())}); err != nil {
		return false, fmt.Errorf("identity: sign out everywhere: %w", err)
	}
	return true, nil
}
