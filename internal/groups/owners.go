package groups

import (
	"context"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// OwnedBy says which groups a person owns, and which they may see for it:
// the groups they own and every group below those (spec §5.1: "Owners of a
// parent group can view child groups, but can edit them only if they also
// own them").
func (s *Service) OwnedBy(ctx context.Context, user string) (owned, visible map[string]bool, err error) {
	all, err := load(ctx, store.New(s.pool))
	if err != nil {
		return nil, nil, err
	}
	owned, visible = map[string]bool{}, map[string]bool{}
	var see func(id string)
	see = func(id string) {
		if visible[id] {
			return
		}
		visible[id] = true
		for _, child := range all[id].Children {
			see(child.ID)
		}
	}
	for id, g := range all {
		if slices.ContainsFunc(g.Owners, func(o Ref) bool { return o.ID == user }) {
			owned[id] = true
			see(id)
		}
	}
	return owned, visible, nil
}
