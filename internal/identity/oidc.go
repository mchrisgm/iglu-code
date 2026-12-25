package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// OIDCSubject is the permanent id of an account at an OpenID Connect provider:
// the pair of issuer and sub, since two providers can use the same sub for
// different people (extension spec §34.1). An issuer has no space in it.
func OIDCSubject(issuer, sub string) string { return issuer + " " + sub }

// SplitOIDCSubject is OIDCSubject undone.
func SplitOIDCSubject(subject string) (issuer, sub string) {
	issuer, sub, _ = strings.Cut(subject, " ")
	return issuer, sub
}

func issuerOf(subject string) string {
	issuer, _ := SplitOIDCSubject(subject)
	return issuer
}

// OIDCAccountsElsewhere counts the accounts in use at another OIDC provider
// than issuer (extension spec §34.6).
func (s *Service) OIDCAccountsElsewhere(ctx context.Context, issuer string) (int64, error) {
	n, err := store.New(store.Route(s.pool)).CountOIDCAccountsElsewhere(ctx, issuer)
	if err != nil {
		return 0, fmt.Errorf("identity: oidc accounts: %w", err)
	}
	return n, nil
}

// DisableOIDCAccountsElsewhere disables them and ends their sessions, in the
// transaction ctx carries if it has one, and returns how many there were.
// Nobody is suspended: whoever has another account keeps it.
func (s *Service) DisableOIDCAccountsElsewhere(ctx context.Context, issuer string) (int64, error) {
	n, err := store.New(store.Route(s.pool)).DisableOIDCAccountsElsewhere(ctx, issuer)
	if err != nil {
		return 0, fmt.Errorf("identity: disable oidc accounts: %w", err)
	}
	return n, nil
}

// OIDCTokens counts the accounts whose provider Iglu asks every 15 minutes.
func (s *Service) OIDCTokens(ctx context.Context) (int64, error) {
	n, err := store.New(store.Route(s.pool)).CountOIDCTokens(ctx)
	if err != nil {
		return 0, fmt.Errorf("identity: oidc tokens: %w", err)
	}
	return n, nil
}

// newClientGrace is how long people have to sign in again after the client ID
// changed, before the provider is asked about them with the token it gave to
// the client before. It refuses that one, which suspends them.
const newClientGrace = 24 * time.Hour

// AnotherOIDCClient signs out everybody but by whom the provider was asked
// about for the client ID before, in the transaction ctx carries.
func (s *Service) AnotherOIDCClient(ctx context.Context, by string) error {
	var id pgtype.UUID
	err := id.Scan(by)
	if err == nil {
		err = store.New(store.Route(s.pool)).AnotherClient(ctx, store.AnotherClientParams{Provider: string(OIDC), By: id, Until: timestamp(s.now().Add(newClientGrace))})
	}
	if err != nil {
		return fmt.Errorf("identity: another oidc client: %w", err)
	}
	return nil
}

// SignInTest is the last test sign-in at the OIDC provider (extension spec §34.5).
type SignInTest struct {
	// SettingsHash stands for the provider's settings it ran with.
	SettingsHash string
	Passed       bool
	// Report is what the provider sent, as JSON; never a token.
	Report json.RawMessage
	// By is the display name of who tested.
	By string
	At time.Time
}

// SaveSignInTest keeps t, made by the user, in place of the one before.
func (s *Service) SaveSignInTest(ctx context.Context, userID string, t SignInTest) error {
	id, err := userUUID(userID)
	if err != nil {
		return err
	}
	if err := store.New(s.pool).SaveSignInTest(ctx, store.SaveSignInTestParams{SettingsHash: t.SettingsHash, Passed: t.Passed, ReportJson: t.Report,
		TestedBy: id, TestedAt: timestamp(s.now())}); err != nil {
		return fmt.Errorf("identity: save sign-in test: %w", err)
	}
	return nil
}

// LastSignInTest returns it, or false when nobody has tested yet.
func (s *Service) LastSignInTest(ctx context.Context) (SignInTest, bool, error) {
	row, err := store.New(s.pool).GetSignInTest(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return SignInTest{}, false, nil
	}
	if err != nil {
		return SignInTest{}, false, fmt.Errorf("identity: last sign-in test: %w", err)
	}
	return SignInTest{SettingsHash: row.SettingsHash, Passed: row.Passed, Report: row.ReportJson, By: row.TestedBy, At: row.TestedAt.Time}, true, nil
}
