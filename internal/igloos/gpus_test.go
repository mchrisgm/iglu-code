package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const testDriver = "580.105.08"

const (
	t4      = "0000:3b:00.0" // on pve-mock
	a100    = "0000:3b:00.0" // on pve2, as is the next
	forVMs  = "0000:d8:00.0"
	bigCard = "A100-PCIE-40GB"
)

// cards gives the cluster two nodes with GPUs: a Tesla T4 on pve-mock, and on
// pve2 a card that can be split and one that is kept for virtual machines.
func (f *fixture) cards(t *testing.T) *hostapi.Fake {
	t.Helper()
	node := hostapi.NewFake()
	node.Cards = map[string]hostapi.GPUs{
		"pve-mock": {Driver: testDriver, Cards: []hostapi.GPU{{PCI: t4, Model: "Tesla T4", MemoryMB: 16384, Bound: "nvidia"}}},
		"pve2": {Driver: testDriver, Cards: []hostapi.GPU{
			{PCI: a100, Model: bigCard, MemoryMB: 40960, Bound: "nvidia", MIG: "off"},
			{PCI: forVMs, Model: "Tesla V100", Bound: "vfio-pci"},
		}},
	}
	node.OnGPUs = func(_ string, g hostapi.GuestGPUs) error {
		var names []string
		for _, r := range g.GPUs {
			names = append(names, r.PCI+r.Slice)
		}
		return f.fake.PassGPUs(g.VMID, names)
	}
	f.Drives = &datasources.Drives{Hosts: node.Hosts(), Broker: &datasources.Broker{Vault: secrets.Fake{}, Checker: &datasources.Checker{
		Catalog: datasources.NewCatalog(f.pool, func() []netip.Prefix { return nil }), Access: datasources.NewAccess(f.pool), Fields: driveRules{}, Decode: func(string, any) error { return nil }}}}
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, template_vmids)
		VALUES ('pve-mock', true, 16, 65536, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', '{9000}'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}', '{}')`)
	f.exec(t, `UPDATE templates SET gpu_driver = $1`, testDriver)
	f.look(t)
	return node
}

func (f *fixture) look(t *testing.T) {
	t.Helper()
	if err := f.TendGPUs(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) card(t *testing.T, node, pci string) store.Gpu {
	t.Helper()
	all, err := store.New(f.pool).GPUs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range all {
		if g.Node == node && g.PciAddress == pci {
			return g
		}
	}
	t.Fatalf("no card %s on %s", pci, node)
	return store.Gpu{}
}

// use has an admin choose what a card is for, and Iglu carry it out.
func (f *fixture) use(t *testing.T, node, pci, mode, profile string) {
	t.Helper()
	if err := f.SetGPUMode(context.Background(), audit.Event{}, f.card(t, node, pci).ID.String(), mode, profile); err != nil {
		t.Fatal(err)
	}
	f.look(t)
	if g := f.card(t, node, pci); g.State != "ready" && (mode != GPUSlices || profile != "") {
		t.Fatalf("the card is %s: %s", g.State, g.StateReason)
	}
}

func asking(mode, model string) map[string]json.RawMessage {
	return map[string]json.RawMessage{"igloos.cores": json.RawMessage("1"), "igloos.memory_mb": json.RawMessage("2048"), "igloos.disk_gb": json.RawMessage("8"),
		"gpu.mode": json.RawMessage(`"` + mode + `"`), "gpu.models": json.RawMessage(`["` + model + `"]`), "gpu.max_per_igloo": json.RawMessage("1")}
}

// asks changes what a stopped igloo asks for.
func (f *fixture) asks(t *testing.T, id pgtype.UUID, mode, model string) {
	t.Helper()
	raw, err := json.Marshal(asking(mode, model))
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || $2::jsonb WHERE id = $1`, id, raw)
}

