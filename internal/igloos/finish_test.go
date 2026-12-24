package igloos

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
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

func TestFinishReplacesNoSavePointOfAnIglooThatIsCutOff(t *testing.T) {
	ctx := context.Background()
	for _, when := range []string{"before it is asked", "while it stops"} {
		t.Run(when, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			id := f.built(t, &dialled{})
			if _, err := f.Snapshot(ctx, id.String(), "mine", 1, audit.Event{}); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
			mine := f.points(t, id.String())[1]
			f.Now = func() time.Time { return time.Now().Add(time.Minute) }
			cut := func() { f.exec(t, `UPDATE igloos SET network_cut_at = now() WHERE id = $1`, id) }
			if when == "while it stops" {
				f.pve = shuttingDown{API: f.pve, during: cut}
			} else {
				cut()
			}
			_, err := f.Finish(ctx, id.String(), Finish{Keep: 1, Replace: mine, Anyway: true}, audit.Event{})
			f.actions.Wait()
			var refused *Refusal
			if when == "before it is asked" && (!errors.As(err, &refused) || refused.Code != "kept") {
				t.Errorf("finish = %v", err)
			}
			if got := f.points(t, id.String()); !slices.Contains(got, mine) {
				t.Errorf("left: %v", got)
			}
		})
	}
}

// shuttingDown is a Proxmox that something happens beside while a guest stops.
type shuttingDown struct {
	proxmox.API
	during func()
}

func (s shuttingDown) Shutdown(ctx context.Context, node string, vmid int, grace time.Duration) (string, error) {
	s.during()
	return s.API.Shutdown(ctx, node, vmid, grace)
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

// jobRunning gives an igloo a job with a run going.
func (f *fixture) jobRunning(t *testing.T, igloo string) (job, run string) {
	t.Helper()
	ctx := context.Background()
	if err := f.pool.QueryRow(ctx, `INSERT INTO jobs (igloo_id, owner_id, name, type, argv_json, workdir, timeout_minutes)
		SELECT id, owner_id, 'train', 'run_now', '["python"]', '/home/dev/work', 60 FROM igloos WHERE id = $1 RETURNING id::text`, igloo).Scan(&job); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `INSERT INTO job_runs (job_id, igloo_id, owner_id, status, "trigger", igloo_was)
		SELECT $2, id, owner_id, 'running', 'manual', 'running' FROM igloos WHERE id = $1 RETURNING id::text`, igloo, job).Scan(&run); err != nil {
		t.Fatal(err)
	}
	return job, run
}

func TestFinishAsksAboutRunningJobs(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	uid := f.built(t, &dialled{})
	id := uid.String()
	_, run := f.jobRunning(t, id)
	_, err := f.Finish(ctx, id, Finish{Keep: 2, Anyway: true}, audit.Event{})
	var jobs *RunningJobs
	if !errors.As(err, &jobs) || len(jobs.Runs) != 1 || jobs.Runs[0].Name != "train" {
		t.Fatalf("Finish with a job running = %v", err)
	}
	ig, err := f.FinishAfterJobs(ctx, id, LaterFinish{Note: "end of day", Keep: 2, By: "alice"}, audit.Event{})
	if err != nil || ig.Status != "running" || ig.FinishAfterJobs == nil {
		t.Fatalf("Finish once the jobs have = %s, %v", ig.Status, err)
	}
	if ig, err = f.KeepRunning(ctx, id, audit.Event{}); err != nil || ig.FinishAfterJobs != nil {
		t.Fatalf("keep running = %v", err)
	}
	if f.audits(t, "igloo.finish_after_jobs", "success") != 1 || f.audits(t, "igloo.finish_after_jobs_cancel", "success") != 1 {
		t.Error("one of the two was not recorded")
	}
	if _, err := f.pool.Exec(ctx, `UPDATE job_runs SET status = 'succeeded', ended_at = now() WHERE id = $1`, run); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Finish(ctx, id, Finish{Keep: 2}, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if _, err := f.FinishAfterJobs(ctx, id, LaterFinish{Keep: 2}, audit.Event{}); err == nil {
		t.Error("a saved igloo was asked to finish later")
	}
}
