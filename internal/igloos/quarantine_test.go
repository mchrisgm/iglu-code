package igloos

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestQuarantineCutsClearsSnapshotsHoldsAndReleasesToSaved(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Internal = testNetwork.Internal
	d := &dialled{}
	id := f.built(t, d)
	d.secrets = nil
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	tokenHash := func() (h []byte) {
		if err := f.pool.QueryRow(ctx, "SELECT agent_token_hash FROM igloos WHERE id = $1", id).Scan(&h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	before := tokenHash()
	node := hostapi.NewFake()
	f.Drives = &datasources.Drives{Hosts: node.Hosts()}
	d.data = nil

	ig, err := f.Quarantine(ctx, id.String(), "Beaconing to a known C2 host", true, by)
	if err != nil {
		t.Fatal(err)
	}
	q := QuarantineOf(ig)
	if ig.Status != "quarantined" || !ig.LegalHold || q == nil || q.Was != "running" || !q.SecretsCleared || len(q.Problems) != 0 {
		t.Fatalf("after quarantine: %s hold %v %+v", ig.Status, ig.LegalHold, q)
	}
	if !q.TokenRevoked || bytes.Equal(tokenHash(), before) {
		t.Error("the agent token was not revoked")
	}
	if len(d.secrets) != 1 || len(d.secrets[0].Secrets) != 0 {
		t.Errorf("the agent was not told to drop its secrets: %+v", d.secrets)
	}
	if fl := node.Flushed(); len(fl) != 1 || fl[0].Igloo == "" || fl[0] != (hostapi.Flows{Igloo: fl[0].Igloo}) {
		t.Errorf("the open connections were not all ended: %+v", fl)
	}
	if len(d.data) != 1 || len(d.data[0].Sources) != 0 {
		t.Errorf("the agent was not told to drop its data credentials: %+v", d.data)
	}
	// The editors' status bar says it is under review (spec §12.20).
	if n := len(d.editor); n == 0 || d.editor[n-1].Status != "quarantined" || d.editor[n-1].Sources == nil || len(d.editor[n-1].Sources) != 0 {
		t.Errorf("the editors were not told: %+v", d.editor)
	}
	if len(q.Snapshots) != 2 || !strings.HasPrefix(q.Snapshots[0], "forensic-") || !strings.HasSuffix(q.Snapshots[1], "-stopped") {
		t.Errorf("snapshots %v", q.Snapshots)
	}
	vmid := f.vmidOf(t, id)
	rules, _ := f.fake.FirewallRules(ctx, proxmox.FakeNode, vmid)
	if len(rules) != 1 || rules[0].Dport != "8081" {
		t.Errorf("firewall %+v", rules)
	}
	if c, _ := f.fake.Container(vmid); c.Status != "stopped" {
		t.Errorf("container %s after quarantine with a stop", c.Status)
	}
	if again, err := f.Quarantine(ctx, id.String(), "again", false, by); err != nil || again.Status != "quarantined" {
		t.Errorf("quarantine twice = %s %v", again.Status, err)
	}

	// The owner can neither start nor delete it, and destroy waits for the hold.
	var busy *Busy
	if _, err := f.Start(ctx, id.String(), by); !errors.As(err, &busy) {
		t.Errorf("start while quarantined = %v", err)
	}
	if _, err := f.Delete(ctx, id.String(), by); !errors.As(err, &busy) {
		t.Errorf("delete while quarantined = %v", err)
	}
	var refusal *Refusal
	if _, err := f.Destroy(ctx, id.String(), by); !errors.As(err, &refusal) || refusal.Code != "kept" {
		t.Errorf("destroy on legal hold = %v", err)
	}
	if err := f.ExcludeFromQuota(ctx, id.String(), true, by); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.Count(ctx, f.owner); n.Total != 0 {
		t.Errorf("an excluded igloo still counts: %+v", n)
	}

	ig, err = f.Release(ctx, id.String(), "False positive", by)
	if err != nil || ig.Status != "saved" || !ig.LegalHold || QuarantineOf(ig) != nil || ig.NetworkCutAt.Valid {
		t.Fatalf("release = %s hold %v cut %v, %v", ig.Status, ig.LegalHold, ig.NetworkCutAt.Valid, err)
	}
	if points := f.points(t, id.String()); !strings.Contains(strings.Join(points, " "), "forensic-") {
		t.Errorf("the forensic snapshots went: %v", points)
	}
	if n := f.audits(t, "igloo.quarantine", audit.Success) + f.audits(t, "igloo.release", audit.Success); n != 2 {
		t.Errorf("%d quarantine and release records", n)
	}
	if changed, err := f.SetLegalHold(ctx, id.String(), false, "case closed", by); err != nil || !changed {
		t.Errorf("remove hold = %v %v", changed, err)
	}
}

// onSnapshot runs something in the middle of a quarantine's steps.
type onSnapshot struct {
	proxmox.API
	do func()
}

func (o onSnapshot) Snapshot(ctx context.Context, node string, vmid int, name, why string) (string, error) {
	o.do()
	return o.API.Snapshot(ctx, node, vmid, name, why)
}

// An emergency stop's network that is restored while a quarantine is at work
// takes the cut from under it; and a quarantine that is released leaves cut
// what a stop still holds (spec §15.1, §15.2).
func TestAQuarantineAndAStopKeepEachOthersCut(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 20000, 20099)
	f.Internal = testNetwork.Internal
	id, _, r := f.running(t, generous)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	f.pve = onSnapshot{f.pve, func() {
		f.exec(t, "UPDATE igloos SET network_cut_at = NULL WHERE id = $1", id)
		if err := r.Pass(ctx); err != nil {
			t.Error(err)
		}
	}}
	ig, err := f.Quarantine(ctx, id.String(), "Beaconing", false, by)
	if err != nil || ig.Status != "quarantined" || len(QuarantineOf(ig).Problems) != 0 {
		t.Fatalf("quarantine = %s %+v %v", ig.Status, QuarantineOf(ig), err)
	}
	if rules, _ := f.fake.FirewallRules(ctx, proxmox.FakeNode, f.vmidOf(t, id)); len(rules) != 1 || rules[0].Dport != "8081" {
		t.Errorf("a quarantined igloo's firewall is %+v", rules)
	}
	if now, _ := f.Get(ctx, id.String()); !now.NetworkCutAt.Valid {
		t.Error("a quarantined igloo is not marked cut")
	}

	f.exec(t, `WITH s AS (INSERT INTO ops_stops (scope, mode, reason) VALUES ('all', 'network_cut', 'incident') RETURNING id)
		INSERT INTO ops_stop_items (stop_id, igloo_id, status) SELECT s.id, $1, 'done' FROM s`, id)
	if ig, err = f.Release(ctx, id.String(), "nothing found", by); err != nil || ig.Status != "saved" || !ig.NetworkCutAt.Valid {
		t.Errorf("released to %s, cut %v, %v; the stop still holds it", ig.Status, ig.NetworkCutAt.Valid, err)
	}
}

func TestQuarantineCanLeaveTheIglooOutOfTheLimitByDefault(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Internal = testNetwork.Internal
	id := f.built(t, &dialled{})
	f.Settings = settingsMap{"quarantine.exclude_from_quota": true}
	ig, err := f.Quarantine(ctx, id.String(), "Beaconing", false, audit.Event{Actor: audit.Actor{UserID: f.owner}})
	if err != nil || !QuarantineOf(ig).QuotaExcluded {
		t.Errorf("quarantine = %+v %v", QuarantineOf(ig), err)
	}
}

func TestQuarantineOfAnIglooInErrorAsksProxmoxWhetherItRuns(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Internal = testNetwork.Internal
	d := &dialled{}
	id := f.built(t, d)
	d.secrets = nil
	f.exec(t, `UPDATE igloos SET status = 'error', error = 'the agent did not answer' WHERE id = $1`, id)

	ig, err := f.Quarantine(ctx, id.String(), "Beaconing", true, audit.Event{Actor: audit.Actor{UserID: f.owner}})
	if err != nil {
		t.Fatal(err)
	}
	q := QuarantineOf(ig)
	if ig.Status != "quarantined" || q == nil || !q.SecretsCleared || len(q.Problems) != 0 || len(q.Snapshots) != 2 {
		t.Fatalf("after quarantine: %s %+v", ig.Status, q)
	}
	if len(d.secrets) != 1 || len(d.secrets[0].Secrets) != 0 {
		t.Errorf("the agent was not told to drop its secrets: %+v", d.secrets)
	}
	if c, _ := f.fake.Container(f.vmidOf(t, id)); c.Status != "stopped" {
		t.Errorf("container %s after quarantine with a stop", c.Status)
	}
}

// An owner whose igloo is cut off learns at once that something is up. Until
// the quarantine is done, the cut keeps what it is to look at.
func TestNothingRemovesTheEvidenceInAnIglooThatIsCutOffOrOnHold(t *testing.T) {
	ctx := context.Background()
	by := audit.Event{}
	for name, mark := range map[string]string{"cut off": "network_cut_at = now()", "on hold": "legal_hold = true"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			f.Entitlements = ents{"backup.schedule": `"daily"`}
			f.Settings = settingsMap{"backup.window": "01:00-03:00", "backup.storage": "pbs"}
			id := f.built(t, &dialled{})
			if err := f.SyncBackupJobs(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := f.Snapshot(ctx, id.String(), "mine", 5, by); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
			ig, _ := f.Get(ctx, id.String())
			backups, err := f.Backups(ctx, ig)
			if err != nil || len(backups) != 1 {
				t.Fatalf("backups %+v, %v", backups, err)
			}
			saved := f.points(t, id.String())[1]
			// It happens while the action looks at Proxmox, before it locks the row.
			f.exec(t, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, id)
			mid := &meanwhile{API: f.pve, do: func() { f.exec(t, "UPDATE igloos SET "+mark+" WHERE id = $1", id) }}
			f.pve = mid
			for what, act := range map[string]func() (Igloo, error){
				"delete":            func() (Igloo, error) { return f.Delete(ctx, id.String(), by) },
				"restore":           func() (Igloo, error) { return f.Restore(ctx, id.String(), saved, by) },
				"reset":             func() (Igloo, error) { return f.Reset(ctx, id.String(), by) },
				"restore a backup":  func() (Igloo, error) { return f.RestoreBackup(ctx, id.String(), backups[0].Volid, by) },
				"delete save point": func() (Igloo, error) { return f.DeleteSavePoint(ctx, id.String(), saved, by) },
			} {
				f.exec(t, `UPDATE igloos SET network_cut_at = NULL, legal_hold = false WHERE id = $1`, id)
				mid.armed.Store(true)
				var refused *Refusal
				if _, err := act(); !errors.As(err, &refused) || refused.Code != "kept" {
					t.Errorf("%s = %v", what, err)
				}
				f.actions.Wait()
				if mid.armed.Load() {
					t.Errorf("%s asked nothing of Proxmox first", what)
				}
			}
			if got := f.points(t, id.String()); !f.exists(t, id) || !slices.Contains(got, saved) {
				t.Errorf("left: %v", got)
			}
		})
	}
}

