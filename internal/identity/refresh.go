package identity

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Why a user is suspended (users.suspended_reason).
const (
	// suspendedByProvider: a sign-in provider stopped vouching for them. A
	// fresh sign-in the provider verifies lifts it.
	suspendedByProvider = "provider"
	// suspendedByDirectory: the firm's SCIM directory says that they left
	// (extension spec §36.4). It lifts that itself when it has them back.
	suspendedByDirectory = "directory"
)

// RefreshResult counts what one round of RefreshDue did.
type RefreshResult struct {
	// Checked accounts had their provider asked.
	Checked int
	// Revoked accounts were disabled: the provider no longer vouches for them.
	Revoked int
	// Suspended users lost their company account or their last valid one.
	Suspended int
	// Failed checks got no answer; they are tried again next interval.
	Failed int
	// Skipped accounts could not be checked: their provider is not
	// configured, or no configured key opens their token.
	Skipped int
}

// RefreshDue asks the provider of every account that has not been checked
// for an interval whether it still vouches for it, and keeps the new refresh
// token (spec §4, "Offboarding and suspension"). An account the provider
// refuses is disabled and its sessions end. The user is suspended when that
// was their account at the company sign-in or their last valid one.
//
// It is safe to run on several servers at once: each account is locked while
// it is checked, and a locked one is left to the server that holds it.
//
// shortcut: accounts are checked one after another, each inside a
// transaction that waits for the provider; a few thousand fit in an
// interval. Check them in parallel when a firm has more.
func (s *Service) RefreshDue(ctx context.Context, providers map[Provider]Refresher, interval time.Duration) (RefreshResult, error) {
	var total RefreshResult
	for ctx.Err() == nil {
		more, err := s.refreshNext(ctx, providers, interval, &total)
		if err != nil {
			return total, err
		}
		if !more {
			break
		}
	}
	return total, ctx.Err()
}

// refreshNext checks the account that has waited longest. more is false when
// none is due.
func (s *Service) refreshNext(ctx context.Context, providers map[Provider]Refresher, interval time.Duration, total *RefreshResult) (more bool, err error) {
	// Counted only once the transaction has committed.
	var did RefreshResult
	// A provider may retire the old token the moment it answers, so once an
	// account is started it is finished and saved even if the server is
	// told to stop meanwhile. The timeout bounds a provider that hangs.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	err = s.inTx(ctx, "refresh tokens", func(q *store.Queries) error {
		now := s.now()
		row, err := q.NextDueToken(ctx, timestamp(now.Add(-interval)))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		more = true
		return s.refreshAccount(ctx, q, providers, row, now, &did)
	})
	if err != nil {
		return false, err
	}
	total.Checked += did.Checked
	total.Revoked += did.Revoked
	total.Suspended += did.Suspended
	total.Failed += did.Failed
	total.Skipped += did.Skipped
	return more, nil
}

// refreshAccount asks the provider about one locked account and saves the
// answer. did counts what happened; the caller reads it once the
// transaction has committed.
func (s *Service) refreshAccount(ctx context.Context, q *store.Queries, providers map[Provider]Refresher, row store.NextDueTokenRow, now time.Time, did *RefreshResult) error {
	provider := Provider(row.Provider)
	account := store.MarkTokenCheckedParams{Provider: row.Provider, Subject: row.Subject, TokenCheckedAt: timestamp(now)}
	bound := tokenContext(provider, row.Subject)

	refresher := providers[provider]
	if refresher != nil && s.ofAnotherClient(row) {
		// Not their fault: they sign in again, and have a day for it.
		did.Skipped++
		slog.WarnContext(ctx, "an account waits for a new sign-in: its token is for the client ID before", "event", "identity.another_client",
			"provider", row.Provider, "user_id", row.UserID.String())
		return q.AnotherClient(ctx, store.AnotherClientParams{Provider: row.Provider, Subject: row.Subject, Until: timestamp(now.Add(newClientGrace)), By: pgtype.UUID{Valid: true}})
	}
	token, openErr := s.keys.Open(row.RefreshToken, bound)
	if refresher == nil || openErr != nil {
		did.Skipped++
		return q.MarkTokenChecked(ctx, account)
	}

	did.Checked++
	got, refreshErr := refresher.Refresh(ctx, string(token))
	if refreshErr == nil && got.Subject != "" && got.Subject != row.Subject {
		// Nothing it says is about this person.
		got, refreshErr = Refreshed{}, errors.New("identity: the provider answered with another account")
	}
	next := got.RefreshToken
	if got.AccessToken != "" {
		// Also beside an error: the trade ended the one held until now.
		if err := s.keepAccess(ctx, q, provider, row.Subject, got); err != nil {
			return err
		}
	}
	if errors.Is(refreshErr, ErrRevoked) {
		did.Revoked++
		suspended, err := revoke(ctx, q, row, now)
		if suspended {
			did.Suspended++
		}
		slog.WarnContext(ctx, "account disabled: its provider no longer vouches for it", "event", "identity.account_disabled",
			"provider", row.Provider, "login", row.Login, "user_id", row.UserID.String(),
			"user_suspended", suspended, "reason", refreshErr.Error())
		return err
	}
	if refreshErr != nil {
		did.Failed++
		slog.WarnContext(ctx, "could not ask the provider about an account; trying again next interval", "event", "identity.refresh_failed",
			"provider", row.Provider, "user_id", row.UserID.String(), "error", refreshErr.Error())
	} else {
		account.Client = s.client(provider)
		// Only a full answer replaces the groups and attributes: an
		// outage must not look like leaving every group.
		if !got.GroupsUnknown {
			if err := setGroups(ctx, q, provider, row.Subject, got.Groups); err != nil {
				return err
			}
		}
		if err := setDirectory(ctx, q, provider, row.Subject, got.Directory); err != nil {
			return err
		}
	}
	if next != "" && next != string(token) {
		sealed, err := s.keys.Seal([]byte(next), bound)
		if err != nil {
			return err
		}
		if err := q.SetRefreshToken(ctx, store.SetRefreshTokenParams{Provider: row.Provider, Subject: row.Subject, RefreshToken: sealed}); err != nil {
			return err
		}
	}
	return q.MarkTokenChecked(ctx, account)
}

