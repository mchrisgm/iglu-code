package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestPlacementFiltersThenPrefersTheEmptiestNode(t *testing.T) {
	now := time.Now()
	seen := pgtype.Timestamptz{Time: now.Add(-time.Minute), Valid: true}
	node := func(name string, cores int32, committed int, edit func(*nodeLoad)) nodeLoad {
		n := nodeLoad{CapacityNode: store.CapacityNode{Node: name, Online: true, Cores: cores, MemoryMb: 64 << 10, State: "active",
			LastSeen: seen, StorageIds: []string{"tank"}, SharedStorageIds: []string{"tank"}}, cores: committed}
		if edit != nil {
			edit(&n)
		}
		return n
	}
	small := need{cores: 4, memoryMB: 4096}
	nodes := []nodeLoad{
		node("a", 16, 30, nil), // 34/48 after
		node("b", 16, 10, nil), // 14/48 after
		node("c", 64, 0, func(n *nodeLoad) { n.State = "draining" }),
		node("d", 64, 0, func(n *nodeLoad) { n.LastSeen.Time = now.Add(-3 * time.Minute) }),
	}
	p, wait := place(nodes, small, "tank", 3, 1, now)
	if p.node != "b" || wait != "" || !strings.Contains(p.why, "c (draining)") || !strings.Contains(p.why, "d (offline)") {
		t.Errorf("place = %+v %q", p, wait)
	}

	// Proxmox hides the size of a node from a token that may not audit it.
	if _, wait := place([]nodeLoad{node("a", 0, 0, func(n *nodeLoad) { n.MemoryMb = 0 })}, small, "tank", 3, 1, now); !strings.Contains(wait, "may not audit nodes") {
		t.Errorf("a node of unknown size: %q", wait)
	}

	// Spreading: equal shares go to the node with fewer of the owner's igloos.
	even := []nodeLoad{node("a", 16, 8, func(n *nodeLoad) { n.mine = 2 }), node("b", 16, 8, nil)}
	if p, _ := place(even, small, "tank", 3, 1, now); p.node != "b" {
		t.Errorf("spread = %+v", p)
	}

	// Labels, GPUs, storage and the template are hard filters.
	gpu := need{cores: 2, memoryMB: 1024, spot: spot{labels: []string{"gpu"}}}
	labelled := []nodeLoad{node("a", 16, 0, nil), node("b", 16, 0, func(n *nodeLoad) { n.Labels, n.noGPU = []string{"gpu"}, "no free Tesla T4" }),
		node("c", 16, 12, func(n *nodeLoad) { n.Labels, n.gpus = []string{"gpu", "fast-disk"}, make([]gpuUnit, 1) })}
	if p, _ := place(labelled, gpu, "tank", 3, 1, now); p.node != "c" || len(p.gpus) != 1 {
		t.Errorf("gpu = %+v", p)
	}
	if _, wait := place(labelled[:2], gpu, "tank", 3, 1, now); wait != "Waiting for a node that can take it: a (no gpu label); b (no free Tesla T4)." {
		t.Errorf("no gpu node: %q", wait)
	}
	local := []nodeLoad{node("a", 16, 0, func(n *nodeLoad) { n.SharedStorageIds = nil }),
		node("b", 16, 10, func(n *nodeLoad) { n.SharedStorageIds, n.TemplateVmids = nil, []int32{9000} })}
	if p, _ := place(local, need{cores: 1, spot: spot{template: 9000}}, "tank", 3, 1, now); p.node != "b" {
		t.Errorf("on local storage a new igloo stays on its template's node: %+v", p)
	}
	if p, _ := place(nodes[:2], need{cores: 1, spot: spot{template: 9000}}, "tank", 3, 1, now); p.node != "b" {
		t.Errorf("on shared storage it goes to the emptiest: %+v", p)
	}

	// A stopped igloo's local disk stays put while its node passes; shared storage moves freely.
	if p, _ := place(local, need{cores: 1, spot: spot{current: "b"}}, "tank", 3, 1, now); p.node != "b" {
		t.Errorf("local disk = %+v", p)
	}
	if p, _ := place(nodes[:2], need{cores: 1, spot: spot{current: "a"}}, "tank", 3, 1, now); p.node != "b" {
		t.Errorf("shared disk = %+v", p)
	}

	// A copy's disk is made next to its source, so on local storage it stays there, wherever the template is.
	if p, _ := place(local, need{cores: 1, spot: spot{near: "a", template: 9000}}, "tank", 3, 1, now); p.node != "a" {
		t.Errorf("copy on local storage = %+v", p)
	}
	if p, _ := place(nodes[:2], need{cores: 1, spot: spot{near: "a"}}, "tank", 3, 1, now); p.node != "b" {
		t.Errorf("copy on shared storage = %+v", p)
	}

	// Drives need a node with iglu-hostd.
	helped := []nodeLoad{node("a", 16, 0, nil), node("b", 16, 10, func(n *nodeLoad) { n.hostd = true })}
	if p, _ := place(helped, need{cores: 1, spot: spot{drives: true}}, "tank", 3, 1, now); p.node != "b" || !strings.Contains(p.why, "a (no iglu-hostd to mount its drives)") {
		t.Errorf("drives = %+v", p)
	}

	// A virtual machine keeps off a node labelled as unable to run one.
	old := []nodeLoad{node("a", 16, 0, func(n *nodeLoad) { n.Labels = []string{"no-vms"} }), node("b", 16, 10, nil)}
	if p, _ := place(old, need{cores: 1, spot: spot{vm: true}}, "tank", 3, 1, now); p.node != "b" || !strings.Contains(p.why, "a (takes no virtual machines)") {
		t.Errorf("a virtual machine = %+v", p)
	}
	if p, _ := place(old, need{cores: 1}, "tank", 3, 1, now); p.node != "a" {
		t.Errorf("a container = %+v", p)
	}

	// While encryption is required, a node whose storage was not found
	// encrypted takes no new igloo and no moved one; what is there may stay.
	open := []nodeLoad{node("a", 16, 0, func(n *nodeLoad) { n.open, n.TemplateVmids = true, []int32{9000} }), node("b", 16, 30, nil)}
	if p, _ := place(open, need{cores: 1, spot: spot{template: 9000}}, "tank", 3, 1, now); p.node != "b" || !strings.Contains(p.why, "a (storage not found encrypted in the last 7 days)") {
		t.Errorf("encryption required = %+v", p)
	}
	if p, _ := place(open, need{cores: 1, spot: spot{current: "a"}}, "tank", 3, 1, now); p.node != "a" {
		t.Errorf("an igloo that is there already = %+v", p)
	}
	if p, _ := place(open, need{cores: 1, spot: spot{near: "a"}}, "tank", 3, 1, now); p.node != "b" {
		t.Errorf("a copy of an igloo that is there = %+v", p)
	}
	if p, wait := place(open[:1], need{cores: 1, spot: spot{current: "b"}}, "tank", 3, 1, now); p.node != "" || wait != "Waiting for a node that can take it: a (storage not found encrypted in the last 7 days)." {
		t.Errorf("a move there = %+v %q", p, wait)
	}

	// Full nodes make it wait for capacity.
	if _, wait := place(nodes[:2], need{cores: 40, memoryMB: 1024}, "tank", 3, 1, now); wait != "Waiting for capacity: no node has room for 40 cores and 1 GB of memory." {
		t.Errorf("full: %q", wait)
	}
}

