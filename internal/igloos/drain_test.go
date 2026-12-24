package igloos

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/secrets"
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

// migrating is a Proxmox that something happens beside when a move starts.
type migrating struct {
	proxmox.API
	during func(context.Context) error
}

func (m migrating) Migrate(ctx context.Context, r proxmox.MigrateRequest) (string, error) {
	if err := m.during(ctx); err != nil {
		return "", err
	}
	return m.API.Migrate(ctx, r)
}

// A local disk is copied as a whole, which can take hours. Proxmox finishes
// that whether or not Iglu still waits.
func TestAMoveHasTheTimeToCopyAWholeDisk(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	id := f.built(t, &dialled{})
	f.fake.AddNode("pve2", 32, 128)
	f.fake.ShareStorage()
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
		VALUES ('pve-mock', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}')`)
	var given []time.Duration
	f.pve = migrating{API: f.pve, during: func(ctx context.Context) error {
		until, _ := ctx.Deadline()
		given = append(given, time.Until(until))
		return nil
	}}
	if _, err := f.MoveOff(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	// A start moves it first when its node takes nothing.
	f.exec(t, `UPDATE capacity_nodes SET state = 'draining' WHERE node = 'pve2'`)
	for _, act := range []func(context.Context, string, audit.Event) (Igloo, error){f.Stop, f.Start} {
		if _, err := act(ctx, id.String(), audit.Event{}); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
	}
	if len(given) != 2 || slices.Min(given) < longTask {
		t.Errorf("the moves had %v, want two of at least %s", given, longTask)
	}
}

// One igloo that cannot leave does not keep the others.
func TestADrainPassesOverAnIglooThatCannotMove(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	id := f.built(t, &dialled{})
	f.fake.AddNode("pve2", 32, 128)
	f.fake.ShareStorage()
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, state, drain_at)
		VALUES ('pve-mock', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', 'draining', now()),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', 'active', NULL)`)
	big := f.igloo(t, "big", "stopped", 20199, 24*time.Hour)
	f.exec(t, `UPDATE igloos SET node = 'pve-mock', created_at = now() - interval '1 day', settings_json = '{"igloos.cores": 64, "igloos.memory_mb": 262144, "igloos.disk_gb": 10}' WHERE id = $1`, big)
	if err := f.DrainNodes(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if ig := f.get(t, id); ig.Node != "pve2" {
		t.Errorf("the small igloo is on %s", ig.Node)
	}
	var note string
	if err := f.pool.QueryRow(ctx, `SELECT drain_note FROM capacity_nodes WHERE node = 'pve-mock'`).Scan(&note); err != nil || !strings.HasPrefix(note, "big: ") {
		t.Errorf("note %q, %v", note, err)
	}
}

// Nor does a quarantined one whose move starts and then fails, which leaves it as it was.
func TestADrainTriesAQuarantinedIglooAfterTheOthers(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	id := f.built(t, &dialled{})
	f.fake.AddNode("pve2", 32, 128)
	f.fake.ShareStorage()
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, state, drain_at)
		VALUES ('pve-mock', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', 'draining', now()),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', 'active', NULL)`)
	held := f.igloo(t, "held", "quarantined", 20199, 24*time.Hour)
	f.exec(t, `UPDATE igloos SET node = 'pve-mock', created_at = now() - interval '1 day', settings_json = '{"igloos.cores": 1, "igloos.memory_mb": 1024, "igloos.disk_gb": 10}' WHERE id = $1`, held)
	for range 2 {
		if err := f.DrainNodes(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
	}
	if ig := f.get(t, id); ig.Node != "pve2" {
		t.Errorf("the other igloo is on %s", ig.Node)
	}
	if ig := f.get(t, held); ig.Status != "quarantined" {
		t.Errorf("the quarantined one is %s", ig.Status)
	}
}

// cannotMount is a node whose iglu-hostd cannot reach any share.
type cannotMount struct{ hostapi.Host }

