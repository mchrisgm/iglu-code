package learning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	groupsvc "github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Reminders tells people when required training is due again, and them and
// their groups' owners when it is overdue (spec §29.3). Each notice goes out
// once per due date, however many instances run the pass.
type Reminders struct {
	Progress *Progress
	Fields   Fields
	Groups   *groupsvc.Service
	Notify   interface {
		SendOnce(ctx context.Context, key string, users []string, n notify.Notice) (bool, error)
	}
	Now func() time.Time
}

// Once runs the pass over everyone who can sign in.
//
// shortcut: works out every person's entitlements each pass; fine for
// thousands of people at an hourly pass, select only members of groups
// with required training if it shows in profiles.
func (r *Reminders) Once(ctx context.Context) error {
	cat, err := r.Progress.Catalogue(ctx)
	if err != nil {
		return err
	}
	users, err := store.New(r.Progress.pool).ActiveUserIDs(ctx)
	if err != nil {
		return fmt.Errorf("learning: reminders: %w", err)
	}
	all, err := r.Groups.List(ctx)
	if err != nil {
		return fmt.Errorf("learning: reminders: %w", err)
	}
	owners := map[string][]string{}
	for _, g := range all {
		for _, o := range g.Owners {
			owners[g.ID] = append(owners[g.ID], o.ID)
		}
	}
	now := r.Now()
	var errs []error
	for _, u := range users {
		errs = append(errs, r.person(ctx, cat, u.String(), owners, now))
	}
	return errors.Join(errs...)
}

func (r *Reminders) person(ctx context.Context, cat Catalogue, user string, owners map[string][]string, now time.Time) error {
	fields, err := r.Fields.For(ctx, user)
	if err != nil {
		return err
	}
	f := Facts{Entitlements: map[string]json.RawMessage{}}
	for k, v := range fields {
		f.Entitlements[k] = v.Value
	}
	if len(RequiredOf(f)) == 0 {
		return nil
	}
	progress, err := r.Progress.Of(ctx, user)
	if err != nil {
		return err
	}
	standing, err := r.Progress.Training(ctx, user, cat, f, progress, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, s := range standing {
		title := cat[s.ID].Title
		key := fmt.Sprintf("training:%s:%s:%s", user, s.ID, s.DueAt.UTC().Format(time.DateOnly))
		switch {
		case s.Status == TrainingOverdue:
			to := []string{user}
			mine, err := r.Groups.Of(ctx, user)
			if err != nil {
				return err
			}
			for _, g := range mine {
				for _, o := range owners[g.ID] {
					if !slices.Contains(to, o) {
						to = append(to, o)
					}
				}
			}
			_, err = r.Notify.SendOnce(ctx, key+":overdue", to, notify.Notice{Kind: notify.TrainingOverdue, Severity: "warning", Link: "/learn",
				Title: "Required training is overdue: " + title,
				Body:  fmt.Sprintf("%s was due on %s. It does not stop existing work, but features that need it stay locked until it is passed.", title, s.DueAt.UTC().Format("2 January 2006"))})
			errs = append(errs, err)
		case s.Status == TrainingDue && !s.PassedAt.IsZero():
			_, err = r.Notify.SendOnce(ctx, key+":due", []string{user}, notify.Notice{Kind: notify.TrainingDue, Severity: "info", Link: "/learn",
				Title: "Time to retake " + title,
				Body:  fmt.Sprintf("Your pass of %s has lapsed, after a new version or the retake period. Take it again by %s.", title, s.DueAt.UTC().Format("2 January 2006"))})
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
