package igloos

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

func TestAFailedNodesIglooIsAdoptedByAnotherAndStartsThere(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20300, 20399)
	id := f.built(t, &dialled{})
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	allowed := func() []netip.Prefix { return nil }
	keys, _ := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	broker := &datasources.Broker{Credentials: datasources.NewCredentials(f.pool, keys), Vault: secrets.Fake{},
		Checker: &datasources.Checker{Catalog: datasources.NewCatalog(f.pool, allowed), Access: datasources.NewAccess(f.pool), Fields: driveRules{}, Decode: func(string, any) error { return nil }}}
	helper := hostapi.NewFake()
	helper.OnAdopt = func(node string, a hostapi.Adopt) error { return f.fake.Adopt(a.VMID, node) }
	f.Drives = &datasources.Drives{Hosts: helper.Hosts(), Broker: broker}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
		VALUES ('pve-mock', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}')`); err != nil {
		t.Fatal(err)
	}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	var refused *Refusal
	if _, err := f.RecoverIgloo(ctx, id.String(), by); !errors.As(err, &refused) || refused.Code != "node_online" {
		t.Fatalf("recovering from a live node = %v", err)
	}

	// pve-mock stops answering; an admin confirms it is off and recovery runs.
	if _, err := f.pool.Exec(ctx, `UPDATE capacity_nodes SET last_seen = now() - interval '5 minutes', recover_at = now() WHERE node = 'pve-mock'`); err != nil {
		t.Fatal(err)
	}
	if err := f.RecoverNodes(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	ig, _ := f.Get(ctx, id.String())
	c, _ := f.fake.Container(f.vmidOf(t, id))
	if ig.Status != "running" || ig.Node != "pve2" || c.Node != "pve2" || c.Status != "running" || len(helper.Adopted) != 1 {
		t.Fatalf("after recovery: %s (%s) on %q, container %s on %q, adopted %v", ig.Status, ig.Error, ig.Node, c.Status, c.Node, helper.Adopted)
	}
	if err := f.RecoverNodes(ctx); err != nil { // nothing left: recovery ends
		t.Fatal(err)
	}
	var left bool
	if err := f.pool.QueryRow(ctx, `SELECT recover_at IS NOT NULL FROM capacity_nodes WHERE node = 'pve-mock'`).Scan(&left); err != nil || left {
		t.Errorf("recovery still on = %v (%v)", left, err)
	}
}

func TestAnIglooThatCannotBeRecoveredKeepsNobodyDown(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20300, 20399)
	id := f.built(t, &dialled{})
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	helper := hostapi.NewFake()
	helper.OnAdopt = func(node string, a hostapi.Adopt) error {
		if a.VMID == 20399 {
			return errors.New("CT 20399 does not exist")
		}
		return f.fake.Adopt(a.VMID, node)
	}
	broker := &datasources.Broker{Vault: secrets.Fake{},
		Checker: &datasources.Checker{Catalog: datasources.NewCatalog(f.pool, func() []netip.Prefix { return nil }), Access: datasources.NewAccess(f.pool), Fields: driveRules{}, Decode: func(string, any) error { return nil }}}
	f.Drives = &datasources.Drives{Hosts: helper.Hosts(), Broker: broker}
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, recover_at)
		VALUES ('pve-mock', true, 32, 131072, 1000, 0, now(), now() - interval '5 minutes', '{local-zfs}', '{local-zfs}', now()),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', NULL)`)
	broken := f.igloo(t, "broken", "error", 20399, 24*time.Hour)
	f.exec(t, `UPDATE igloos SET node = 'pve-mock', settings_json = '{"igloos.cores": 1, "igloos.memory_mb": 1024, "igloos.disk_gb": 10}' WHERE id = $1`, broken)
	for range 4 {
		if err := f.RecoverNodes(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
	}
	if ig := f.get(t, id); ig.Node != "pve2" || ig.Status != "running" {
		t.Errorf("the good igloo is %s on %s (%s)", ig.Status, ig.Node, ig.Error)
	}
	var note string
	if err := f.pool.QueryRow(ctx, `SELECT drain_note FROM capacity_nodes WHERE node = 'pve-mock'`).Scan(&note); err != nil || !strings.HasPrefix(note, "broken: ") || !strings.Contains(note, "CT 20399 does not exist") {
		t.Errorf("note %q, %v", note, err)
	}
	// It is not tried, and written down, every few seconds.
	if n := f.audits(t, "igloo.recover", "success"); n != 2 {
		t.Errorf("%d tries, want one each", n)
	}
}

