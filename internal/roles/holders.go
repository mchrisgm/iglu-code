package roles

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Holders lists the people who may do permission everywhere right now, in a
// Microsoft session: who gets organisation-wide notices such as alerts
// (spec §22). An eligible role counts only while activated.
func (s *Service) Holders(ctx context.Context, permission Permission) ([]string, error) {
	return s.holders(ctx, func(held Permissions) bool {
		return slices.ContainsFunc(held.Grants, func(g Grant) bool { return g.Permission == permission && g.Scope.Type == ScopeGlobal })
	})
}

// HoldersOn lists the people who may do permission to one thing right now.
func (s *Service) HoldersOn(ctx context.Context, permission Permission, on Resource) ([]string, error) {
	return s.holders(ctx, func(held Permissions) bool { return held.Authorize(permission, on).Allowed })
}

func (s *Service) holders(ctx context.Context, may func(Permissions) bool) ([]string, error) {
	admins, err := s.Admins(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range admins {
		held, err := s.Effective(ctx, a.UserID, true)
		if err != nil {
			return nil, err
		}
		if may(held) {
			out = append(out, a.UserID)
		}
	}
	return out, nil
}

// HoldersAbout lists the people who may do permission to a group right now,
// or to a person with no group given, or to the whole organisation with
// neither.
func (s *Service) HoldersAbout(ctx context.Context, permission Permission, person, group string) ([]string, error) {
	on, err := s.ResourceOf(ctx, person)
	if group != "" {
		on, err = s.GroupResource(ctx, group, "")
	}
	if err != nil {
		return nil, err
	}
	return s.HoldersOn(ctx, permission, on)
}

// HoldersOver lists the people who hold one of the named roles right now
// over a person: for the whole organisation, or for a cost centre or group
// the person is in.
func (s *Service) HoldersOver(ctx context.Context, names []string, person string) ([]string, error) {
	on, err := s.ResourceOf(ctx, person)
	if err != nil {
		return nil, err
	}
	q := store.New(s.pool)
	ids, err := q.RoleIDsByName(ctx, names)
	if err != nil {
		return nil, fmt.Errorf("roles: holders: %w", err)
	}
	rows, err := q.RoleHolders(ctx, store.RoleHoldersParams{RoleIds: ids, AnyScope: true, At: pgtype.Timestamptz{Time: s.now(), Valid: true}})
	if err != nil {
		return nil, fmt.Errorf("roles: holders: %w", err)
	}
	var out []string
	for _, r := range rows {
		var scope Scope
		_ = json.Unmarshal(r.ScopeJson, &scope) // one that does not parse covers nothing
		if id := r.ID.String(); scope.covers(on) && !slices.Contains(out, id) && s.matchesAccountRule(ctx, r.Login) {
			out = append(out, id)
		}
	}
	return out, nil
}
