package datasources

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Credential is a person's own sign-in for a source, without its password
// (spec §8.2, Profile → Data credentials).
type Credential struct {
	Source   string // slug
	Username string
	// Remember is false for a credential kept for the current session only.
	Remember bool
	Updated  time.Time
}

// Limits on what a person may store.
const (
	MaxCredentialUsername = 256
	MaxCredentialPassword = 4096
)

var errNoCredential = &Problem{Code: "not_found", Message: "You have no credentials stored for this source."}

// Credentials keeps people's own credentials for user_password sources,
// sealed with the keyring; one kept for a session only stays in memory.
type Credentials struct {
	db   *store.DB
	keys *keyring.Keyring
	now  func() time.Time

	mu sync.Mutex
	// shortcut: session-only credentials live in this server's memory, so behind
	// several servers the broker on another one does not see them; share them when Iglu runs replicas.
	session map[credKey]sessionCred
}

type credKey struct{ user, source string }

type sessionCred struct {
	sessionKey         []byte
	username, password string
	at                 time.Time
}

// NewCredentials returns Credentials on pool.
func NewCredentials(pool *pgxpool.Pool, keys *keyring.Keyring) *Credentials {
	return &Credentials{db: store.Route(pool), keys: keys, now: time.Now, session: map[credKey]sessionCred{}}
}

// credContext binds a sealed password to its person and source.
func credContext(user, source string) []byte {
	return []byte("data_credentials.secret_enc:" + user + ":" + source)
}

// printable reports whether s has no control characters.
func printable(s string) bool {
	return !strings.ContainsFunc(s, unicode.IsControl)
}

// Put stores user's credentials for src. With remember false they are kept
// for the session with sessionKey only, and any stored ones are deleted.
func (c *Credentials) Put(ctx context.Context, user string, sessionKey []byte, src Source, username, password string, remember bool) (Credential, error) {
	switch {
	case !slices.Contains(src.AuthModes, "user_password"):
		return Credential{}, &Problem{Code: "not_allowed", Message: src.Name + " does not take personal credentials."}
	case username == "" || len(username) > MaxCredentialUsername || !printable(username):
		return Credential{}, invalid("username", fmt.Sprintf("Use a user name of up to %d characters.", MaxCredentialUsername))
	case password == "" || len(password) > MaxCredentialPassword || strings.ContainsRune(password, 0):
		return Credential{}, invalid("password", fmt.Sprintf("Use a password of up to %d characters.", MaxCredentialPassword))
	}
	key := credKey{user, src.ID}
	params, err := credParams(user, src.ID)
	if err != nil {
		return Credential{}, err
	}
	q := store.New(c.db)
	if !remember {
		if _, err := q.DeleteDataCredential(ctx, store.DeleteDataCredentialParams(params)); err != nil {
			return Credential{}, fmt.Errorf("datasources: credentials: %w", err)
		}
		now := c.now()
		c.mu.Lock()
		c.session[key] = sessionCred{sessionKey: sessionKey, username: username, password: password, at: now}
		c.mu.Unlock()
		return Credential{Source: src.Slug, Username: username, Updated: now}, nil
	}
	sealed, err := c.keys.Seal([]byte(password), credContext(user, src.ID))
	if err != nil {
		return Credential{}, err
	}
	at, err := q.PutDataCredential(ctx, store.PutDataCredentialParams{UserID: params.UserID, SourceID: params.SourceID, Username: username, SecretEnc: sealed})
	if err != nil {
		return Credential{}, fmt.Errorf("datasources: credentials: %w", err)
	}
	c.mu.Lock()
	delete(c.session, key)
	c.mu.Unlock()
	return Credential{Source: src.Slug, Username: username, Remember: true, Updated: at.Time}, nil
}

