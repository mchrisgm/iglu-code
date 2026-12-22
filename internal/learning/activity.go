package learning

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Activity is one of a person's own actions, as the tutorial event it
// completes (spec §29.3): it reaches the browser over the live connection.
type Activity struct {
	Event      string `json:"event"`
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
}

// activityEvents maps audited actions to the server events steps wait for.
// Starting an igloo is also resuming it when it was saved; the audit entry
// does not say which, so a start counts as both.
var activityEvents = map[string][]string{
	"igloo.create":               {"igloo.created"},
	"igloo.start":                {"igloo.started", "igloo.resumed"},
	"igloo.finish":               {"igloo.saved"},
	"igloo.open":                 {"igloo.opened"},
	"access_request.create":      {"access_request.submitted"},
	"data_request.create":        {"access_request.submitted"},
	"access_request.decide":      {"access_request.decided"},
	"data_request.decide":        {"access_request.decided"},
	"download.request":           {"download.requested"},
	"download.approve":           {"download.decided"},
	"download.reject":            {"download.decided"},
	"site.create":                {"site.named"}, // naming a site is making one (§24.4)
	"project.create":             {"project.created"},
	"data.attach":                {"data_source.attached"},
	"access_review.decide":       {"review.decided"},
	"change_request.approve":     {"change.decided"},
	"change_request.reject":      {"change.decided"},
	"group.create":               {"group.created"},
	"group.members.add":          {"group.members_added"},
	"policy.attach":              {"policy.attached"},
	"policy.group_value.set":     {"setting.group_value_set"},
	"settings.change":            {"setting.changed"},
	"data_source.create":         {"data_source.created"},
	"data_source.test":           {"data_source.tested"},
	"package_registry.create":    {"package_registry.created"},
	"package_registry.test":      {"package_registry.tested"},
	"config.export":              {"config.exported"},
	"config.import_validate":     {"config.checked"},
	"barrier.create":             {"barrier.created"},
	"barrier.crossing_approve":   {"barrier.crossing_decided"},
	"barrier.crossing_reject":    {"barrier.crossing_decided"},
	"privacy.export":             {"person.exported"},
	"igloo.ask_to_finish":        {"team.asked_to_finish"},
	"ops.emergency_stop":         {"emergency_stop.started"},
	"ops.emergency_stop_restore": {"emergency_stop.released"},
	"job.create":                 {"job.scheduled"}, // only with a schedule: see ActivityOf
	"job.change":                 {"job.scheduled"},
	// A step done inside the workspace, reported by the igloo's agent;
	// target_id is walkthrough/step.
	"tutorial.workspace_step": {"tutorial.workspace_step"},
}

// LatestActivity is where a new live connection starts: only actions after
// it are sent.
func (p *Progress) LatestActivity(ctx context.Context) (int64, error) {
	return store.New(p.pool).LatestAuditID(ctx)
}

// ActivitySince is a person's tutorial events after audit id after, and the
// id to ask after next.
func (p *Progress) ActivitySince(ctx context.Context, userID string, after int64) ([]Activity, int64, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return nil, after, fmt.Errorf("learning: activity: %w", err)
	}
	rows, err := store.New(p.pool).ActivityOf(ctx, store.ActivityOfParams{Actor: id, After: after, Actions: slices.Sorted(maps.Keys(activityEvents))})
	if err != nil {
		return nil, after, fmt.Errorf("learning: activity: %w", err)
	}
	var out []Activity
	for _, r := range rows {
		for _, e := range activityEvents[r.Action] {
			out = append(out, Activity{Event: e, TargetType: r.TargetType, TargetID: r.TargetID})
		}
		after = r.ID
	}
	return out, after, nil
}
