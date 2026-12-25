package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// need is what an igloo adds to its billing group's pooled use.
type need struct {
	cores, memoryMB, igloos, diskGB int
	gpu                             gpuAsk
	spot                            // where it may go, for placement (spec §15.3)
	// practice igloos take from the practice pool, not a team's (spec §29.3).
	practice bool
}

// needOf reads an igloo's size from its settings; creating adds its disk too,
// while starting a stopped or saved one does not (its disk is counted already).
func needOf(settings []byte, creating bool) need {
	var s sizes
	_ = json.Unmarshal(settings, &s) // written by Iglu; a size it lacks counts as 0
	n := need{cores: s.Cores, memoryMB: s.MemoryMB, igloos: 1, gpu: gpuAskOf(settings)}
	if creating {
		n.diskGB = s.DiskGB
	}
	return n
}

// from keeps an import where its file can be read: on node, or anywhere the
// storage of that file is shared with.
func (n *need) from(node pgtype.Text, file string) {
	if node.Valid {
		n.template, n.archive, n.holder = 0, archiveOn(file), node.String
	}
}

// wait is why a request does not fit now: the group whose pooled quota it
// would pass, and the words its owner sees.
type wait struct {
	group  pgtype.UUID
	reason string
	// priority is 1 when the owner is in a priority group (spec §12.9).
	priority int16
	// gpu is the lane it waits in when only a GPU is short, so that requests
	// that ask for none go past it.
	gpu string
}

// admitTeam reports a wait when n would take any group up the billing
// group's chain past one of its pooled quotas (spec §5.8), or when an earlier
// request waits for one of them (self is the igloo asking, if it exists;
// priority its owner's). It locks those
// quotas for the rest of q's transaction, so two admissions cannot both take
// the last of a pool. A billing group with no quota up its chain admits all.
func admitTeam(ctx context.Context, q *store.Queries, self, group pgtype.UUID, priority int16, n need) (*wait, error) {
	if !group.Valid {
		return nil, nil
	}
	chain, err := q.QuotaChain(ctx, group)
	if err != nil {
		return nil, err
	}
	groups := make([]pgtype.UUID, 0, len(chain))
	for _, c := range chain {
		groups = append(groups, c.GroupQuota.GroupID)
		used, err := q.GroupQuotaUsage(ctx, c.GroupQuota.GroupID)
		if err != nil {
			return nil, err
		}
		l := c.GroupQuota
		for _, r := range []struct {
			limit      pgtype.Int4
			used, adds int
			unit       string
		}{
			{l.RunningCores, int(used.RunningCores), n.cores, "cores"},
			{l.RunningMemoryGb, (int(used.RunningMemoryMb) + 1023) / 1024, (n.memoryMB + 1023) / 1024, "GB of memory"},
			{l.RunningIgloos, int(used.RunningIgloos), n.igloos, "running igloos"},
			{l.TotalDiskGb, int(used.TotalDiskGb), n.diskGB, "GB of disk"},
			{l.Gpus, int(used.Gpus), n.gpu.count, "GPUs"},
		} {
			if r.limit.Valid && r.adds > 0 && r.used+r.adds > int(r.limit.Int32) {
				w := &wait{group: l.GroupID, reason: fmt.Sprintf("Waiting for team capacity: %s is using %d of %d %s.", c.GroupName, r.used, r.limit.Int32, r.unit)}
				if r.unit == "GPUs" {
					w.gpu = n.gpu.lane()
				}
				return w, nil
			}
		}
	}
	if len(groups) == 0 {
		return nil, nil
	}
	// First in, first out per team (D-236): a smaller request waits its turn.
	ahead, err := q.TeamWaitAhead(ctx, store.TeamWaitAheadParams{ID: self, Priority: priority, Groups: groups, Gpu: n.gpu.lane()})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &wait{group: ahead, gpu: n.gpu.lane(), reason: "Waiting for team capacity: requests made earlier go first."}, nil
}

