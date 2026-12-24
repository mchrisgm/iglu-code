package ops

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/servers"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The scopes only an emergency stop has; a stop for users or a tag leaves a
// freeze on the owners it reached.
const (
	ScopeUsers = "users"
	ScopeTag   = "tag"
)

// StopBatch is how many igloos an emergency stop works on at once (spec
// §15.1: parallel batches of 10).
const StopBatch = 10

// StopItemTimeout bounds one igloo's part, waiting for another action
// included.
const StopItemTimeout = 10 * time.Minute

// ConfirmAll is what an admin types to stop every igloo.
const ConfirmAll = "STOP ALL"

// ErrNotNetworkCut refuses to restore the network after a stop of another
// mode.
var ErrNotNetworkCut = errors.New("ops: the stop did not cut the network")

// ErrNoStop means there is no emergency stop with the id.
var ErrNoStop = errors.New("ops: no such emergency stop")

// proxmoxTag is what Proxmox accepts as a tag.
var proxmoxTag = regexp.MustCompile(`^[a-z0-9_][a-z0-9_+.-]{0,63}$`)

// StopDraft is an emergency stop as an admin asks for it (spec §15.1).
type StopDraft struct {
	Scope string
	// Targets are group, template or user ids, or the one Proxmox tag.
	Targets []string
	Mode    string
	Reason  string
}

// Check validates the draft and returns the field at fault with a sentence.
func (d *StopDraft) Check() (field, problem string) {
	d.Reason = strings.TrimSpace(d.Reason)
	d.Targets = slices.Compact(slices.Sorted(slices.Values(d.Targets)))
	switch {
	case !slices.Contains([]string{ScopeAll, ScopeGroups, ScopeTemplates, ScopeUsers, ScopeTag}, d.Scope):
		return "scope", "The scope is all, groups, templates, users or tag."
	case (d.Scope == ScopeAll) != (len(d.Targets) == 0), len(d.Targets) > 100:
		return "targets", "Choose up to 100 targets for a scoped stop, and none for all."
	case d.Scope == ScopeTag && (len(d.Targets) != 1 || !proxmoxTag.MatchString(d.Targets[0])):
		return "targets", "Give one Proxmox tag, such as iglu-gpu."
	case !slices.Contains([]string{igloos.SaveAndStop, igloos.HardStop, igloos.NetworkCut}, d.Mode):
		return "mode", "The mode is save_and_stop, hard_stop or network_cut."
	case d.Reason == "" || utf8.RuneCountInString(d.Reason) > 500 || strings.ContainsFunc(d.Reason, unicode.IsControl):
		return "reason", "Give a reason of one line, at most 500 characters."
	}
	return "", ""
}

// Stop is an emergency stop with its progress.
type Stop struct {
	ID, Scope, Mode, Reason string
	Targets                 []string
	CreatedBy               string
	CreatedAt               time.Time
	FinishedAt              *time.Time
	Done, Failed, Skipped   int
	Remaining               int
	Items                   []StopItem
}

// StopItem is one igloo's part of a stop.
type StopItem struct {
	IglooID, Name, Owner, Status, Error string
	FinishedAt                          *time.Time
}

// Confirmation is what an admin must type to make the stop: STOP ALL, the
// tag, the one target's name, or STOP <n> GROUPS (TEMPLATES, USERS) for
// several. ok is false when a target does not exist.
func (s *Service) Confirmation(ctx context.Context, d StopDraft) (phrase string, ok bool, err error) {
	switch d.Scope {
	case ScopeAll:
		return ConfirmAll, true, nil
	case ScopeTag:
		return d.Targets[0], true, nil
	}
	names, err := s.names(ctx, d.Scope, d.Targets)
	if err != nil || len(names) != len(d.Targets) {
		return "", false, err
	}
	if len(names) == 1 {
		for _, n := range names {
			return n, true, nil
		}
	}
	return fmt.Sprintf("STOP %d %s", len(names), strings.ToUpper(d.Scope)), true, nil
}

// names maps each target that exists to its name.
func (s *Service) names(ctx context.Context, scope string, targets []string) (map[string]string, error) {
	q := store.New(s.pool)
	out := map[string]string{}
	if scope == ScopeTemplates {
		rows, err := q.TemplateNames(ctx, targets)
		for _, r := range rows {
			out[r.ID] = r.Name
		}
		return out, err
	}
	ids := make([]pgtype.UUID, 0, len(targets))
	for _, t := range targets {
		var id pgtype.UUID
		if id.Scan(t) == nil {
			ids = append(ids, id)
		}
	}
	var rows []store.UserNamesRow
	var err error
	if scope == ScopeGroups {
		var groups []store.GroupNamesRow
		groups, err = q.GroupNames(ctx, ids)
		for _, g := range groups {
			rows = append(rows, store.UserNamesRow(g))
		}
	} else {
		rows, err = q.UserNames(ctx, ids)
	}
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, err
}

