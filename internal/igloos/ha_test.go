package igloos

import (
	"context"
	"errors"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestIgloosOnSharedStorageAreLeftToProxmoxHA(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20500, 20599)
	id := f.built(t, &dialled{})
	vmid := f.vmidOf(t, id)
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	settings := settingsMap{"cluster.pve_storage": "local-zfs", "ha.auto_recover": true}
	f.Settings = settings
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
		VALUES ('pve-mock', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}')`); err != nil {
		t.Fatal(err)
	}
	admins := proxmox.HAResource{SID: "ct:777", State: "started", Comment: "the admin's own"}
	f.fake.SetHA(admins, 777)

	if err := f.SyncHA(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.SyncHA(ctx); err != nil { // already a resource: nothing to add
		t.Fatal(err)
	}
	have, _ := f.fake.HAResources(ctx)
	if len(have) != 2 || have[1] != (proxmox.HAResource{SID: proxmox.HASID(vmid), State: "started", Comment: proxmox.HAComment}) {
		t.Fatalf("resources = %+v", have)
	}

	// pve-mock fails: Iglu leaves recovery to Proxmox HA, which restarts
	// the container on pve2; Iglu follows it there.
	if _, err := f.pool.Exec(ctx, `UPDATE capacity_nodes SET last_seen = now() - interval '5 minutes' WHERE node = 'pve-mock'`); err != nil {
		t.Fatal(err)
	}
	var refused *Refusal
	if _, err := f.RecoverIgloo(ctx, id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); !errors.As(err, &refused) || refused.Code != "ha_recovers" {
		t.Fatalf("manual recovery = %v", err)
	}
	if err := f.fake.Adopt(vmid, "pve2"); err != nil {
		t.Fatal(err)
	}
	if err := f.SyncHA(ctx); err != nil {
		t.Fatal(err)
	}
	ig, _ := f.Get(ctx, id.String())
	if ig.Node != "pve2" || ig.Status != "running" {
		t.Errorf("after HA moved it: %s on %q", ig.Status, ig.Node)
	}

	// Turned off, Iglu removes its own resources and leaves the admin's.
	settings["ha.auto_recover"] = false
	if err := f.SyncHA(ctx); err != nil {
		t.Fatal(err)
	}
	if have, _ := f.fake.HAResources(ctx); len(have) != 1 || have[0] != admins {
		t.Errorf("after turning it off: %+v", have)
	}
}
