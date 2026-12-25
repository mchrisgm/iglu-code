package identity

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// tokenContext binds a sealed refresh token to the account it belongs to, so
// a ciphertext copied into another row or column does not open.
func tokenContext(provider Provider, subject string) []byte {
	return []byte("identities.refresh_token:" + string(provider) + ":" + subject)
}

// remember stores what a sign-in or link brought beside the profile: the
// account's groups, what the directory says, and its refresh token, sealed. A profile without a token
// leaves the stored one alone: it is still the newest Iglu holds.
func (s *Service) remember(ctx context.Context, q *store.Queries, p Profile) error {
	if err := setGroups(ctx, q, p.Provider, p.Subject, p.Groups); err != nil {
		return err
	}
	if err := setDirectory(ctx, q, p.Provider, p.Subject, p.Directory); err != nil {
		return err
	}
	if p.RefreshToken == "" {
		return q.DropTokenOfAnotherClient(ctx, store.DropTokenOfAnotherClientParams{Provider: string(p.Provider), Subject: p.Subject, Client: s.client(p.Provider)})
	}
	sealed, err := s.keys.Seal([]byte(p.RefreshToken), tokenContext(p.Provider, p.Subject))
	if err != nil {
		return fmt.Errorf("seal the refresh token: %w", err)
	}
	if err := q.SetRefreshToken(ctx, store.SetRefreshTokenParams{Provider: string(p.Provider), Subject: p.Subject, RefreshToken: sealed}); err != nil {
		return err
	}
	if err := forgetAccessToken(ctx, q, string(p.Provider), p.Subject); err != nil {
		return err
	}
	// The provider vouched for the account just now, so the next check is a
	// full interval away.
	return q.MarkTokenChecked(ctx, store.MarkTokenCheckedParams{Provider: string(p.Provider), Subject: p.Subject, TokenCheckedAt: timestamp(s.now()), Client: s.client(p.Provider)})
}

// client is the client ID Iglu has at the provider now, or "" when it is not known.
func (s *Service) client(p Provider) string {
	if s.ClientID == nil {
		return ""
	}
	return s.ClientID(p)
}

// ofAnotherClient says whether an account's refresh token was given to another
// client ID than Iglu has now, so that the provider would refuse it.
func (s *Service) ofAnotherClient(row store.NextDueTokenRow) bool {
	now := s.client(Provider(row.Provider))
	return row.TokenClient != "" && now != "" && row.TokenClient != now
}

func forgetAccessToken(ctx context.Context, q *store.Queries, provider, subject string) error {
	return q.SetAccessToken(ctx, store.SetAccessTokenParams{Provider: provider, Subject: subject})
}

// Reseal seals every stored token that an older key sealed with the newest
// key (spec §4, `iglu-admin rotate-keys`). A token that no configured key
// opens is left as it is and counted in failed: the fix is to put its key
// back, so nothing is thrown away.
func (s *Service) Reseal(ctx context.Context) (done, failed int, err error) {
	err = s.inTx(ctx, "reseal tokens", func(q *store.Queries) error {
		rows, err := q.LockRefreshTokens(ctx)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if !s.keys.Stale(row.RefreshToken) {
				continue
			}
			bound := tokenContext(Provider(row.Provider), row.Subject)
			plain, err := s.keys.Open(row.RefreshToken, bound)
			if err != nil {
				failed++
				continue
			}
			sealed, err := s.keys.Seal(plain, bound)
			if err != nil {
				return err
			}
			if err := q.SetRefreshToken(ctx, store.SetRefreshTokenParams{Provider: row.Provider, Subject: row.Subject, RefreshToken: sealed}); err != nil {
				return err
			}
			// Sealed with the same old key; the next use refreshes it.
			if err := forgetAccessToken(ctx, q, row.Provider, row.Subject); err != nil {
				return err
			}
			done++
		}
		// The Azure DevOps push app's tokens (D-169, 5c).
		pushes, err := q.LockADOPushTokens(ctx)
		if err != nil {
			return err
		}
		for _, row := range pushes {
			if !s.keys.Stale(row.RefreshToken) {
				continue
			}
			bound := pushContext(row.Subject)
			plain, err := s.keys.Open(row.RefreshToken, bound)
			if err != nil {
				failed++
				continue
			}
			sealed, err := s.keys.Seal(plain, bound)
			if err != nil {
				return err
			}
			if err := q.SetADOPushToken(ctx, store.SetADOPushTokenParams{UserID: row.UserID, RefreshToken: sealed}); err != nil {
				return err
			}
			done++
		}
		// The break-glass account's TOTP secret (spec §4).
		glass, err := q.BreakGlassForUpdate(ctx)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !s.keys.Stale(glass.TotpSecretEnc) {
			return nil
		}
		if err != nil {
			return err
		}
		plain, err := s.keys.Open(glass.TotpSecretEnc, glassContext)
		if err != nil {
			failed++
			return nil
		}
		sealed, err := s.keys.Seal(plain, glassContext)
		if err == nil {
			err = q.ResealBreakGlass(ctx, sealed)
		}
		if err == nil {
			done++
		}
		return err
	})
	return done, failed, err
}