// inScope lists the igloos with a container that the stop reaches.
func (s *Service) inScope(ctx context.Context, d StopDraft) ([]store.StopCandidatesRow, error) {
	all, err := store.New(s.pool).StopCandidates(ctx)
	if err != nil {
		return nil, err
	}
	var tagged []int32
	if d.Scope == ScopeTag {
		if s.Tagged == nil {
			return nil, errors.New("ops: Proxmox tags cannot be read")
		}
		if tagged, err = s.Tagged(ctx, d.Targets[0]); err != nil {
			return nil, fmt.Errorf("ops: reading Proxmox tags: %w", err)
		}
	}
	groups := map[pgtype.UUID][]string{}
	var out []store.StopCandidatesRow
	for _, ig := range all {
		in := false
		switch d.Scope {
		case ScopeAll:
			in = true
		case ScopeTemplates:
			in = slices.Contains(d.Targets, ig.TemplateID) || slices.Contains(d.Targets, ig.BasedOn)
		case ScopeUsers:
			in = slices.Contains(d.Targets, ig.OwnerID.String())
		case ScopeTag:
			in = slices.Contains(tagged, ig.Vmid.Int32)
		case ScopeGroups:
			g, ok := groups[ig.OwnerID]
			if !ok {
				if g, err = s.groupsOf(ctx, ig.OwnerID); err != nil {
					return nil, err
				}
				groups[ig.OwnerID] = g
			}
			in = slices.ContainsFunc(d.Targets, func(t string) bool { return slices.Contains(g, t) })
		}
		if in {
			out = append(out, ig)
		}
	}
	return out, nil
}

// Preview counts the igloos and owners a checked stop would reach and gives
// its confirmation phrase; ok is false when a target does not exist.
func (s *Service) Preview(ctx context.Context, d StopDraft) (iglooCount, owners int, phrase string, ok bool, err error) {
	if phrase, ok, err = s.Confirmation(ctx, d); err != nil || !ok {
		return 0, 0, "", ok, err
	}
	reached, err := s.inScope(ctx, d)
	if err != nil {
		return 0, 0, "", false, err
	}
	people := map[pgtype.UUID]bool{}
	for _, ig := range reached {
		people[ig.OwnerID] = true
	}
	return len(reached), len(people), phrase, true, nil
}

// Begin records a checked emergency stop: one item per igloo in scope, the
// audit event for the stop, and a freeze over the same scope that stays on
// until it is lifted (spec §15.1). Every owner reached is told. Run does the
// work. by is the admin's event (actor, request id); a stop from the host
// tool has no actor.
func (s *Service) Begin(ctx context.Context, d StopDraft, by audit.Event) (Stop, error) {
	reached, err := s.inScope(ctx, d)
	if err != nil {
		return Stop{}, err
	}
	var owners []string
	for _, ig := range reached {
		owners = append(owners, ig.OwnerID.String())
	}
	owners = slices.Compact(slices.Sorted(slices.Values(owners)))
	stop := Stop{Scope: d.Scope, Targets: d.Targets, Mode: d.Mode, Reason: d.Reason, CreatedBy: by.Actor.UserID, Remaining: len(reached)}
	if stop.Targets == nil {
		stop.Targets = []string{}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		arg := store.InsertStopParams{Scope: d.Scope, Targets: stop.Targets, Mode: d.Mode, Reason: d.Reason, ServerID: s.server()}
		_ = arg.CreatedBy.Scan(by.Actor.UserID) // none from the host tool
		row, err := q.InsertStop(ctx, arg)
		if err != nil {
			return err
		}
		stop.ID, stop.CreatedAt = row.ID.String(), row.CreatedAt.Time
		for _, ig := range reached {
			if err := q.InsertStopItem(ctx, store.InsertStopItemParams{StopID: row.ID, IglooID: ig.ID}); err != nil {
				return err
			}
		}
		message := "Iglu is paused after an emergency stop. IT will lift it once it is safe."
		if s.Settings != nil {
			// A stop never fails for want of a message: the default stays.
			_ = s.Settings.Decode("ops.stop_freeze_message", &message)
		}
		if f := stopFreeze(d, owners, message); f != nil {
			fa := store.InsertFreezeParams{Scope: f.Scope, Targets: f.Targets, Message: f.Message, StartsAt: pgtype.Timestamptz{Time: s.Now(), Valid: true}, Reason: d.Reason, StopID: row.ID}
			fa.CreatedBy = arg.CreatedBy
			if _, err := q.InsertFreeze(ctx, fa); err != nil {
				return err
			}
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "ops.emergency_stop", "emergency_stop", stop.ID, audit.Success
		given := by.Details
		by.Details = map[string]any{"scope": d.Scope, "targets": stop.Targets, "mode": d.Mode, "reason": d.Reason, "igloos": len(reached)}
		maps.Copy(by.Details, given)
		return s.Audit.Record(ctx, tx, by)
	})
	if err != nil {
		return Stop{}, fmt.Errorf("ops: %w", err)
	}
	if s.Notices != nil && len(owners) > 0 {
		if _, err := s.Notices.Send(ctx, owners, stopNotice(d.Mode)); err != nil {
			slog.Error("owners were not told of an emergency stop", "event", "ops.emergency_stop_notice_failed", "stop_id", stop.ID, "error", err.Error())
		}
	}
	return stop, nil
}