func (f *fixture) restarted(t *testing.T, id pgtype.UUID) Igloo {
	t.Helper()
	ctx := context.Background()
	if f.get(t, id).Status == "running" {
		_, err := f.Stop(ctx, id.String(), audit.Event{})
		f.done(t, id, err, "stopped")
	}
	ig, err := f.Start(ctx, id.String(), audit.Event{})
	if ig.WaitAction.Valid {
		t.Fatal(ig.WaitReason)
	}
	return f.done(t, id, err, "running")
}

func (f *fixture) offers(t *testing.T) map[string]GPUOffer {
	t.Helper()
	all, err := f.GPUOffers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]GPUOffer{}
	for _, o := range all {
		out[o.Mode+" "+o.Model] = o
	}
	return out
}

func TestAnIglooHasItsGPUWhileItRuns(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	node := f.cards(t)
	f.use(t, "pve-mock", t4, GPUShared, "")
	f.asks(t, id, GPUShared, "Tesla T4")

	ig := f.restarted(t, id)
	if got := f.guest(t, id).Config.Get("dev0"); ig.Node != "pve-mock" || !strings.Contains(got, t4) {
		t.Fatalf("on %s with dev0 %q", ig.Node, got)
	}
	var g struct {
		Mode, Model string
		Count       int
	}
	if err := json.Unmarshal(ig.GpuJson, &g); err != nil || g.Mode != GPUShared || g.Model != "Tesla T4 (shared)" || g.Count != 1 {
		t.Errorf("counted as %s, %v", ig.GpuJson, err)
	}
	if o := f.offers(t)["shared Tesla T4"]; o.Free != 3 || o.Total != 4 || o.MemoryMB != 4096 || o.Driver != testDriver {
		t.Errorf("offered %+v", o)
	}
	// A restart keeps the card.
	_, err := f.Restart(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "running")
	if got := node.GuestGPUs(f.vmidOf(t, id)); len(got) != 1 {
		t.Errorf("after a restart it has %v", got)
	}

	_, err = f.Stop(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "stopped")
	if o := f.offers(t)["shared Tesla T4"]; o.Free != 4 {
		t.Errorf("a stopped igloo holds a GPU: %+v", o)
	}
	f.asks(t, id, GPUNone, "")
	f.restarted(t, id)
	if c := f.guest(t, id); c.Config.Has("dev0") || hasGPU(f.get(t, id)) {
		t.Errorf("it still has %q (%s)", c.Config.Get("dev0"), f.get(t, id).GpuJson)
	}
}

func TestIgloosQueueForTheSameGPU(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	f.cards(t)
	f.use(t, "pve2", a100, GPUSlices, "")
	f.use(t, "pve2", a100, GPUSlices, "3g.40gb")
	model := bigCard + " 3g.40gb"
	if o := f.offers(t)["mig "+model]; o.Total != 2 || o.Free != 2 || o.Most != 2 {
		t.Fatalf("offered %+v", o)
	}
	f.asks(t, id, GPUSlices, model)
	if ig := f.restarted(t, id); ig.Node != "pve2" {
		t.Fatalf("on %s, away from the slices", ig.Node)
	}
	create := func(name string, settings map[string]json.RawMessage) Igloo {
		t.Helper()
		ig, err := f.Create(ctx, audit.Event{Actor: audit.Actor{UserID: f.owner}}, NewIgloo{Owner: f.owner, Name: name, Template: "base", MaxIgloos: 9, MaxRunning: 9, Settings: settings})
		if err != nil {
			t.Fatal(err)
		}
		return ig
	}
	if ig := create("second", asking(GPUSlices, model)); ig.Status != "queued" || !hasGPU(f.get(t, ig.ID)) {
		t.Fatalf("the second slice: %s (%s), %s", ig.Status, ig.WaitReason, ig.GpuJson)
	}
	third := create("third", asking(GPUSlices, model))
	if third.Status != "waiting" || !strings.Contains(third.WaitReason, "no free "+model) {
		t.Fatalf("with no slice left: %s (%s)", third.Status, third.WaitReason)
	}
	fourth := create("fourth", asking(GPUSlices, model))
	if fourth.Status != "waiting" || !strings.Contains(fourth.WaitReason, "earlier go first") {
		t.Errorf("behind the third: %s (%s)", fourth.Status, fourth.WaitReason)
	}
	if at, err := f.Positions(ctx); err != nil || at[third.ID.String()] != 1 || at[fourth.ID.String()] != 2 {
		t.Errorf("places in the queue: %v, %v", at, err)
	}
	if ig := create("without", asking(GPUNone, "")); ig.Status != "queued" {
		t.Errorf("one that asks for no GPU waits too: %s", ig.WaitReason)
	}
	if err := f.AdmitWaiting(ctx); err != nil || f.get(t, third.ID).Status != "waiting" {
		t.Fatalf("let in without a slice: %v", err)
	}
	_, err := f.Stop(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "stopped")
	if err := f.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	if ig := f.get(t, third.ID); ig.Status != "queued" || !hasGPU(ig) {
		t.Errorf("after the first stopped: %s (%s)", ig.Status, ig.WaitReason)
	}
	// The first cannot take its slice back, and its container must not start with it.
	ig, err := f.Start(ctx, id.String(), audit.Event{})
	if err != nil || !ig.WaitAction.Valid {
		t.Errorf("started without a free slice: %s, %v", ig.Status, err)
	}
}