func TestAnIglooIsPlacedOnTheEmptiestNodeAndMovedThere(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.built(t, d) // before the sampler has seen a node: on the template's node, unplaced
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, template_vmids)
		VALUES ('pve-mock', true, 4, 16384, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', '{9000}'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', '{}')`); err != nil {
		t.Fatal(err)
	}
	stopStart := func() Igloo {
		t.Helper()
		if _, err := f.Stop(ctx, id.String(), by); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
		if _, err := f.Start(ctx, id.String(), by); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
		ig, _ := f.Get(ctx, id.String())
		if ig.Status != "running" {
			t.Fatalf("after the start: %s (%s)", ig.Status, ig.Error)
		}
		return ig
	}
	ig := stopStart()
	c, _ := f.fake.Container(f.vmidOf(t, id))
	if ig.Node != "pve2" || c.Node != "pve2" || len(f.fake.Migrated) != 1 {
		t.Fatalf("igloo on %q, container on %q, moves %v", ig.Node, c.Node, f.fake.Migrated)
	}
	var why string
	if err := f.pool.QueryRow(ctx, `SELECT data_json->>'what' FROM igloo_events WHERE igloo_id = $1 AND kind = 'placement' ORDER BY id DESC LIMIT 1`, id).Scan(&why); err != nil ||
		!strings.HasPrefix(why, "pve2: ") {
		t.Errorf("placement event %q (%v)", why, err)
	}

	// A draining node takes nothing: the next start goes back.
	if _, err := f.pool.Exec(ctx, `UPDATE capacity_nodes SET state = 'draining' WHERE node = 'pve2'`); err != nil {
		t.Fatal(err)
	}
	if ig := stopStart(); ig.Node != "pve-mock" {
		t.Errorf("after draining pve2: on %q", ig.Node)
	}

	// A template's node labels are hard: with none carrying gpu, a new igloo waits.
	if _, err := f.pool.Exec(ctx, `UPDATE templates SET node_labels = '{gpu}'; UPDATE capacity_nodes SET state = 'active'`); err != nil {
		t.Fatal(err)
	}
	fresh, err := f.Create(ctx, by, NewIgloo{Owner: f.owner, Name: "second", Template: ig.TemplateID, MaxIgloos: 5, MaxRunning: 5,
		Settings: map[string]json.RawMessage{"igloos.cores": json.RawMessage("2"), "igloos.memory_mb": json.RawMessage("2048"), "igloos.disk_gb": json.RawMessage("8")}})
	if err != nil || fresh.Status != "waiting" || !strings.Contains(fresh.WaitReason, "no gpu label") {
		t.Fatalf("a gpu template with no gpu node = %s %q, %v", fresh.Status, fresh.WaitReason, err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE capacity_nodes SET labels = '{gpu}' WHERE node = 'pve2'`); err != nil {
		t.Fatal(err)
	}
	if err := f.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	if took, err := p.Next(ctx); err != nil || !took {
		t.Fatalf("Next = %v, %v", took, err)
	}
	c, _ = f.fake.Container(f.vmidOf(t, fresh.ID))
	if node := f.nodeOf(t, fresh.ID); c.Node != "pve2" || node != "pve2" {
		t.Errorf("cloned on the template's node and moved: container on %q, igloo on %q", c.Node, node)
	}
}