// meanwhile is a Proxmox that something happens beside, once armed, when it
// is asked for an igloo's save points or backups.
type meanwhile struct {
	proxmox.API
	armed atomic.Bool
	do    func()
}

func (m *meanwhile) once() {
	if m.armed.CompareAndSwap(true, false) {
		m.do()
	}
}

func (m *meanwhile) Snapshots(ctx context.Context, node string, vmid int) ([]proxmox.Snapshot, error) {
	m.once()
	return m.API.Snapshots(ctx, node, vmid)
}

func (m *meanwhile) Backups(ctx context.Context, node, storage string, vmid int) ([]proxmox.Backup, error) {
	m.once()
	return m.API.Backups(ctx, node, storage, vmid)
}

// snapping is a Proxmox that something happens beside while it takes a snapshot.
type snapping struct {
	proxmox.API
	during func()
}

func (s snapping) Snapshot(ctx context.Context, node string, vmid int, name, note string) (string, error) {
	s.during()
	return s.API.Snapshot(ctx, node, vmid, name, note)
}

// slowVault is a vault that something happens beside while it is read.
type slowVault struct {
	secrets.Fake
	during func()
}

func (v slowVault) Secret(ctx context.Context, name string) (string, error) {
	v.during()
	return v.Fake.Secret(ctx, name)
}