// queueTimeout is how long a request may wait for admission
// (capacity.queue_timeout_minutes, spec §12.9).
func (s *Service) queueTimeout() int {
	minutes := 30
	if s.Settings != nil {
		_ = s.Settings.Decode("capacity.queue_timeout_minutes", &minutes) // the registry's default on a miss
	}
	return minutes
}

// enqueue puts an igloo in the admission queue in q's transaction; one
// already waiting keeps its place, and fresh is false.
func (s *Service) enqueue(ctx context.Context, q *store.Queries, id pgtype.UUID, action, savePoint string, w *wait) (ig Igloo, fresh bool, err error) {
	p := store.WaitIglooParams{ID: id, WaitAction: action, WaitGroupID: w.group, WaitReason: w.reason, TimeoutMinutes: int32(s.queueTimeout()), WaitPriority: w.priority, WaitGpu: w.gpu} //nolint:gosec // the setting is bounded
	if savePoint != "" {
		p.WaitSavePoint = pgtype.Text{String: savePoint, Valid: true}
	}
	ig, err = q.WaitIgloo(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		ig, err = q.UpdateIglooWait(ctx, store.UpdateIglooWaitParams{ID: id, WaitGroupID: w.group, WaitReason: w.reason, WaitGpu: w.gpu})
		return ig, false, err
	}
	return ig, err == nil, err
}

// CancelWait takes an igloo out of the admission queue: a waiting create is
// deleted, as nothing was made for it; a start or resume is dropped.
func (s *Service) CancelWait(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	var key pgtype.UUID
	if err := key.Scan(id); err != nil {
		return Igloo{}, ErrNotFound
	}
	var ig Igloo
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		if ig, err = q.DeleteWaitingCreate(ctx, key); err == nil {
			ig.Status = "deleting"
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		} else if ig, err = q.EndIglooWait(ctx, store.EndIglooWaitParams{ID: key}); errors.Is(err, pgx.ErrNoRows) {
			return &Refusal{Code: "not_waiting", Message: "This igloo is not waiting for capacity."}
		} else if err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.wait_cancel", "igloo", id, audit.Success
		by.Details = map[string]any{"owner": ig.OwnerID.String()}
		return s.audit.Record(ctx, tx, by)
	})
	return ig, err
}

// AdmitWaiting goes through the admission queue, oldest first, letting in
// what fits now and failing what has waited too long (spec §5.8, §12.9).
// Once a request for a group does not fit, later ones for it wait too, so
// the queue stays first in, first out; one that waits for a GPU holds back only
// those that wait for the same.
func (s *Service) AdmitWaiting(ctx context.Context) error {
	waits, err := store.New(s.pool).IglooWaits(ctx)
	if err != nil {
		return err
	}
	type queue struct {
		group pgtype.UUID
		gpu   string
	}
	blocked := map[queue]bool{}
	for _, w := range waits {
		if w.WaitGroupID.Valid && (blocked[queue{w.WaitGroupID, ""}] || blocked[queue{w.WaitGroupID, w.WaitGpu}]) {
			continue
		}
		if !s.Now().Before(w.WaitUntil.Time) {
			err = errors.Join(err, s.endWait(ctx, w.ID, "Waited too long for capacity, so this was not done. Try again later, or ask the team to stop an igloo."))
			continue
		}
		waiting, admitErr := s.admitOne(ctx, w)
		var no *Refusal
		var busy *Busy
		switch {
		case errors.As(admitErr, &no):
			err = errors.Join(err, s.endWait(ctx, w.ID, no.Message))
		case errors.As(admitErr, &busy) && busy.Status == "moving":
			// A drain moves its disk; it keeps its place meanwhile.
		case errors.As(admitErr, &busy):
			err = errors.Join(err, s.endWait(ctx, w.ID, "The igloo was busy when its turn came, so it was not started."))
		case admitErr != nil:
			err = errors.Join(err, admitErr)
		case waiting:
			blocked[queue{w.WaitGroupID, w.WaitGpu}] = true
		}
	}
	return err
}

