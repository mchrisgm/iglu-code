package igloos

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// A small start that fits does not get in ahead of an older, bigger one that
// waits for the same team pool (spec §5.8, D-236).
func TestANewRequestWaitsBehindAnOlderOneForTheSameTeam(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	var team pgtype.UUID
	if err := f.pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Technology') RETURNING id`).Scan(&team); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO group_quotas (group_id, running_cores) VALUES ($1, 8)`, team)
	sized := func(name, status string, cores int) pgtype.UUID {
		id := f.igloo(t, name, status, 0, 0)
		f.exec(t, `UPDATE igloos SET billing_group_id = $2, settings_json = jsonb_build_object('igloos.cores', $3::int, 'igloos.memory_mb', 1024, 'igloos.disk_gb', 10) WHERE id = $1`, id, team, cores)
		return id
	}
	sized("busy", "running", 6)
	alice, bob := sized("alice", "stopped", 4), sized("bob", "stopped", 2)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	for _, id := range []pgtype.UUID{alice, bob} {
		if ig, err := f.Start(ctx, id.String(), by); err != nil || ig.Status != "stopped" || !ig.WaitAction.Valid {
			t.Fatalf("start of %s = %s, waiting %v, %v", ig.Name, ig.Status, ig.WaitAction.Valid, err)
		}
	}

	// Room for the older one only: it gets in, and the later one keeps waiting.
	// The older one's start holds its cores until both have been looked at; it
	// has no container, so it would fail and give them back.
	held := &heldStarts{API: f.pve, gate: make(chan struct{})}
	f.pve = held
	f.exec(t, `UPDATE group_quotas SET running_cores = 10`)
	err := f.AdmitWaiting(ctx)
	close(held.gate)
	f.actions.Wait()
	if err != nil {
		t.Fatal(err)
	}
	for id, waits := range map[pgtype.UUID]bool{alice: false, bob: true} {
		if ig, _ := f.Get(ctx, id.String()); ig.WaitAction.Valid != waits {
			t.Errorf("%s waiting = %v, want %v", ig.Name, ig.WaitAction.Valid, waits)
		}
	}
}

// heldStarts is a cluster on which a start's work waits at its first call.
type heldStarts struct {
	proxmox.API
	gate chan struct{}
}

func (h *heldStarts) Config(ctx context.Context, node string, vmid int) (map[string]string, error) {
	<-h.gate
	return h.API.Config(ctx, node, vmid)
}

// Two starts at once cannot both take the owner's last running place (spec §12.9).
func TestTwoStartsAtOnceCannotBothTakeTheOwnersLastPlace(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Entitlements = ents{"igloos.max_running_igloos": `1`}
	ids := []pgtype.UUID{f.igloo(t, "alice", "stopped", 0, 0), f.igloo(t, "bob", "stopped", 0, 0)}
	f.exec(t, `UPDATE igloos SET settings_json = '{"igloos.cores": 1, "igloos.memory_mb": 1024, "igloos.disk_gb": 10}'`)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	held := &heldStarts{API: f.pve}
	f.pve = held

	for round := range 5 {
		f.exec(t, `UPDATE igloos SET status = 'stopped', error = ''`)
		held.gate = make(chan struct{}) // the first start keeps its place until both have been answered
		errs := make([]error, len(ids))
		var wg sync.WaitGroup
		for i, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = f.Start(ctx, id.String(), by)
			}()
		}
		wg.Wait()
		close(held.gate)
		f.actions.Wait()
		refused := 0
		for _, err := range errs {
			var no *Refusal
			if errors.As(err, &no) && no.Code == "running_limit" {
				refused++
			} else if err != nil {
				t.Fatal(err)
			}
		}
		if refused != 1 {
			t.Fatalf("round %d: %d of 2 starts refused, want 1", round, refused)
		}
	}

	// A practice igloo takes no place (spec §29.3), so it starts beside one that runs.
	f.exec(t, `UPDATE igloos SET status = 'running' WHERE id = $1`, ids[0])
	practice := f.igloo(t, "try-it", "stopped", 0, 0)
	f.exec(t, `UPDATE igloos SET practice = true, practice_tutorial = 'first-igloo' WHERE id = $1`, practice)
	if _, err := f.Start(ctx, practice.String(), by); err != nil {
		t.Errorf("starting a practice igloo at the limit = %v", err)
	}
	f.actions.Wait()
}

// A saved igloo's save points take disk from its team and the cluster (spec
// §5.8 "Disk counts rootfs plus snapshots of saved igloos too", D-605).
func TestSavePointsCountAgainstTheTeamsDisk(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20400, 20499)
	var team pgtype.UUID
	if err := f.pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Technology') RETURNING id`).Scan(&team); err != nil {
		t.Fatal(err)
	}
	sized := func(name, status string, vmid int) {
		id := f.igloo(t, name, status, vmid, 0)
		f.exec(t, `UPDATE igloos SET billing_group_id = $2, node = 'pve1', settings_json = '{"igloos.disk_gb": 40}' WHERE id = $1`, id, team)
	}
	sized("saved", "saved", 20401)
	sized("plain", "stopped", 20402)
	node := hostapi.NewFake()
	r := &Reconciler{svc: f.Service, Hosts: node.Hosts()}
	q := store.New(f.pool)
	disk := func() (team64, cluster int64) {
		t.Helper()
		if err := r.MeasureSavePoints(ctx); err != nil {
			t.Fatal(err)
		}
		u, err := q.GroupQuotaUsage(ctx, team)
		if err != nil {
			t.Fatal(err)
		}
		c, err := q.ClusterCommitment(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return int64(u.TotalDiskGb), c.DiskGb
	}
	if team, all := disk(); team != 80 || all != 80 {
		t.Errorf("with no save points: team %d GB, cluster %d GB, want 80", team, all)
	}
	node.Snapshots = func(node string) []hostapi.SavePoints {
		if node != "pve1" {
			return []hostapi.SavePoints{{VMID: 20402, Bytes: 99 << 30}} // a replica elsewhere
		}
		return []hostapi.SavePoints{{VMID: 20401, Bytes: 5<<30 + 1}, {VMID: 777, Bytes: 9 << 30}}
	}
	if team, all := disk(); team != 86 || all != 86 {
		t.Errorf("with 5 GB of save points: team %d GB, cluster %d GB, want 86", team, all)
	}
	node.Snapshots = nil
	if team, all := disk(); team != 80 || all != 80 {
		t.Errorf("with them deleted: team %d GB, cluster %d GB, want 80", team, all)
	}
}
