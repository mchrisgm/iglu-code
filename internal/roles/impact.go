package roles

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Impact is what saving a change to a role would do (spec §4.1, the role
// editor's impact preview).
type Impact struct {
	// People is how many active people hold the role now, directly, through
	// an Entra group or through a role that inherits from it.
	People int
	// Gained and Lost are the permissions the role would start and stop
	// giving, sorted.
	Gained, Lost []Permission
}

// Impact works out what giving the custom role id these permissions and
// parents would do, and stores nothing.
func (s *Service) Impact(ctx context.Context, id string, permissions []Permission, parents []string) (Impact, error) {
	tx, set, key, err := s.custom(ctx, id)
	if err != nil {
		return Impact{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }() // nothing is stored
	at := key.String()

	// The role, and every role that inherits from it, reaches people.
	var reach []pgtype.UUID
	for roleKey := range set {
		if roleKey == at || slices.Contains(set.ancestors(roleKey), at) {
			var roleID pgtype.UUID
			if err := roleID.Scan(roleKey); err != nil {
				return Impact{}, fmt.Errorf("roles: impact: %w", err)
			}
			reach = append(reach, roleID)
		}
	}
	rows, err := store.New(tx).RoleHolders(ctx, store.RoleHoldersParams{RoleIds: reach, AnyScope: true, At: pgtype.Timestamptz{Time: s.now(), Valid: true}})
	if err != nil {
		return Impact{}, fmt.Errorf("roles: impact: %w", err)
	}
	people := map[pgtype.UUID]bool{}
	for _, r := range rows {
		if s.matchesAccountRule(ctx, r.Login) {
			people[r.ID] = true
		}
	}

	before := set.Effective(at)
	now := set[at]
	if _, _, err := set.put(at, Draft{Name: now.Name, Description: now.Description, Permissions: permissions, Parents: parents}); err != nil {
		return Impact{}, err
	}
	after := set.Effective(at)
	out := Impact{People: len(people)}
	for p := range after {
		if _, had := before[p]; !had {
			out.Gained = append(out.Gained, p)
		}
	}
	for p := range before {
		if _, has := after[p]; !has {
			out.Lost = append(out.Lost, p)
		}
	}
	slices.Sort(out.Gained)
	slices.Sort(out.Lost)
	return out, nil
}
