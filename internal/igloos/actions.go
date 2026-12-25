package igloos

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ShutdownGrace is how long a stopping igloo may shut down on its own
// before Proxmox stops it (spec §12.6).
const ShutdownGrace = 30 * time.Second

// ErrNotFound means there is no igloo with the id.
var ErrNotFound = errors.New("no such igloo")

// Busy refuses an action because of the igloo's status: another action is
// running, or the igloo is in no state for this one.
type Busy struct{ Status string }

func (b *Busy) Error() string { return "the igloo is " + b.Status }

// Igloo is an igloo's record.
type Igloo = store.Igloo

// Get returns one igloo.
func (s *Service) Get(ctx context.Context, id string) (Igloo, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return Igloo{}, ErrNotFound
	}
	ig, err := store.New(store.Route(s.pool)).IglooByID(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Igloo{}, ErrNotFound
	}
	return ig, err
}

// Of lists a person's igloos, newest first.
func (s *Service) Of(ctx context.Context, owner string) ([]Igloo, error) {
	var uid pgtype.UUID
	if err := uid.Scan(owner); err != nil {
		return nil, err
	}
	return store.New(store.Route(s.pool)).IgloosOf(ctx, uid)
}

// Restart shuts a running igloo down and starts it again, which applies
// settings that wait for a restart (the "Restart now" of spec §12.5).
//
// One that asks for another GPU than it has, or for none any more, is stopped
// and then started as any other: it waits for its card if none is free.
func (s *Service) Restart(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	now, err := s.Get(ctx, id)
	if err != nil {
		return now, err
	}
	ask, err := s.gpuAllowed(ctx, now.OwnerID, now.SettingsJson)
	if err != nil {
		return Igloo{}, err
	}
	a := &action{name: "restart", from: []string{"running"}, to: "stopping", detail: "Restarting"}
	if ask != heldGPU(now.GpuJson) {
		a.done, a.next = "stopped", s.startNext(id, by)
	}
	a.work = func(ctx context.Context, ig Igloo, _ string) error {
		// Its container may be down already, such as after a failed start
		// on the node Proxmox HA moved it to.
		if up, err := s.containerRuns(ctx, ig); err != nil {
			return err
		} else if up {
			if err := s.stopWork(ctx, ig); err != nil {
				return err
			}
		}
		if a.next != nil {
			return nil
		}
		return s.startWork(ctx, ig)
	}
	return s.act(ctx, id, by, a)
}

// startNext starts an igloo anew after an action, or queues it.
func (s *Service) startNext(id string, by audit.Event) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := s.Start(ctx, id, by)
		return err
	}
}

// action is one thing done to an existing igloo: it moves the igloo from
// one of the statuses it starts from to a transitional one at once, does its
// work in the background and then moves it on.
type action struct {
	name, to, detail string
	from             []string
	// done is the status after the work; empty goes back to where it was.
	done string
	// already are the statuses in which the action has nothing to do.
	already []string
	// check, if set, may refuse the action before anything changes.
	check func(ctx context.Context, ig Igloo) error
	// still, if set, may refuse it once the igloo's row is locked, for what
	// changed since check. It must not take long.
	still func(ctx context.Context, q *store.Queries, ig Igloo) error
	// chosen, if set, is the node that check picked, with its GPUs, instead of
	// one that admission picks.
	chosen *placement
	// details join the audit record.
	details map[string]any
	// work is done in the background; nil leaves the igloo to the
	// provisioner, which builds it again from its archive.
	work func(ctx context.Context, ig Igloo, was string) error
	// next, if set, follows once the igloo is in done. It must not take long.
	next func(ctx context.Context) error
	// limit is how long the work may take, instead of StuckAfter.
	limit time.Duration
	// unattended: nobody asked for it, so a failure is told to the admins.
	unattended bool
	// quiet: who asked waits on ended and tells, so a failure that did the
	// igloo no damage is not told to its owner.
	quiet bool
	// ended, if set, receives the work's outcome once the igloo has moved
	// on; started says whether act began the work at all.
	ended   chan error
	started bool
}

// harmless is a failure that did the igloo no damage: it is left in status,
// not in error, so its owner can go on using it.
type harmless struct {
	status string
	error
}

// intact marks err, if there is one, as harmless.
func intact(status string, err error) error {
	if err == nil {
		return nil
	}
	return harmless{status, err}
}

