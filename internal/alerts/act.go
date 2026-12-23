package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// actFor is how long one server has to carry out an alert's actions before
// another may: stopping an igloo waits for its work to end.
const actFor = 15 * time.Minute

// ErrLater is what Stop answers while an igloo is between two states: what it
// becomes is not known yet, so the stop is tried again actAgain later.
var ErrLater = errors.New("the igloo is between two states")

const actAgain = 15 * time.Second

// Act carries out what alerts ask. What fails says so on the alert and is
// not tried again before the rule fires a cooldown later: an igloo that is
// gone, or that Proxmox cannot reach, is for a person to look at.
func (s *Service) Act(ctx context.Context) error {
	q := store.New(s.pool)
	var problems []error
	for ctx.Err() == nil {
		// One at a time, so that each has all of actFor.
		now := s.Now().UTC()
		a, err := q.ClaimAlertToAct(ctx, store.ClaimAlertToActParams{Now: at(now), Until: at(now.Add(actFor))})
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return errors.Join(append(problems, fmt.Errorf("alerts: actions: %w", err))...)
		}
		problems = append(problems, s.carryOut(ctx, q, a))
	}
	return errors.Join(problems...)
}

func (s *Service) carryOut(ctx context.Context, q *store.Queries, a store.Alert) error {
	var actions []Action
	if err := json.Unmarshal(a.ActionsJson, &actions); err != nil {
		return fmt.Errorf("alerts: actions of %s: %w", a.ID, err)
	}
	var again pgtype.Timestamptz
	for _, was := range actions {
		if was.Status != "pending" {
			continue
		}
		// Someone may have closed the alert since the one before it.
		if still, err := q.ActionPending(ctx, store.ActionPendingParams{ID: a.ID, Action: was.Action}); err != nil {
			return fmt.Errorf("alerts: actions of %s: %w", a.ID, err)
		} else if !still {
			continue
		}
		err := s.do(ctx, a, was.Action)
		if ctx.Err() != nil {
			return ctx.Err() // Iglu is stopping; what was not done stays to do
		}
		if errors.Is(err, ErrLater) {
			again = at(s.Now().UTC().Add(actAgain))
			continue
		}
		now := s.Now().UTC()
		next, outcome := Action{Action: was.Action, Status: "done", At: &now}, audit.Success
		if err != nil {
			next.Status, next.Note, outcome = "failed", err.Error(), audit.Failure
		}
		if err := s.Audit.Write(ctx, audit.Event{Action: "alert.action", TargetType: "alert", TargetID: a.ID.String(), Outcome: outcome,
			Details: map[string]any{"rule": a.RuleID, "action": was.Action}}); err != nil {
			return err
		}
		// Called off while it ran, it has happened all the same.
		if err := move(ctx, q, a.ID, next, "pending", "cancelled"); err != nil {
			return err
		}
	}
	if err := q.EndActing(ctx, store.EndActingParams{ID: a.ID, Until: again}); err != nil {
		return fmt.Errorf("alerts: actions of %s: %w", a.ID, err)
	}
	return nil
}

func (s *Service) do(ctx context.Context, a store.Alert, action string) error {
	why := "The anomaly rule " + a.RuleName + " fired."
	switch action {
	case ActNotifyOwner:
		return s.tellOwner(ctx, a)
	case ActFreezeUser:
		return s.FreezeUser(ctx, a.UserID.String(), why)
	}
	if s.Stop == nil || s.Quarantine == nil {
		return errors.New("Iglu has no cluster to stop igloos on") //nolint:staticcheck // ST1005: people read it
	}
	switch action {
	case ActStop:
		return s.Stop(ctx, a.IglooID.String(), why)
	case ActQuarantine:
		return s.Quarantine(ctx, a.IglooID.String(), why)
	}
	return fmt.Errorf("alerts: no action %q", action)
}
