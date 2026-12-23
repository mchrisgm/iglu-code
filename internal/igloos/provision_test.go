package igloos

import (
	"context"
	"encoding/json"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/metrics/metricstest"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
)

var testNetwork = network.Config{
	Subnet:   netip.MustParsePrefix("10.77.0.0/24"),
	Bridge:   "vmbr1",
	Gateway:  netip.MustParseAddr("10.77.0.1"),
	Internal: netip.MustParseAddr("10.77.0.2"),
	DNS:      netip.MustParseAddr("10.77.0.1"),
}

// provisioning adds the registered template base 2026.12.1 (container 9000)
// and gives the owner a Microsoft sign-in name.
func (f *fixture) provisioning(t *testing.T) *Provisioner {
	t.Helper()
	ctx := context.Background()
	kind := KindContainer
	if f.vm {
		kind = KindLinuxVM
		f.fake.AddVMTemplate(9000)
	}
	if f.windows {
		kind = KindWindowsVM
	}
	if err := store.New(f.pool).UpsertTemplate(ctx, store.UpsertTemplateParams{
		ID: "base", Version: "2026.12.1", Name: "Base", Flavour: "base", Status: "current", Vmid: 9000, Kind: pgtype.Text{String: kind, Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
	if f.windows {
		f.exec(t, `UPDATE templates SET apps = '{desktop}'`)
	}
	if _, err := f.pool.Exec(ctx, "INSERT INTO identities (provider, subject, user_id, login) VALUES ('microsoft', 'oid-olga', $1, 'olga@firm.example')", f.owner); err != nil {
		t.Fatal(err)
	}
	return NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
}

// queue asks for an igloo of the given size on a template version.
func (f *fixture) queue(t *testing.T, name, version string, settings map[string]any) pgtype.UUID {
	t.Helper()
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	var owner pgtype.UUID
	if err := owner.Scan(f.owner); err != nil {
		t.Fatal(err)
	}
	id, err := store.New(f.pool).InsertIgloo(context.Background(), store.InsertIglooParams{
		OwnerID: owner, Name: name, TemplateID: "base", TemplateVersion: version, SettingsJson: raw,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func size(cores, memoryMB, diskGB int, docker bool) map[string]any {
	return map[string]any{"igloos.cores": cores, "igloos.memory_mb": memoryMB, "igloos.disk_gb": diskGB, "features.docker": docker}
}

func (f *fixture) vmidOf(t *testing.T, id pgtype.UUID) int {
	t.Helper()
	var vmid int
	if err := f.pool.QueryRow(context.Background(), "SELECT vmid FROM igloos WHERE id = $1", id).Scan(&vmid); err != nil {
		t.Fatal(err)
	}
	return vmid
}

func (f *fixture) events(t *testing.T, id pgtype.UUID, kind string) []map[string]any {
	t.Helper()
	rows, err := f.pool.Query(context.Background(), "SELECT data_json FROM igloo_events WHERE igloo_id = $1 AND kind = $2 ORDER BY id", id, kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var m map[string]any
		if err := rows.Scan(&m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestAQueuedIglooIsBuiltIsolatedAndStarted(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p := f.provisioning(t)
	id := f.queue(t, "risk-model", "2026.12.1", size(2, 4096, 20, false))
	waited, cloned := metricstest.Total(metrics.QueueWait), metricstest.Total(metrics.ProvisionDuration, "step", "clone")

	if took, err := p.Next(ctx); err != nil || !took {
		t.Fatalf("Next = %v, %v", took, err)
	}
	// Other tests build igloos at the same time, so at least one more.
	if metricstest.Total(metrics.QueueWait) < waited+1 || metricstest.Total(metrics.ProvisionDuration, "step", "clone") < cloned+1 {
		t.Error("the queue wait and the clone step were not observed for /metrics")
	}
	if status, reason := f.statusOf(t, id); status != "starting" {
		t.Fatalf("status %s (%s)", status, reason)
	}
	var short, ip, node, detail string
	if err := f.pool.QueryRow(ctx, "SELECT short_id, host(ip), node, status_detail FROM igloos WHERE id = $1", id).Scan(&short, &ip, &node, &detail); err != nil {
		t.Fatal(err)
	}
	if detail != "Waiting for the igloo to check in" {
		t.Errorf("detail %q", detail)
	}
	if ip != "10.77.0.3" || node != proxmox.FakeNode {
		t.Errorf("ip %s on node %q", ip, node)
	}
	ct, ok := f.fake.Container(20000)
	if !ok {
		t.Fatal("no container 20000")
	}
	want := map[string]string{
		"hostname": "iglu-risk-model", "cores": "2", "memory": "4096", "swap": "2048", "onboot": "0", "unprivileged": "1",
		"description": "Iglu igloo " + id.String() + " owner olga@firm.example",
		"tags":        "iglu;iglu-" + short + ";owner-" + strings.ReplaceAll(f.owner, "-", "")[:8],
		"net0":        "name=eth0,bridge=vmbr1,hwaddr=" + strings.ToUpper(network.MAC(id).String()) + ",ip=10.77.0.3/24,gw=10.77.0.1,firewall=1",
		"nameserver":  "10.77.0.1",
	}
	for k, v := range want {
		if got := ct.Config.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if ct.Config.Has("features") {
		t.Errorf("features %q without docker", ct.Config.Get("features"))
	}
	if ct.Status != "running" || ct.Pool != "iglu" || ct.Disks["rootfs"] != "20G" {
		t.Errorf("status %s, pool %q, rootfs %s", ct.Status, ct.Pool, ct.Disks["rootfs"])
	}
	if ct.Firewall.Get("enable") != "1" || ct.Firewall.Get("policy_in") != "DROP" || len(ct.Rules) != len(network.Baseline(testNetwork, id)) {
		t.Errorf("firewall %v with %d rules", ct.Firewall, len(ct.Rules))
	}
	var steps []string
	for _, e := range f.events(t, id, "provision.step") {
		if _, timed := e["ms"].(float64); !timed {
			t.Errorf("step without a duration: %v", e)
		}
		steps = append(steps, e["step"].(string))
	}
	if got := strings.Join(steps, ","); got != "address,clone,configure,resize,firewall,start" {
		t.Errorf("steps %s", got)
	}
	if took, err := p.Next(ctx); err != nil || took {
		t.Errorf("an empty queue gave %v, %v", took, err)
	}
}

// §7.1: a full subnet tells the admins once an hour, not only the owner.
func TestAFullSubnetAlertsTheAdminsOnceAnHour(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p := f.provisioning(t)
	p.network.Subnet = netip.MustParsePrefix("10.77.0.0/30") // the gateway, Iglu and the broadcast: nothing left
	var admin string
	if err := f.pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Ada') RETURNING id::text`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	f.Notices = notify.New(f.pool)
	f.Admins = func(context.Context) ([]string, error) { return []string{admin}, nil }
	f.Now = func() time.Time { return time.Date(2026, 3, 2, 9, 30, 0, 0, time.UTC) }
	for _, name := range []string{"one", "two"} {
		id := f.queue(t, name, "2026.12.1", size(1, 2048, 10, false))
		if _, err := p.Next(ctx); err != nil {
			t.Fatal(err)
		}
		if status, reason := f.statusOf(t, id); status != "error" || !strings.Contains(reason, "no free addresses") {
			t.Fatalf("status %s (%s)", status, reason)
		}
	}
	var got int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = $2", admin, notify.AddressPoolFull).Scan(&got); err != nil || got != 1 {
		t.Errorf("admin alerts %d, %v", got, err)
	}
}

func TestDockerTurnsOnNestingAndSwapStopsAt4GB(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p := f.provisioning(t)
	f.queue(t, "builder", "2026.12.1", size(4, 16384, 40, true))
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	ct, _ := f.fake.Container(20000)
	if ct.Config.Get("features") != "nesting=1" || ct.Config.Get("swap") != "4096" {
		t.Errorf("features %q, swap %s", ct.Config.Get("features"), ct.Config.Get("swap"))
	}
}

// Proxmox lets no API token set keyctl, which docker needs (spec §12.2).
func TestTheNodesHelperSetsKeyctlForDockerAndClearsItWithDocker(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p := f.provisioning(t)
	helper := hostapi.NewFake()
	helper.OnDocker = func(d hostapi.Docker) error { return f.fake.SetDocker(d.VMID, d.On) }
	broker := &datasources.Broker{Vault: secrets.Fake{},
		Checker: &datasources.Checker{Catalog: datasources.NewCatalog(f.pool, func() []netip.Prefix { return nil }), Access: datasources.NewAccess(f.pool), Fields: driveRules{}, Decode: func(string, any) error { return nil }}}
	f.Drives = &datasources.Drives{Hosts: helper.Hosts(), Broker: broker}
	id := f.queue(t, "builder", "2026.12.1", size(4, 8192, 40, true))
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	features := func() string { ct, _ := f.fake.Container(20000); return ct.Config.Get("features") }
	if got := features(); got != "nesting=1,keyctl=1" {
		t.Fatalf("features %q with docker", got)
	}

	ig, _ := f.Get(ctx, id.String())
	have, err := f.fake.Config(ctx, proxmox.FakeNode, 20000)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.resize(ctx, ig, sizes{Cores: 2, MemoryMB: 4096, DiskGB: 40}, have); err != nil {
		t.Fatal(err)
	}
	if ct, _ := f.fake.Container(20000); features() != "" || ct.Config.Get("cores") != "2" {
		t.Errorf("without docker: features %q, cores %s", features(), ct.Config.Get("cores"))
	}
}

func TestATemplateFeatureIsRemovedWithoutDocker(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p := f.provisioning(t)
	if err := f.fake.Configure(ctx, proxmox.FakeNode, 9000, url.Values{"features": {"nesting=1"}}); err != nil {
		t.Fatal(err)
	}
	f.queue(t, "plain", "2026.12.1", size(1, 2048, 10, false))
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if ct, _ := f.fake.Container(20000); ct.Config.Has("features") {
		t.Errorf("features %q kept", ct.Config.Get("features"))
	}
}

func TestTheQueueIsFirstInFirstOut(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p := f.provisioning(t)
	first := f.queue(t, "first", "2026.12.1", size(1, 2048, 10, false))
	second := f.queue(t, "second", "2026.12.1", size(1, 2048, 10, false))
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if status, _ := f.statusOf(t, second); status != "queued" {
		t.Errorf("the later igloo went first: %s", status)
	}
	if status, _ := f.statusOf(t, first); status != "starting" {
		t.Errorf("first is %s", status)
	}
}

func TestWorkersNeverTakeTheSameIgloo(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p := f.provisioning(t)
	const n = 6
	ids := make([]pgtype.UUID, n)
	for i := range ids {
		ids[i] = f.queue(t, "igloo-"+string(rune('a'+i)), "2026.12.1", size(1, 2048, 10, false))
	}
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if _, err := p.Next(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	seen := map[int]bool{}
	for _, id := range ids {
		if status, reason := f.statusOf(t, id); status != "starting" {
			t.Errorf("%s is %s (%s)", id, status, reason)
		}
		v := f.vmidOf(t, id)
		if seen[v] {
			t.Errorf("container %d used twice", v)
		}
		seen[v] = true
	}
}

func TestAnIglooThatCannotBeBuiltSaysWhy(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		setup   func(t *testing.T, f *fixture)
		version string
		reason  string
	}{
		{name: "unknown version", version: "2099.1.1", reason: "Template base 2099.1.1 is not registered"},
		{name: "blocked", version: "2026.12.1", reason: "Template base 2026.12.1 is blocked",
			setup: func(t *testing.T, f *fixture) {
				if _, err := f.pool.Exec(ctx, "UPDATE templates SET status = 'blocked'"); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "container gone", version: "2026.12.1", reason: "number 9001 is not on the cluster",
			setup: func(t *testing.T, f *fixture) {
				if _, err := f.pool.Exec(ctx, "UPDATE templates SET vmid = 9001"); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "privileged", version: "2026.12.1", reason: "privileged",
			setup: func(t *testing.T, f *fixture) {
				if err := f.fake.Configure(ctx, proxmox.FakeNode, 9000, url.Values{"delete": {"unprivileged"}}); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "no size", version: "2026.12.1", reason: "igloos.cores"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			p := f.provisioning(t)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			settings := size(1, 2048, 10, false)
			if tc.name == "no size" {
				delete(settings, "igloos.cores")
			}
			id := f.queue(t, "doomed", tc.version, settings)
			if took, err := p.Next(ctx); err != nil || !took {
				t.Fatalf("Next = %v, %v", took, err)
			}
			status, reason := f.statusOf(t, id)
			if status != "error" || !strings.Contains(reason, tc.reason) {
				t.Errorf("status %s, reason %q, want it to mention %q", status, reason, tc.reason)
			}
			if failed := f.events(t, id, "provision.failed"); len(failed) != 1 || failed[0]["error"] != reason {
				t.Errorf("failure events %v", failed)
			}
		})
	}
}

func TestACheckedInIglooIsFinishedBeforeTheNextOneIsBuilt(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, p := f.enrolled(t, &dialled{})
	queued := f.queue(t, "next-in-line", "2026.12.1", size(1, 2048, 10, false))

	if took, err := p.Next(ctx); err != nil || !took {
		t.Fatalf("Next = %v, %v", took, err)
	}
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Errorf("the checked-in igloo is %s (%s)", status, reason)
	}
	if status, _ := f.statusOf(t, queued); status != "queued" {
		t.Errorf("the queued igloo is %s, want it to wait", status)
	}
}

// A practice igloo is tagged so an emergency stop's tag scope can drill on
// practice igloos alone (spec §29.3).
func TestAPracticeIglooIsTagged(t *testing.T) {
	ip := netip.MustParseAddr("10.77.0.3")
	plan := store.ProvisionPlanRow{OwnerID: pgtype.UUID{Valid: true}, ShortID: pgtype.Text{String: "abc", Valid: true}, Ip: &ip}
	for practice, want := range map[bool]bool{true: true, false: false} {
		plan.Practice = practice
		tags := guestConfig(testNetwork, plan, sizes{}, map[string]string{"rootfs": ""}).Get("tags")
		if strings.Contains(tags, ";iglu-practice") != want {
			t.Errorf("practice %v: tags %q", practice, tags)
		}
	}
}