// Start starts a stopped or saved igloo's container and waits for its agent (spec
// §12.6), or has an archived one restored (§12.8). by says who asked, for the
// audit record.
func (s *Service) Start(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	if ig, err := s.Get(ctx, id); err != nil {
		return ig, err
	} else if ig.Status == "archived" {
		return s.act(ctx, id, by, s.restoring())
	}
	return s.act(ctx, id, by, &action{
		name: "start", from: []string{"stopped", "saved"}, to: "starting", detail: "Starting", done: "running",
		already: []string{"starting", "running"}, check: s.startable,
		work: func(ctx context.Context, ig Igloo, _ string) error { return s.startWork(ctx, ig) },
	})
}

// Stop flushes a running igloo's disks and shuts its container down, forced
// after ShutdownGrace (spec §12.6). On an igloo in error it is the Retry of
// spec §12.2: whatever still runs is shut down and the igloo can start again.
func (s *Service) Stop(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	return s.act(ctx, id, by, &action{
		name: "stop", from: []string{"running", "error"}, to: "stopping", detail: "Shutting down", done: "stopped",
		already: []string{"stopping", "stopped"}, check: s.retryable,
		work: func(ctx context.Context, ig Igloo, was string) error {
			if was == "error" {
				return s.stopIfRunning(ctx, ig)
			}
			return s.stopWork(ctx, ig)
		},
	})
}

// retryable refuses to bring back an igloo in error that must not start: one
// under review, or one whose build never reached the base save point and so
// may have no firewall yet.
func (s *Service) retryable(ctx context.Context, ig Igloo) error {
	if ig.Status != "error" {
		return nil
	}
	if string(ig.QuarantineJson) != "{}" {
		return &Refusal{"kept", "This igloo is under review by IT."}
	}
	points, err := s.SavePoints(ctx, ig)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(points, func(p SavePoint) bool { return p.Name == BaseSnapshot }) {
		return nil
	}
	if backups, err := s.Backups(ctx, ig); err != nil {
		return err
	} else if len(backups) > 0 { // a restore replaced its disk and did not end well
		return &Refusal{"needs_backup", "This igloo's disk is not complete, so it cannot start. Restore one of its backups."}
	}
	return &Refusal{"never_built", "This igloo never finished building, so it can only be deleted."}
}

func (s *Service) startWork(ctx context.Context, ig Igloo) error { return s.start(ctx, ig, false) }

// start brings an igloo up. One that is up runs already, as a rollback to a
// save point that holds its programs starts it.
func (s *Service) start(ctx context.Context, ig Igloo, up bool) error {
	if err := s.noteWork(ctx, ig.ID, WorkUnknown); err != nil {
		return err
	}
	size, err := readSizes(ig.SettingsJson)
	if err != nil {
		return err
	}
	have, err := s.pve.Config(ctx, ig.Node, int(ig.Vmid.Int32))
	if err != nil {
		return err
	}
	// Blocked versions past their grace period switch at this start, after
	// a save point of the stopped disk (spec §12.22).
	due, err := s.dueBlocked(ctx, ig)
	if err != nil {
		return err
	}
	// Its programs can only go on in the machine they ran in.
	same := len(due) == 0 && len(sizeConfig(size, have)) == 0 && !tooSmall(size, have) && !hasGPU(ig) && !passesGPU(have)
	switch {
	case up && !same:
		if err := s.shutDown(ctx, ig); err != nil {
			return err
		}
		up = false
	case !up && same:
		up = s.resumePrograms(ctx, ig)
	}
	if !up {
		if err := s.resize(ctx, ig, size, have); err != nil {
			return err
		}
		if len(due) > 0 {
			if err := s.saveBeforeSwitch(ctx, ig, due); err != nil {
				return err
			}
		}
		if err := s.prepareDrives(ctx, ig.ID, ig.OwnerID, ig.TemplateID, ig.SettingsJson, ig.Node, int(ig.Vmid.Int32)); err != nil {
			return err
		}
		if err := s.setGPUs(ctx, ig.Node, int(ig.Vmid.Int32), ig.ID, have); err != nil {
			return s.release(ctx, ig.ID, err)
		}
		if err := s.task(ctx, func() (string, error) { return s.pve.Start(ctx, ig.Node, int(ig.Vmid.Int32)) }); err != nil {
			return s.release(ctx, ig.ID, fmt.Errorf("the igloo did not start: %w", err))
		}
	}
	s.Drives.Started(ctx, ig.Node, int(ig.Vmid.Int32), ig.ID.String())
	agent, err := s.renewAgent(ctx, ig)
	if err != nil {
		return err
	}
	if ig.WorkspaceKind == KindWindowsVM {
		if err := s.setDesktop(ctx, ig.ID, agent); err != nil {
			return err
		}
	}
	if len(due) > 0 {
		if err := s.switchBlocked(ctx, ig, agent, due); err != nil {
			return err
		}
	}
	s.rereadPins(ctx, ig, agent)
	// Entitlements may have changed while it was stopped (spec §12.8, Resume);
	// the reconciler brings the firewall and anything else back in line.
	now, err := s.Get(ctx, ig.ID.String())
	if err != nil {
		return err
	}
	if err := s.applyConfig(ctx, ig.ID, now.OwnerID, ig.WorkspaceKind, agent, now.SettingsJson); err != nil {
		return err
	}
	if err := s.applyApps(ctx, ig.ID, agent, now.SettingsJson, true, agentapi.Status{}); err != nil {
		return err
	}
	if ig.WorkspaceKind != KindWindowsVM { // which serves none
		if err := s.applySites(ctx, ig.ID, agent); err != nil {
			return err
		}
	}
	// Resume always fetches again, so a secret rotated in the vault takes
	// effect without anyone acting (spec §12.10).
	return s.applySecrets(ctx, ig.ID, now.OwnerID, agent, now.SettingsJson)
}

