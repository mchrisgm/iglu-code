package identity

import (
	"context"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// setGroups replaces an account's stored external groups with the list its
// provider has just given. The list is the whole truth: a group not in it
// is one the account no longer holds.
func setGroups(ctx context.Context, q *store.Queries, provider Provider, subject string, groups []ExternalGroup) error {
	if err := q.DeleteExternalGroups(ctx, store.DeleteExternalGroupsParams{Provider: string(provider), Subject: subject}); err != nil {
		return err
	}
	ids, names := make([]string, 0, len(groups)), make([]string, 0, len(groups))
	seen := map[string]bool{}
	for _, g := range groups {
		if g.ID == "" || seen[g.ID] {
			continue
		}
		seen[g.ID] = true
		ids, names = append(ids, g.ID), append(names, g.Name)
	}
	if len(ids) == 0 {
		return nil
	}
	return q.AddExternalGroups(ctx, store.AddExternalGroupsParams{Provider: string(provider), Subject: subject, Ids: ids, Names: names})
}
