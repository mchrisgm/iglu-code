package roles

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// AdminCount says how many active people hold the admin role, and how many
// should: MIN_ADMINS, and never fewer than two, the number below which the
// admin area warns (spec §4.1).
func (s *Service) AdminCount(ctx context.Context) (have, need int, err error) {
	admins, err := s.admins(ctx, store.New(s.pool), pgtype.UUID{})
	if err != nil {
		return 0, 0, fmt.Errorf("roles: count admins: %w", err)
	}
	return len(admins), max(2, s.minAdmins()), nil
}