func TestACardIsNotGivenTwice(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	f.cards(t)
	f.use(t, "pve2", forVMs, GPUDedicated, "")
	q := store.New(f.pool)
	units, err := f.gpuUnits(ctx, q, id)
	if err != nil || len(units) != 1 {
		t.Fatalf("%v, %v", units, err)
	}
	p := placement{node: "pve2", gpus: units}
	other := f.igloo(t, "other", "starting", 0, 0)
	if err := f.allocate(ctx, q, other, p); err != nil {
		t.Fatal(err)
	}
	if err := f.allocate(ctx, q, id, p); refusal(err) != "no_node" {
		t.Errorf("the same card again: %v", err)
	}
	if err := f.allocate(ctx, q, other, p); err != nil {
		t.Errorf("its own card again: %v", err)
	}
}

func TestSettingsMustFitAGPUThereIs(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.built(t, &dialled{})
	f.cards(t)
	f.use(t, "pve-mock", t4, GPUShared, "")
	f.use(t, "pve2", forVMs, GPUDedicated, "")
	two := asking(GPUShared, "Tesla T4")
	two["gpu.max_per_igloo"] = json.RawMessage("2")
	several := asking(GPUShared, "Tesla T4")
	several["gpu.models"] = json.RawMessage(`["Tesla T4", "Tesla V100"]`)
	for name, c := range map[string]struct {
		settings map[string]json.RawMessage
		change   string
		want     string
	}{
		"fits":               {asking(GPUShared, "Tesla T4"), "", ""},
		"none":               {asking(GPUNone, ""), "", ""},
		"two on one node":    {two, "", "gpu_none"},
		"several models":     {several, "", "gpu_choice"},
		"an unused card":     {asking(GPUSlices, bigCard), "", "gpu_none"},
		"whole in container": {asking(GPUDedicated, "Tesla T4"), "", "gpu_kind"},
		"shared in a VM":     {asking(GPUShared, "Tesla T4"), `UPDATE templates SET kind = 'vm_linux'`, "gpu_kind"},
		"whole in Windows":   {asking(GPUDedicated, "Tesla V100"), `UPDATE templates SET kind = 'vm_windows'`, ""},
		"no GPU software":    {asking(GPUShared, "Tesla T4"), `UPDATE templates SET kind = 'lxc', gpu_driver = ''`, "gpu_template"},
	} {
		if c.change != "" {
			f.exec(t, c.change)
		}
		if err := f.checkGPU(ctx, "base", "2026.12.1", c.settings); refusal(err) != c.want {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		f.exec(t, `UPDATE templates SET kind = 'lxc', gpu_driver = $1`, testDriver)
	}
}

// NVIDIA's libraries in the container must be of the node's driver version.
func TestAContainerWaitsForANodeWithItsDriver(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	f.cards(t)
	f.use(t, "pve-mock", t4, GPUShared, "")
	f.exec(t, `UPDATE templates SET gpu_driver = '570.1.1'`)
	f.asks(t, id, GPUShared, "Tesla T4")
	_, err := f.Stop(context.Background(), id.String(), audit.Event{})
	f.done(t, id, err, "stopped")
	ig, err := f.Start(context.Background(), id.String(), audit.Event{})
	if err != nil || !strings.Contains(ig.WaitReason, "GPU driver "+testDriver+", not 570.1.1") {
		t.Errorf("waits because %q, %v", ig.WaitReason, err)
	}
}

func TestAFailedStartGivesTheGPUBack(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	node := f.cards(t)
	f.use(t, "pve-mock", t4, GPUShared, "")
	f.asks(t, id, GPUShared, "Tesla T4")
	_, err := f.Stop(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "stopped")
	node.OnGPUs = func(string, hostapi.GuestGPUs) error { return errors.New("pct set failed") }
	_, err = f.Start(ctx, id.String(), audit.Event{})
	if ig := f.done(t, id, err, "error"); !strings.Contains(ig.Error, "GPU could not be set") || hasGPU(ig) {
		t.Errorf("%q, holding %s", ig.Error, ig.GpuJson)
	}
	if o := f.offers(t)["shared Tesla T4"]; o.Free != 4 {
		t.Errorf("offered %+v", o)
	}
}

// Proxmox moves no virtual machine that has a card of its node, nor keeps its
// memory, so Iglu takes the card out first and gives it one on the new node.
func TestAVirtualMachineWithAGPUIsSavedAndMovedWithoutIt(t *testing.T) {
	ctx := context.Background()
	f, id := builtVM(t, &dialled{})
	node := f.cards(t)
	f.exec(t, `DELETE FROM gpus WHERE node = 'pve-mock'`) // else it keeps the name nvidia-smi gave it
	node.Cards["pve-mock"] = hostapi.GPUs{Cards: []hostapi.GPU{{PCI: t4, Model: "Tesla V100", Bound: "vfio-pci"}}}
	f.look(t)
	f.use(t, "pve-mock", t4, GPUDedicated, "")
	f.keepPrograms(t, id)
	f.asks(t, id, GPUDedicated, "Tesla V100")
	if ig := f.restarted(t, id); ig.Node != "pve-mock" || !f.guest(t, id).Config.Has("hostpci0") {
		t.Fatalf("on %s with %q", ig.Node, f.guest(t, id).Config.Get("hostpci0"))
	}
	_, err := f.Finish(ctx, id.String(), Finish{Keep: 5, Anyway: true}, audit.Event{})
	if ig := f.done(t, id, err, "saved"); ig.ProgramsPoint.Valid {
		t.Error("its programs were saved, which Proxmox cannot do")
	}
	f.restarted(t, id)

	// Without a card elsewhere it leaves its node all the same, and waits for one.
	f.exec(t, `UPDATE capacity_nodes SET state = 'draining', drain_at = now() WHERE node = 'pve-mock'`)
	_, err = f.MoveOff(ctx, id.String(), audit.Event{})
	if ig := f.done(t, id, err, "stopped"); ig.Node != "pve2" || ig.WaitAction.String != "start" || !strings.Contains(ig.WaitReason, "pve2 (no Tesla V100)") || hasGPU(ig) {
		t.Fatalf("on %s, waiting because %q, with %s", ig.Node, ig.WaitReason, ig.GpuJson)
	}
	f.use(t, "pve2", forVMs, GPUDedicated, "")
	err = f.AdmitWaiting(ctx)
	if ig := f.done(t, id, err, "running"); ig.Node != "pve2" || !strings.Contains(f.guest(t, id).Config.Get("hostpci0"), forVMs) {
		t.Fatalf("on %s with %q", ig.Node, f.guest(t, id).Config.Get("hostpci0"))
	}
	// With one there it goes on running, though not while it moves.
	f.exec(t, `UPDATE capacity_nodes SET state = 'active'`)
	_, err = f.MoveOff(ctx, id.String(), audit.Event{})
	ig := f.done(t, id, err, "running")
	if got := f.guest(t, id).Config.Get("hostpci0"); ig.Node != "pve-mock" || !strings.Contains(got, t4) || strings.HasSuffix(f.fake.Migrated[len(f.fake.Migrated)-1], "+") {
		t.Errorf("on %s with %q, moves %v", ig.Node, got, f.fake.Migrated)
	}
	if o := f.offers(t)["dedicated Tesla V100"]; o.Free != 1 || o.Total != 2 || o.Most != 1 || o.Driver != "" {
		t.Errorf("offered %+v", o)
	}
}

// The database takes the cards back, so no way of stopping can forget to.
func TestAnIglooUnderReviewGivesItsGPUBackOnceItIsStopped(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	f.cards(t)
	f.use(t, "pve-mock", t4, GPUShared, "")
	f.asks(t, id, GPUShared, "Tesla T4")
	free := func(want int, when string) {
		t.Helper()
		if o := f.offers(t)["shared Tesla T4"]; o.Free != want {
			t.Errorf("%s: %+v", when, o)
		}
	}
	f.restarted(t, id)
	_, err := f.Stop(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "stopped")
	f.exec(t, `UPDATE igloos SET status = 'error' WHERE id = $1`, id)
	free(4, "stopped, then in error")
	f.exec(t, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, id)
	f.restarted(t, id)

	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	if _, err := f.Quarantine(ctx, id.String(), "Beaconing", false, by); err != nil {
		t.Fatal(err)
	}
	free(3, "under review and running")
	if ig, err := f.Quarantine(ctx, id.String(), "Beaconing", true, by); err != nil || hasGPU(f.get(t, id)) {
		t.Fatalf("%s, %v", ig.GpuJson, err)
	}
	free(4, "under review and stopped")
}

func TestThePolicyDecidesAboutAGPUAtEachStart(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	may := ents{"igloos.cores": "8", "igloos.memory_mb": "8192", "igloos.disk_gb": "50", "features.sudo": "true",
		"gpu.mode": `"shared"`, "gpu.models": `["Tesla*"]`, "gpu.max_per_igloo": "1"}
	id, _, r := f.running(t, may)
	f.Entitlements, f.Notices = may, notify.New(f.pool)
	f.cards(t)
	f.use(t, "pve-mock", t4, GPUShared, "")
	f.asks(t, id, GPUShared, "Tesla T4")
	restart := func() Igloo {
		t.Helper()
		_, err := f.Restart(ctx, id.String(), audit.Event{})
		return f.done(t, id, err, "running")
	}
	// A move gives it no card that it has not been given at a start.
	_, err := f.MoveOff(ctx, id.String(), audit.Event{})
	if ig := f.done(t, id, err, "running"); hasGPU(ig) {
		t.Errorf("moved to %s and given %s", ig.Node, ig.GpuJson)
	}
	if ig := restart(); !hasGPU(ig) || ig.Node != "pve-mock" {
		t.Fatalf("restarted on %s with %s after its owner asked for a GPU", ig.Node, ig.GpuJson)
	}

	may["gpu.models"] = `["A100*"]`
	now := time.Now()
	f.Now = func() time.Time { return now }
	pass := func() {
		t.Helper()
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
	}
	pass()
	pass()
	if got := f.told(t, notify.IglooGPUSoon); len(got) != 1 || f.get(t, id).Status != "running" {
		t.Fatalf("when the policy changed: told %v, %s", got, f.get(t, id).Status)
	}
	// Given back and taken away again, it is warned again.
	may["gpu.models"] = `["Tesla*"]`
	pass()
	now = now.Add(31 * time.Minute)
	f.exec(t, `UPDATE capacity_nodes SET last_seen = now() + interval '1 day'`)
	may["gpu.models"] = `["A100*"]`
	pass()
	if got := f.told(t, notify.IglooGPUSoon); len(got) != 2 || f.get(t, id).Status != "running" {
		t.Fatalf("when the policy changed again: told %v, %s", got, f.get(t, id).Status)
	}
	pass()
	f.done(t, id, nil, "saved")
	if got := f.told(t, notify.IglooGPUStopped); len(got) != 1 {
		t.Errorf("told %v", got)
	}
	f.asks(t, id, GPUShared, "Tesla T4") // as if it had stopped before the policy changed
	if ig := f.restarted(t, id); hasGPU(ig) {
		t.Errorf("started with %s", ig.GpuJson)
	}
}

func TestANodeWithoutItsHelperGivesNoGPUs(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	node := f.cards(t)
	f.use(t, "pve2", a100, GPUSlices, "")
	f.use(t, "pve2", a100, GPUSlices, "3g.40gb")
	f.asks(t, id, GPUSlices, bigCard+" 3g.40gb")
	f.restarted(t, id)
	works := f.Drives.Hosts
	f.Drives.Hosts = func(string) (hostapi.Host, error) { return nil, errors.New("connection refused") }
	f.look(t)
	if g := f.card(t, "pve2", a100); g.State != "not_ready" || !strings.Contains(g.StateReason, "connection refused") || !hasGPU(f.get(t, id)) {
		t.Errorf("%s (%s), igloo with %s", g.State, g.StateReason, f.get(t, id).GpuJson)
	}
	// Its restart also made the card forget its slices, which the igloo is still down for.
	node.Cards["pve2"].Cards[0].Slices = nil
	f.Drives.Hosts = works
	f.look(t)
	if g := f.card(t, "pve2", a100); g.State != "ready" || len(node.Cards["pve2"].Cards[0].Slices) != 2 {
		t.Errorf("%s (%s), slices %v", g.State, g.StateReason, node.Cards["pve2"].Cards[0].Slices)
	}
}

func TestACardIsMadeReadyForItsUse(t *testing.T) {
	on := hostapi.GPUs{Driver: testDriver}
	slice := hostapi.GPUSlice{ID: "1", Profile: "3g.20gb"}
	for name, c := range map[string]struct {
		g     store.Gpu
		c     hostapi.GPU
		found hostapi.GPUs
		want  string
		split *hostapi.MIG
	}{
		"off":                {store.Gpu{Mode: "off"}, hostapi.GPU{}, on, "", nil},
		"shared":             {store.Gpu{Mode: GPUShared}, hostapi.GPU{Bound: "nvidia"}, on, "", nil},
		"shared, not split":  {store.Gpu{Mode: GPUShared}, hostapi.GPU{Bound: "nvidia", MIG: "off"}, on, "", nil},
		"shared but split":   {store.Gpu{Mode: GPUShared}, hostapi.GPU{Bound: "nvidia", MIG: "on"}, on, "being made whole", &hostapi.MIG{}},
		"shared, kept":       {store.Gpu{Mode: GPUShared}, hostapi.GPU{Bound: "vfio-pci"}, on, "no NVIDIA driver", nil},
		"does not answer":    {store.Gpu{Mode: GPUShared}, hostapi.GPU{Bound: "nvidia"}, hostapi.GPUs{Problem: "nvidia-smi hangs"}, "nvidia-smi hangs", nil},
		"dedicated":          {store.Gpu{Mode: GPUDedicated}, hostapi.GPU{Bound: "vfio-pci"}, on, "", nil},
		"dedicated, in use":  {store.Gpu{Mode: GPUDedicated}, hostapi.GPU{Bound: "nvidia"}, on, "bind it to vfio-pci", nil},
		"slices":             {store.Gpu{Mode: GPUSlices, MigProfile: "3g.20gb"}, hostapi.GPU{Bound: "nvidia", MIG: "on", Slices: []hostapi.GPUSlice{slice}}, on, "", nil},
		"slices, no size":    {store.Gpu{Mode: GPUSlices}, hostapi.GPU{Bound: "nvidia", MIG: "on"}, on, "Choose the size", nil},
		"slices to turn on":  {store.Gpu{Mode: GPUSlices}, hostapi.GPU{Bound: "nvidia", MIG: "off"}, on, "being split", &hostapi.MIG{On: true}},
		"gone after restart": {store.Gpu{Mode: GPUSlices, MigProfile: "3g.20gb"}, hostapi.GPU{Bound: "nvidia", MIG: "on"}, on, "being split", &hostapi.MIG{On: true, Profile: "3g.20gb"}},
		"another size":       {store.Gpu{Mode: GPUSlices, MigProfile: "1g.5gb"}, hostapi.GPU{Bound: "nvidia", MIG: "on", Slices: []hostapi.GPUSlice{slice}}, on, "being split", &hostapi.MIG{On: true, Profile: "1g.5gb"}},
		"waits for restart":  {store.Gpu{Mode: GPUSlices}, hostapi.GPU{Bound: "nvidia", MIG: "restart"}, on, "Restart the node", nil},
		"cannot be split":    {store.Gpu{Mode: GPUSlices}, hostapi.GPU{Bound: "nvidia"}, on, "cannot be split", nil},
	} {
		reason, split := gpuState(c.g, c.c, c.found)
		if (reason == "") != (c.want == "") || !strings.Contains(reason, c.want) {
			t.Errorf("%s: %q, want %q", name, reason, c.want)
		}
		if (split == nil) != (c.split == nil) || split != nil && *split != *c.split {
			t.Errorf("%s: split %+v, want %+v", name, split, c.split)
		}
	}
}

func TestACardInUseKeepsItsUse(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	node := f.cards(t)
	f.use(t, "pve2", a100, GPUShared, "")
	f.asks(t, id, GPUShared, bigCard)
	f.restarted(t, id)
	card := f.card(t, "pve2", a100).ID.String()
	if err := f.SetGPUMode(ctx, audit.Event{}, card, GPUSlices, ""); refusal(err) != "gpu_in_use" || strings.Contains(err.Error(), f.get(t, id).Name) {
		t.Errorf("changed under an igloo: %v", err)
	}
	for _, c := range []struct{ id, mode, profile, want string }{
		{card, "half", "", "bad_request"}, {card, GPUSlices, "9g.99gb", "gpu_size"}, {card, GPUShared, "1g.10gb", "gpu_size"},
		{f.card(t, "pve-mock", t4).ID.String(), GPUSlices, "", "gpu_not_splittable"},
	} {
		if err := f.SetGPUMode(ctx, audit.Event{}, c.id, c.mode, c.profile); refusal(err) != c.want {
			t.Errorf("%s %s: %v, want %s", c.mode, c.profile, err, c.want)
		}
	}
	if err := f.SetGPUMode(ctx, audit.Event{}, "11111111-1111-1111-1111-111111111111", "off", ""); !errors.Is(err, ErrNoGPU) {
		t.Errorf("an unknown card: %v", err)
	}
	if n := f.audits(t, "cluster.gpu.change", audit.Success); n != 1 {
		t.Errorf("%d changes in the audit log, want 1", n)
	}

	// A node that lost the card keeps nobody waiting for it in vain.
	node.Cards["pve2"] = hostapi.GPUs{}
	f.look(t)
	if g := f.card(t, "pve2", a100); g.State != "missing" {
		t.Errorf("the card is %s", g.State)
	}
	cards, err := f.GPUCards(ctx)
	if err != nil || len(cards) != 3 || !slices.ContainsFunc(cards, func(c GPUCard) bool { return len(c.Holders) == 1 && c.Holders[0].IglooID == id }) {
		t.Errorf("listed %+v, %v", cards, err)
	}
}

func TestAnIglooKeepsToItsShareOfASharedGPU(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	f.Notices = notify.New(f.pool)
	node := f.cards(t)
	f.use(t, "pve-mock", t4, GPUShared, "")
	f.asks(t, id, GPUShared, "Tesla T4")
	f.restarted(t, id)
	uses := func(mb int) {
		c := node.Cards["pve-mock"].Cards[0]
		c.Users = []hostapi.GPUUser{{VMID: f.vmidOf(t, id), MemoryMB: mb}, {VMID: 101, MemoryMB: 9000}}
		node.Cards["pve-mock"].Cards[0] = c
		f.look(t)
	}
	now := time.Now()
	f.Now = func() time.Time { return now }
	uses(4096)
	if got := f.told(t, notify.IglooGPUSoon); len(got) != 0 {
		t.Fatalf("told within its share: %v", got)
	}
	uses(5000)
	now = now.Add(9 * time.Minute)
	uses(5000)
	if got := f.told(t, notify.IglooGPUSoon); len(got) != 1 || !strings.Contains(got[0], "4.9 GB of the memory of the Tesla T4, and its share is 4.0 GB") {
		t.Fatalf("told %v", got)
	}
	uses(100) // it gave some back, so its ten minutes start again
	uses(5000)
	now = now.Add(9 * time.Minute)
	uses(5000)
	if ig := f.get(t, id); ig.Status != "running" {
		t.Fatalf("stopped too early: %s", ig.Status)
	}
	now = now.Add(2 * time.Minute)
	uses(5000)
	f.done(t, id, nil, "saved")
	if got := f.told(t, notify.IglooGPUStopped); len(got) != 1 {
		t.Errorf("told %v", got)
	}
}

func TestAgentsSayHowBusyTheirGPUsAre(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	agent := &dialled{}
	id := f.built(t, agent)
	f.cards(t)
	if got, err := f.GPUUse(t.Context()); err != nil || len(got) != 0 {
		t.Fatalf("without a GPU = %+v, %v", got, err)
	}
	f.use(t, "pve-mock", t4, GPUShared, "")
	f.asks(t, id, GPUShared, "Tesla T4")
	f.restarted(t, id)
	got, err := f.GPUUse(t.Context())
	if err != nil || got[id.String()].Cards != 1 || got[id.String()].Use == nil {
		t.Errorf("with one = %+v, %v", got, err)
	}
}

func TestAnIglooGivesItsGPUBackAfterItsHours(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, ents{"igloos.cores": "8", "igloos.memory_mb": "8192", "igloos.disk_gb": "50", "features.sudo": "true",
		"gpu.mode": `"shared"`, "gpu.models": `["Tesla*"]`, "gpu.max_per_igloo": "1", "gpu.max_running_hours": "8"})
	f.cards(t)
	f.use(t, "pve-mock", t4, GPUShared, "")
	pass := func() {
		t.Helper()
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
	}
	f.exec(t, `UPDATE capacity_nodes SET last_seen = now() + interval '3 days'`)
	now := time.Now().Add(20 * time.Hour)
	f.Now = func() time.Time { return now }
	pass()
	if s := f.get(t, id).Status; s != "running" {
		t.Fatalf("one without a GPU is %s", s)
	}
	f.asks(t, id, GPUShared, "Tesla T4")
	f.restarted(t, id)
	now = now.Add(7*time.Hour + 45*time.Minute)
	pass()
	pass()
	if got := f.told(t, notify.IglooGPUSoon); len(got) != 1 || f.get(t, id).Status != "running" {
		t.Fatalf("before the end: told %v, %s", got, f.get(t, id).Status)
	}
	now = now.Add(time.Hour)
	pass()
	f.done(t, id, nil, "saved")
	if got := f.told(t, notify.IglooGPUStopped); len(got) != 1 {
		t.Errorf("told %v", got)
	}
}