// admitOne tries one waiting request; it reports whether it still waits.
func (s *Service) admitOne(ctx context.Context, w store.IglooWaitsRow) (bool, error) {
	by := audit.Event{Details: map[string]any{"admitted_after_wait": true}}
	switch w.WaitAction.String {
	case "start":
		ig, err := s.Start(ctx, w.ID.String(), by)
		return ig.WaitAction.Valid, err
	case "resume":
		ig, err := s.Restore(ctx, w.ID.String(), w.WaitSavePoint.String, by)
		return ig.WaitAction.Valid, err
	}
	made, err := s.Get(ctx, w.ID.String())
	if err != nil {
		return false, err
	}
	if !made.Practice {
		if err := s.withinBudget(ctx, made.OwnerID, made.BillingGroupID); err != nil {
			return false, err
		}
	}
	gpu, err := s.gpuAllowed(ctx, made.OwnerID, made.SettingsJson)
	if err != nil {
		return false, err
	}
	still := false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		ig, err := q.LockWaitingCreate(ctx, w.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // cancelled meanwhile
		} else if err != nil {
			return err
		}
		// A freeze that began while it waited still refuses the create (spec §15.1).
		if err := s.frozen(ctx, ig.OwnerID, ig.TemplateID); err != nil {
			return err
		}
		size := needOf(ig.SettingsJson, true)
		size.practice, size.gpu = ig.Practice, gpu
		if size.spot, err = spotOf(ctx, q, ig.ID, ig.TemplateID, ig.TemplateVersion, ""); err != nil {
			return err
		}
		if size.near, err = besideSource(ctx, q, ig.DuplicateFrom); err != nil {
			return err
		}
		size.from(ig.ImportNode, ig.RestoreFrom.String)
		wt, at, err := s.admit(ctx, q, ig.ID, ig.OwnerID, ig.BillingGroupID, size)
		if err != nil || wt != nil {
			still = wt != nil
			return err
		}
		if err := q.AdmitWaitingCreate(ctx, w.ID); err != nil {
			return err
		}
		if err := s.placed(ctx, q, ig.ID, at, true); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{Action: "igloo.admit", TargetType: "igloo", TargetID: w.ID.String(), Outcome: audit.Success,
			Details: map[string]any{"owner": ig.OwnerID.String(), "action": "create"}})
	})
	if err == nil && !still && s.Queued != nil {
		s.Queued()
	}
	return still, err
}

// endWait fails a waiting request with why, and tells its owner.
func (s *Service) endWait(ctx context.Context, id pgtype.UUID, why string) error {
	var ig Igloo
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if ig, err = store.New(tx).EndIglooWait(ctx, store.EndIglooWaitParams{ID: id, Error: why}); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{Action: "igloo.wait_fail", TargetType: "igloo", TargetID: id.String(), Outcome: audit.Failure,
			Details: map[string]any{"owner": ig.OwnerID.String(), "reason": why}})
	})
	if err != nil || !ig.ID.Valid || s.Notices == nil {
		return err
	}
	_, err = s.Notices.Send(ctx, []string{ig.OwnerID.String()}, notify.Notice{
		Kind: notify.IglooAdmission, Severity: "warning", Link: "/?igloo=" + ig.ID.String(),
		Title: ig.Name + " did not get capacity", Body: why,
	})
	return err
}

// admit reports a wait when n does not fit now: past a pooled quota up the
// billing group's chain (spec §5.8), or past the cluster's capacity (spec
// §12.9). It locks the quotas, then the node rows, for the rest of q's
// transaction, always in that order. self is the igloo asking, if it exists.
// When it fits, the placement names the node it goes to, if the sampler has
// seen any (spec §15.3).
func (s *Service) admit(ctx context.Context, q *store.Queries, self, owner, group pgtype.UUID, n need) (*wait, placement, error) {
	priority, err := s.priority(ctx, q, owner)
	if err != nil {
		return nil, placement{}, err
	}
	var p placement
	var w *wait
	if n.practice {
		err = s.admitPractice(ctx, q, self, n)
	} else {
		w, err = admitTeam(ctx, q, self, group, priority, n)
	}
	if w == nil && err == nil {
		w, p, err = s.admitHost(ctx, q, self, owner, priority, n)
	}
	if w != nil {
		w.priority = priority
	}
	return w, p, err
}

