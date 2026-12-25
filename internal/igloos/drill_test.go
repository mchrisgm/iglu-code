package igloos

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// drilled is the agent in a restored igloo: it says which work folders were
// read, and runs look while one is.
type drilled struct {
	*dialled
	look func()
	err  error
}

func (d *drilled) WorkFiles(ctx context.Context, path string) (agentapi.Listing, error) {
	if d.look != nil {
		d.look()
	}
	if d.err != nil {
		return agentapi.Listing{}, d.err
	}
	return d.dialled.WorkFiles(ctx, path)
}

// drilling is a cluster with one running igloo that has a backup, a provisioner
// to drill with, and the agent a restored igloo gets.
func drilling(t *testing.T, f *fixture) (*Provisioner, *drilled, pgtype.UUID) {
	t.Helper()
	f.fake.AddBackupStorage("pbs", true)
	f.Settings = settingsMap{"backup.storage": "pbs"}
	id := f.built(t, &dialled{})
	d := &drilled{dialled: &dialled{}}
	f.Dial = func(addr netip.AddrPort, pin, control string) Agent {
		d.dial(addr, pin, control)
		return d
	}
	f.exec(t, "UPDATE igloos SET vmid_at = now() - interval '2 days'")
	f.fake.BackUp(int(f.get(t, id).Vmid.Int32), "pbs", time.Now().Add(-time.Hour))
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	p.drillWait = 2 * time.Second
	return p, d, id
}

// agents enrols what drills start, with the given key, until the test ends.
func (f *fixture) agents(t *testing.T, key string) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() { stop(); <-done })
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			rows, _ := store.New(f.pool).UnenrolledIgloos(ctx)
			for _, w := range rows {
				_, _ = f.Enrol(ctx, Enrolment{Source: *w.Ip, MAC: w.Mac.String(), Key: key, BuildID: testBuild, CertSHA256: testCertPin})
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
}

func (f *fixture) lastDrill(t *testing.T) Drill {
	t.Helper()
	all, err := f.Drills(context.Background(), 5)
	if err != nil || len(all) == 0 {
		t.Fatalf("Drills = %d, %v", len(all), err)
	}
	return all[0]
}

// nothingLeft checks that a drill took its container and address away again.
func (f *fixture) nothingLeft(t *testing.T, igloo int) {
	t.Helper()
	ctx := context.Background()
	guests, err := f.fake.Resources(ctx, "vm")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range guests {
		if g.VMID != 9000 && g.VMID != igloo {
			t.Errorf("container %d in pool %q is still there", g.VMID, g.Pool)
		}
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM ip_allocations WHERE igloo_id IS NULL AND released_at IS NULL)
		+ (SELECT count(*) FROM restore_drill_samples WHERE vmid IS NOT NULL OR ip IS NOT NULL OR control_sealed IS NOT NULL)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d addresses or containers are still held, %v", n, err)
	}
}

func TestADrillRestoresABackupShutInReadsItAndRemovesIt(t *testing.T) {
	bothKinds(t, testADrillRestoresABackupShutInReadsItAndRemovesIt)
}

