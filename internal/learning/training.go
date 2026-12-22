package learning

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The states of a required tutorial for a person (spec §29.3).
const (
	TrainingPassed  = "passed"
	TrainingDue     = "due"
	TrainingOverdue = "overdue"
)

const day = 24 * time.Hour

// Standing is where a person is with one required tutorial.
type Standing struct {
	ID     string
	Status string
	// DueAt is when it is due; for a pass, when it was.
	DueAt time.Time
	// PassedAt is the last pass, if any; RetakeAt when it lapses, if it does.
	PassedAt, RetakeAt time.Time
}

// RecertOf is learning.recert_days from a person's entitlements; 0 never.
func RecertOf(f Facts) int {
	var n int
	_ = json.Unmarshal(f.Entitlements["learning.recert_days"], &n)
	return n
}

// Current is whether p is a pass that still counts: of the tutorial's
// current version, and within recertDays of being passed (spec §29.3).
func Current(t Tutorial, p store.TutorialProgress, recertDays int, now time.Time) bool {
	if !p.PassedAt.Valid || int(p.PassedVersion.Int32) < t.Version {
		return false
	}
	return recertDays <= 0 || now.Before(p.PassedAt.Time.Add(time.Duration(recertDays)*day))
}

// Passed lists the tutorials whose pass still counts, for the gates that
// require them (spec §8.3 require_tutorials).
func Passed(cat Catalogue, progress map[string]store.TutorialProgress, recertDays int, now time.Time) []string {
	var out []string
	for id, p := range progress {
		if t, ok := cat[id]; ok && Current(t, p, recertDays, now) {
			out = append(out, id)
		}
	}
	return out
}

// Fields gives a person's merged policy fields.
type Fields interface {
	For(ctx context.Context, userID string) (map[string]entitlements.Field, error)
}

// PassedNow gives the tutorials whose pass counts for a person now, with
// their own learning.recert_days, for the data checks.
func (p *Progress) PassedNow(fields Fields) func(ctx context.Context, userID string) ([]string, error) {
	return func(ctx context.Context, userID string) ([]string, error) {
		cat, err := p.Catalogue(ctx)
		if err != nil {
			return nil, err
		}
		got, err := fields.For(ctx, userID)
		if err != nil {
			return nil, err
		}
		var recert int
		_ = json.Unmarshal(got["learning.recert_days"].Value, &recert)
		progress, err := p.Of(ctx, userID)
		if err != nil {
			return nil, err
		}
		return Passed(cat, progress, recert, time.Now()), nil
	}
}

// Training is a person's standing with each tutorial their policies
// require, in the order the policies list them. A required tutorial is due
// due_days after their first sign-in; a pass that lapses is due again
// due_days after Iglu first sees it lapse, a date kept until they pass again.
func (p *Progress) Training(ctx context.Context, userID string, cat Catalogue, f Facts, progress map[string]store.TutorialProgress, now time.Time) ([]Standing, error) {
	required := RequiredOf(f)
	if len(required) == 0 {
		return []Standing{}, nil
	}
	var user pgtype.UUID
	if err := user.Scan(userID); err != nil {
		return nil, fmt.Errorf("learning: training: %w", err)
	}
	q := store.New(p.pool)
	since, err := q.TrainingBasis(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("learning: training: %w", err)
	}
	recert := RecertOf(f)
	out := make([]Standing, 0, len(required))
	for _, r := range required {
		t, ok := cat[r.ID]
		if !ok {
			continue // a policy naming a tutorial that is gone requires nothing
		}
		grace := time.Duration(r.DueDays) * day
		pr := progress[r.ID]
		s := Standing{ID: r.ID, DueAt: since.Time.Add(grace)}
		if pr.PassedAt.Valid {
			s.PassedAt = pr.PassedAt.Time
			if recert > 0 {
				s.RetakeAt = pr.PassedAt.Time.Add(time.Duration(recert) * day)
			}
		}
		switch {
		case Current(t, pr, recert, now):
			s.Status, s.DueAt = TrainingPassed, pr.PassedAt.Time
			if err := q.DropTrainingDue(ctx, store.DropTrainingDueParams{UserID: user, TutorialID: r.ID}); err != nil {
				return nil, fmt.Errorf("learning: training: %w", err)
			}
		case pr.PassedAt.Valid:
			due, err := q.PutTrainingDue(ctx, store.PutTrainingDueParams{UserID: user, TutorialID: r.ID, DueAt: pgtype.Timestamptz{Time: now.Add(grace), Valid: true}})
			if err != nil {
				return nil, fmt.Errorf("learning: training: %w", err)
			}
			s.DueAt = due.Time
		}
		if s.Status == "" {
			s.Status = TrainingDue
			if now.After(s.DueAt) {
				s.Status = TrainingOverdue
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// Required is the tutorials a person's policies require, in that order, and
// whether their pass counts now, for the editors' Learn panel (spec §12.20).
func (p *Progress) Required(ctx context.Context, userID string, fields Fields) ([]agentapi.EditorTutorial, error) {
	got, err := fields.For(ctx, userID)
	if err != nil {
		return nil, err
	}
	f := Facts{Entitlements: map[string]json.RawMessage{}}
	for k, v := range got {
		f.Entitlements[k] = v.Value
	}
	out := []agentapi.EditorTutorial{}
	required := RequiredOf(f)
	if len(required) == 0 {
		return out, nil
	}
	cat, err := p.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	progress, err := p.Of(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, r := range required {
		if t, ok := cat[r.ID]; ok {
			out = append(out, agentapi.EditorTutorial{ID: t.ID, Title: Fill(t.Title, f), Required: true, Done: Current(t, progress[t.ID], RecertOf(f), time.Now())})
		}
	}
	return out, nil
}