// resize gives the stopped igloo, which has have on Proxmox, the cores, memory
// and docker its settings ask for. A start is the safe restart at which
// smaller resources take effect (spec §12.5).
func (s *Service) resize(ctx context.Context, ig Igloo, size sizes, have map[string]string) error {
	if err := s.setSize(ctx, ig.Node, int(ig.Vmid.Int32), size, have, sizeConfig(size, have)); err != nil {
		return fmt.Errorf("the igloo's size was not changed: %w", err)
	}
	if tooSmall(size, have) {
		if err := s.task(ctx, func() (string, error) {
			return s.pve.Resize(ctx, ig.Node, int(ig.Vmid.Int32), proxmox.SystemDisk(proxmox.IsVM(have)), strconv.Itoa(size.DiskGB)+"G")
		}); err != nil {
			return fmt.Errorf("the disk did not grow: %w", err)
		}
	}
	return nil
}

// tooSmall says whether the disk has yet to grow to its size, as after an edit
// (spec §5.4). A disk never shrinks.
func tooSmall(size sizes, have map[string]string) bool {
	mb, ok := diskMB(have[proxmox.SystemDisk(proxmox.IsVM(have))])
	return ok && mb < int64(size.DiskGB)*1024
}

// diskMB reads the size from a Proxmox disk entry such as
// "local-zfs:subvol-101-disk-0,size=10G" (pct.conf, qm.conf), in MB.
func diskMB(entry string) (int64, bool) {
	for part := range strings.SplitSeq(entry, ",") {
		v, ok := strings.CutPrefix(part, "size=")
		if !ok || v == "" {
			continue
		}
		unit := map[byte]int64{'K': -1, 'M': 1, 'G': 1024, 'T': 1024 * 1024}[v[len(v)-1]]
		n, err := strconv.ParseInt(v[:len(v)-1], 10, 64)
		switch {
		case err != nil || unit == 0:
			return 0, false
		case unit < 0:
			return n / 1024, true
		}
		return n * unit, true
	}
	return 0, false
}

// stopWork saves the editor settings of an igloo that is up and stops it. A
// pull request igloo's unpushed work is noted, as nobody can ask after this.
func (s *Service) stopWork(ctx context.Context, ig Igloo) error {
	s.saveSettings(ctx, ig)
	if err := s.noteWork(ctx, ig.ID, s.workIn(ctx, ig)); err != nil {
		return err
	}
	return s.shutDown(ctx, ig)
}

// shutDown stops an igloo whose owner is not finishing their work in it: an
// emergency, a quarantine or a copy.
func (s *Service) shutDown(ctx context.Context, ig Igloo) error {
	s.flush(ctx, ig) // the shutdown syncs the disks too
	if err := s.task(ctx, func() (string, error) {
		return s.pve.Shutdown(ctx, ig.Node, int(ig.Vmid.Int32), ShutdownGrace)
	}); err != nil {
		return fmt.Errorf("the igloo did not stop: %w", err)
	}
	s.releaseDrives(ctx, ig)
	return nil
}

