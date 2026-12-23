package tunnel

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// desktop opens Alice's igloo for user, whom answer allows until it says
// otherwise.
func (f *fixture) desktop(t *testing.T, user string, answer *error) *Held {
	t.Helper()
	var id, igloo pgtype.UUID
	if err := errors.Join(id.Scan(user), igloo.Scan(f.igloo)); err != nil {
		t.Fatal(err)
	}
	ig, err := store.New(f.pool).IglooByID(context.Background(), igloo)
	if err != nil {
		t.Fatal(err)
	}
	x, err := f.OpenDesktop(context.Background(), id, ig, pgtype.UUID{}, func(context.Context) error { return *answer }, func(_ context.Context, opened bool, d Tunnel) {
		f.hear(map[bool]string{true: "open ", false: "close "}[opened]+d.Object(), d)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { x.Close(Finished) })
	return x
}

func TestADesktopIsCutWhenItsCheckSaysSo(t *testing.T) {
	f := newFixture(t)
	for want, answer := range map[string]error{NotAllowed: Refuse("not_yours", "Not yours."), SignedOut: End(SignedOut)} {
		allowed := error(nil)
		x := f.desktop(t, f.alice, &allowed)
		f.Recheck()
		if err := f.Pass(context.Background()); err != nil {
			t.Fatal(err)
		}
		select {
		case <-x.Done():
			t.Fatalf("%s: cut while it was allowed: %s", want, x.Why())
		default:
		}
		allowed = answer
		f.Recheck()
		if err := f.Pass(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := x.Why(); got != want {
			t.Errorf("cut for %q, want %q", got, want)
		}
	}
}

// Its picture moves by itself, so that only what the person does keeps an
// igloo from being stopped for idleness.
func TestADesktopIsInUseWhenItsPersonDoesSomething(t *testing.T) {
	f := newFixture(t)
	allowed := error(nil)
	x := f.desktop(t, f.alice, &allowed)
	active := func() string {
		if err := f.Pass(context.Background()); err != nil {
			t.Fatal(err)
		}
		return f.one(t, `SELECT (last_active_at = $2)::text FROM igloos WHERE id = $1`, f.igloo, f.Now())
	}
	x.Moved(0, 5000)
	if active() != "false" {
		t.Error("a picture alone counts as work")
	}
	x.Worked()
	if active() != "true" {
		t.Error("a click does not count as work")
	}
	f.advance(2 * time.Minute)
	if active() != "false" {
		t.Error("one click counts for ever")
	}
	if got := f.one(t, `SELECT bytes_out::text FROM tunnels WHERE id = $1`, x.ID()); got != "5000" {
		t.Errorf("bytes out %s", got)
	}
}

func TestADesktopOfSomeoneElseIsHeldAndKilled(t *testing.T) {
	f := newFixture(t)
	bob := f.one(t, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	allowed := error(nil)
	x := f.desktop(t, bob, &allowed)
	if err := f.Pass(context.Background()); err != nil {
		t.Fatal(err)
	}
	var id pgtype.UUID
	if err := id.Scan(x.ID()); err != nil {
		t.Fatal(err)
	}
	row, open, err := f.ByID(context.Background(), id)
	if err != nil || !open || row.Kind != KindDesktop {
		t.Fatalf("%+v, open %t, %v", row, open, err)
	}
	if ok, err := f.Kill(context.Background(), id); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := f.Pass(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := x.Why(); got != "killed" {
		t.Errorf("ended for %q", got)
	}
	if got := f.heard(); !slices.Equal(got, []string{"open desktop_session", "close desktop_session killed"}) {
		t.Errorf("recorded %q", got)
	}
}
