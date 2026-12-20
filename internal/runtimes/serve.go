package runtimes

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Artifact is the path in the store folder dir of the artifact with this
// SHA-256, when igloos may install it (published and not blocked), or ""
// when they may not or there is none.
func (s *Service) Artifact(ctx context.Context, dir, sha256 string) (string, error) {
	if dir == "" || !sumPattern.MatchString(sha256) {
		return "", nil
	}
	ref, err := store.New(s.pool).ServableRuntime(ctx, sha256)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("runtimes: artifact %s: %w", sha256, err)
	}
	// Refs are written by the import as the bare SHA-256; anything else is
	// not served rather than joined into a path.
	if !sumPattern.MatchString(ref) {
		return "", nil
	}
	return filepath.Join(dir, ref), nil
}