// task starts a Proxmox task and waits for it to end.
func (s *Service) task(ctx context.Context, start func() (string, error)) error {
	upid, err := start()
	if err != nil || upid == "" { // no task: Proxmox had it done already
		return err
	}
	return s.pve.Wait(ctx, upid)
}

// act moves the igloo into the action's transitional status, with an event
// and an audit record in the same transaction, and starts the work. An igloo
// already where the action leads is returned as it is.
func (s *Service) act(ctx context.Context, id string, by audit.Event, a *action) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	if slices.Contains(a.already, ig.Status) {
		return ig, nil
	}
	was := ig.Status
	if !slices.Contains(a.from, was) {
		return Igloo{}, &Busy{Status: was}
	}
	if a.check != nil {
		if err := a.check(ctx, ig); err != nil {
			return Igloo{}, err
		}
	}
	// Starting or resuming takes from the team's pools and the cluster, and
	// so does a restore that starts an igloo that was not running.
	restores := a.to == "queued" // from its archive: a build in all but name
	starts := restores || a.done == "running" || a.done == "starting" && was != "running"
	// A failed node's recovery brings back what was running; it is not a new
	// start. Practice igloos never count (§29.3).
	most := int64(-1)
	var gpu gpuAsk
	if starts {
		if gpu, err = s.gpuAllowed(ctx, ig.OwnerID, ig.SettingsJson); err != nil {
			return Igloo{}, err
		}
	}
	if starts && a.name != "recover" && !ig.Practice {
		// Read before the transaction: they take their own connections.
		if err := s.withinBudget(ctx, ig.OwnerID, ig.BillingGroupID); err != nil {
			return Igloo{}, err
		}
		if most, err = s.runningLimit(ctx, ig.OwnerID.String()); err != nil {
			return Igloo{}, err
		}
	}
	waited := false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		// The row first, then admission's quota and node locks: a second call
		// waits here rather than counting this igloo and queueing it.
		now, err := q.LockIglooStatus(ctx, ig.ID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && now != was {
			return &Busy{Status: was}
		} else if err != nil {
			return err
		}
		if a.still != nil {
			if err := a.still(ctx, q, ig); err != nil {
				return err
			}
		}
		if starts {
			if most >= 0 {
				if err := ownerRoom(ctx, q, ig, most); err != nil {
					return err
				}
			}
			size := needOf(ig.SettingsJson, restores)
			size.practice, size.gpu = ig.Practice, gpu
			if size.spot, err = spotOf(ctx, q, ig.ID, ig.TemplateID, ig.TemplateVersion, ig.Node); err != nil {
				return err
			}
			if restores {
				size.current, size.archive, size.holder = "", archiveOn(ig.ArchiveRef), ig.ArchiveNode.String
			}
			wt, at, err := s.admit(ctx, q, ig.ID, ig.OwnerID, ig.BillingGroupID, size)
			if err != nil {
				return err
			}
			if wt != nil {
				if a.done == "starting" { // a restore is refused: the queue only starts and resumes
					return &Refusal{Code: "no_capacity", Message: wt.reason}
				}
				savePoint, _ := a.details["save_point"].(string)
				action := map[bool]string{true: "start", false: "resume"}[a.name == "start"]
				var fresh bool
				if ig, fresh, err = s.enqueue(ctx, q, ig.ID, action, savePoint, wt); err != nil || !fresh {
					waited = err == nil
					return err
				}
				waited = true
				by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.wait", "igloo", ig.ID.String(), audit.Success
				by.Details = map[string]any{"owner": ig.OwnerID.String(), "action": action, "reason": wt.reason}
				return s.audit.Record(ctx, tx, by)
			}
			if err := q.ClearIglooWait(ctx, ig.ID); err != nil {
				return err
			}
			if a.chosen == nil {
				if err := s.placed(ctx, q, ig.ID, at, restores); err != nil {
					return err
				}
				if !restores && at.node != "" && at.node != ig.Node && ig.Vmid.Valid {
					a.work, a.limit = s.movingFirst(at.node, a.work), longTask+time.Hour
				}
			}
		}
		if a.chosen != nil {
			if err := s.placed(ctx, q, ig.ID, *a.chosen, false); err != nil {
				return err
			}
		}
		moved, err := q.BeginIglooAction(ctx, store.BeginIglooActionParams{ID: ig.ID, Status: a.to, Detail: a.detail, ExpectedStatus: was})
		if errors.Is(err, pgx.ErrNoRows) {
			return &Busy{Status: ig.Status}
		}
		if err != nil {
			return err
		}
		ig = moved
		if err := event(ctx, q, ig.ID, "action."+a.name, map[string]any{"by": by.Actor.UserID}); err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo."+a.name, "igloo", ig.ID.String(), audit.Success
		given := by.Details
		by.Details = map[string]any{"owner": ig.OwnerID.String(), "from": was}
		maps.Copy(by.Details, given)
		maps.Copy(by.Details, a.details)
		return s.audit.Record(ctx, tx, by)
	})
	var busy *Busy
	if errors.As(err, &busy) {
		// Another request moved it first: report where it is now.
		if now, getErr := s.Get(ctx, id); getErr == nil {
			if slices.Contains(a.already, now.Status) {
				return now, nil
			}
			busy.Status = now.Status
		}
	}
	if err != nil {
		return Igloo{}, err
	}
	if waited {
		return ig, nil
	}
	if a.work == nil {
		if s.Queued != nil {
			s.Queued()
		}
		return ig, nil
	}
	s.actions.Add(1)
	a.started = true
	go s.finish(context.WithoutCancel(ctx), ig, was, a)
	return ig, nil
}

