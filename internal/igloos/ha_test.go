package igloos

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/secrets"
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
	if len(have) != 2 || have[1] != (proxmox.HAResource{SID: proxmox.HASID(vmid, false), State: "started", Comment: proxmox.HAComment}) {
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

// Proxmox HA picks the node itself: Iglu checks it against its own placement
// rules, and starts an igloo with network drives again once the new node has
// mounted them (spec §15.3).
func TestAnIglooProxmoxMovedIsSettledOnItsNewNode(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20600, 20699)
	id := f.built(t, &dialled{})
	vmid := f.vmidOf(t, id)
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs", "ha.auto_recover": true}
	var admin string
	if err := f.pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Ada') RETURNING id::text`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	f.Notices = notify.New(f.pool)
	f.Admins = func(context.Context) ([]string, error) { return []string{admin}, nil }
	broker := &datasources.Broker{Vault: secrets.Fake{},
		Checker: &datasources.Checker{Catalog: datasources.NewCatalog(f.pool, func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }), Access: datasources.NewAccess(f.pool), Fields: driveRules{}, Decode: func(string, any) error { return nil }}}
	share, err := broker.Checker.Catalog.Create(ctx, "research", datasources.Draft{Name: "Research", Type: "nfs", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Server: "10.20.1.5", Export: "/research"}, AuthModes: []string{"service"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) VALUES ($1, $2, 'read', 'service')`, id, share.ID)
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
		VALUES ('pve-mock', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}')`)
	node := hostapi.NewFake()
	canMount := true
	f.Drives = &datasources.Drives{Broker: broker, Hosts: func(n string) (hostapi.Host, error) {
		h, err := node.Hosts()(n)
		if !canMount {
			return cannotMount{h}, err
		}
		return h, err
	}}
	moved := func(to string) (starts int, alerts []string) {
		t.Helper()
		if err := f.fake.Adopt(vmid, to); err != nil {
			t.Fatal(err)
		}
		if err := f.SyncHA(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
		if ig, _ := f.Get(ctx, id.String()); ig.Node != to || ig.Status != "running" {
			t.Fatalf("after HA moved it to %s: %s (%s) on %q", to, ig.Status, ig.Error, ig.Node)
		}
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM igloo_events WHERE igloo_id = $1 AND kind = 'action.restart'`, id).Scan(&starts); err != nil {
			t.Fatal(err)
		}
		rows, err := f.pool.Query(ctx, `SELECT body FROM notifications WHERE user_id = $1 AND kind = $2`, admin, notify.IglooMisplaced)
		if err != nil {
			t.Fatal(err)
		}
		if alerts, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			t.Fatal(err)
		}
		return starts, alerts
	}

	if starts, alerts := moved("pve2"); starts != 1 || len(alerts) != 0 {
		t.Errorf("a node that takes it: %d restarts, alerts %q", starts, alerts)
	}
	mounts, _ := node.ListMounts(ctx)
	if !slices.ContainsFunc(mounts, func(m hostapi.Mount) bool { return strings.Contains(m.Path, "research") }) {
		t.Errorf("the share is not mounted after the move: %+v", mounts)
	}

	// Back on a full node that cannot reach the share either.
	canMount = false
	f.exec(t, `UPDATE capacity_nodes SET memory_mb = 1 WHERE node = 'pve-mock'`)
	starts, alerts := moved("pve-mock")
	if starts != 1 || len(alerts) != 1 || !strings.Contains(alerts[0], "no node has room") || !strings.Contains(alerts[0], "cannot mount Research") {
		t.Errorf("a node that cannot take it: %d restarts, alerts %q", starts, alerts)
	}
}

// A move that outlasted Iglu's wait leaves an igloo in error whose container
// is on the new node, where neither a retry nor a deletion would look.
func TestAnIglooInErrorIsFollowedToItsNode(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20600, 20699)
	id := f.built(t, &dialled{})
	f.fake.AddNode("pve2", 32, 128)
	f.fake.ShareStorage()
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs", "ha.auto_recover": true}
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
		VALUES ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}')`)
	f.exec(t, `UPDATE igloos SET status = 'error', error = 'still running after the wait' WHERE id = $1`, id)
	if err := f.fake.Adopt(f.vmidOf(t, id), "pve2"); err != nil {
		t.Fatal(err)
	}
	if err := f.SyncHA(ctx); err != nil {
		t.Fatal(err)
	}
	if ig := f.get(t, id); ig.Node != "pve2" || ig.Status != "error" {
		t.Errorf("%s on %s", ig.Status, ig.Node)
	}
	if have, err := f.fake.HAResources(ctx); err != nil || len(have) != 0 {
		t.Errorf("HA has %+v, %v", have, err)
	}
	if _, err := f.Stop(ctx, id.String(), audit.Event{}); err != nil { // Retry
		t.Fatal(err)
	}
	f.actions.Wait()
	if ig := f.get(t, id); ig.Status != "stopped" {
		t.Errorf("after the retry: %s (%s)", ig.Status, ig.Error)
	}
}