func TestALocalDiskWithoutABackupIsNotRecovered(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20400, 20499)
	id := f.built(t, &dialled{})
	f.fake.AddNode("pve2", 32, 128)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs", "backup.storage": "pbs"}
	f.Drives = &datasources.Drives{Hosts: hostapi.NewFake().Hosts()}
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids)
		VALUES ('pve-mock', true, 32, 131072, 1000, 0, now(), now() - interval '5 minutes', '{local-zfs}'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}')`); err != nil {
		t.Fatal(err)
	}
	var refused *Refusal
	if _, err := f.RecoverIgloo(ctx, id.String(), audit.Event{}); !errors.As(err, &refused) || refused.Code != "no_backup" {
		t.Fatalf("a local disk with no backup = %v", err)
	}

	// With a backup, it is adopted and the backup restored there; it enrols again.
	helper := hostapi.NewFake()
	helper.OnAdopt = func(node string, a hostapi.Adopt) error { return f.fake.Adopt(a.VMID, node) }
	f.Drives.Hosts = helper.Hosts()
	vmid := f.vmidOf(t, id)
	if err := f.fake.SetBackupJob(ctx, "iglu-test", url.Values{"storage": {"pbs"}, "vmid": {strconv.Itoa(vmid)}}, false); err != nil {
		t.Fatal(err)
	}
	// Recovering from a backup starts a stopped igloo, so it needs room.
	f.exec(t, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, id)
	other := f.igloo(t, "other", "running", 0, 0)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs", "backup.storage": "pbs", "capacity.max_running_igloos_global": 1}
	if _, err := f.RecoverIgloo(ctx, id.String(), audit.Event{}); !errors.As(err, &refused) || refused.Code != "no_capacity" {
		t.Fatalf("recovering a stopped igloo into a full cluster = %v", err)
	}
	f.exec(t, `DELETE FROM igloos WHERE id = $1`, other)
	f.Frozen = func(context.Context, pgtype.UUID, string) (string, error) { return "stop all", nil }
	if _, err := f.RecoverIgloo(ctx, id.String(), audit.Event{}); !errors.As(err, &refused) || refused.Code != "frozen" {
		t.Fatalf("recovering from a backup under a freeze = %v", err)
	}
	f.Frozen = nil
	ig, err := f.RecoverIgloo(ctx, id.String(), audit.Event{})
	if err != nil || ig.Status != "moving" {
		t.Fatalf("recover = %s, %v", ig.Status, err)
	}
	f.actions.Wait()
	ig, _ = f.Get(ctx, id.String())
	c, _ := f.fake.Container(vmid)
	if ig.Status != "starting" || ig.Node != "pve2" || c.Node != "pve2" || c.Status != "running" || !ig.RestoreFrom.Valid {
		t.Errorf("after recovery from the backup: %s (%s) on %q, container %s on %q", ig.Status, ig.Error, ig.Node, c.Status, c.Node)
	}
}

func TestAQuarantinedIglooIsRecoveredFromSharedStorageAndStaysStopped(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20300, 20399)
	f.Internal = testNetwork.Internal
	id := f.built(t, &dialled{})
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs", "ha.auto_recover": true}
	helper := hostapi.NewFake()
	helper.OnAdopt = func(node string, a hostapi.Adopt) error { return f.fake.Adopt(a.VMID, node) }
	f.Drives = &datasources.Drives{Hosts: helper.Hosts()}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	if _, err := f.Quarantine(ctx, id.String(), "Beaconing", false, by); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
		VALUES ('pve-mock', true, 32, 131072, 1000, 0, now(), now() - interval '5 minutes', '{local-zfs}', '{local-zfs}'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}')`)
	if _, err := f.RecoverIgloo(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	ig, _ := f.Get(ctx, id.String())
	if ig.Status != "quarantined" || ig.Node != "pve2" || len(helper.Adopted) != 1 {
		t.Fatalf("after recovery: %s (%s) on %q, adopted %v", ig.Status, ig.Error, ig.Node, helper.Adopted)
	}
}
