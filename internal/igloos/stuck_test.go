package igloos

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// quitting is a Proxmox whose snapshot never ends before the caller gives up.
type quitting struct {
	proxmox.API
	quit context.CancelFunc
}

func (q quitting) Snapshot(context.Context, string, int, string, string) (string, error) {
	q.quit()
	return "", errors.New("still running after the wait")
}

func TestTheReconcileLoopFindsStuckIgloos(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	_, _, r := f.running(t, generous)
	stuck := f.igloo(t, "stuck", "starting", 0, 25*time.Minute)
	busy := f.igloo(t, "busy", "saving", 0, 5*time.Minute)
	// The longest single step: the agent may take 20 minutes to install languages.
	installing := f.igloo(t, "installing", "configuring", 0, 19*time.Minute)
	// Enrolled and waiting for a free worker, however long that takes.
	waiting := f.igloo(t, "waiting", "configuring", 0, time.Hour)
	f.exec(t, `UPDATE igloos SET status_detail = 'Waiting for the agent' WHERE id = $1`, waiting)

	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ got, want string }{
		"stuck":      {first(f.statusOf(t, stuck)), "error"},
		"busy":       {first(f.statusOf(t, busy)), "saving"},
		"installing": {first(f.statusOf(t, installing)), "configuring"},
		"waiting":    {first(f.statusOf(t, waiting)), "configuring"},
	} {
		if c.got != c.want {
			t.Errorf("%s: %s, want %s", name, c.got, c.want)
		}
	}
}

func first(a, _ string) string { return a }

func TestABuildStepRestartsTheStuckTimer(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.igloo(t, "slow", "creating", 0, time.Hour)
	if err := store.New(f.pool).SetIglooDetail(ctx, store.SetIglooDetailParams{ID: id, Status: "creating", Detail: "Copying the template"}); err != nil {
		t.Fatal(err)
	}
	if got, err := f.failStuck(ctx); err != nil || len(got) != 0 {
		t.Errorf("a building igloo was judged stuck: %v, %v", got, err)
	}
}

func TestAFailureIsRecordedAfterTheWorksContextEnds(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	ig, err := f.Get(context.Background(), id.String())
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE igloos SET status = 'stopping' WHERE id = $1`, id)

	// The work gives up with its context, as at the 15 minute limit.
	ctx, quit := context.WithCancel(context.Background())
	f.actions.Add(1)
	f.finish(ctx, ig, "running", &action{name: "stop", to: "stopping", done: "stopped",
		work: func(context.Context, Igloo, string) error { quit(); return errors.New("still running after the wait") }})
	if status, _ := f.statusOf(t, id); status != "error" {
		t.Errorf("status %s, want error", status)
	}
}

func TestABuildFailureIsRecordedWhileTheServerStops(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id, _, p := f.enrolled(t, &dialled{})
	ctx, quit := context.WithCancel(context.Background())
	f.pve = quitting{f.fake, quit}
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if status, _ := f.statusOf(t, id); status != "error" {
		t.Errorf("status %s, want error", status)
	}
}