// admitPractice refuses a practice igloo that would take the practice pool
// past learning.practice_cores or learning.practice_memory_gb (spec §29.3).
// It does not wait: a tutorial can try again later.
func (s *Service) admitPractice(ctx context.Context, q *store.Queries, self pgtype.UUID, n need) error {
	cores, memoryGB := 8, 16
	if s.Settings != nil {
		_ = s.Settings.Decode("learning.practice_cores", &cores) // the registry's default on a miss
		_ = s.Settings.Decode("learning.practice_memory_gb", &memoryGB)
	}
	used, err := q.PracticePoolUse(ctx, self)
	if err != nil {
		return err
	}
	if int(used.Cores)+n.cores > cores || int(used.MemoryMb)+n.memoryMB > memoryGB*1024 {
		return &Refusal{Code: "practice_full", Message: "Every practice igloo is in use. Try again in a while, or carry on without one."}
	}
	return nil
}

// priority is 1 when owner is in one of capacity.priority_groups.
func (s *Service) priority(ctx context.Context, q *store.Queries, owner pgtype.UUID) (int16, error) {
	in, err := s.inGroupsOf(ctx, q, "capacity.priority_groups", owner)
	if in {
		return 1, err
	}
	return 0, err
}

// inGroupsOf says whether a person is in one of the groups a setting names,
// or in a group below one.
func (s *Service) inGroupsOf(ctx context.Context, q *store.Queries, setting string, person pgtype.UUID) (bool, error) {
	var names []string
	if s.Settings != nil {
		if err := s.Settings.Decode(setting, &names); err != nil {
			return false, err
		}
	}
	if len(names) == 0 {
		return false, nil
	}
	for i := range names {
		names[i] = strings.ToLower(names[i])
	}
	return q.InNamedGroup(ctx, store.InNamedGroupParams{Person: person, Names: names})
}

