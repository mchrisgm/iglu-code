package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// editable are the statuses an igloo's settings may be edited in (spec §5.4:
// a saved or running igloo, and a stopped one as well).
var editable = []string{"running", "stopped", "saved"}

// EditSettings stores an igloo's new settings, already checked against its
// owner's entitlements, with an audit record of what changed (spec §5.4,
// §12.6). It returns the changed keys that wait for a restart: those whose
// registry entry says so, on a running igloo. A stopped igloo takes them all
// at its next start, and the reconciler pushes the rest to a running one.
// billTo is the group it is billed to from now on (spec §14.2), or empty to
// leave that alone.
func (s *Service) EditSettings(ctx context.Context, id string, by audit.Event, settings map[string]json.RawMessage, billTo string) (Igloo, []string, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, nil, err
	}
	if !slices.Contains(editable, ig.Status) {
		return Igloo{}, nil, &Busy{Status: ig.Status}
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &stored); err != nil {
		return Igloo{}, nil, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	changes, restart := map[string]any{}, []string{}
	for _, d := range registry.All() {
		before, after := stored[d.Key], settings[d.Key]
		if after == nil || same(before, after) {
			continue
		}
		changes[d.Key] = map[string]json.RawMessage{"before": before, "after": after}
		if ig.Status == "running" && d.Restart == registry.RestartIgloo {
			restart = append(restart, d.Key)
		}
	}
	var group pgtype.UUID
	if billTo != "" && billTo != ig.BillingGroupID.String() {
		if err := group.Scan(billTo); err != nil {
			return Igloo{}, nil, fmt.Errorf("billing group %q: %w", billTo, err)
		}
		// Running, it holds cores in its team's pools; the next start asks
		// the new team for them.
		if ig.Status == "running" {
			return Igloo{}, nil, &Refusal{Code: "running", Message: "Stop or save the igloo before you bill it to another team."}
		}
		before, _ := json.Marshal(ig.BillingGroupID.String()) // a string always marshals
		after, _ := json.Marshal(billTo)
		changes["billing_group"] = map[string]json.RawMessage{"before": before, "after": after}
	}
	if len(changes) == 0 {
		return ig, restart, nil
	}
	var was, now sizes
	_ = json.Unmarshal(ig.SettingsJson, &was) // checked above as an object
	if raw, ok := settings["igloos.disk_gb"]; ok && json.Unmarshal(raw, &now.DiskGB) == nil && now.DiskGB < was.DiskGB {
		return Igloo{}, nil, &Refusal{Code: "disk_shrink",
			Message: fmt.Sprintf("A disk can grow but not shrink. Keep it at %d GB or more.", was.DiskGB)}
	}
	maps.Copy(stored, settings)
	for _, k := range []string{"gpu.mode", "gpu.models", "gpu.max_per_igloo"} {
		if _, changed := changes[k]; !changed {
			continue
		}
		if err := s.checkGPU(ctx, ig.TemplateID, ig.TemplateVersion, stored); err != nil {
			return Igloo{}, nil, err
		}
		break
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return Igloo{}, nil, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		// The row first, then the quotas and nodes, as an action locks them.
		if status, err := q.LockIglooStatus(ctx, ig.ID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		} else if status != ig.Status {
			return &Busy{Status: "changing"}
		}
		if err := s.roomToGrow(ctx, q, ig, group.Valid, raw); err != nil {
			return err
		}
		edited, err := q.EditIglooSettings(ctx, store.EditIglooSettingsParams{ID: ig.ID, SettingsJson: raw, Was: ig.SettingsJson})
		if errors.Is(err, pgx.ErrNoRows) {
			return &Busy{Status: "changing"} // moved or edited meanwhile
		}
		if err != nil {
			return err
		}
		ig = edited
		if group.Valid {
			if err := moveBilling(ctx, q, &ig, group); err != nil {
				return err
			}
		}
		if err := event(ctx, q, ig.ID, "settings.edited", map[string]any{"by": by.Actor.UserID, "keys": slices.Sorted(maps.Keys(changes))}); err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.settings", "igloo", ig.ID.String(), audit.Success
		by.Details = map[string]any{"owner": ig.OwnerID.String(), "status": ig.Status, "changes": changes}
		return s.audit.Record(ctx, tx, by)
	})
	if err != nil {
		return Igloo{}, nil, err
	}
	return ig, restart, nil
}

