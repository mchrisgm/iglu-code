package igloos

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

type fixture struct {
	*Service
	pool  *pgxpool.Pool
	fake  *proxmox.Fake
	owner string
	vm    bool // its template is a virtual machine
	// windows: its template is one of Windows
	windows bool
}

func newFixture(t *testing.T, first, last int) *fixture {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{pool: pool, fake: proxmox.NewFake(9000)}
	f.Service = New(pool, f.fake, audit.New(pool, keys), keys, first, last)
	f.firewallWait = 0
	if err := pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ('Olga Owner') RETURNING id::text").Scan(&f.owner); err != nil {
		t.Fatal(err)
	}
	return f
}

// igloo adds an igloo record with a status, a container id (0 for none) and
// how long ago its status changed.
func (f *fixture) igloo(t *testing.T, name, status string, vmid int, since time.Duration) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	var v any
	if vmid != 0 {
		v = vmid
	}
	err := f.pool.QueryRow(context.Background(),
		"INSERT INTO igloos (owner_id, name, status, vmid, status_at) VALUES ($1, $2, $3, $4, now() - make_interval(secs => $5)) RETURNING id",
		f.owner, name, status, v, since.Seconds()).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// container puts a container on the fake cluster.
func (f *fixture) container(t *testing.T, vmid int, tags string) {
	t.Helper()
	ctx := context.Background()
	upid, err := f.fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: vmid, Hostname: "iglu-x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.fake.Wait(ctx, upid); err != nil {
		t.Fatal(err)
	}
	if err := f.fake.Configure(ctx, proxmox.FakeNode, vmid, url.Values{"tags": {tags}}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) statusOf(t *testing.T, id pgtype.UUID) (status, reason string) {
	t.Helper()
	if err := f.pool.QueryRow(context.Background(), "SELECT status, error FROM igloos WHERE id = $1", id).Scan(&status, &reason); err != nil {
		t.Fatal(err)
	}
	return status, reason
}

func TestContainerIDsSkipWhatIsTaken(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20003)
	f.igloo(t, "held", "running", 20000, 0)
	f.container(t, 20001, "") // another guest on the cluster
	a := f.igloo(t, "first", "queued", 0, 0)
	b := f.igloo(t, "second", "queued", 0, 0)
	c := f.igloo(t, "third", "queued", 0, 0)

	if got, err := f.AllocateVMID(ctx, a); err != nil || got != 20002 {
		t.Fatalf("first got %d, %v", got, err)
	}
	if got, err := f.AllocateVMID(ctx, b); err != nil || got != 20003 {
		t.Fatalf("second got %d, %v", got, err)
	}
	if _, err := f.AllocateVMID(ctx, c); !errors.Is(err, ErrNoVMID) {
		t.Fatalf("a full range gave %v", err)
	}
	if _, err := f.AllocateVMID(ctx, a); err == nil {
		t.Error("an igloo got a second id")
	}
}

func TestConcurrentAllocationsNeverShareAnID(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	const n = 12
	ids := make([]pgtype.UUID, n)
	for i := range ids {
		ids[i] = f.igloo(t, "igloo-"+string(rune('a'+i)), "queued", 0, 0)
	}
	got := make([]int, n)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			v, err := f.AllocateVMID(ctx, ids[i])
			if err != nil {
				t.Error(err)
			}
			got[i] = v
		})
	}
	wg.Wait()
	seen := map[int]bool{}
	for _, v := range got {
		if seen[v] {
			t.Fatalf("id %d given twice: %v", v, got)
		}
		seen[v] = true
	}
}

func TestRecoveryReportsOrphansAndFailsWhatIsBroken(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 29999)
	f.container(t, 20000, "iglu;iglu-11111111")            // owned
	f.container(t, 20001, "iglu;iglu-22222222;owner-abcd") // orphan
	f.container(t, 20002, "web")                           // not Iglu's
	healthy := f.igloo(t, "healthy", "running", 20000, time.Hour)
	missing := f.igloo(t, "missing", "stopped", 20005, time.Hour)
	stuck := f.igloo(t, "stuck", "starting", 0, 25*time.Minute)
	busy := f.igloo(t, "busy", "starting", 0, 5*time.Minute)
	queued := f.igloo(t, "queued", "queued", 0, time.Hour)
	going := f.igloo(t, "going", "deleting", 20006, time.Minute) // by another server, which just removed the container

	r, err := f.Recover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Orphans) != 1 || r.Orphans[0].VMID != 20001 {
		t.Errorf("orphans = %+v", r.Orphans)
	}
	if len(r.Missing) != 1 || r.Missing[0] != missing.String() || len(r.Stuck) != 1 || r.Stuck[0] != stuck.String() {
		t.Errorf("report = %+v", r)
	}
	for id, want := range map[pgtype.UUID][2]string{
		healthy: {"running", ""},
		missing: {"error", "container missing"},
		stuck:   {"error", "stuck starting for over 15 minutes"},
		busy:    {"starting", ""},
		queued:  {"queued", ""},
		going:   {"deleting", ""},
	} {
		if s, reason := f.statusOf(t, id); s != want[0] || reason != want[1] {
			t.Errorf("%s: %s %q, want %v", id, s, reason, want)
		}
	}
	orphans, err := store.New(f.pool).IglooOrphans(ctx)
	if err != nil || len(orphans) != 1 || orphans[0].Vmid != 20001 || orphans[0].Tags != "iglu;iglu-22222222;owner-abcd" {
		t.Errorf("stored orphans = %+v, %v", orphans, err)
	}
	if _, ok := f.fake.Container(20001); !ok {
		t.Error("recovery deleted an orphan")
	}
	var audited, events int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = 'igloo.recover'").Scan(&audited); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM igloo_events WHERE kind = 'recovery.error'").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if audited != 2 || events != 2 {
		t.Errorf("audited %d, events %d", audited, events)
	}

	// A second pass changes nothing more, and an orphan that is gone is forgotten.
	upid, _ := f.fake.Delete(ctx, proxmox.FakeNode, 20001)
	_ = f.fake.Wait(ctx, upid)
	r, err = f.Recover(ctx)
	if err != nil || len(r.Orphans)+len(r.Missing)+len(r.Stuck) != 0 {
		t.Errorf("second pass = %+v, %v", r, err)
	}
	if orphans, _ := store.New(f.pool).IglooOrphans(ctx); len(orphans) != 0 {
		t.Errorf("a removed orphan is still listed: %+v", orphans)
	}
}

func TestTagged(t *testing.T) {
	for tags, want := range map[string]bool{"iglu": true, "a;iglu;b": true, "iglu-1234": false, "": false, "x,iglu": true} {
		if tagged(tags) != want {
			t.Errorf("tagged(%q) = %v", tags, !want)
		}
	}
}