// A pass reads its igloos once and may take minutes, so a quarantine can
// come at any moment of it.
func TestAPassUnderWayGivesAQuarantinedIglooNothingBack(t *testing.T) {
	ctx := context.Background()
	type scene struct {
		f          *fixture
		d          *dialled
		r          *Reconciler
		quarantine func() // once
		pass       func()
	}
	for name, play := range map[string]func(scene){
		"after it read the igloo": func(s scene) {
			targets, err := store.New(s.f.pool).ReconcileTargets(ctx, pgtype.UUID{})
			if err != nil || len(targets) != 1 {
				t.Fatalf("targets %+v, %v", targets, err)
			}
			s.quarantine()
			_ = s.r.one(ctx, targets[0])
		},
		"while it asks the agent": func(s scene) {
			s.d.onStatus = s.quarantine
			s.pass()
		},
		"while it reads the vault": func(s scene) {
			s.f.Secrets.Vault = slowVault{Fake: s.f.Secrets.Vault.(secrets.Fake), during: s.quarantine}
			s.pass()
		},
		"during the forensic snapshot": func(s scene) {
			s.f.pve = snapping{API: s.f.pve, during: s.pass}
			s.quarantine()
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			f.Internal = testNetwork.Internal
			catalog := secrets.NewCatalog(f.pool)
			if _, err := catalog.Create(ctx, "market-data", secrets.Draft{Name: "Market data", VaultName: "md", EnvVar: "MARKET_DATA_KEY"}); err != nil {
				t.Fatal(err)
			}
			f.Secrets = &secrets.Delivery{Catalog: catalog, Vault: secrets.Fake{"md": "s3cr3t"}}
			e := ents{"secrets.secret_names": `["market-data"]`} //nolint:gosec // G101: a secret's name, no value
			maps.Copy(e, generous)
			f.Entitlements = e
			id, d, r := f.running(t, e)
			f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"secrets.secret_names": ["market-data"]}' WHERE id = $1`, id)
			by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
			var once sync.Once
			var ig Igloo
			play(scene{f: f, d: d, r: r, pass: func() { _ = r.Pass(ctx) }, quarantine: func() {
				once.Do(func() {
					var err error
					if ig, err = f.Quarantine(ctx, id.String(), "Beaconing", false, by); err != nil {
						t.Errorf("quarantine: %v", err)
					}
				})
			}})
			if q := QuarantineOf(ig); ig.Status != "quarantined" || q == nil || len(q.Problems) != 0 {
				t.Fatalf("%s %+v", ig.Status, q)
			}
			rules, err := f.fake.FirewallRules(ctx, proxmox.FakeNode, f.vmidOf(t, id))
			if err != nil || len(rules) != 1 || rules[0].Dport != "8081" {
				t.Errorf("the firewall of a quarantined igloo: %+v, %v", rules, err)
			}
			if last := d.secrets[len(d.secrets)-1]; len(last.Secrets) != 0 {
				t.Errorf("a quarantined igloo has %d secrets", len(last.Secrets))
			}
		})
	}
}

