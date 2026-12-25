package igloos

import (
	"context"
	"errors"
	"io"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func (d *dialled) WorkArchive(ctx context.Context, without ...string) (io.ReadCloser, int64, error) {
	if d.workErr != nil {
		return nil, 0, d.workErr
	}
	tarball, size, err := agentapi.Fake{}.WorkArchive(ctx, without...)
	if d.workSize != 0 {
		size = d.workSize
	}
	if d.workStream != nil {
		return io.NopCloser(d.workStream), 0, nil
	}
	return tarball, size, err
}

func (d *dialled) RestoreWork(ctx context.Context, r io.Reader) (agentapi.Restored, error) {
	if d.workStream != nil {
		n, err := io.Copy(io.Discard, r)
		return agentapi.Restored{Bytes: n}, err
	}
	if d.aroundRestore != nil {
		d.aroundRestore(false)
		defer d.aroundRestore(true)
	}
	got, err := agentapi.Fake{}.RestoreWork(ctx, r)
	d.restored = append(d.restored, got)
	return got, err
}

// newerTemplate registers base 2026.12.2, built after the version igloos
// are built from.
func (f *fixture) newerTemplate(t *testing.T) {
	t.Helper()
	if err := store.New(f.pool).UpsertTemplate(context.Background(), store.UpsertTemplateParams{
		ID: "base", Version: "2026.12.2", Name: "Base", Flavour: "base", Status: "current", Vmid: 9001,
		BuiltAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMoveCheckRefusesWhatCannotMove(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.built(t, d)

	var no *Refusal
	if _, err := f.MoveCheck(ctx, id.String(), f.owner); !errors.As(err, &no) || no.Code != "no_update" {
		t.Errorf("with no newer version: %v", err)
	}
	f.newerTemplate(t)
	if _, err := f.MoveCheck(ctx, id.String(), "00000000-0000-0000-0000-000000000001"); !errors.As(err, &no) || no.Code != "owner_only" {
		t.Errorf("by someone else: %v", err)
	}
	d.workSize = 21 * gb
	if _, err := f.MoveCheck(ctx, id.String(), f.owner); !errors.As(err, &no) || no.Code != "too_big" ||
		!strings.Contains(no.Message, "21.0 GB; a move carries at most 20 GB") {
		t.Errorf("a 21 GB folder: %v", err)
	}
	d.workSize = 0
	if ig, err := f.MoveCheck(ctx, id.String(), f.owner); err != nil || ig.ID != id {
		t.Errorf("MoveCheck = %v, %v", ig.ID, err)
	}
	// A stopped igloo moves too; its folder is measured at the copy.
	d.workSize = 21 * gb
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET status = 'stopped' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.MoveCheck(ctx, id.String(), f.owner); err != nil {
		t.Errorf("a stopped igloo: %v", err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET status = 'archived' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	var busy *Busy
	if _, err := f.MoveCheck(ctx, id.String(), f.owner); !errors.As(err, &busy) {
		t.Errorf("an archived igloo: %v", err)
	}
}

func TestMoveWorkCopiesTheFolderAndTellsTheOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Notices = notify.New(f.pool)
	d := &dialled{}
	old := f.built(t, d)
	next := f.queue(t, "next", "2026.12.1", size(1, 2048, 10, false))
	var owner pgtype.UUID
	if err := owner.Scan(f.owner); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET moved_from = $1 WHERE id = $2", old, next); err != nil {
		t.Fatal(err)
	}
	if err := f.moveWork(ctx, next, owner, "next", old, d, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(d.restored) != 1 || d.restored[0].Files != 5 {
		t.Errorf("restored %+v", d.restored)
	}
	if got := f.events(t, next, "move.done"); len(got) != 1 || got[0]["files"] != float64(5) {
		t.Errorf("move.done events %v", got)
	}
	var title, body string
	if err := f.pool.QueryRow(ctx, "SELECT title, body FROM notifications WHERE kind = $1", notify.IglooMoved).Scan(&title, &body); err != nil ||
		title != "Your work is in next" || body != "5 files (under 1 MB) copied from enrolling. Check your work, then delete enrolling." {
		t.Errorf("notice %q %q, %v", title, body, err)
	}

	// The old igloo is deleting meanwhile: the new one is told, and offers no delete.
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET status = 'deleting' WHERE id = $1", old); err != nil {
		t.Fatal(err)
	}
	if err := f.moveWork(ctx, next, owner, "next", old, d, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := f.events(t, next, "move.failed"); len(got) != 1 || got[0]["error"] != "enrolling is deleting, so its work folder cannot be read" {
		t.Errorf("move.failed events %v", got)
	}
	var cleared bool
	if err := f.pool.QueryRow(ctx, "SELECT moved_from IS NULL FROM igloos WHERE id = $1", next).Scan(&cleared); err != nil || !cleared {
		t.Errorf("moved_from cleared %v, %v", cleared, err)
	}
}

func TestMoveWorkStartsAStoppedIglooForTheCopyOnly(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	old := f.built(t, d)
	if _, err := f.Stop(ctx, old.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	// Its template is blocked past the grace period, so it could not start on its own.
	if _, err := f.pool.Exec(ctx, "UPDATE templates SET status = 'blocked', blocked_at = now() - interval '30 days'"); err != nil {
		t.Fatal(err)
	}
	next := f.queue(t, "next", "2026.12.1", size(1, 2048, 10, false))
	var owner pgtype.UUID
	if err := owner.Scan(f.owner); err != nil {
		t.Fatal(err)
	}
	if err := f.moveWork(ctx, next, owner, "next", old, d, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := f.events(t, next, "move.done"); len(got) != 1 {
		t.Errorf("move.done events %v, failed %v", got, f.events(t, next, "move.failed"))
	}
	if status, reason := f.statusOf(t, old); status != "stopped" {
		t.Errorf("the old igloo is %s (%s), want stopped again", status, reason)
	}
	if c, _ := f.fake.Container(f.vmidOf(t, old)); c.Status != "stopped" {
		t.Errorf("the old container is %s", c.Status)
	}

	// Too big now: the copy is refused, and the old igloo is stopped again all the same.
	d.workSize = 21 * gb
	if err := f.moveWork(ctx, next, owner, "next", old, d, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := f.events(t, next, "move.failed"); len(got) != 1 || !strings.Contains(got[0]["error"].(string), "over the 20 GB a move carries") {
		t.Errorf("move.failed events %v", got)
	}
	if status, _ := f.statusOf(t, old); status != "stopped" {
		t.Errorf("after the refused copy the old igloo is %s", status)
	}

	// Without a firewall nothing is copied, and it is stopped, not in error.
	f.Exposed = func(context.Context, netip.Addr) bool { return true }
	if err := f.moveWork(ctx, next, owner, "next", old, d, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := f.events(t, next, "move.failed"); len(got) != 2 || !strings.Contains(got[1]["error"].(string), "the firewall of this igloo has no effect") {
		t.Errorf("move.failed events %v", got)
	}
	if status, reason := f.statusOf(t, old); status != "stopped" {
		t.Errorf("without a firewall the old igloo is %s (%s)", status, reason)
	}
}

func TestProgressSaysHowFarTheCopyHasGot(t *testing.T) {
	var said []string
	p := &progress{r: strings.NewReader(strings.Repeat("x", 3<<20)), total: 2 << 20, detail: func(s string) error { said = append(said, s); return nil }}
	if _, err := io.Copy(io.Discard, p); err != nil {
		t.Fatal(err)
	}
	if last := said[len(said)-1]; last != "Copying your work folder: 2 MB of 2 MB" {
		t.Errorf("last detail %q", last)
	}
	if amount(3*gb/2) != "1.5 GB" {
		t.Errorf("amount = %s", amount(3*gb/2))
	}
}

func TestAMovedIglooCopiesInsteadOfCloning(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id, _, p := f.enrolled(t, d)
	// The fixture has one agent, so the igloo moves from itself;
	// it is configuring, so the copy fails and says so.
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET moved_from = id,
		repo_refs_json = '[{"provider":"github","repo":"firm/app"}]' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("status %s (%s)", status, reason)
	}
	if len(d.cloned) != 0 {
		t.Errorf("a moved igloo cloned %v", d.cloned)
	}
	if got := f.events(t, id, "move.failed"); len(got) != 1 || got[0]["error"] != "enrolling is configuring, so its work folder cannot be read" {
		t.Errorf("move.failed events %v", got)
	}
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) { clear(b); return len(b), nil }

// The header is counted before the second walk, so the stream may be longer.
func TestCopyStopsAStreamLongerThanTheCapWhateverItsHeaderSaid(t *testing.T) {
	old := tarSlack
	tarSlack = 1 << 20
	t.Cleanup(func() { tarSlack = old })
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Settings = settingsMap{"igloos.migrate_max_gb": 0}
	d := &dialled{}
	id := f.built(t, d)
	ig, err := f.Get(ctx, id.String())
	if err != nil {
		t.Fatal(err)
	}
	d.workStream = io.LimitReader(zeros{}, 3<<20)
	got, err := f.copyWork(ctx, ig, d, func(string) error { return nil })
	if err == nil || got.Bytes > 1<<20 {
		t.Errorf("copied %d bytes, %v; want a refusal at the cap", got.Bytes, err)
	}
}

// A personal secret scoped to the old igloo reaches the one it moves to (spec §12.7).
func TestAMoveCarriesScopedPersonalSecrets(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	f.exec(t, `INSERT INTO personal_secrets (id, user_id, name, value_enc, delivery, igloo_ids)
		SELECT gen_random_uuid(), owner_id, 'SCOPED', '\x00', 'env', ARRAY[id] FROM igloos WHERE id = $1`, id)
	f.exec(t, `INSERT INTO personal_secrets (id, user_id, name, value_enc, delivery, igloo_ids)
		SELECT gen_random_uuid(), owner_id, 'OTHER', '\x00', 'env', ARRAY[gen_random_uuid()] FROM igloos WHERE id = $1`, id)
	var template string
	if err := f.pool.QueryRow(ctx, `SELECT template_id FROM igloos WHERE id = $1`, id).Scan(&template); err != nil {
		t.Fatal(err)
	}
	moved, err := f.Create(ctx, audit.Event{}, NewIgloo{Owner: f.owner, Name: "moved", Template: template, MovedFrom: id.String(), MaxIgloos: 5, MaxRunning: 5})
	if err != nil {
		t.Fatal(err)
	}
	var names string
	if err := f.pool.QueryRow(ctx, `SELECT string_agg(name, ',' ORDER BY name) FROM personal_secrets WHERE $1 = ANY(igloo_ids)`, moved.ID).Scan(&names); err != nil || names != "SCOPED" {
		t.Fatalf("the new igloo holds %q, %v", names, err)
	}
}
