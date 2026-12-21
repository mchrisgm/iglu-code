package pending

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// FirstDay is what a person sees when they first sign in (spec §4.2,
// §29.1), without their entitlements, which the caller adds.
type FirstDay struct {
	// Persona is empty when the welcome flow will ask. PersonaFrom says
	// where it comes from: "invitation", "user" or a group's name.
	Persona, PersonaFrom string
	Welcome              []Welcome
	WelcomeNote          string
	TourMandatory        bool
	// GroupIDs are the groups the day is built from.
	GroupIDs  []string
	Tutorials []Step
}

// Welcome is one group's welcome message.
type Welcome struct{ GroupID, GroupName, Message string }

// Step is one tutorial on the first-day path, with whether it is included
// and why.
type Step struct {
	ID       string
	Included bool
	Reason   string
}

// FirstDayOf previews an invitation's first day: its persona or its
// groups' default, and the welcome its groups give.
func (s *Service) FirstDayOf(ctx context.Context, id string) (FirstDay, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return FirstDay{}, err
	}
	groups := make([]string, len(p.Groups))
	for i, m := range p.Groups {
		groups[i] = m.GroupID
	}
	from := ""
	if p.Persona != "" {
		from = "invitation"
	}
	return s.firstDay(ctx, p.Persona, from, p.WelcomeNote, groups)
}

// FirstDayOfUser is the same for someone in Iglu: their own persona, or
// their groups' default, and the note on the invitation they claimed.
func (s *Service) FirstDayOfUser(ctx context.Context, userID string) (FirstDay, error) {
	var uid pgtype.UUID
	if uid.Scan(userID) != nil {
		return FirstDay{}, ErrNotFound
	}
	row, err := store.New(s.pool).UserFirstDay(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return FirstDay{}, ErrNotFound
	}
	if err != nil {
		return FirstDay{}, fmt.Errorf("pending: first day: %w", err)
	}
	groups := make([]string, len(row.GroupIds))
	for i, g := range row.GroupIds {
		groups[i] = g.String()
	}
	from := ""
	if row.Persona != "" {
		from = "user"
	}
	return s.firstDay(ctx, row.Persona, from, row.WelcomeNote, groups)
}

func (s *Service) firstDay(ctx context.Context, persona, from, note string, groups []string) (FirstDay, error) {
	ids := make([]pgtype.UUID, len(groups))
	for i, g := range groups {
		_ = ids[i].Scan(g) // stored ids
	}
	rows, err := store.New(s.pool).GroupOnboardingOf(ctx, ids)
	if err != nil {
		return FirstDay{}, fmt.Errorf("pending: first day: %w", err)
	}
	day := FirstDay{Persona: persona, PersonaFrom: from, WelcomeNote: note, GroupIDs: groups, Welcome: []Welcome{}, Tutorials: []Step{}}
	pinned := map[string]bool{}
	for _, g := range rows {
		if day.Persona == "" && g.DefaultPersona != "" {
			day.Persona, day.PersonaFrom = g.DefaultPersona, g.Name
		}
		if g.WelcomeMessage != "" {
			day.Welcome = append(day.Welcome, Welcome{GroupID: g.ID.String(), GroupName: g.Name, Message: g.WelcomeMessage})
		}
		day.TourMandatory = day.TourMandatory || g.TourMandatory
		// shortcut: the path is the groups' pinned tutorials alone, until the
		// learning centre orders required training and entitled tutorials
		// around them (issue #307).
		for _, t := range g.OnboardingTutorials {
			if !pinned[t] {
				pinned[t] = true
				day.Tutorials = append(day.Tutorials, Step{ID: t, Included: true, Reason: "Pinned by " + g.Name})
			}
		}
	}
	return day, nil
}