func testADrillRestoresABackupShutInReadsItAndRemovesIt(t *testing.T, f *fixture) {
	ctx := context.Background()
	p, d, id := drilling(t, f)
	f.agents(t, testKey)
	ig := f.get(t, id)
	d.look = func() {
		guests, _ := f.fake.Resources(ctx, "vm")
		i := slices.IndexFunc(guests, func(g proxmox.Resource) bool { return g.Pool == "iglu-drill" })
		if i < 0 {
			t.Error("no container is in the drill's pool")
			return
		}
		c, _ := f.fake.Container(guests[i].VMID)
		if c.Status != "running" || c.Config.Get("onboot") != "0" || !strings.Contains(c.Config.Get("tags"), "iglu-drill") {
			t.Errorf("the restored container is %s with %v", c.Status, c.Config)
		}
		if own, _ := f.fake.Container(int(ig.Vmid.Int32)); c.Config.Get("net0") == own.Config.Get("net0") || c.Config.Get("net0") == "" {
			t.Errorf("its network card is the igloo's: %s", c.Config.Get("net0"))
		}
		if c.Firewall.Get("enable") != "1" || c.Firewall.Get("policy_in") != "DROP" || c.Firewall.Get("policy_out") != "DROP" {
			t.Errorf("its firewall is %v", c.Firewall)
		}
		for _, r := range c.Rules {
			if (r.Type == "out" && (r.Dport != "8788" || r.Dest != testNetwork.Internal.String())) || (r.Type == "in" && r.Dport != strconv.Itoa(agentapi.Port)) {
				t.Errorf("its firewall lets through %+v", r)
			}
		}
		// The restored container is the drill's, not an orphan that the
		// reconciler would report.
		var known bool
		used, err := store.New(f.pool).UsedVMIDs(ctx, store.UsedVMIDsParams{First: 20000, Last: 20099})
		for _, v := range used {
			known = known || int(v) == c.VMID
		}
		if err != nil || !known {
			t.Errorf("container %d is not known to be in use: %v, %v", c.VMID, used, err)
		}
	}
	if err := p.drill(ctx); err != nil {
		t.Fatal(err)
	}
	got := f.lastDrill(t)
	if got.Result != "passed" || !got.Scheduled || len(got.Samples) != 1 || got.Samples[0].Result != "passed" || got.Samples[0].IglooName != ig.Name || got.Slowest() <= 0 {
		t.Fatalf("the drill = %+v", got)
	}
	if d.pin != testCertPin || d.control == "" {
		t.Errorf("the agent was reached with pin %q", d.pin)
	}
	f.nothingLeft(t, int(ig.Vmid.Int32))
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Errorf("the igloo itself is %s", status)
	}
	if f.audits(t, "backup.drill.start", "success") != 1 || f.audits(t, "backup.drill.finish", "success") != 1 {
		t.Error("the drill is not in the audit log")
	}

	// The next one is due in a week.
	if err := p.drill(ctx); err != nil || f.lastDrill(t).ID != got.ID {
		t.Fatalf("a second run right after = %v, drill %v", err, f.lastDrill(t).ID)
	}
	f.exec(t, "UPDATE restore_drills SET at = at - interval '7 days'")
	if err := p.drill(ctx); err != nil || f.lastDrill(t).ID == got.ID {
		t.Fatalf("a run a week later = %v, and began no drill", err)
	}
}