// runningLimit is an owner's igloos.max_running_igloos, or -1 with no limit.
func (s *Service) runningLimit(ctx context.Context, owner string) (int64, error) {
	if s.Entitlements == nil {
		return -1, nil
	}
	ents, err := s.Entitlements.For(ctx, owner)
	if err != nil {
		return 0, err
	}
	limit, ok := ents["igloos.max_running_igloos"]
	if !ok {
		return -1, nil
	}
	var most int64
	if err := json.Unmarshal(limit.Value, &most); err != nil {
		return 0, fmt.Errorf("igloos.max_running_igloos: %w", err)
	}
	return most, nil
}

// ownerRoom refuses to start an igloo when its owner already runs most. It
// holds the owner's lock for the rest of q's transaction, so two starts at
// once cannot both take the last place (spec §12.9). A request already
// waiting was counted when it joined the queue.
func ownerRoom(ctx context.Context, q *store.Queries, ig Igloo, most int64) error {
	if err := q.LockOwnerIgloos(ctx, ig.OwnerID.String()); err != nil {
		return err
	}
	if now, err := q.IglooByID(ctx, ig.ID); err != nil || now.WaitAction.Valid {
		return err
	}
	count, err := q.CountIgloosOf(ctx, ig.OwnerID)
	if err != nil {
		return err
	}
	if count.Running >= most {
		return &Refusal{Code: "running_limit", Message: "The owner has as many running igloos as they may. Stop one first."}
	}
	return nil
}

// finish does an action's work and moves the igloo on. A harmless failure
// leaves the igloo usable; any other puts it in error, or leaves it archived.
// It outlives the request (ctx is detached from it); a crash part way leaves
// the igloo in its transitional status for recovery (StuckAfter) to find.
func (s *Service) finish(ctx context.Context, ig Igloo, was string, a *action) {
	defer s.actions.Done()
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(a.limit, StuckAfter))
	defer cancel()
	began := time.Now()
	err := a.work(ctx, ig, was)
	// The outcome is recorded even when the work used up its time.
	ctx, recorded := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer recorded()
	q := store.New(s.pool)
	done := a.done
	if done == "" {
		done = was
	}
	if a.ended != nil {
		defer func() { a.ended <- err }()
	}
	if err == nil {
		var n int64
		n, err = q.MoveIglooStatus(ctx, store.MoveIglooStatusParams{ID: ig.ID, Status: done, ExpectedStatus: a.to})
		if err == nil && n > 0 {
			err = event(ctx, q, ig.ID, "action.done", map[string]any{"action": a.name, "ms": time.Since(began).Milliseconds()})
		}
		if err == nil {
			if a.next != nil && n > 0 {
				if err := a.next(ctx); err != nil {
					slog.Warn("what follows an igloo action failed", "event", "igloo.next_failed", "igloo_id", ig.ID.String(), "action", a.name, "error", err.Error())
					s.unharmed(ctx, ig.ID, done, "It did not start again: "+err.Error())
				}
			}
			return
		}
	}
	reason := err.Error()
	slog.Error("an igloo action failed", "event", "igloo.action_failed", "igloo_id", ig.ID.String(), "action", a.name, "error", reason)
	var h harmless
	var now string // the status it ends in, empty when it moved on by itself
	var dbErr error
	if errors.As(err, &h) {
		var n int64
		if n, dbErr = q.MoveIglooStatus(ctx, store.MoveIglooStatusParams{ID: ig.ID, Status: h.status, ExpectedStatus: a.to}); n > 0 {
			now = h.status
		}
	} else {
		now, dbErr = markError(ctx, q, ig.ID, reason, a.to)
	}
	if dbErr == nil && now != "" {
		dbErr = event(ctx, q, ig.ID, "action.failed", map[string]any{"action": a.name, "error": reason})
		switch {
		case a.unattended:
			s.archiveFailed(ctx, ig, reason)
		case !a.quiet || now == "error":
			s.failed(ctx, ig.ID, now, reason)
		}
	}
	if dbErr != nil {
		slog.Error("the failed action was not recorded; recovery will catch it", "event", "igloo.action_record_failed", "igloo_id", ig.ID.String(), "error", dbErr.Error())
	}
}

