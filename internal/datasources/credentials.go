package datasources

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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
// sealed with the keyring. One kept for a session only goes with the session
// and is in a table that never reaches the WAL or a backup (migration 00065).
type Credentials struct {
	db   *store.DB
	keys *keyring.Keyring
}

// NewCredentials returns Credentials on pool.
func NewCredentials(pool *pgxpool.Pool, keys *keyring.Keyring) *Credentials {
	return &Credentials{db: store.Route(pool), keys: keys}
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
// for the session with sessionKey only, in place of any stored ones.
func (c *Credentials) Put(ctx context.Context, user string, sessionKey []byte, src Source, username, password string, remember bool) (Credential, error) {
	switch {
	case !slices.Contains(src.AuthModes, "user_password"):
		return Credential{}, &Problem{Code: "not_allowed", Message: src.Name + " does not take personal credentials."}
	case username == "" || len(username) > MaxCredentialUsername || !printable(username):
		return Credential{}, invalid("username", fmt.Sprintf("Use a user name of up to %d characters.", MaxCredentialUsername))
	case password == "" || len(password) > MaxCredentialPassword || strings.ContainsRune(password, 0):
		return Credential{}, invalid("password", fmt.Sprintf("Use a password of up to %d characters.", MaxCredentialPassword))
	}
	params, err := credParams(user, src.ID)
	if err != nil {
		return Credential{}, err
	}
	sealed, err := c.keys.Seal([]byte(password), credContext(user, src.ID))
	if err != nil {
		return Credential{}, err
	}
	q := store.New(c.db)
	var at pgtype.Timestamptz
	if remember {
		at, err = q.PutDataCredential(ctx, store.PutDataCredentialParams{UserID: params.UserID, SourceID: params.SourceID, Username: username, SecretEnc: sealed})
	} else {
		at, err = q.PutDataSessionCredential(ctx, store.PutDataSessionCredentialParams{UserID: params.UserID, SourceID: params.SourceID, SessionHash: sessionKey, Username: username, SecretEnc: sealed})
	}
	if err != nil {
		return Credential{}, fmt.Errorf("datasources: credentials: %w", err)
	}
	return Credential{Source: src.Slug, Username: username, Remember: remember, Updated: at.Time}, nil
}

// List returns user's credentials by source, the session-only ones of a
// session that has not ended included.
func (c *Credentials) List(ctx context.Context, user string) ([]Credential, error) {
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
		out = append(out, Credential{Source: r.Slug, Username: r.Username, Remember: r.Remember, Updated: r.UpdatedAt.Time})
	}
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
	return row.Username, password, row.Remember, row.UpdatedAt.Time, nil
}

// Delete removes user's credentials for src, stored or session-only.
func (c *Credentials) Delete(ctx context.Context, user string, src Source) error {
	params, err := credParams(user, src.ID)
	if err != nil {
		return err
	}
	n, err := store.New(c.db).DeleteDataCredential(ctx, store.DeleteDataCredentialParams(params))
	if err != nil {
		return fmt.Errorf("datasources: credentials: %w", err)
	}
	if n == 0 {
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
