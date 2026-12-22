package igloos

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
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
