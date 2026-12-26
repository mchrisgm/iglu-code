package hosting

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// SharedSite is another person's site that the viewer may open.
type SharedSite struct {
	Site
	Owner string
}

// Shared lists the sites others host that user may open now (spec §29
// "Shared with me"), each one held to MayView.
// shortcut: a few queries a candidate; batch them if firm-wide sites reach the hundreds.
func (s *Service) Shared(ctx context.Context, user string) ([]SharedSite, error) {
	rows, err := s.candidates(ctx, user)
	if err != nil {
		return nil, err
	}
	out := []SharedSite{}
	for _, r := range rows {
		may, err := s.MayView(ctx, r.Site, user)
		if err != nil {
			return nil, err
		}
		if may {
			out = append(out, SharedSite{Site: s.view(ctx, r.Site, r.Site.Exposure), Owner: r.OwnerName})
		}
	}
	return out, nil
}

// SharedIDs are the ids of others' sites whose audience reaches user, before
// their igloo's limits and barriers: check each with MayView before showing it.
func (s *Service) SharedIDs(ctx context.Context, user string) ([]string, error) {
	rows, err := s.candidates(ctx, user)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Site.ID.String())
	}
	return out, nil
}

// MayViewID is MayView of a site by its id.
func (s *Service) MayViewID(ctx context.Context, id, user string) (bool, error) {
	var key pgtype.UUID
	if err := key.Scan(id); err != nil {
		return false, nil //nolint:nilerr // not an id, so no site
	}
	site, err := store.New(s.pool).SiteByID(ctx, key)
	if err != nil {
		return false, fmt.Errorf("hosting: may view: %w", err)
	}
	return s.MayView(ctx, site, user)
}

func (s *Service) candidates(ctx context.Context, user string) ([]store.SharedSiteCandidatesRow, error) {
	var viewer pgtype.UUID
	if err := viewer.Scan(user); err != nil {
		return nil, fmt.Errorf("hosting: shared sites: user id: %w", err)
	}
	held, err := s.Groups(ctx, user)
	if err != nil {
		return nil, err
	}
	groups := make([]string, 0, len(held))
	for _, g := range held {
		groups = append(groups, g.ID)
	}
	rows, err := store.New(s.pool).SharedSiteCandidates(ctx, store.SharedSiteCandidatesParams{Viewer: viewer, ViewerID: user, Groups: groups})
	if err != nil {
		return nil, fmt.Errorf("hosting: shared sites: %w", err)
	}
	return rows, nil
}
