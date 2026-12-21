package learning

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Reach is who a completion report covers: everyone, or the people of these
// cost centres and the members of these groups (with the groups nested
// under them already counted in).
type Reach struct {
	Everywhere  bool
	CostCentres []string
	Groups      []pgtype.UUID
}

// ReportRow is one group's standing with one tutorial (spec §29.3).
type ReportRow struct {
	GroupID    pgtype.UUID
	GroupName  string
	Members    int
	TutorialID string
	Completed  int
	InProgress int
	Overdue    int
	// Scores sums the last quiz scores of Scored members, for the average.
	Scores, Scored int
}

// Standings is each covered person's required training and progress, by
// user id: what a report counts and what access reviews show.
type Standings map[pgtype.UUID]PersonStanding

// PersonStanding is one person's progress and required training.
type PersonStanding struct {
	Progress map[string]store.TutorialProgress
	Required []Standing
	Recert   int
}

// StandingsOf works out the progress and required training of these people.
//
// shortcut: works out each person's entitlements one by one; fine for a
// report of thousands of people, batch entitlements if it shows in profiles.
func (p *Progress) StandingsOf(ctx context.Context, fields Fields, cat Catalogue, users []pgtype.UUID, now time.Time) (Standings, error) {
	q := store.New(p.pool)
	rows, err := q.TutorialProgressOfUsers(ctx, users)
	if err != nil {
		return nil, fmt.Errorf("learning: standings: %w", err)
	}
	out := make(Standings, len(users))
	for _, u := range users {
		out[u] = PersonStanding{Progress: map[string]store.TutorialProgress{}}
	}
	for _, r := range rows {
		out[r.UserID].Progress[r.TutorialID] = r
	}
	for _, u := range users {
		got, err := fields.For(ctx, u.String())
		if err != nil {
			return nil, err
		}
		f := Facts{Entitlements: map[string]json.RawMessage{}}
		for k, v := range got {
			f.Entitlements[k] = v.Value
		}
		ps := out[u]
		ps.Recert = RecertOf(f)
		if ps.Required, err = p.Training(ctx, u.String(), cat, f, ps.Progress, now); err != nil {
			return nil, err
		}
		out[u] = ps
	}
	return out, nil
}

// Report counts, by group and tutorial, who has a pass that still counts,
// who is part way through, who is overdue, and the quiz scores: rows for
// the tutorials someone in the group has started or is required to take,
// by group name then tutorial id.
func (p *Progress) Report(ctx context.Context, fields Fields, reach Reach, now time.Time) ([]ReportRow, error) {
	cat, err := p.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	members, err := store.New(p.pool).LearningReportMembers(ctx, store.LearningReportMembersParams{
		Everywhere: reach.Everywhere, Groups: reach.Groups, CostCentres: reach.CostCentres})
	if err != nil {
		return nil, fmt.Errorf("learning: report: %w", err)
	}
	var users []pgtype.UUID
	seen := map[pgtype.UUID]bool{}
	for _, m := range members {
		if !seen[m.UserID] {
			seen[m.UserID] = true
			users = append(users, m.UserID)
		}
	}
	standings, err := p.StandingsOf(ctx, fields, cat, users, now)
	if err != nil {
		return nil, err
	}
	type key struct {
		group    pgtype.UUID
		tutorial string
	}
	rows := map[key]*ReportRow{}
	size := map[pgtype.UUID]int{}
	for _, m := range members {
		size[m.GroupID]++
		ps := standings[m.UserID]
		row := func(id string) *ReportRow {
			k := key{m.GroupID, id}
			if rows[k] == nil {
				rows[k] = &ReportRow{GroupID: m.GroupID, GroupName: m.GroupName, TutorialID: id}
			}
			return rows[k]
		}
		for id, pr := range ps.Progress {
			t, ok := cat[id]
			if !ok {
				continue
			}
			r := row(id)
			switch {
			case Current(t, pr, ps.Recert, now):
				r.Completed++
			case pr.Status == "in_progress":
				r.InProgress++
			}
			if pr.Score.Valid {
				r.Scores += int(pr.Score.Int32)
				r.Scored++
			}
		}
		for _, st := range ps.Required {
			r := row(st.ID)
			if st.Status == TrainingOverdue {
				r.Overdue++
			}
		}
	}
	out := make([]ReportRow, 0, len(rows))
	for _, r := range rows {
		r.Members = size[r.GroupID]
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].GroupName != out[j].GroupName {
			return out[i].GroupName < out[j].GroupName
		}
		if out[i].GroupID != out[j].GroupID {
			return out[i].GroupID.String() < out[j].GroupID.String()
		}
		return out[i].TutorialID < out[j].TutorialID
	})
	return out, nil
}
