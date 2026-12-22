package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// actFor is how long one server has to carry out an alert's actions before
// another may: stopping an igloo waits for its work to end.
const actFor = 15 * time.Minute

// Act carries out what alerts ask. What fails says so on the alert and is
// not tried again before the rule fires a cooldown later: an igloo that is
// gone, or that Proxmox cannot reach, is for a person to look at.
func (s *Service) Act(ctx context.Context) error {
	q := store.New(s.pool)
	now := s.Now().UTC()
	rows, err := q.ClaimAlertsToAct(ctx, store.ClaimAlertsToActParams{Now: at(now), Until: at(now.Add(actFor))})
	if err != nil {
		return fmt.Errorf("alerts: actions: %w", err)
	}
	var problems []error
	for _, a := range rows {
		problems = append(problems, s.carryOut(ctx, q, a))
	}
	return errors.Join(problems...)
}

func (s *Service) carryOut(ctx context.Context, q *store.Queries, a store.Alert) error {
	var actions []Action
	if err := json.Unmarshal(a.ActionsJson, &actions); err != nil {
		return fmt.Errorf("alerts: actions of %s: %w", a.ID, err)
	}
	for _, was := range actions {
		if was.Status != "pending" {
			continue
		}
		err := s.do(ctx, a, was.Action)
		if ctx.Err() != nil {
			return ctx.Err() // Iglu is stopping; what was not done stays to do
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
		if err := move(ctx, q, a.ID, was, next); err != nil {
			return err
		}
	}
	if err := q.EndActing(ctx, a.ID); err != nil {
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