func TestRefreshSecretsGivesACutIglooNone(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Secrets = &secrets.Delivery{Catalog: secrets.NewCatalog(f.pool), Vault: secrets.Fake{}}
	d := &dialled{}
	id := f.built(t, d)
	f.exec(t, `UPDATE igloos SET network_cut_at = now() WHERE id = $1`, id)
	d.secrets = nil
	var refused *Refusal
	if _, err := f.RefreshSecrets(ctx, id.String(), audit.Event{}); !errors.As(err, &refused) || refused.Code != "network_cut" || len(d.secrets) != 0 {
		t.Errorf("refresh = %v, sent %+v", err, d.secrets)
	}
}

// Its owner is root in it, so a secret that is there for a moment is one they have.
func TestACutIglooIsNotHandedItsSecretsWhenItStarts(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	catalog := secrets.NewCatalog(f.pool)
	if _, err := catalog.Create(ctx, "market-data", secrets.Draft{Name: "Market data", VaultName: "md", EnvVar: "MARKET_DATA_KEY"}); err != nil {
		t.Fatal(err)
	}
	e := ents{"secrets.secret_names": `["market-data"]`} //nolint:gosec // G101: a secret's name, no value
	maps.Copy(e, generous)
	f.Entitlements = e
	id, d, _ := f.running(t, e)
	f.exec(t, `UPDATE igloos SET network_cut_at = now(), settings_json = settings_json || '{"secrets.secret_names": ["market-data"]}' WHERE id = $1`, id)
	f.Secrets = &secrets.Delivery{Catalog: catalog, Vault: slowVault{Fake: secrets.Fake{"md": "s3cr3t"}, during: func() { t.Error("the vault was asked") }}}
	d.secrets = nil
	ig := f.get(t, id)
	if err := f.applySecrets(ctx, ig.ID, ig.OwnerID, d, ig.SettingsJson); err != nil {
		t.Fatal(err)
	}
	if len(d.secrets) != 1 || len(d.secrets[0].Secrets) != 0 {
		t.Errorf("sent %+v, want one empty list", d.secrets)
	}
}

