package igloos

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
)

func TestFinishWarnsOfUnpushedWorkThenSavesAndStops(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	uid := f.built(t, d)
	id := uid.String()
	clock := time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC)
	f.Now = func() time.Time { return clock }
	d.repos = []agentapi.RepoStatus{
		{Dir: "/home/dev/work/app", Branch: "main", Changed: 2, Upstream: true},
		{Dir: "/home/dev/work/docs", Branch: "main", Upstream: true},
	}

	_, err := f.Finish(ctx, id, Finish{Note: "end of day", Keep: 2}, audit.Event{})
	var unsaved *UnsavedWork
	if !errors.As(err, &unsaved) || len(unsaved.Repos) != 1 || unsaved.Repos[0].Dir != "/home/dev/work/app" {
		t.Fatalf("Finish with unpushed work = %v", err)
	}
	if status, _ := f.statusOf(t, uid); status != "running" {
		t.Fatalf("after the warning: %s", status)
	}

	ig, err := f.Finish(ctx, id, Finish{Note: "end of day", Keep: 2, Anyway: true}, audit.Event{})
	if err != nil || ig.Status != "saving" {
		t.Fatalf("Finish anyway = %s, %v", ig.Status, err)
	}
	f.actions.Wait()
	if status, _ := f.statusOf(t, ig.ID); status != "saved" {
		t.Fatalf("after Finish: %s", status)
	}
	if got := f.points(t, id); !slices.Equal(got, []string{"base", "save-20261218-170000"}) {
		t.Fatalf("save points %v", got)
	}
	if d.synced == 0 {
		t.Error("the disks were not flushed")
	}
	if n := f.audits(t, "igloo.finish", "success"); n != 1 {
		t.Errorf("%d igloo.finish events", n)
	}

	// Resume pushes the current settings to the agent again (spec §12.8).
	applied := len(d.applied)
	if _, err := f.Start(ctx, id, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if len(d.applied) != applied+1 {
		t.Errorf("resume applied the settings %d times", len(d.applied)-applied)
	}

	// At the policy's limit Finish asks which save point to replace.
	d.repos = nil
	clock = clock.Add(time.Hour)
	if _, err := f.Finish(ctx, id, Finish{Keep: 1}, audit.Event{}); refusal(err) != "save_points_full" {
		t.Fatalf("Finish at the limit = %v", err)
	}
	if _, err := f.Finish(ctx, id, Finish{Keep: 1, Replace: "base"}, audit.Event{}); refusal(err) != "no_save_point" {
		t.Fatalf("replacing the base = %v", err)
	}
	if _, err := f.Finish(ctx, id, Finish{Keep: 1, Replace: "save-20261218-170000"}, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if got := f.points(t, id); !slices.Equal(got, []string{"base", "save-20261218-180000"}) {
		t.Fatalf("after replacing: %v", got)
	}
}

func TestFinishWithoutNamedSavePointsTakesAnAutosave(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.built(t, d).String()
	f.Now = func() time.Time { return time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC) }
	if _, err := f.Finish(ctx, id, Finish{}, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if got := f.points(t, id); !slices.Equal(got, []string{"base", "auto-20261218-170000"}) {
		t.Fatalf("save points %v", got)
	}
}

func TestUnsavedWorkListsDirtyRepositoriesOfARunningIgloo(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{repos: []agentapi.RepoStatus{{Dir: "/home/dev/work/app", Unpushed: 3}, {Dir: "/home/dev/work/ok"}}}
	id := f.built(t, d).String()
	ig, _ := f.Get(ctx, id)
	repos, checked := f.UnsavedWork(ctx, ig)
	if !checked || len(repos) != 1 || repos[0].Unpushed != 3 {
		t.Fatalf("unsaved work = %+v, %v", repos, checked)
	}
	d.down = true
	if _, checked := f.UnsavedWork(ctx, ig); checked {
		t.Error("an agent that does not answer was counted as checked")
	}
}