// List returns user's credentials by source, the session-only ones of a
// session that has not ended included.
func (c *Credentials) List(ctx context.Context, user string, catalog *Catalog) ([]Credential, error) {
	var u pgtype.UUID
	if err := u.Scan(user); err != nil {
		return nil, err
	}
	rows, err := store.New(c.db).DataCredentialsOf(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("datasources: credentials: %w", err)
	}
	out := make([]Credential, 0, len(rows))
	for _, r := range rows {
		out = append(out, Credential{Source: r.Slug, Username: r.Username, Remember: true, Updated: r.UpdatedAt.Time})
	}
	c.mu.Lock()
	mine := map[string]sessionCred{}
	for k, v := range c.session {
		if k.user == user {
			mine[k.source] = v
		}
	}
	c.mu.Unlock()
	var slugs map[string]string
	for id, v := range mine {
		if alive, err := c.alive(ctx, user, id, v); err != nil || !alive {
			if err != nil {
				return nil, err
			}
			continue
		}
		if slugs == nil {
			all, err := catalog.List(ctx)
			if err != nil {
				return nil, err
			}
			slugs = map[string]string{}
			for _, s := range all {
				slugs[s.ID] = s.Slug
			}
		}
		if slug, ok := slugs[id]; ok { // a source deleted since is left out
			out = append(out, Credential{Source: slug, Username: v.username, Updated: v.at})
		}
	}
	slices.SortFunc(out, func(a, b Credential) int { return strings.Compare(a.Source, b.Source) })
	return out, nil
}

// Get returns user's credential for src, without the password.
func (c *Credentials) Get(ctx context.Context, user string, src Source) (Credential, error) {
	name, _, remember, at, err := c.secret(ctx, user, src.ID, false)
	if err != nil {
		return Credential{}, err
	}
	return Credential{Source: src.Slug, Username: name, Remember: remember, Updated: at}, nil
}

// Secret returns user's user name and password for the source with id, for
// the data broker only.
func (c *Credentials) Secret(ctx context.Context, user, sourceID string) (username, password string, err error) {
	username, password, _, _, err = c.secret(ctx, user, sourceID, true)
	return username, password, err
}

func (c *Credentials) secret(ctx context.Context, user, sourceID string, open bool) (string, string, bool, time.Time, error) {
	c.mu.Lock()
	v, ok := c.session[credKey{user, sourceID}]
	c.mu.Unlock()
	if ok {
		alive, err := c.alive(ctx, user, sourceID, v)
		if err != nil {
			return "", "", false, time.Time{}, err
		}
		if alive {
			return v.username, v.password, false, v.at, nil
		}
	}
	params, err := credParams(user, sourceID)
	if err != nil {
		return "", "", false, time.Time{}, err
	}
	row, err := store.New(c.db).DataCredential(ctx, store.DataCredentialParams(params))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, time.Time{}, errNoCredential
	}
	if err != nil {
		return "", "", false, time.Time{}, fmt.Errorf("datasources: credentials: %w", err)
	}
	password := ""
	if open {
		plain, err := c.keys.Open(row.SecretEnc, credContext(user, sourceID))
		if err != nil {
			return "", "", false, time.Time{}, fmt.Errorf("datasources: credentials: %w", err)
		}
		password = string(plain)
	}
	return row.Username, password, true, row.UpdatedAt.Time, nil
}

// alive says whether v's session has not ended, forgetting v when it has.
func (c *Credentials) alive(ctx context.Context, user, sourceID string, v sessionCred) (bool, error) {
	ok, err := store.New(c.db).SessionAlive(ctx, v.sessionKey)
	if err != nil {
		return false, fmt.Errorf("datasources: credentials: %w", err)
	}
	if !ok {
		c.mu.Lock()
		if cur, still := c.session[credKey{user, sourceID}]; still && cur.at.Equal(v.at) {
			delete(c.session, credKey{user, sourceID})
		}
		c.mu.Unlock()
	}
	return ok, nil
}

// Delete removes user's credentials for src, stored or session-only.
func (c *Credentials) Delete(ctx context.Context, user string, src Source) error {
	c.mu.Lock()
	_, had := c.session[credKey{user, src.ID}]
	delete(c.session, credKey{user, src.ID})
	c.mu.Unlock()
	params, err := credParams(user, src.ID)
	if err != nil {
		return err
	}
	n, err := store.New(c.db).DeleteDataCredential(ctx, store.DeleteDataCredentialParams(params))
	if err != nil {
		return fmt.Errorf("datasources: credentials: %w", err)
	}
	if n == 0 && !had {
		return errNoCredential
	}
	return nil
}

type credIDs struct{ UserID, SourceID pgtype.UUID }

func credParams(user, source string) (credIDs, error) {
	var p credIDs
	if err := errors.Join(p.UserID.Scan(user), p.SourceID.Scan(source)); err != nil {
		return credIDs{}, err
	}
	return p, nil
}