func (cannotMount) Mount(context.Context, hostapi.MountRequest) (string, error) {
	return "", &hostapi.Error{Status: 502, Message: "mount error(113): no route to host"}
}

func TestAMoveWaitsUntilTheNewNodeCanMountTheDrives(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	id := f.built(t, &dialled{})
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
		VALUES ('pve-mock', true, 4, 16384, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}')`)
	broker := &datasources.Broker{Vault: secrets.Fake{},
		Checker: &datasources.Checker{Catalog: datasources.NewCatalog(f.pool, func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }), Access: datasources.NewAccess(f.pool), Fields: driveRules{}, Decode: func(string, any) error { return nil }}}
	share, err := broker.Checker.Catalog.Create(ctx, "research", datasources.Draft{Name: "Research", Type: "nfs", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Server: "10.20.1.5", Export: "/research"}, AuthModes: []string{"service"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) VALUES ($1, $2, 'read', 'service')`, id, share.ID)
	node := hostapi.NewFake()
	bad := true
	f.Drives = &datasources.Drives{Broker: broker, Hosts: func(n string) (hostapi.Host, error) {
		h, err := node.Hosts()(n)
		if n == "pve2" && bad {
			return cannotMount{h}, err
		}
		return h, err
	}}

	var refused *Refusal
	if _, err := f.MoveOff(ctx, id.String(), audit.Event{}); !errors.As(err, &refused) || !strings.Contains(refused.Message, "cannot mount Research") {
		t.Fatalf("a move to a node that cannot mount = %v", err)
	}
	if ig, _ := f.Get(ctx, id.String()); ig.Status != "running" || ig.Node != "pve-mock" || len(f.fake.Migrated) != 0 {
		t.Fatalf("after a refused move: %s on %q, moves %v", ig.Status, ig.Node, f.fake.Migrated)
	}
	bad = false
	if _, err := f.MoveOff(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if ig, _ := f.Get(ctx, id.String()); ig.Node != "pve2" {
		t.Errorf("after the share answered: %s on %q (%s)", ig.Status, ig.Node, ig.Error)
	}
}

// A quarantined igloo on a draining node holds the drain while it runs, and
// moves, still quarantined, once security has stopped it (spec §15.3).
func TestADrainHoldsOnARunningQuarantinedIglooAndMovesAStoppedOne(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	f.Internal = testNetwork.Internal
	id := f.built(t, &dialled{})
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	if _, err := f.Quarantine(ctx, id.String(), "Beaconing", false, by); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, state, drain_at)
		VALUES ('pve-mock', true, 4, 16384, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', 'draining', now()),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', 'active', NULL)`)
	drain := func() (state, note string) {
		t.Helper()
		if err := f.DrainNodes(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
		if err := f.pool.QueryRow(ctx, `SELECT state, drain_note FROM capacity_nodes WHERE node = 'pve-mock'`).Scan(&state, &note); err != nil {
			t.Fatal(err)
		}
		return state, note
	}
	if state, note := drain(); state != "draining" || !strings.Contains(note, "quarantined and still running") || len(f.fake.Migrated) != 0 {
		t.Fatalf("with it running: %s, %q, moves %v", state, note, f.fake.Migrated)
	}

	ig, err := f.Quarantine(ctx, id.String(), "Node maintenance", true, by)
	if err != nil || !strings.HasSuffix(QuarantineOf(ig).Snapshots[len(QuarantineOf(ig).Snapshots)-1], "-stopped") {
		t.Fatalf("stopping it = %+v %v", QuarantineOf(ig), err)
	}
	drain()
	ig, _ = f.Get(ctx, id.String())
	if ig.Status != "quarantined" || ig.Node != "pve2" || !ig.NetworkCutAt.Valid {
		t.Fatalf("after the move: %s (%s) on %q, cut %v", ig.Status, ig.Error, ig.Node, ig.NetworkCutAt.Valid)
	}
	if state, _ := drain(); state != "maintenance" {
		t.Errorf("the emptied node is %s", state)
	}
}