// admitHost reports a wait when n would take the cluster past its limits:
// committed cores or memory over the overcommit ratios, disk over the disk
// ceiling, or the global running cap, or when earlier requests wait for
// capacity, or when no node can take it (spec §15.3); otherwise it places n
// on a node. Until the sampler has seen a node, only the running cap applies
// and nothing is placed.
func (s *Service) admitHost(ctx context.Context, q *store.Queries, self, owner pgtype.UUID, priority int16, n need) (*wait, placement, error) {
	nodes, err := q.LockCapacityNodes(ctx)
	if err != nil {
		return nil, placement{}, err
	}
	required, encrypted, err := s.encrypted(ctx, q)
	if err != nil {
		return nil, placement{}, err
	}
	ahead, err := q.CountHostWaitsAhead(ctx, store.CountHostWaitsAheadParams{ID: self, Priority: priority,
		PastCreates: required && n.current != "" && !slices.Contains(encrypted, n.current), Gpu: n.gpu.lane()})
	if err != nil {
		return nil, placement{}, err
	}
	if ahead > 0 {
		return &wait{gpu: n.gpu.lane(), reason: "Waiting for capacity: requests made earlier go first."}, placement{}, nil
	}
	used, err := q.ClusterCommitment(ctx)
	if err != nil {
		return nil, placement{}, err
	}
	cpu, mem, disk, running := 3.0, 1.0, 85, 0
	if s.Settings != nil { // the registry's defaults on a miss
		_ = s.Settings.Decode("capacity.cpu_overcommit", &cpu)
		_ = s.Settings.Decode("capacity.mem_overcommit", &mem)
		_ = s.Settings.Decode("capacity.disk_ceiling_pct", &disk)
		_ = s.Settings.Decode("capacity.max_running_igloos_global", &running)
	}
	if running > 0 && n.igloos > 0 && int(used.RunningIgloos)+n.igloos > running {
		return &wait{reason: fmt.Sprintf("Waiting for capacity: %d of %d igloos are running.", used.RunningIgloos, running)}, placement{}, nil
	}
	if len(nodes) == 0 {
		if n.gpu.count > 0 {
			return &wait{gpu: n.gpu.lane(), reason: "Waiting until Iglu has seen the servers and their GPUs."}, placement{}, nil
		}
		if !required {
			return nil, placement{}, nil
		}
		return &wait{reason: "Waiting until Iglu has seen the cluster: only a node with encrypted storage may take it."}, placement{}, nil
	}
	var cores, memMB, diskGB int64
	for _, nd := range nodes {
		cores, memMB, diskGB = cores+int64(nd.Cores), memMB+nd.MemoryMb, diskGB+nd.StorageGb
	}
	if cores == 0 && n.cores > 0 {
		return &wait{reason: "Waiting for a node that can take it: " + unknownSize + "."}, placement{}, nil
	}
	committed, err := q.NodeCommitments(ctx, owner)
	if err != nil {
		return nil, placement{}, err
	}
	// N+1 (spec §15.3): keep free what the busiest node's running igloos
	// have committed, so they fit elsewhere if that node fails.
	var spareCores, spareMemMB int64
	nPlusOne, kept := false, ""
	if s.Settings != nil {
		_ = s.Settings.Decode("capacity.n_plus_one", &nPlusOne)
	}
	if nPlusOne {
		for _, c := range committed {
			spareCores, spareMemMB = max(spareCores, int64(c.Cores)), max(spareMemMB, c.MemoryMb)
		}
		kept = ", keeping room for the busiest node's igloos"
	}
	for _, r := range []struct {
		used, adds, limit, spare int64
		unit                     string
	}{
		{int64(used.Cores), int64(n.cores), int64(float64(cores) * cpu), spareCores, "cores"},
		{(used.MemoryMb + 1023) / 1024, (int64(n.memoryMB) + 1023) / 1024, int64(float64(memMB)*mem) / 1024, (spareMemMB + 1023) / 1024, "GB of memory"},
		{used.DiskGb, int64(n.diskGB), diskGB * int64(disk) / 100, 0, "GB of disk"},
	} {
		if r.adds > 0 && r.used+r.adds > r.limit-r.spare {
			why := ""
			if r.spare > 0 {
				why = kept
			}
			return &wait{reason: fmt.Sprintf("Waiting for capacity: the cluster has %d of %d %s committed%s.", r.used, r.limit, r.unit, why)}, placement{}, nil
		}
	}
	if n.stays && n.cores+n.memoryMB == 0 {
		return nil, placement{}, nil // only its disk grows, where it is
	}
	loads, err := s.loadsOf(ctx, q, nodes, committed)
	if err != nil {
		return nil, placement{}, err
	}
	if err := s.withGPUs(ctx, q, loads, n, self); err != nil {
		return nil, placement{}, err
	}
	storage, _, _ := s.placing()
	p, why := place(loads, n, storage, cpu, mem, s.Now())
	if why == "" {
		return nil, p, nil
	}
	w := &wait{reason: why}
	for i := range loads {
		loads[i].noGPU = ""
	}
	if _, other := place(loads, n, storage, cpu, mem, s.Now()); other == "" {
		w.gpu = n.gpu.lane() // only the GPU is short
	}
	return w, p, nil
}

// encrypted is Encrypted for the igloo storage.
func (s *Service) encrypted(ctx context.Context, q *store.Queries) (required bool, nodes []string, err error) {
	if s.Encrypted == nil {
		return false, nil, nil
	}
	storage, _, _ := s.placing()
	return s.Encrypted(ctx, q, storage)
}