// stopFreeze is the freeze a stop leaves on: the stop's own scope, or the
// owners it reached for a stop by users or tag; nil when a tag reached none.
func stopFreeze(d StopDraft, owners []string, message string) *Freeze {
	f := &Freeze{Scope: d.Scope, Targets: d.Targets, Message: message}
	if d.Scope == ScopeTag {
		if len(owners) == 0 {
			return nil
		}
		f.Scope, f.Targets = ScopeUsers, owners
	}
	if f.Targets == nil {
		f.Targets = []string{}
	}
	return f
}

func stopNotice(mode string) notify.Notice {
	n := notify.Notice{Kind: notify.IglooEmergencyStop, Severity: "warning", Link: "/igloos"}
	switch mode {
	case igloos.SaveAndStop:
		n.Title, n.Body = "IT is stopping your igloos", "An emergency stop is saving and stopping your running igloos. Your work is kept in a save point. You can start them again once IT lifts the pause."
	case igloos.HardStop:
		n.Title, n.Body = "IT has stopped your igloos", "An emergency stop is shutting your running igloos down at once, without a save point. You can start them again once IT lifts the pause."
	default:
		n.Title, n.Body = "IT has cut your igloos off the network", "An emergency stop has cut your igloos off the network. They keep running, but cannot reach anything until IT restores them."
	}
	return n
}

// Run works through a stop's pending igloos, StopBatch at a time, records
// each outcome as it comes and marks the stop finished. Each igloo's own
// audit record names the stop, as a child of its event. It returns once
// every igloo is done, failed or skipped.
func (s *Service) Run(ctx context.Context, id string, by audit.Event) error {
	var sid pgtype.UUID
	if sid.Scan(id) != nil {
		return ErrNoStop
	}
	q := store.New(s.pool)
	rows, err := q.Stops(ctx, sid)
	if err != nil {
		return fmt.Errorf("ops: %w", err)
	}
	if len(rows) == 0 {
		return ErrNoStop
	}
	mode := rows[0].Mode
	pending, err := q.PendingStopItems(ctx, sid)
	if err != nil {
		return fmt.Errorf("ops: %w", err)
	}
	child := by
	child.Details = map[string]any{"stop_id": id, "reason": rows[0].Reason}
	maps.Copy(child.Details, by.Details)
	var wg sync.WaitGroup
	slots := make(chan struct{}, StopBatch)
	for _, ig := range pending {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			ictx, cancel := context.WithTimeout(ctx, StopItemTimeout)
			defer cancel()
			did, err := s.Halt(ictx, ig.String(), mode, child)
			arg := store.FinishStopItemParams{StopID: sid, IglooID: ig, Status: "done"}
			switch {
			case err != nil:
				arg.Status, arg.Error = "failed", err.Error()
				slog.Error("an igloo was not stopped", "event", "ops.emergency_stop_failed", "stop_id", id, "igloo_id", ig.String(), "error", err.Error())
			case !did:
				arg.Status = "skipped"
			}
			if err := q.FinishStopItem(context.WithoutCancel(ctx), arg); err != nil {
				slog.Error("an emergency stop's progress was not recorded", "event", "ops.emergency_stop_record_failed", "stop_id", id, "error", err.Error())
			}
		})
	}
	wg.Wait()
	if err := q.FinishStop(context.WithoutCancel(ctx), sid); err != nil {
		return fmt.Errorf("ops: %w", err)
	}
	return nil
}

// StillCut is an igloo that a restore leaves cut, because another "stop" or a
// "quarantine" holds it.
type StillCut struct{ IglooID, Name, Why string }