func (f *fixture) nodeOf(t *testing.T, id pgtype.UUID) string {
	t.Helper()
	var node string
	if err := f.pool.QueryRow(context.Background(), "SELECT node FROM igloos WHERE id = $1", id).Scan(&node); err != nil {
		t.Fatal(err)
	}
	return node
}

func TestNPlusOneKeepsRoomForTheBusiestNode(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20200, 20299)
	id := f.built(t, &dialled{})
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"igloos.cores": 4, "igloos.memory_mb": 1024}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen)
		VALUES ('pve-mock', true, 4, 65536, 1000, 0, now(), now()), ('pve2', true, 8, 65536, 1000, 0, now(), now())`); err != nil {
		t.Fatal(err)
	}
	ig, _ := f.Get(ctx, id.String())
	create := func(name string) Igloo {
		t.Helper()
		fresh, err := f.Create(ctx, audit.Event{Actor: audit.Actor{UserID: f.owner}}, NewIgloo{Owner: f.owner, Name: name, Template: ig.TemplateID, MaxIgloos: 5, MaxRunning: 5,
			Settings: map[string]json.RawMessage{"igloos.cores": json.RawMessage("6"), "igloos.memory_mb": json.RawMessage("1024"), "igloos.disk_gb": json.RawMessage("8")}})
		if err != nil {
			t.Fatal(err)
		}
		return fresh
	}
	f.Settings = settingsMap{"capacity.cpu_overcommit": 1.0, "capacity.n_plus_one": true}
	got := create("kept")
	if got.Status != "waiting" || !strings.Contains(got.WaitReason, "keeping room for the busiest node") {
		t.Errorf("with N+1: %s %q", got.Status, got.WaitReason)
	}
	if _, err := f.CancelWait(ctx, got.ID.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Fatal(err)
	}
	f.Settings = settingsMap{"capacity.cpu_overcommit": 1.0}
	if got := create("fits"); got.Status == "waiting" {
		t.Errorf("without N+1 10 of 12 cores fit: %q", got.WaitReason)
	}
}

// While encrypted storage is required, a new igloo waits for a node whose
// storage was found so, and before Iglu knows of any node too (spec §18).
func TestANewIglooWaitsForEncryptedStorage(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.templates(t, store.UpsertTemplateParams{ID: "base", Version: "2026.12.1", Name: "Base", Flavour: "base", Status: "current", Vmid: 9000})
	f.Settings = settingsMap{"cluster.pve_storage": "tank"}
	var encrypted []string
	f.Encrypted = func(_ context.Context, _ *store.Queries, storage string) (bool, []string, error) {
		if storage != "tank" {
			t.Errorf("asked about the storage %q", storage)
		}
		return true, encrypted, nil
	}
	create := func(name, reason string) {
		t.Helper()
		ig, err := f.Create(ctx, audit.Event{Actor: audit.Actor{UserID: f.owner}}, NewIgloo{Owner: f.owner, Name: name, Template: "base", MaxIgloos: 5, MaxRunning: 5,
			Settings: map[string]json.RawMessage{"igloos.cores": json.RawMessage("2"), "igloos.memory_mb": json.RawMessage("2048"), "igloos.disk_gb": json.RawMessage("8")}})
		if err != nil || ig.Status != "waiting" || !strings.Contains(ig.WaitReason, reason) {
			t.Errorf("%s: %s %q, %v", name, ig.Status, ig.WaitReason, err)
		}
	}
	create("first", "Waiting until Iglu has seen the cluster")
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, template_vmids)
		VALUES ('pve-mock', true, 4, 16384, 1000, 0, now(), now(), '{tank}', '{tank}', '{9000}')`); err != nil {
		t.Fatal(err)
	}
	queued := func() (n int) {
		t.Helper()
		if err := errors.Join(f.AdmitWaiting(ctx), f.pool.QueryRow(ctx, `SELECT count(*) FROM igloos WHERE status = 'queued'`).Scan(&n)); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := queued(); n != 0 {
		t.Errorf("%d igloos went to an unchecked storage", n)
	}
	encrypted = []string{"pve-mock"}
	if n := queued(); n != 1 {
		t.Errorf("%d igloos were let in, want 1", n)
	}
	encrypted = nil
	create("second", "pve-mock (storage not found encrypted in the last 7 days)")
}