// loadsOf joins each node with what running igloos have taken of it, whether
// it can mount drives (any node can when drives are not set up), and whether
// its storage may take a disk.
func (s *Service) loadsOf(ctx context.Context, q *store.Queries, nodes []store.CapacityNode, committed []store.NodeCommitmentsRow) ([]nodeLoad, error) {
	required, encrypted, err := s.encrypted(ctx, q)
	if err != nil {
		return nil, err
	}
	loads := make([]nodeLoad, len(nodes))
	for i, nd := range nodes {
		loads[i].CapacityNode = nd
		loads[i].open = required && !slices.Contains(encrypted, nd.Node)
		loads[i].hostd = s.Drives == nil
		if !loads[i].hostd {
			_, err := s.Drives.Hosts.For(nd.Node)
			loads[i].hostd = err == nil
		}
		for _, c := range committed {
			if c.Node == nd.Node {
				loads[i].cores, loads[i].memoryMB, loads[i].mine = int(c.Cores), c.MemoryMb, int(c.Mine)
			}
		}
	}
	return loads, nil
}

// placing is the igloo storage and overcommit ratios placement weighs; no
// storage set means storage does not filter.
func (s *Service) placing() (storage string, cpu, mem float64) {
	cpu, mem = 3.0, 1.0
	if s.Settings != nil { // the registry's defaults on a miss
		_ = s.Settings.Decode("cluster.pve_storage", &storage)
		_ = s.Settings.Decode("capacity.cpu_overcommit", &cpu)
		_ = s.Settings.Decode("capacity.mem_overcommit", &mem)
	}
	return storage, cpu, mem
}

// Positions gives each waiting igloo's place in the admission queue,
// counted from 1 (spec §12.9 "Waiting for capacity (position N)"). A request
// that waits for a GPU is ahead only of those that wait for the same.
func (s *Service) Positions(ctx context.Context) (map[string]int, error) {
	waits, err := store.New(s.pool).IglooWaits(ctx)
	if err != nil {
		return nil, err
	}
	out, ahead := make(map[string]int, len(waits)), map[string]int{}
	for _, w := range waits {
		ahead[w.WaitGpu]++
		out[w.ID.String()] = ahead[w.WaitGpu]
		if w.WaitGpu != "" {
			out[w.ID.String()] += ahead[""]
		}
	}
	return out, nil
}

// Promote moves a waiting request to the front of the admission queue,
// ahead of priority groups' (spec §12.9 "cancel and promote").
func (s *Service) Promote(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	var key pgtype.UUID
	if err := key.Scan(id); err != nil {
		return Igloo{}, ErrNotFound
	}
	var ig Igloo
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if ig, err = store.New(tx).PromoteIglooWait(ctx, key); errors.Is(err, pgx.ErrNoRows) {
			return &Refusal{Code: "not_waiting", Message: "This igloo is not waiting for capacity."}
		} else if err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.wait_promote", "igloo", id, audit.Success
		by.Details = map[string]any{"owner": ig.OwnerID.String()}
		return s.audit.Record(ctx, tx, by)
	})
	return ig, err
}

// Estimate says whether a new igloo of this size would be admitted now, and
// if not, why (spec §12.9, the setup dialog's GET /api/capacity/estimate).
// It runs the admission check and rolls it back, so it changes nothing.
func (s *Service) Estimate(ctx context.Context, owner, group string, cores, memoryMB, diskGB int) (string, error) {
	var o, g pgtype.UUID
	if err := o.Scan(owner); err != nil {
		return "", err
	}
	if group != "" {
		if err := g.Scan(group); err != nil {
			return "", err
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }() // only read, and its locks let go
	w, _, err := s.admit(ctx, store.New(tx), pgtype.UUID{}, o, g, need{cores: cores, memoryMB: memoryMB, igloos: 1, diskGB: diskGB})
	if w == nil || err != nil {
		return "", err
	}
	return w.reason, nil
}
