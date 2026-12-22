package learning

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// ChecklistStep is one getting-started step (spec §29.1): the audit action
// that shows it done and, for an optional step, who is entitled to it.
type ChecklistStep struct {
	ID       string
	Action   string
	Requires string
}

// Checklist is the getting-started checklist in order. A sample is run by
// making a project from one of the guided sample starters.
var Checklist = []ChecklistStep{
	{ID: "create", Action: "igloo.create"},
	{ID: "open", Action: "igloo.open"},
	{ID: "sample", Action: "project.sample", Requires: "learning.samples && projects.enabled && projects.create_repos"},
	{ID: "finish", Action: "igloo.finish"},
	{ID: "site", Action: "site.create", Requires: "hosting.enabled"},
	{ID: "data", Action: "data.attach", Requires: "size(data_access) > 0"},
}

// StepState is a checklist step for one person: done, and since when.
type StepState struct {
	ID     string
	Done   bool
	DoneAt time.Time
}

// Onboarding is a person's onboarding state with their checklist.
type Onboarding struct {
	store.OnboardingProgress
	Steps []StepState
}

// Onboarding reads a person's onboarding, making it on first read with
// "What's new" seen up to latest, and records checklist steps their own
// actions show done since the last read.
func (p *Progress) Onboarding(ctx context.Context, userID string, f Facts, latest string) (Onboarding, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return Onboarding{}, fmt.Errorf("learning: onboarding: %w", err)
	}
	q := store.New(p.pool)
	row, err := q.OnboardingOf(ctx, store.OnboardingOfParams{UserID: id, Latest: latest})
	if err != nil {
		return Onboarding{}, fmt.Errorf("learning: onboarding: %w", err)
	}
	done := map[string]string{}          // step id -> RFC 3339 time
	_ = json.Unmarshal(row.Steps, &done) // written below; the column is a JSON object
	actions, err := q.OnboardingDoneSteps(ctx, id)
	if err != nil {
		return Onboarding{}, fmt.Errorf("learning: onboarding: %w", err)
	}
	seen := map[string]bool{}
	for _, a := range actions {
		seen[a] = true
	}
	now := time.Now().UTC().Format(time.RFC3339)
	fresh := map[string]string{}
	for _, s := range Checklist {
		if _, ok := done[s.ID]; !ok && seen[s.Action] {
			fresh[s.ID] = now
		}
	}
	if len(fresh) > 0 {
		raw, err := json.Marshal(fresh)
		if err != nil {
			return Onboarding{}, err
		}
		if row, err = q.MarkOnboardingSteps(ctx, store.MarkOnboardingStepsParams{UserID: id, Steps: raw}); err != nil {
			return Onboarding{}, fmt.Errorf("learning: onboarding: %w", err)
		}
		for k, v := range fresh {
			done[k] = v
		}
	}
	out := Onboarding{OnboardingProgress: row}
	for _, s := range Checklist {
		if !Holds(s.Requires, f) {
			continue
		}
		st := StepState{ID: s.ID}
		if at, ok := done[s.ID]; ok {
			st.Done = true
			st.DoneAt, _ = time.Parse(time.RFC3339, at)
		}
		out.Steps = append(out.Steps, st)
	}
	return out, nil
}

// SaveOnboarding records a person's answer to the welcome, the checklist's
// dismissal or the "What's new" they have seen.
func (p *Progress) SaveOnboarding(ctx context.Context, params store.SaveOnboardingParams) (store.OnboardingProgress, error) {
	row, err := store.New(p.pool).SaveOnboarding(ctx, params)
	if err != nil {
		return row, fmt.Errorf("learning: save onboarding: %w", err)
	}
	return row, nil
}

// SetPersona records the person's answer to the welcome's persona question
// (spec §4.2, §29.1).
func (p *Progress) SetPersona(ctx context.Context, user pgtype.UUID, persona string) error {
	if err := store.New(p.pool).SetPersona(ctx, store.SetPersonaParams{UserID: user, Persona: pgtype.Text{String: persona, Valid: true}}); err != nil {
		return fmt.Errorf("learning: persona: %w", err)
	}
	return nil
}
