package servers

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Allow spends one of key's perMinute requests, which all Iglu servers count
// together (spec §15.3): a burst of up to perMinute, refilled evenly. When it
// refuses, it also returns how long until the next.
func Allow(ctx context.Context, pool *pgxpool.Pool, key string, perMinute int) (ok bool, retry time.Duration, err error) {
	row, err := store.New(pool).TakeToken(ctx, store.TakeTokenParams{Key: key, LeftThen: float64(perMinute - 1)})
	if err != nil {
		return false, 0, fmt.Errorf("servers: limit: %w", err)
	}
	if row.Allowed {
		return true, 0, nil
	}
	return false, time.Duration((1 - row.Tokens) * 60 / float64(perMinute) * float64(time.Second)), nil
}

// ForgetLimits drops the keys whose allowance is full again.
func (s *Server) ForgetLimits(ctx context.Context) error {
	if err := store.New(s.pool).ForgetTokens(ctx); err != nil {
		return fmt.Errorf("servers: limits: %w", err)
	}
	return nil
}