func TestAHoldIsNotPromisedOnAnIglooThatIsBeingDeleted(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.igloo(t, "going", "deleting", 0, 0)
	var busy *Busy
	if changed, err := f.SetLegalHold(ctx, id.String(), true, "case 7", audit.Event{}); !errors.As(err, &busy) || changed {
		t.Errorf("hold on an igloo being deleted = %v, %v", changed, err)
	}
	if n := f.audits(t, "igloo.legal_hold", audit.Success); n != 0 {
		t.Errorf("%d records of a hold that keeps nothing", n)
	}
}

// firstApplyFails fails the first call network.Apply makes.
type firstApplyFails struct {
	proxmox.API
	failed *bool
}

func (p firstApplyFails) FirewallOptions(ctx context.Context, node string, vmid int, v url.Values) error {
	if !*p.failed {
		*p.failed = true
		return errors.New("the Proxmox API timed out")
	}
	return p.API.FirewallOptions(ctx, node, vmid, v)
}

func TestQuarantineAgainRunsTheStepsThatFailed(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Internal = testNetwork.Internal
	d := &dialled{freezeErr: errors.New("no answer")}
	id := f.built(t, d)
	f.jobRunning(t, id.String())
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	f.pve = firstApplyFails{API: f.pve, failed: new(bool)}

	ig, err := f.Quarantine(ctx, id.String(), "Beaconing", false, by)
	if err != nil {
		t.Fatal(err)
	}
	if q := QuarantineOf(ig); q == nil || len(q.Problems) != 2 || !strings.HasPrefix(q.Problems[0], "firewall: ") || q.Problems[1] != "jobs: no answer" {
		t.Fatalf("after the failed cut and freeze: %+v", q)
	}
	d.freezeErr = nil
	ig, err = f.Quarantine(ctx, id.String(), "Again", false, by)
	if err != nil {
		t.Fatal(err)
	}
	if q := QuarantineOf(ig); q == nil || len(q.Problems) != 0 || q.Reason != "Beaconing" {
		t.Errorf("after trying again: %+v", q)
	}
	if d.froze != 2 {
		t.Errorf("the jobs were frozen %d times", d.froze)
	}
	rules, _ := f.fake.FirewallRules(ctx, proxmox.FakeNode, f.vmidOf(t, id))
	if len(rules) != 1 || rules[0].Dport != "8081" {
		t.Errorf("firewall %+v", rules)
	}
}

func TestQuarantineCutsAnIglooBusyWithAnotherActionAndWaitsForIt(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Internal = testNetwork.Internal
	haltWait = 10 * time.Millisecond
	t.Cleanup(func() { haltWait = 2 * time.Second })
	id := f.built(t, &dialled{})
	f.exec(t, `UPDATE igloos SET status = 'saving' WHERE id = $1`, id)
	cutWhileBusy := make(chan bool, 1)
	go func() {
		time.Sleep(200 * time.Millisecond)
		var cut bool
		_ = f.pool.QueryRow(ctx, `SELECT network_cut_at IS NOT NULL FROM igloos WHERE id = $1`, id).Scan(&cut)
		cutWhileBusy <- cut
		_, _ = f.pool.Exec(ctx, `UPDATE igloos SET status = 'running' WHERE id = $1`, id)
	}()

	ig, err := f.Quarantine(ctx, id.String(), "Beaconing", false, audit.Event{Actor: audit.Actor{UserID: f.owner}})
	if err != nil {
		t.Fatal(err)
	}
	if !<-cutWhileBusy {
		t.Error("the network was not cut while the igloo was busy")
	}
	if ig.Status != "quarantined" || QuarantineOf(ig).Was != "running" {
		t.Errorf("after quarantine: %s %+v", ig.Status, QuarantineOf(ig))
	}
}
