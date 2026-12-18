package igloos

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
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
