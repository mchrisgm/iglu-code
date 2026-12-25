package igloos

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// noDelete is a Proxmox that fails to delete containers, as a crash part way
// would leave them.
type noDelete struct{ *proxmox.Fake }

func (noDelete) Delete(context.Context, string, int) (string, error) {
	return "", errors.New("connection reset")
}

func (f *fixture) exists(t *testing.T, id pgtype.UUID) bool {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM igloos WHERE id = $1", id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func TestDeleteRemovesTheContainerTheAddressAndTheRecord(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	uid := f.built(t, &dialled{})
	vmid := f.vmidOf(t, uid)

	if _, err := f.Delete(ctx, uid.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if f.exists(t, uid) {
		t.Error("the igloo's record is still there")
	}
	if _, ok := f.fake.Container(vmid); ok {
		t.Error("the container is still there")
	}
	var released int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM ip_allocations WHERE released_at IS NOT NULL").Scan(&released); err != nil || released != 1 {
		t.Errorf("%d addresses released, %v", released, err)
	}
	if n := f.audits(t, "igloo.delete", audit.Success); n != 1 {
		t.Errorf("%d igloo.delete records", n)
	}
}

// lateList is a Proxmox whose list of guests is some seconds old, from before
// they started, as it is for up to ten seconds.
type lateList struct{ *proxmox.Fake }

func (l lateList) Resources(ctx context.Context, kind string) ([]proxmox.Resource, error) {
	all, err := l.Fake.Resources(ctx, kind)
	if kind == "vm" {
		for i := range all {
			all[i].Status = "stopped"
		}
	}
	return all, err
}

func TestWhatJustStartedIsStoppedFirst(t *testing.T) {
	ctx := context.Background()
	by := audit.Event{}

	t.Run("deleted", func(t *testing.T) {
		f := newFixture(t, 20000, 20099)
		uid := f.built(t, &dialled{})
		f.pve = lateList{f.fake}
		if _, err := f.Delete(ctx, uid.String(), by); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
		if f.exists(t, uid) {
			status, reason := f.statusOf(t, uid)
			t.Errorf("the igloo is still there: %s (%s)", status, reason)
		}
	})
	t.Run("in error and stopped", func(t *testing.T) {
		f := newFixture(t, 20000, 20099)
		uid := f.built(t, &dialled{})
		f.exec(t, "UPDATE igloos SET status = 'error' WHERE id = $1", uid)
		f.pve = lateList{f.fake}
		if _, err := f.Stop(ctx, uid.String(), by); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
		if c, _ := f.fake.Container(f.vmidOf(t, uid)); c.Status != "stopped" {
			t.Errorf("Iglu calls the igloo stopped, and its container is %s", c.Status)
		}
	})
	t.Run("a drill's container", func(t *testing.T) {
		f := newFixture(t, 20000, 20099)
		p, _, id := drilling(t, f)
		f.agents(t, testKey)
		p.svc.pve = lateList{f.fake}
		if err := p.drill(ctx); err != nil {
			t.Fatal(err)
		}
		f.nothingLeft(t, f.vmidOf(t, id))
	})
	t.Run("a team template's copy", func(t *testing.T) {
		f := newFixture(t, 20000, 20099)
		p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
		vmid := f.vmidOf(t, f.built(t, &dialled{}))
		f.pve = lateList{f.fake}
		if err := p.removeCopy(ctx, vmid); err != nil {
			t.Fatal(err)
		}
		if _, ok := f.fake.Container(vmid); ok {
			t.Error("the copy is still there")
		}
	})
}