// revoke disables an account its provider refused and ends the sessions that
// signed in with it. The user is suspended, and all their sessions end, when
// the company sign-in refused them or no account they can sign in with remains
// (spec §4, §35.1).
func revoke(ctx context.Context, q *store.Queries, row store.NextDueTokenRow, now time.Time) (suspended bool, err error) {
	if err := q.DisableIdentity(ctx, store.DisableIdentityParams{Provider: row.Provider, Subject: row.Subject, TokenCheckedAt: timestamp(now)}); err != nil {
		return false, err
	}
	if _, err := q.DeleteSessionsByProvider(ctx, store.DeleteSessionsByProviderParams{UserID: row.UserID, AuthProvider: row.Provider}); err != nil {
		return false, err
	}
	// A disabled account holds no groups (spec §4: "and its teams").
	if err := q.DeleteExternalGroups(ctx, store.DeleteExternalGroupsParams{Provider: row.Provider, Subject: row.Subject}); err != nil {
		return false, err
	}
	company, err := companyProvider(ctx, q)
	if err != nil {
		return false, err
	}
	suspended = Provider(row.Provider) == company
	if !suspended {
		held, err := q.ListIdentities(ctx, row.UserID)
		if err != nil {
			return false, err
		}
		suspended = true
		for _, h := range held {
			if h.WayIn {
				suspended = false
			}
		}
	}
	if !suspended {
		return false, nil
	}
	if err := q.SuspendUser(ctx, store.SuspendUserParams{ID: row.UserID, SuspendedReason: pgtype.Text{String: suspendedByProvider, Valid: true}}); err != nil {
		return false, err
	}
	_, err = q.DeleteUserSessions(ctx, row.UserID)
	return true, err
}

// readmit decides whether an account that exists already may sign in, now
// that its provider has verified it again. A disabled account becomes active:
// the provider is the authority on it. A user the providers had suspended is
// reinstated, unless the company sign-in still refuses their account there. One
// the SCIM directory had suspended is too, once it allows that (Admit) and its
// provider verified them. A user suspended by a person stays suspended.
func readmit(ctx context.Context, q *store.Queries, p Profile, found store.GetIdentityRow) error {
	if found.IdentityStatus != "active" {
		if err := q.EnableIdentity(ctx, store.EnableIdentityParams{Provider: string(p.Provider), Subject: p.Subject}); err != nil {
			return err
		}
	}
	if found.UserStatus == "active" {
		return nil
	}
	if by := found.SuspendedReason.String; by != suspendedByProvider && (by != suspendedByDirectory || p.Provider != OIDC) {
		return ErrDenied
	}
	company, err := companyProvider(ctx, q)
	if err != nil {
		return err
	}
	held, err := q.ListIdentities(ctx, found.UserID)
	if err != nil {
		return err
	}
	for _, h := range held {
		if Provider(h.Provider) == company && h.Status != "active" {
			return ErrDenied
		}
	}
	slog.InfoContext(ctx, "user reinstated: their provider vouches for them again", "event", "identity.user_reinstated",
		"provider", string(p.Provider), "user_id", found.UserID.String())
	return q.ReinstateUser(ctx, found.UserID)
}