// roomToGrow refuses settings that make an igloo bigger than its team's pools
// or the cluster have room for now (spec §5.8, §12.9). A running igloo takes
// its new cores and memory at once: they count from the edit on, and its
// restart does not ask for them. A stopped one asks at its next start. One that
// moves to another team is held to that team's pools by moveBilling.
func (s *Service) roomToGrow(ctx context.Context, q *store.Queries, ig Igloo, moves bool, settings []byte) error {
	was, now := needOf(ig.SettingsJson, true), needOf(settings, true)
	n := need{diskGB: max(0, now.diskGB-was.diskGB)}
	if ig.Status == "running" {
		n.cores, n.memoryMB = max(0, now.cores-was.cores), max(0, now.memoryMB-was.memoryMB)
	}
	if n.cores+n.memoryMB+n.diskGB == 0 {
		return nil
	}
	if ig.Practice {
		if ig.Status != "running" {
			return nil
		}
		return s.admitPractice(ctx, q, ig.ID, now)
	}
	var err error
	if n.spot, err = spotOf(ctx, q, ig.ID, ig.TemplateID, ig.TemplateVersion, ig.Node); err != nil {
		return err
	}
	n.stays = true
	team := ig.BillingGroupID
	if moves {
		team = pgtype.UUID{}
	}
	w, _, err := s.admit(ctx, q, ig.ID, ig.OwnerID, team, n)
	if w == nil || err != nil {
		return err
	}
	why := w.reason
	if _, after, ok := strings.Cut(why, ": "); ok { // what it would wait for
		why = after
	}
	why = "There is no room for this size now: " + why
	if n.cores+n.memoryMB > 0 {
		why += " Stop the igloo first, and it starts at the new size once there is room."
	}
	return &Refusal{Code: "no_capacity", Message: why}
}

// moveBilling bills a stopped or saved igloo to another group, whose pooled
// quotas must have room for its disk and its sites (spec §5.8).
func moveBilling(ctx context.Context, q *store.Queries, ig *Igloo, group pgtype.UUID) error {
	n, err := q.SetIglooBillingGroup(ctx, store.SetIglooBillingGroupParams{ID: ig.ID, BillingGroupID: group})
	if err != nil {
		return err
	}
	if n == 0 {
		return &Busy{Status: "changing"}
	}
	ig.BillingGroupID = group
	return poolsHold(ctx, q, group, true)
}

// poolsHold refuses a group whose pooled disk, or hosted sites, or those of a
// group above it, the igloos billed to it are now over.
func poolsHold(ctx context.Context, q *store.Queries, group pgtype.UUID, sites bool) error {
	chain, err := q.QuotaChain(ctx, group)
	if err != nil {
		return err
	}
	for _, c := range chain {
		used, err := q.GroupQuotaUsage(ctx, c.GroupQuota.GroupID) // counts the igloo here already
		if err != nil {
			return err
		}
		for i, r := range []struct {
			limit pgtype.Int4
			used  int32
			unit  string
		}{{c.GroupQuota.TotalDiskGb, used.TotalDiskGb, "GB of disk"}, {c.GroupQuota.Sites, used.Sites, "hosted sites"}} {
			if r.limit.Valid && r.used > r.limit.Int32 && (i == 0 || sites) {
				return &Refusal{Code: "team_full", Message: fmt.Sprintf("%s has no room for this igloo: it would use %d of its %d %s.", c.GroupName, r.used, r.limit.Int32, r.unit)}
			}
		}
	}
	return nil
}

// same says whether two JSON values are equal, whatever their spacing.
func same(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}