func TestADeleteThatBreaksLeavesARenamedContainerToFinishLater(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	uid := f.built(t, &dialled{})
	vmid := f.vmidOf(t, uid)

	f.pve = noDelete{f.fake}
	if _, err := f.Delete(ctx, uid.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	status, reason := f.statusOf(t, uid)
	c, _ := f.fake.Container(vmid)
	var short string
	if err := f.pool.QueryRow(ctx, "SELECT short_id FROM igloos WHERE id = $1", uid).Scan(&short); err != nil {
		t.Fatal(err)
	}
	if status != "error" || c.Config.Get("hostname") != "iglu-deleting-"+short || c.Status != "stopped" {
		t.Fatalf("status %s (%s), container %q %s", status, reason, c.Config.Get("hostname"), c.Status)
	}

	// Deleting it again finishes the job.
	f.pve = f.fake
	if _, err := f.Delete(ctx, uid.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if _, ok := f.fake.Container(vmid); ok || f.exists(t, uid) {
		t.Error("the second delete left something behind")
	}
}

func TestDeleteKeepsWhatIsOnLegalHoldAndWorksWithoutAContainer(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	held := f.igloo(t, "held", "stopped", 0, 0)
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET legal_hold = true WHERE id = $1", held); err != nil {
		t.Fatal(err)
	}
	var refused *Refusal
	if _, err := f.Delete(ctx, held.String(), audit.Event{}); !errors.As(err, &refused) || refused.Code != "kept" {
		t.Errorf("deleting an igloo on legal hold = %v", err)
	}
	queued := f.igloo(t, "queued", "queued", 0, 0)
	if _, err := f.Delete(ctx, queued.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if f.exists(t, queued) {
		t.Error("a queued igloo was not deleted")
	}
	var busy *Busy
	if _, err := f.Delete(ctx, f.igloo(t, "building", "creating", 0, 0).String(), audit.Event{}); !errors.As(err, &busy) {
		t.Errorf("deleting an igloo being built = %v", err)
	}
}

func (f *fixture) job(t *testing.T, id pgtype.UUID) {
	t.Helper()
	f.exec(t, `INSERT INTO jobs (igloo_id, owner_id, name, type, argv_json, workdir, timeout_minutes) VALUES ($1, $2, 'load', 'run_now', '["true"]', '/home/dev/work', 5)`, id, f.owner)
}

// The job history of a person with an igloo on legal hold is kept, also that of
// their other igloos, so those are neither deleted nor handed over (spec §12.8, §23).
func TestAnotherIgloosLegalHoldKeepsAnIgloosJobs(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	held := f.igloo(t, "held", "stopped", 0, 0)
	hold := func(on bool) { f.exec(t, `UPDATE igloos SET legal_hold = $2 WHERE id = $1`, held, on) }
	f.job(t, id)

	// The hold comes while the igloo is on its way to somebody else.
	o, to := f.offered(t, id)
	if _, err := f.AcceptOffer(ctx, o, to, func(context.Context) error { hold(true); return nil }, as(to.ID)); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if ig := f.get(t, id); ig.OwnerID != toUUID(f.owner) || f.count(t, `SELECT count(*) FROM jobs`) != 1 {
		t.Errorf("handed over to %s with %d jobs left", ig.OwnerID, f.count(t, `SELECT count(*) FROM jobs`))
	}
	if got := refusedAs(f.Transferable(ctx, f.get(t, id))); got != "kept" {
		t.Errorf("a transfer = %q", got)
	}

	if _, err := f.Delete(ctx, id.String(), as(f.owner)); refusedAs(err) != "kept" {
		t.Errorf("a deletion = %v", err)
	}
	f.exec(t, `UPDATE igloos SET status = 'quarantined' WHERE id = $1`, id)
	if _, err := f.Destroy(ctx, id.String(), as(f.owner)); refusedAs(err) != "kept" {
		t.Errorf("a destruction = %v", err)
	}
	f.exec(t, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, id)

	// Iglu's own clean-up leaves it alone, and takes what has no jobs.
	other := f.igloo(t, "other", "stopped", 0, 0)
	f.exec(t, `UPDATE users SET status = 'suspended', suspended_reason = 'manual', suspended_at = now() - interval '15 days' WHERE id = $1`, f.owner)
	if ids, err := store.New(f.pool).IgloosOfLongSuspended(ctx, f.stamp()); err != nil || len(ids) != 1 || ids[0] != other {
		t.Errorf("the clean-up takes %v, %v; want only %s", ids, err, other)
	}
	hold(false)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if f.exists(t, id) {
		t.Error("it is still kept after the hold")
	}
}
