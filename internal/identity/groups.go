package identity

import (
	"context"
	"maps"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// setGroups replaces an account's stored external groups with the list its
// provider has just given. The list is the whole truth: a group not in it
// is one the account no longer holds. The same list as before writes nothing,
// since every write makes all servers check again what is open.
//
// The groups of an OIDC account come from where identity.oidc_groups_source
// says: while that is SCIM, internal/scim writes them and nobody else.
func setGroups(ctx context.Context, q *store.Queries, provider Provider, subject string, groups []ExternalGroup) error {
	if provider == OIDC {
		source, err := q.OIDCGroupsSource(ctx)
		if err != nil || source == "scim" {
			return err
		}
	}
	names := map[string]string{}
	for _, g := range groups {
		if _, seen := names[g.ID]; g.ID != "" && !seen {
			names[g.ID] = g.Name
		}
	}
	rows, err := q.ExternalGroupsOf(ctx, store.ExternalGroupsOfParams{Provider: string(provider), Subject: subject})
	if err != nil {
		return err
	}
	stored := make(map[string]string, len(rows))
	for _, r := range rows {
		stored[r.GroupID] = r.Name
	}
	if maps.Equal(stored, names) {
		return nil
	}
	if err := q.DeleteExternalGroups(ctx, store.DeleteExternalGroupsParams{Provider: string(provider), Subject: subject}); err != nil {
		return err
	}
	add := store.AddExternalGroupsParams{Provider: string(provider), Subject: subject, Ids: make([]string, 0, len(names)), Names: make([]string, 0, len(names))}
	for id, name := range names {
		add.Ids, add.Names = append(add.Ids, id), append(add.Names, name)
	}
	return q.AddExternalGroups(ctx, add)
}
