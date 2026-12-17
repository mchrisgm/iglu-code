package identity

import (
	"context"
	"fmt"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// tokenContext binds a sealed refresh token to the account it belongs to, so
// a ciphertext copied into another row or column does not open.
func tokenContext(provider Provider, subject string) []byte {
	return []byte("identities.refresh_token:" + string(provider) + ":" + subject)
}

// keepToken stores the refresh token a sign-in or link brought, sealed. A
// profile without one leaves the stored token alone: it is still the newest
// Iglu holds.
func (s *Service) keepToken(ctx context.Context, q *store.Queries, p Profile) error {
	if p.RefreshToken == "" {
		return nil
	}
	sealed, err := s.keys.Seal([]byte(p.RefreshToken), tokenContext(p.Provider, p.Subject))
	if err != nil {
		return fmt.Errorf("seal the refresh token: %w", err)
	}
	if err := q.SetRefreshToken(ctx, store.SetRefreshTokenParams{Provider: string(p.Provider), Subject: p.Subject, RefreshToken: sealed}); err != nil {
		return err
	}
	// The provider vouched for the account just now, so the next check is a
	// full interval away.
	return q.MarkTokenChecked(ctx, store.MarkTokenCheckedParams{Provider: string(p.Provider), Subject: p.Subject, TokenCheckedAt: timestamp(s.now())})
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
			done++
		}
		return nil
	})
	return done, failed, err
}