// markError puts an igloo in error, or back where it is unharmed (see
// MarkIglooError), and says which: empty when its status had moved on.
func markError(ctx context.Context, q *store.Queries, id pgtype.UUID, reason, was string) (string, error) {
	now, err := q.MarkIglooError(ctx, store.MarkIglooErrorParams{ID: id, Error: reason, ExpectedStatus: was})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return now, err
}

func event(ctx context.Context, q *store.Queries, id pgtype.UUID, kind string, data map[string]any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return q.InsertIglooEvent(ctx, store.InsertIglooEventParams{IglooID: id, Kind: kind, DataJson: raw})
}

// ErrKeyReused refuses an Idempotency-Key first used for another action.
var ErrKeyReused = errors.New("the Idempotency-Key was used for another request")

// ErrKeyInFlight refuses an Idempotency-Key whose first request is running.
var ErrKeyInFlight = errors.New("the first request with this Idempotency-Key is still running")

// Once runs do at most once per person and key for 24 hours (spec §12.1):
// a repeat of the same operation on the same target gets the first answer
// back. Only answers that did something (2xx) are kept: a refusal changed
// nothing, so a retry (say, now confirmed) runs again.
func (s *Service) Once(ctx context.Context, user, key, operation, target string, do func() (int, []byte, error)) (int, []byte, error) {
	var uid pgtype.UUID
	if err := uid.Scan(user); err != nil {
		return 0, nil, err
	}
	q := store.New(s.pool)
	if err := q.PurgeIdempotencyKeys(ctx, uid); err != nil {
		return 0, nil, err
	}
	n, err := q.ClaimIdempotencyKey(ctx, store.ClaimIdempotencyKeyParams{UserID: uid, Key: key, Operation: operation, Target: target})
	if err != nil {
		return 0, nil, err
	}
	if n == 0 {
		first, err := q.IdempotencyKey(ctx, store.IdempotencyKeyParams{UserID: uid, Key: key})
		switch {
		case err != nil:
			return 0, nil, err
		case first.Operation != operation || first.Target != target:
			return 0, nil, ErrKeyReused
		case first.Status == 0:
			return 0, nil, ErrKeyInFlight
		}
		return int(first.Status), first.Body, nil
	}
	status, body, err := do()
	var code int32
	if status >= 100 && status <= 599 {
		code = int32(status)
	} else if err == nil {
		err = fmt.Errorf("%d is not an HTTP status", status)
	}
	if err != nil || code >= 300 {
		// A detached context: the key must be released even if the request
		// was cancelled, or every retry would be told it is still running.
		forgetErr := q.ForgetIdempotencyKey(context.WithoutCancel(ctx), store.ForgetIdempotencyKeyParams{UserID: uid, Key: key})
		return status, body, errors.Join(err, forgetErr)
	}
	return status, body, q.FinishIdempotencyKey(context.WithoutCancel(ctx), store.FinishIdempotencyKeyParams{UserID: uid, Key: key, Status: code, Body: body})
}

// Used counts what an assistant does in an igloo for its owner as use of it,
// so that it is not stopped as idle meanwhile.
func (s *Service) Used(ctx context.Context, ig Igloo) error {
	return store.New(s.pool).MarkIglooUsed(ctx, store.MarkIglooUsedParams{ID: ig.ID, At: pgtype.Timestamptz{Time: s.Now(), Valid: true}})
}