// RestoreNetwork ends the cut of every igloo a network_cut stop reached that
// nothing else holds; the reconciler puts each running one's baseline firewall
// back. It returns how many that were and which stay cut. by is the admin's
// event, recorded as ops.emergency_stop_restore with the reason.
func (s *Service) RestoreNetwork(ctx context.Context, id, reason string, by audit.Event) (int, []StillCut, error) {
	stop, err := s.StopByID(ctx, id)
	if err != nil {
		return 0, nil, err
	}
	if stop.Mode != igloos.NetworkCut {
		return 0, nil, ErrNotNetworkCut
	}
	var sid pgtype.UUID
	_ = sid.Scan(id) // StopByID read it
	restored, held, still := 0, []string{}, []StillCut{}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := errors.Join(q.LockCuttingStops(ctx), q.LetGoOfNetwork(ctx, sid)); err != nil {
			return err
		}
		rows, err := q.RestoreStopNetwork(ctx, sid)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Restored {
				restored++
				continue
			}
			x := StillCut{IglooID: r.ID.String(), Name: r.Name, Why: "stop"}
			if r.Quarantined {
				x.Why = "quarantine"
			}
			held, still = append(held, x.IglooID), append(still, x)
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "ops.emergency_stop_restore", "emergency_stop", id, audit.Success
		by.Details = map[string]any{"reason": reason, "restored": restored, "still_cut": held}
		return s.Audit.Record(ctx, tx, by)
	})
	if err != nil {
		return 0, nil, fmt.Errorf("ops: %w", err)
	}
	return restored, still, nil
}

// StalledAfter is how long a stop may go without an igloo ending before
// another server takes it over although its own still runs, or when nobody
// knows whose it is; longer than StopItemTimeout.
const StalledAfter = 15 * time.Minute

// TakeOver runs the unfinished stops whose server is gone (spec §15.1,
// §15.3), so none is left half done, and those nothing has moved on for idle.
// A server that starts also takes those that name no server: the restart may
// have cut them short, and two may work one stop (D-325).
func (s *Service) TakeOver(ctx context.Context, idle time.Duration, starting bool) {
	q := store.New(s.pool)
	failed := func(id string, err error) {
		slog.Error("an unfinished emergency stop was not taken over", "event", "ops.emergency_stop_resume_failed", "stop_id", id, "error", err.Error())
	}
	rows, err := q.StalledStops(ctx, store.StalledStopsParams{IdleSeconds: idle.Seconds(), LeaseSeconds: servers.Lease.Seconds(), Starting: starting})
	if err != nil {
		failed("", err)
		return
	}
	for _, r := range rows {
		if n, err := q.TakeStop(ctx, store.TakeStopParams{ID: r.ID, ServerID: s.server(), Was: r.ServerID}); err != nil {
			failed(r.ID.String(), err)
		} else if n > 0 {
			if err := s.Run(ctx, r.ID.String(), audit.Event{}); err != nil {
				failed(r.ID.String(), err)
			}
		}
	}
}

// server is ServerID for the database, NULL when it is not set.
func (s *Service) server() (id pgtype.UUID) {
	_ = id.Scan(s.ServerID)
	return id
}

// Watch looks at once and every ten seconds, until ctx ends, for stops to
// take over. It is not a monitored worker: one pass lasts as long as the stop
// it takes over.
func (s *Service) Watch(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for starting := true; ; starting = false {
		s.TakeOver(ctx, StalledAfter, starting)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Stops lists the newest emergency stops with their counts, without items.
func (s *Service) Stops(ctx context.Context) ([]Stop, error) {
	return s.stops(ctx, pgtype.UUID{})
}

// StopByID returns one stop with its items, pending ones last.
func (s *Service) StopByID(ctx context.Context, id string) (Stop, error) {
	var sid pgtype.UUID
	if sid.Scan(id) != nil {
		return Stop{}, ErrNoStop
	}
	list, err := s.stops(ctx, sid)
	if err != nil {
		return Stop{}, err
	}
	if len(list) == 0 {
		return Stop{}, ErrNoStop
	}
	items, err := store.New(s.pool).StopItems(ctx, sid)
	if err != nil {
		return Stop{}, fmt.Errorf("ops: %w", err)
	}
	stop := list[0]
	stop.Items = make([]StopItem, len(items))
	for i, it := range items {
		stop.Items[i] = StopItem{IglooID: it.IglooID.String(), Name: it.Name, Owner: it.OwnerID.String(), Status: it.Status, Error: it.Error, FinishedAt: timeOf(it.FinishedAt)}
	}
	return stop, nil
}

func (s *Service) stops(ctx context.Context, id pgtype.UUID) ([]Stop, error) {
	rows, err := store.New(s.pool).Stops(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("ops: %w", err)
	}
	out := make([]Stop, len(rows))
	for i, r := range rows {
		out[i] = Stop{ID: r.ID.String(), Scope: r.Scope, Targets: r.Targets, Mode: r.Mode, Reason: r.Reason, CreatedAt: r.CreatedAt.Time, FinishedAt: timeOf(r.FinishedAt),
			Done: int(r.Done), Failed: int(r.Failed), Skipped: int(r.Skipped), Remaining: int(r.Pending)}
		if r.CreatedBy.Valid {
			out[i].CreatedBy = r.CreatedBy.String()
		}
	}
	return out, nil
}

func timeOf(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}