func TestADrillIsDueWeeklyMonthlyOrNever(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	due := func(every string, daysAgo int) bool {
		t.Helper()
		f.exec(t, "DELETE FROM restore_drills")
		if daysAgo >= 0 {
			f.exec(t, "INSERT INTO restore_drills (scheduled, at, finished_at, result) VALUES (true, now() - make_interval(days => $1), now(), 'passed')", daysAgo)
			f.exec(t, "INSERT INTO restore_drills (scheduled, finished_at, result) VALUES (false, now(), 'passed')") // asked for, so it does not count
		}
		f.Settings = settingsMap{"dr.restore_drill": every}
		got, err := f.drillDue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, c := range []struct {
		every   string
		daysAgo int
		want    bool
	}{{"weekly", -1, true}, {"weekly", 6, false}, {"weekly", 7, true}, {"monthly", 27, false}, {"monthly", 32, true}, {"off", -1, false}, {"off", 90, false}} {
		if got := due(c.every, c.daysAgo); got != c.want {
			t.Errorf("%s, last %d days ago: due = %v", c.every, c.daysAgo, got)
		}
	}
}

func TestABackupThatDoesNotStartItsAgentOrCannotBeReadFailsTheDrill(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p, d, id := drilling(t, f)
	ig := f.get(t, id)
	p.drillWait = 50 * time.Millisecond
	if err := p.drill(ctx); err != nil {
		t.Fatal(err)
	}
	got := f.lastDrill(t)
	if got.Result != "failed" || !strings.Contains(got.Samples[0].Detail, "did not enrol") {
		t.Fatalf("without an agent: %+v", got)
	}
	f.nothingLeft(t, int(ig.Vmid.Int32))
	bad, err := store.New(f.pool).FailedDrill(ctx)
	if err != nil || bad.ID != got.ID || bad.Failed != 1 || bad.Tried != 1 {
		t.Errorf("FailedDrill = %+v, %v", bad, err)
	}

	f.agents(t, testKey)
	p.drillWait, d.err = 2*time.Second, errors.New("input/output error")
	if _, err := f.StartDrill(ctx, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	if err := p.drill(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.lastDrill(t); got.Result != "failed" || got.Scheduled || !strings.Contains(got.Samples[0].Detail, "input/output error") {
		t.Fatalf("with an unreadable work folder: %+v", got)
	}
	f.nothingLeft(t, int(ig.Vmid.Int32))

	f.Exposed = func(context.Context, netip.Addr) bool { return true }
	if _, err := f.StartDrill(ctx, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	if err := p.drill(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.lastDrill(t); got.Result != "failed" || !strings.Contains(got.Samples[0].Detail, "the firewall of this igloo has no effect") {
		t.Fatalf("without a firewall: %+v", got)
	}
	f.nothingLeft(t, int(ig.Vmid.Int32))
	if f.audits(t, "backup.drill.finish", "failure") != 3 {
		t.Error("the failed drills are not in the audit log")
	}
}

func TestARestoredIglooEnrolsOnlyWithTheKeyOfItsTemplateBuild(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	p, _, _ := drilling(t, f)
	f.agents(t, "another-key")
	p.drillWait = 200 * time.Millisecond
	if err := p.drill(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.lastDrill(t); got.Result != "failed" || f.audits(t, "igloo.enrol", "denied") == 0 {
		t.Fatalf("with another key: %+v", got)
	}
}

func TestADrillTakesDrivesAndDevicesOffAndStartsNothingThatKeepsOne(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p, _, id := drilling(t, f)
	f.agents(t, testKey)
	ig := f.get(t, id)
	node := hostapi.NewFake()
	node.OnGPUs = func(_ string, g hostapi.GuestGPUs) error { return f.fake.PassGPUs(g.VMID, nil) }
	f.Drives = &datasources.Drives{Hosts: node.Hosts()}
	// The igloo had a second disk, a GPU and a second network card when it was
	// backed up.
	if err := f.fake.Configure(ctx, ig.Node, int(ig.Vmid.Int32), map[string][]string{"mp1": {"local-zfs:subvol-1,mp=/srv"}, "net1": {"name=eth1,bridge=vmbr0"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.fake.PassGPUs(int(ig.Vmid.Int32), []string{"0000:3b:00.0"}); err == nil {
		t.Fatal("a running container got a GPU")
	}
	if _, err := f.Stop(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if err := f.fake.PassGPUs(int(ig.Vmid.Int32), []string{"0000:3b:00.0"}); err != nil {
		t.Fatal(err)
	}
	f.fake.BackUp(int(ig.Vmid.Int32), "pbs", time.Now())
	if err := p.drill(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.lastDrill(t); got.Result != "passed" {
		t.Fatalf("the drill = %+v", got.Samples)
	}

	p.svc.pve = keepsMounts{f.fake}
	node.OnGPUs = nil
	if _, err := f.StartDrill(ctx, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	if err := p.drill(ctx); err != nil {
		t.Fatal(err)
	}
	got := f.lastDrill(t)
	if got.Result != "failed" || !strings.Contains(got.Samples[0].Detail, "still has dev0, mp1, net1") || got.Samples[0].BootedAt.Valid {
		t.Fatalf("a container that keeps its mounts: %+v", got.Samples)
	}
	f.nothingLeft(t, int(ig.Vmid.Int32))
}

// keepsMounts is a Proxmox that takes nothing off a container.
type keepsMounts struct{ *proxmox.Fake }

func (k keepsMounts) Configure(ctx context.Context, node string, vmid int, values url.Values) error {
	delete(values, "delete")
	return k.Fake.Configure(ctx, node, vmid, values)
}

func TestADrillGoesOnAfterItsServerStoppedAndGivesUpAfterThreeTries(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	p, d, id := drilling(t, f)
	f.agents(t, testKey)
	ig := f.get(t, id)
	for try := range drillTries {
		ctx, stop := context.WithCancel(context.Background())
		d.look = stop
		if err := p.drill(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("run %d, stopped halfway = %v", try, err)
		}
		if x := f.lastDrill(t); x.FinishedAt.Valid || x.Samples[0].Result != "" || !x.Samples[0].Vmid.Valid {
			t.Fatalf("run %d left %+v", try, x)
		}
		if try == 0 { // the next server ends it
			d.look = nil
			p2 := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
			if err := p2.drill(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := f.lastDrill(t); got.Result != "passed" || got.Samples[0].Tries != 2 {
				t.Fatalf("the drill another server took over: %+v", got)
			}
			f.nothingLeft(t, int(ig.Vmid.Int32))
			if _, err := f.StartDrill(context.Background(), pgtype.UUID{}); err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithCancel(context.Background())
			d.look = stop
			_ = p.drill(ctx)
		}
	}
	d.look = nil
	if err := p.drill(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.lastDrill(t); got.Result != "failed" || !strings.Contains(got.Samples[0].Detail, "stopped during it") {
		t.Fatalf("after three stops: %+v", got)
	}
	f.nothingLeft(t, int(ig.Vmid.Int32))
}

func TestADrillLeavesAContainerThatIsNotItsOwnAlone(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p, _, id := drilling(t, f)
	ig := f.get(t, id)
	f.exec(t, `WITH d AS (INSERT INTO restore_drills (scheduled) VALUES (true) RETURNING id)
		INSERT INTO restore_drill_samples (drill_id, position, igloo_id, igloo_name, backup, backup_at, node, vmid, tries, started_at)
		SELECT id, 0, $1, 'x', 'pbs:x', now(), 'pve-mock', $2, 1, now() - interval '5 hours' FROM d`, id, int(ig.Vmid.Int32))
	if err := p.drill(ctx); err == nil || !strings.Contains(err.Error(), "left it alone") {
		t.Fatalf("drill = %v", err)
	}
	if c, ok := f.fake.Container(int(ig.Vmid.Int32)); !ok || c.Status != "running" {
		t.Fatal("the drill touched a container that is not its own")
	}
	if got := f.lastDrill(t); got.Result != "failed" {
		t.Errorf("the drill is %q", got.Result)
	}
}

func TestStartingADrillNeedsABackupAndNoOtherDrill(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	refused := func(want string) {
		t.Helper()
		var no *Refusal
		if _, err := f.StartDrill(ctx, pgtype.UUID{}); !errors.As(err, &no) || no.Code != want {
			t.Fatalf("StartDrill = %v, want %s", err, want)
		}
	}
	refused("backups_off")
	f.fake.AddBackupStorage("pbs", true)
	f.Settings = settingsMap{"backup.storage": "pbs"}
	refused("no_backup")
	id := f.built(t, &dialled{})
	f.fake.BackUp(int(f.get(t, id).Vmid.Int32), "pbs", time.Now())
	if _, err := f.StartDrill(ctx, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	refused("drill_running")
}

// vanishing is a Proxmox where a backup is deleted just before it is restored.
type vanishing struct {
	*proxmox.Fake
	gone *string
}

func (v vanishing) Restore(ctx context.Context, req proxmox.RestoreRequest) (string, error) {
	if *v.gone == "" {
		*v.gone = req.Volid
		if _, err := v.DeleteBackup(ctx, req.Node, "pbs", req.Volid); err != nil {
			return "", err
		}
	}
	return v.Fake.Restore(ctx, req)
}

// unlisted is a cluster that does not reach its backup storage.
type unlisted struct{ *proxmox.Fake }

func (unlisted) Backups(context.Context, string, string, int) ([]Backup, error) {
	return nil, errors.New("the storage is not online")
}

// Nobody knows whether igloos could be restored while their backups cannot even
// be listed, so a drill that is due says so instead of never taking place.
func TestADueDrillFailsWhenNoBackupCanBeListed(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p, _, _ := drilling(t, f)
	p.svc.pve = unlisted{f.fake}
	if err := p.drill(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.lastDrill(t); got.Result != "failed" || !strings.Contains(got.Detail, "none could be listed through "+proxmox.FakeNode) {
		t.Errorf("the drill = %+v", got)
	}
}

func TestADrillTriesThreeIgloosAndPicksAnotherWhenABackupIsDeletedFirst(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	p, _, id := drilling(t, f)
	f.agents(t, testKey)
	for n, name := range []string{"second", "third", "fourth"} {
		f.container(t, 20050+n, "iglu")
		more := f.igloo(t, name, "running", 20050+n, 0)
		f.exec(t, `UPDATE igloos i SET node = 'pve-mock', vmid_at = now() - interval '2 days', template_id = o.template_id, template_version = o.template_version FROM igloos o WHERE i.id = $1 AND o.id = $2`, more, id)
		f.fake.BackUp(20050+n, "pbs", time.Now().Add(-time.Hour))
	}
	var gone string
	p.svc.pve = vanishing{f.fake, &gone}
	if err := p.drill(ctx); err != nil {
		t.Fatal(err)
	}
	got := f.lastDrill(t)
	if got.Result != "passed" || len(got.Samples) != 3 {
		t.Fatalf("the drill = %+v", got)
	}
	seen := map[string]bool{}
	for _, x := range got.Samples {
		if seen[x.IglooName] || x.Backup == gone {
			t.Errorf("restored %s from %s after %v, and %s was deleted", x.IglooName, x.Backup, seen, gone)
		}
		seen[x.IglooName] = true
	}

	// One whose every backup goes before its turn has nothing to say.
	f.exec(t, "DELETE FROM igloos WHERE name <> 'enrolling'")
	list, _ := f.fake.Backups(ctx, "pve-mock", "pbs", 0)
	for _, b := range list {
		_, _ = f.fake.DeleteBackup(ctx, "pve-mock", "pbs", b.Volid)
	}
	f.fake.BackUp(int(f.get(t, id).Vmid.Int32), "pbs", time.Now().Add(-time.Minute))
	if _, err := f.StartDrill(ctx, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	gone = ""
	if err := p.drill(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.lastDrill(t); got.Result != "failed" || got.Detail != "No igloo has a backup to restore." || len(got.Samples) != 0 {
		t.Fatalf("with no backup left: %+v", got)
	}
}
