package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// hardStop reads whether a person's policies stop them at a used-up budget
// (budget.hard_budget_stop, spec §14.4).
func hardStop(ents *entitlements.Service) func(ctx context.Context, user string) (bool, error) {
	return func(ctx context.Context, user string) (bool, error) {
		held, err := ents.For(ctx, user)
		if err != nil {
			return false, err
		}
		stops := false
		if f, ok := held["budget.hard_budget_stop"]; ok {
			if err := json.Unmarshal(f.Value, &stops); err != nil {
				return false, fmt.Errorf("budget.hard_budget_stop: %w", err)
			}
		}
		return stops, nil
	}
}

// budgetManagers lists who decides about a group's budget.
func budgetManagers(access *roles.Service) func(ctx context.Context, group, costCentre string) ([]string, error) {
	return func(ctx context.Context, group, costCentre string) ([]string, error) {
		on, err := access.GroupResource(ctx, group, costCentre)
		if err != nil {
			return nil, err
		}
		return access.HoldersOn(ctx, "budgets.manage", on)
	}
}