// Igloos whose disk is on a node keep starting there while new ones wait for
// encrypted storage (D-702): those are not in line for the same room.
func TestAStartDoesNotWaitBehindOneForEncryptedStorage(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	if _, err := f.Stop(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	var encrypted []string
	f.Encrypted = func(context.Context, *store.Queries, string) (bool, []string, error) { return true, encrypted, nil }
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, template_vmids)
		VALUES ('pve-mock', true, 16, 65536, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', '{9000}')`); err != nil {
		t.Fatal(err)
	}
	ig, err := f.Create(ctx, by, NewIgloo{Owner: f.owner, Name: "new", Template: "base", MaxIgloos: 5, MaxRunning: 5,
		Settings: map[string]json.RawMessage{"igloos.cores": json.RawMessage("2"), "igloos.memory_mb": json.RawMessage("2048"), "igloos.disk_gb": json.RawMessage("8")}})
	if err != nil || ig.Status != "waiting" {
		t.Fatalf("the new igloo is %s, %v", ig.Status, err)
	}
	if ig, err = f.Start(ctx, id.String(), by); err != nil || ig.WaitAction.Valid {
		t.Fatalf("the start waits: %q, %v", ig.WaitReason, err)
	}
	f.actions.Wait()
	if _, err := f.Stop(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	// On an encrypted node both want the same room, and the first in line has it.
	encrypted = []string{"pve-mock"}
	if ig, err = f.Start(ctx, id.String(), by); err != nil || !strings.Contains(ig.WaitReason, "requests made earlier go first") {
		t.Errorf("the start on an encrypted node: %q, %v", ig.WaitReason, err)
	}
}