// Why RefreshNow could not refresh an account.
var (
	// ErrNoToken: there is nothing to ask the provider with. The person has
	// no such active account, it has no refresh token Iglu can open, or its
	// provider cannot be asked again. Signing in again is the way out.
	ErrNoToken = errors.New("identity: no way to ask the provider about the account again")
	// ErrUnavailable: the provider gave no answer. Nothing was changed.
	ErrUnavailable = errors.New("identity: the provider did not answer")
)

// RefreshNow asks the provider about one person's account now, without
// waiting for the interval, and keeps its groups, attributes and new token
// as RefreshDue does (spec §4.1: "I just activated a role"). The error
// wraps ErrRevoked when the provider refused the account, which is then
// disabled and its sessions ended exactly as in the background round.
func (s *Service) RefreshNow(ctx context.Context, providers map[Provider]Refresher, userID string, provider Provider) error {
	return s.refreshUnless(ctx, providers, userID, provider, nil)
}

// refreshUnless is RefreshNow, but asks nothing when enough, called with the
// account locked, says that is no longer needed.
func (s *Service) refreshUnless(ctx context.Context, providers map[Provider]Refresher, userID string, provider Provider, enough func(ctx context.Context, q *store.Queries) (bool, error)) error {
	var user pgtype.UUID
	if err := user.Scan(userID); err != nil {
		return ErrNoToken
	}
	var did RefreshResult
	// As in refreshNext: once the provider is asked, the answer is saved,
	// whatever becomes of a change the caller is in the middle of.
	ctx, cancel := context.WithTimeout(store.Apart(context.WithoutCancel(ctx)), time.Minute)
	defer cancel()
	err := s.inTx(ctx, "refresh one account", func(q *store.Queries) error {
		row, err := q.TokenOfUser(ctx, store.TokenOfUserParams{UserID: user, Provider: string(provider)})
		if errors.Is(err, pgx.ErrNoRows) {
			did.Skipped++
			return nil
		}
		if err != nil {
			return err
		}
		if enough != nil {
			if done, err := enough(ctx, q); err != nil || done {
				return err
			}
		}
		return s.refreshAccount(ctx, q, providers, store.NextDueTokenRow(row), s.now(), &did)
	})
	switch {
	case err != nil:
		return err
	case did.Revoked > 0:
		return ErrRevoked
	case did.Failed > 0:
		return ErrUnavailable
	case did.Skipped > 0:
		return ErrNoToken
	}
	return nil
}

// accessMargin is how long before its expiry an access token is replaced.
const accessMargin = 5 * time.Minute

// accessContext binds a sealed access token to its account, as tokenContext
// does a refresh token.
func accessContext(provider Provider, subject string) []byte {
	return []byte("identities.access_token:" + string(provider) + ":" + subject)
}

// keepAccess keeps an account's newest access token. GitHub's goes on the
// account's row, sealed: a refresh on any server ends the one before it, so
// all servers must share the newest. Microsoft's stay valid until they
// expire, so each server keeps its own in memory.
func (s *Service) keepAccess(ctx context.Context, q *store.Queries, provider Provider, subject string, r Refreshed) error {
	if provider != GitHub {
		s.holdAccess(string(provider)+"/"+subject, r)
		return nil
	}
	sealed, err := s.keys.Seal([]byte(r.AccessToken), accessContext(provider, subject))
	if err != nil {
		return err
	}
	return q.SetAccessToken(ctx, store.SetAccessTokenParams{Provider: string(provider), Subject: subject, AccessToken: sealed, AccessExpiresAt: timestamp(r.AccessExpiry)})
}

// heldAccess returns the access token kept for a person's account, or "" when
// none is valid for a few minutes more. ErrNoToken means they have no such
// active account.
func (s *Service) heldAccess(ctx context.Context, q *store.Queries, user pgtype.UUID, provider Provider) (string, error) {
	row, err := q.AccessTokenOfUser(ctx, store.AccessTokenOfUserParams{UserID: user, Provider: string(provider)})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoToken
	}
	if err != nil {
		return "", err
	}
	if provider != GitHub {
		return s.heldInMemory(string(provider) + "/" + row.Subject).AccessToken, nil
	}
	if !s.now().Add(accessMargin).Before(row.AccessExpiresAt.Time) {
		return "", nil
	}
	token, err := s.keys.Open(row.AccessToken, accessContext(provider, row.Subject))
	if err != nil {
		return "", nil // sealed with a key that is gone: a refresh brings another
	}
	return string(token), nil
}

