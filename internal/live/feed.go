package live

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// feedActions are the audited actions the events feed shows (spec §19.5):
// new igloos, approvals, change requests, kill switches, quarantine, sites
// and alerts. The value names the audit detail that completes the sentence, empty
// for none. An igloo's or a site's change of state is seen in the samples.
var feedActions = map[string]string{
	"igloo.create":               "",
	"igloo.quarantine":           "",
	"igloo.release":              "",
	"igloo.legal_hold":           "on",
	"access_request.decide":      "status",
	"data_request.decide":        "status",
	"download.approve":           "status",
	"download.reject":            "status",
	"duplicate.approve":          "status",
	"duplicate.reject":           "status",
	"export.approve":             "status",
	"export.reject":              "status",
	"change_request.propose":     "operation",
	"change_request.approve":     "operation",
	"change_request.reject":      "operation",
	"change_request.withdraw":    "operation",
	"change_request.emergency":   "operation",
	"change_request.review":      "operation",
	"ops.freeze":                 "scope",
	"ops.freeze_lift":            "",
	"ops.emergency_stop":         "scope",
	"ops.emergency_stop_restore": "",
	"site.create":                "",
	"site.revoke":                "",
	"site.expire":                "",
	"alert.raise":                "severity",
}

// Feed reads the events feed's actions after an audit event, for the people
// reach covers, and where to read on from; asked with -1 it gives only where
// to start. Who did it is left to the audit log, which has its own
// permission.
func (s *Sampler) Feed(ctx context.Context, reach Reach, after int64) ([]Event, int64, error) {
	if s.src.Feed == nil {
		return nil, after, nil
	}
	return s.src.Feed(ctx, reach, after)
}

// feedOf is Feed over the audit log.
func feedOf(q *store.Queries) func(context.Context, Reach, int64) ([]Event, int64, error) {
	actions := slices.Sorted(maps.Keys(feedActions))
	return func(ctx context.Context, reach Reach, after int64) ([]Event, int64, error) {
		upto, err := q.LatestAuditID(ctx)
		if err != nil || after < 0 || upto <= after {
			return nil, max(after, upto), err
		}
		groups, err := uuids(reach.Groups)
		if err != nil {
			return nil, after, err
		}
		barred, err := uuids(slices.Collect(maps.Keys(reach.Barred)))
		if err != nil {
			return nil, after, err
		}
		p := store.LiveFeedParams{After: after, Upto: upto, Actions: actions, Everywhere: reach.Everywhere,
			CostCentres: reach.CostCentres, Groups: groups, Barred: barred}
		if v := reach.Alerts; v != nil {
			for _, ids := range []struct {
				from []string
				into *[]pgtype.UUID
			}{{v.Groups, &p.AlertGroups}, {v.Barred, &p.AlertBarred}, {v.Opened, &p.AlertOpened}} {
				if *ids.into, err = uuids(ids.from); err != nil {
					return nil, after, err
				}
			}
			if err := p.Viewer.Scan(v.ID); err != nil {
				return nil, after, fmt.Errorf("live: viewer: %w", err)
			}
			p.AlertsEverywhere, p.AlertCostCentres = v.Everywhere, append([]string{}, v.CostCentres...)
		}
		rows, err := q.LiveFeed(ctx, p)
		if err != nil {
			return nil, after, fmt.Errorf("live: feed: %w", err)
		}
		out := make([]Event, 0, len(rows))
		for _, r := range rows {
			var details map[string]any
			_ = json.Unmarshal(r.DetailsJson, &details) // the audit log only stores objects
			if _, again := details["retried"]; again {  // a quarantine carrying on, not a new one
				continue
			}
			e := Event{At: r.Ts.Time, Name: r.Name, Kind: "action", Action: r.Action, Target: r.TargetType, ID: r.TargetID}
			if key := feedActions[r.Action]; key != "" && details[key] != nil {
				e.Detail = fmt.Sprint(details[key])
			}
			out = append(out, e)
		}
		return out, upto, nil
	}
}

func uuids(ids []string) ([]pgtype.UUID, error) {
	out := make([]pgtype.UUID, len(ids))
	for i, id := range ids {
		if err := out[i].Scan(id); err != nil {
			return nil, fmt.Errorf("live: %q: %w", id, err)
		}
	}
	return out, nil
}
