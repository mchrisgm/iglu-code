package igloos

import (
	"context"
	"testing"
)

func TestADrainMovesRunningIgloosAfterTheNoticeThenRestsTheNode(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	id := f.built(t, &dialled{})
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, template_vmids, state, drain_at)
		VALUES ('pve-mock', true, 4, 16384, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', '{9000}', 'draining', now() + interval '10 minutes'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', '{}', 'active', NULL)`); err != nil {
		t.Fatal(err)
	}
	drain := func() {
		t.Helper()
		if err := f.DrainNodes(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
	}
	drain() // within the notice a running igloo stays
	if ig, _ := f.Get(ctx, id.String()); ig.Status != "running" || ig.Node != "pve-mock" || len(f.fake.Migrated) != 0 {
		t.Fatalf("before drain_at: %s on %q, moves %v", ig.Status, ig.Node, f.fake.Migrated)
	}

	if _, err := f.pool.Exec(ctx, `UPDATE capacity_nodes SET drain_at = now() - interval '1 second' WHERE node = 'pve-mock'`); err != nil {
		t.Fatal(err)
	}
	drain()
	ig, _ := f.Get(ctx, id.String())
	c, _ := f.fake.Container(f.vmidOf(t, id))
	if ig.Status != "running" || ig.Node != "pve2" || c.Node != "pve2" || len(f.fake.Migrated) != 1 {
		t.Fatalf("after drain_at: %s (%s) on %q, container on %q, moves %v", ig.Status, ig.Error, ig.Node, c.Node, f.fake.Migrated)
	}
	drain()
	var state string
	if err := f.pool.QueryRow(ctx, `SELECT state FROM capacity_nodes WHERE node = 'pve-mock'`).Scan(&state); err != nil || state != "maintenance" {
		t.Fatalf("an empty draining node is %q (%v)", state, err)
	}

	// Nowhere to go: the igloo stays and the node says why.
	if _, err := f.pool.Exec(ctx, `UPDATE capacity_nodes SET state = 'draining', drain_at = now() WHERE node = 'pve2'`); err != nil {
		t.Fatal(err)
	}
	drain()
	var note string
	if err := f.pool.QueryRow(ctx, `SELECT drain_note FROM capacity_nodes WHERE node = 'pve2'`).Scan(&note); err != nil || note == "" {
		t.Fatalf("drain note %q (%v)", note, err)
	}
	if ig, _ := f.Get(ctx, id.String()); ig.Status != "running" || ig.Node != "pve2" {
		t.Errorf("with no node to go to: %s on %q", ig.Status, ig.Node)
	}
}