func (s *Service) holdAccess(key string, r Refreshed) {
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	s.access[key] = Refreshed{AccessToken: r.AccessToken, AccessExpiry: r.AccessExpiry}
}

// heldInMemory is the token this server holds under key, if it is valid for
// a few minutes more.
func (s *Service) heldInMemory(key string) Refreshed {
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	if t := s.access[key]; s.now().Add(accessMargin).Before(t.AccessExpiry) {
		return t
	}
	return Refreshed{}
}

// AccessToken returns a token that acts as the person at the provider, to
// list what they may see there (spec §10). It asks the provider for a new
// one, as RefreshNow does, when Iglu holds none valid for a few minutes
// more. ErrNoToken means the provider gives none, or the person must sign
// in with it again.
func (s *Service) AccessToken(ctx context.Context, providers map[Provider]Refresher, userID string, provider Provider) (string, error) {
	var user pgtype.UUID
	if err := user.Scan(userID); err != nil {
		return "", ErrNoToken
	}
	if held, err := s.heldAccess(ctx, store.New(s.pool), user, provider); held != "" || err != nil {
		return held, err
	}
	// Whoever waited for the account finds the token another call just got,
	// and must not end it with a refresh of its own.
	var held string
	err := s.refreshUnless(ctx, providers, userID, provider, func(ctx context.Context, q *store.Queries) (bool, error) {
		var err error
		held, err = s.heldAccess(ctx, q, user, provider)
		return held != "", err
	})
	if held == "" && err == nil {
		held, err = s.heldAccess(ctx, store.New(s.pool), user, provider)
	}
	if held == "" && err == nil {
		err = ErrNoToken
	}
	return held, err
}

// ResourceRedeemer is a provider that can redeem a refresh token for an
// access token to another resource (Microsoft: one refresh token serves
// every resource the person consented to).
type ResourceRedeemer interface {
	ResourceToken(ctx context.Context, refreshToken, scope string) (Refreshed, error)
}

// ResourceToken returns a Microsoft access token for scope that acts as the
// person, and when it expires, for the data broker's entra_token mode (spec
// §8.2). A token is kept in memory until a few minutes before it expires; a
// refresh token Microsoft rotates is sealed and stored. ErrNoToken means the
// person has no active Microsoft account here, or the provider cannot
// redeem for a resource; other errors are Microsoft's refusal.
func (s *Service) ResourceToken(ctx context.Context, providers map[Provider]Refresher, userID, scope string) (string, time.Time, error) {
	redeemer, ok := providers[Microsoft].(ResourceRedeemer)
	var user pgtype.UUID
	if !ok || user.Scan(userID) != nil {
		return "", time.Time{}, ErrNoToken
	}
	// Asked first, because the account may be unlinked, or another linked, since.
	account, err := store.New(s.pool).AccessTokenOfUser(ctx, store.AccessTokenOfUserParams{UserID: user, Provider: string(Microsoft)})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, ErrNoToken
	}
	if err != nil {
		return "", time.Time{}, err
	}
	key := func(subject string) string { return string(Microsoft) + "/" + subject + "/" + scope }
	if held := s.heldInMemory(key(account.Subject)); held.AccessToken != "" {
		return held.AccessToken, held.AccessExpiry, nil
	}
	var got Refreshed
	ctx, cancel := context.WithTimeout(store.Apart(context.WithoutCancel(ctx)), time.Minute) // as in refreshUnless
	defer cancel()
	err = s.inTx(ctx, "redeem a resource token", func(q *store.Queries) error {
		row, err := q.TokenOfUser(ctx, store.TokenOfUserParams{UserID: user, Provider: string(Microsoft)})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoToken
		}
		if err != nil {
			return err
		}
		if s.ofAnotherClient(store.NextDueTokenRow(row)) {
			return ErrNoToken // the next check has them sign in again
		}
		account.Subject = row.Subject
		bound := tokenContext(Microsoft, row.Subject)
		token, err := s.keys.Open(row.RefreshToken, bound)
		if err != nil {
			return ErrNoToken
		}
		if got, err = redeemer.ResourceToken(ctx, string(token), scope); err != nil {
			return err
		}
		if got.RefreshToken == "" || got.RefreshToken == string(token) {
			return nil
		}
		sealed, err := s.keys.Seal([]byte(got.RefreshToken), bound)
		if err != nil {
			return err
		}
		return q.SetRefreshToken(ctx, store.SetRefreshTokenParams{Provider: row.Provider, Subject: row.Subject, RefreshToken: sealed})
	})
	if err != nil {
		return "", time.Time{}, err
	}
	s.holdAccess(key(account.Subject), got)
	return got.AccessToken, got.AccessExpiry, nil
}
