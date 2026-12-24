package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/store"
)

var pull12 = source.PullRequest{Number: 12, Title: "Fix the rate", Author: "bob", Source: "fix-rate", Target: "main", WebURL: "https://github.com/firm/app/pull/12", Head: "c1", State: source.Open}

func TestForPRSaysWhatToClone(t *testing.T) {
	github := source.Repo{Provider: source.GitHub, FullName: "firm/app"}
	ado := source.Repo{Provider: source.AzureDevOps, FullName: "firm/proj/models"}
	fork := func(from string) source.PullRequest {
		p := pull12
		p.Fork = from
		return p
	}
	closed := pull12
	closed.State = source.Closed
	for _, c := range []struct {
		name  string
		repo  source.Repo
		pull  source.PullRequest
		forks bool
		want  RepoRef
		code  string
	}{
		{"GitHub", github, pull12, false, RepoRef{Provider: source.GitHub, Repo: "firm/app", Branch: "fix-rate", PR: 12}, ""},
		{"Azure DevOps", ado, pull12, false, RepoRef{Provider: source.AzureDevOps, Repo: "firm/proj/models", Branch: "fix-rate", PR: 12}, ""},
		{"closed", github, closed, true, RepoRef{}, "pr_closed"},
		{"a fork", github, fork("eve/app"), false, RepoRef{}, "pr_fork"},
		{"a deleted fork", github, fork(source.GoneFork), false, RepoRef{}, "pr_fork"},
		{"a fork, allowed", github, fork("eve/app"), true, RepoRef{Provider: source.GitHub, Repo: "firm/app", PR: 12}, ""},
		{"an Azure DevOps fork, allowed", ado, fork("firm/proj/mine"), true, RepoRef{Provider: source.AzureDevOps, Repo: "firm/proj/mine", Branch: "fix-rate", PR: 12}, ""},
		{"a deleted Azure DevOps fork", ado, fork(source.GoneFork), true, RepoRef{}, "pr_fork"},
	} {
		_, ref, err := ForPR(c.repo, c.pull, c.forks)
		var no *Refusal
		if errors.As(err, &no); c.code != "" {
			if no == nil || no.Code != c.code {
				t.Errorf("%s: %v, want %s", c.name, err, c.code)
			}
			continue
		}
		if err != nil || ref != c.want {
			t.Errorf("%s: %+v, %v; want %+v", c.name, ref, err, c.want)
		}
	}
}

// reviewing builds a pull request igloo whose clone went well.
func (f *fixture) reviewing(t *testing.T, d *dialled) pgtype.UUID {
	t.Helper()
	ctx := context.Background()
	id, _, p := f.enrolled(t, d)
	repo, _ := f.Repos.Repo(ctx, f.owner, source.GitHub, "firm/app")
	pr, ref, err := ForPR(repo, pull12, false)
	if err != nil {
		t.Fatal(err)
	}
	rawPR, _ := json.Marshal(pr)
	refs, _ := json.Marshal([]RepoRef{ref})
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET kind = 'pr', pr_ref_json = $2, repo_refs_json = $3 WHERE id = $1", id, rawPR, refs); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("status %s (%s)", status, reason)
	}
	return id
}

func (f *fixture) prOf(t *testing.T, id pgtype.UUID) PR {
	t.Helper()
	p, err := PROf(f.record(t, id.String()))
	if err != nil || p == nil {
		t.Fatalf("pull request %+v, %v", p, err)
	}
	return *p
}

func TestAPullRequestIglooChecksItOutAndUpdatesIt(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{pull: func() (source.PullRequest, error) { return pull12, nil }}
	d := &dialled{}
	id := f.reviewing(t, d)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	if len(d.cloned) != 1 || d.cloned[0].Branch != "" || d.cloned[0].PR == nil || *d.cloned[0].PR != (agentapi.PullRequest{Number: 12, Ref: "refs/pull/12/head", PushTo: "fix-rate"}) {
		t.Fatalf("the agent was asked for %+v", d.cloned)
	}
	if p := f.prOf(t, id); p.HeadSHA != "c1" || p.Work != WorkUnknown {
		t.Errorf("after the clone: %+v", p)
	}

	// Unpushed work in its folder stops the update, work elsewhere does not.
	d.repos = []agentapi.RepoStatus{{Dir: "app", Changed: 1}, {Dir: "other", Changed: 1}}
	var unsaved *UnsavedWork
	if _, err := f.UpdatePR(ctx, id.String(), false, by); !errors.As(err, &unsaved) || len(unsaved.Repos) != 1 || unsaved.Repos[0].Dir != "app" {
		t.Fatalf("an update over changed files = %v", err)
	}
	// So does what the pull request's branch may have while another is checked out.
	d.repos = []agentapi.RepoStatus{{Dir: "app", Branch: "main", Elsewhere: 1}}
	if _, err := f.UpdatePR(ctx, id.String(), false, by); !errors.As(err, &unsaved) {
		t.Fatalf("an update over commits of a branch that is not checked out = %v", err)
	}
	if _, err := f.UpdatePR(ctx, id.String(), true, by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if len(d.prUpdates) != 1 || !d.prUpdates[0].Discard || d.prUpdates[0].PR.Number != 12 {
		t.Fatalf("updates %+v", d.prUpdates)
	}
	if p := f.prOf(t, id); p.HeadSHA != "c2" || p.LatestSHA != "c2" {
		t.Errorf("after the update: %+v", p)
	}
	if n := f.audits(t, "igloo.pr_update", "success"); n != 1 {
		t.Errorf("%d records of the update", n)
	}

	// A stash and other branches survive an update, so nobody is asked.
	d.repos = []agentapi.RepoStatus{{Dir: "app", Branch: "pr-12", Elsewhere: 2}}
	if _, err := f.UpdatePR(ctx, id.String(), false, by); err != nil {
		t.Fatalf("an update that loses nothing = %v", err)
	}
	f.actions.Wait()
	if len(d.prUpdates) != 2 || d.prUpdates[1].Discard {
		t.Fatalf("updates %+v", d.prUpdates)
	}

	// What the agent refuses harms nothing; a folder that is gone is cloned.
	d.repos, d.prErr = nil, &agentapi.Refused{Status: 409, Message: "the update would lose 1 changed files"}
	if _, err := f.UpdatePR(ctx, id.String(), false, by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, _ := f.statusOf(t, id); status != "running" || len(d.cloned) != 1 {
		t.Errorf("after a refused update: %s, %d clones", status, len(d.cloned))
	}
	d.prErr = &agentapi.Refused{Status: 404, Message: "no repository"}
	if _, err := f.UpdatePR(ctx, id.String(), false, by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, _ := f.statusOf(t, id); status != "running" || len(d.cloned) != 2 {
		t.Errorf("after an update of a missing folder: %s, %d clones", status, len(d.cloned))
	}

	normal := f.igloo(t, "normal", "running", 20090, 0)
	var no *Refusal
	if _, err := f.UpdatePR(ctx, normal.String(), false, by); !errors.As(err, &no) || no.Code != "no_pr" {
		t.Errorf("updating a normal igloo = %v", err)
	}
}

func TestAClosedPullRequestsIglooIsStoppedAndLaterDeleted(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	pull, lookup := pull12, error(nil)
	f.Repos = repos{pull: func() (source.PullRequest, error) { return pull, lookup }}
	f.Notices = notify.New(f.pool)
	now := time.Now()
	f.Now = func() time.Time { return now }
	d := &dialled{}
	id := f.reviewing(t, d)
	tend := func(want string) {
		t.Helper()
		if err := f.TendPRs(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
		status := "gone"
		if ig, err := f.Get(ctx, id.String()); err == nil {
			status = ig.Status
		}
		if status != want {
			t.Fatalf("the igloo is %s, want %s", status, want)
		}
	}
	notices := func() (titles []string) {
		t.Helper()
		var owner pgtype.UUID
		_ = owner.Scan(f.owner)
		rows, err := f.pool.Query(ctx, "SELECT title FROM notifications WHERE user_id = $1 AND kind = 'igloo.pr_closed' ORDER BY created_at", owner)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			titles = append(titles, s)
		}
		return titles
	}

	pull.Head, pull.Title = "c3", "Fix the rate, again"
	tend("running")
	if p := f.prOf(t, id); p.LatestSHA != "c3" || p.HeadSHA != "c1" || p.Title != "Fix the rate, again" || p.ClosedAt != nil {
		t.Errorf("a new commit: %+v", p)
	}
	lookup = source.ErrNoPull // the owner lost their access
	tend("running")
	lookup, pull.State = nil, source.Closed
	d.repos = []agentapi.RepoStatus{{Dir: "app", Unpushed: 1}}
	tend("saved")
	if p := f.prOf(t, id); p.ClosedAt == nil || !p.Stopped || p.Work != WorkSome {
		t.Errorf("once closed: %+v", p)
	}
	if got := notices(); len(got) != 1 || !strings.Contains(got[0], "was closed") {
		t.Errorf("notices %q", got)
	}

	// Opened again, it is as if nothing happened; closed again, it starts over.
	pull.State = source.Open
	tend("saved")
	if p := f.prOf(t, id); p.ClosedAt != nil || p.Stopped {
		t.Errorf("opened again: %+v", p)
	}
	now = now.Add(time.Hour)
	pull.State = source.Merged
	tend("saved")
	// Its owner may start it meanwhile: it is stopped once for each closing.
	if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	tend("running")

	// When its time is up, unpushed work keeps it.
	now = now.Add(24*time.Hour + time.Minute)
	tend("running")
	tend("running")
	if got := notices(); len(got) != 3 || !strings.Contains(got[2], "was not deleted") {
		t.Errorf("notices %q", got)
	}
	d.repos, d.unread = nil, 1 // a repository git cannot read may hold some
	tend("running")
	d.unread = 0
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET legal_hold = true WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	tend("running")
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET legal_hold = false WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	f.job(t, id)
	other := f.igloo(t, "other", "stopped", 0, 0)
	f.exec(t, "UPDATE igloos SET legal_hold = true WHERE id = $1", other) // which keeps this one's jobs
	tend("running")
	f.exec(t, "UPDATE igloos SET legal_hold = false WHERE id = $1", other)
	lookup = errors.New("the provider is down") // a merge is for good, so nobody asks
	tend("gone")

	var reason, number string
	if err := f.pool.QueryRow(ctx, "SELECT details_json->>'reason', details_json->'pr'->>'number' FROM audit_events WHERE action = 'igloo.delete'").Scan(&reason, &number); err != nil || reason != "its pull request was merged" || number != "12" {
		t.Errorf("the delete's record: %q, %q, %v", reason, number, err)
	}
	if n := f.audits(t, "igloo.park", "success"); n != 1 {
		t.Errorf("%d records of a stop", n)
	}
}

func TestAStoppedPullRequestIglooIsDeletedOnlyWhenNothingIsLost(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	pull := pull12
	pull.State = source.Closed
	f.Repos = repos{pull: func() (source.PullRequest, error) { return pull, nil }}
	d := &dialled{}
	id := f.reviewing(t, d)
	if _, err := f.Finish(ctx, id.String(), Finish{Keep: 5}, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if p := f.prOf(t, id); p.Work != WorkNone {
		t.Fatalf("stopped with everything pushed: %+v", p)
	}
	points, err := f.SavePoints(ctx, f.record(t, id.String()))
	if err != nil {
		t.Fatal(err)
	}
	f.Now = func() time.Time { return time.Now().Add(-48 * time.Hour) }
	if err := f.TendPRs(ctx); err != nil {
		t.Fatal(err)
	}
	f.Now = time.Now
	// The disk goes back to a moment whose work nobody has looked at.
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET status = 'stopped' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Restore(ctx, id.String(), points[len(points)-1].Name, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if err := f.TendPRs(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, _ := f.statusOf(t, id); status != "stopped" {
		t.Fatalf("with unknown work the igloo is %s", status)
	}
	if _, err := f.Reset(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if err := f.PRChanged(ctx, source.GitHub, "Firm/App", 12); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if _, err := f.Get(ctx, id.String()); !errors.Is(err, ErrNotFound) {
		t.Errorf("after a reset there was nothing to lose, yet the igloo is still there: %v", err)
	}
}

// A pass over many igloos takes minutes, and its list of them is as old.
func TestAPullRequestIglooThatChangedDuringAPassIsNotDeleted(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	pull := pull12
	pull.State = source.Merged
	f.Repos = repos{pull: func() (source.PullRequest, error) { return pull, nil }}
	d := &dialled{}
	id := f.reviewing(t, d)
	if _, err := f.Finish(ctx, id.String(), Finish{Keep: 5}, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	f.Now = func() time.Time { return time.Now().Add(-48 * time.Hour) }
	if err := f.TendPRs(ctx); err != nil {
		t.Fatal(err)
	}
	f.Now = time.Now
	listed, p := f.record(t, id.String()), f.prOf(t, id)
	if !p.Stopped || p.Work != WorkNone {
		t.Fatalf("the igloo is not one to delete: %+v", p)
	}
	for name, since := range map[string]string{
		"used again":   `UPDATE igloos SET pr_ref_json = pr_ref_json - 'unpushed' WHERE id = $1`,
		"kept":         `UPDATE igloos SET kind = 'normal' WHERE id = $1`,
		"opened again": `UPDATE igloos SET pr_ref_json = pr_ref_json - 'closed_at' WHERE id = $1`,
	} {
		if _, err := f.pool.Exec(ctx, since, id); err != nil {
			t.Fatal(err)
		}
		if err := f.cleanUp(ctx, listed, p); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		f.actions.Wait()
		if status, _ := f.statusOf(t, id); status != "saved" {
			t.Fatalf("%s since the list was made, and now it is %q", name, status)
		}
		if _, err := f.pool.Exec(ctx, "UPDATE igloos SET kind = 'pr', pr_ref_json = $2 WHERE id = $1", id, listed.PrRefJson); err != nil {
			t.Fatal(err)
		}
	}

	// Kept at the last moment, while the agent is asked for its work.
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET status = 'running' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	d.onStatus = func() {
		if _, err := f.KeepPR(ctx, id.String(), 9, audit.Event{}); err != nil {
			t.Error(err)
		}
	}
	if err := f.cleanUp(ctx, f.record(t, id.String()), p); err != nil {
		t.Error(err)
	}
	f.actions.Wait()
	if ig := f.record(t, id.String()); ig.Status != "running" || ig.Kind != "normal" {
		t.Errorf("kept while Iglu was about to delete it, the igloo is %s and %s", ig.Kind, ig.Status)
	}
}

type noRollback struct{ proxmox.API }

func (noRollback) Rollback(context.Context, string, int, string) (string, error) {
	return "", errors.New("the storage does not answer")
}

func TestAFailedResetDoesNotSayThatNothingWouldBeLost(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{pull: func() (source.PullRequest, error) { return pull12, nil }}
	id := f.reviewing(t, &dialled{repos: []agentapi.RepoStatus{{Dir: "app", Unpushed: 1}}})
	f.pve = noRollback{f.pve}
	if _, err := f.Reset(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, _ := f.statusOf(t, id); status != "error" {
		t.Fatalf("after a reset that failed the igloo is %s", status)
	}
	if p := f.prOf(t, id); p.Work == WorkNone {
		t.Error("the disk still has its work, and Iglu says there is none")
	}
}

func TestPullRequestIgloosHaveALimitOfTheirOwnUntilKept(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	f.templates(t, store.UpsertTemplateParams{ID: "base", Version: "1", Name: "Base", Flavour: "base", Status: "current", Vmid: 9000})
	repo, _ := f.Repos.Repo(ctx, f.owner, source.GitHub, "firm/app")
	pr, ref, err := ForPR(repo, pull12, false)
	if err != nil {
		t.Fatal(err)
	}
	normal := NewIgloo{Owner: f.owner, Name: "mine", Template: "base", MaxIgloos: 1, MaxPRs: 1, MaxRunning: 9}
	review := normal
	review.Name, review.PR, review.Repos = "review", &pr, []RepoRef{ref}
	if _, err := f.Create(ctx, audit.Event{}, normal); err != nil {
		t.Fatal(err)
	}
	ig, err := f.Create(ctx, audit.Event{}, review)
	if err != nil || ig.Kind != "pr" {
		t.Fatalf("a pull request igloo beside a full quota: %s, %v", ig.Kind, err)
	}
	var no *Refusal
	review.Name = "another"
	if _, err := f.Create(ctx, audit.Event{}, review); !errors.As(err, &no) || no.Code != "pr_igloo_limit" {
		t.Errorf("a second one = %v", err)
	}
	if _, err := f.KeepPR(ctx, ig.ID.String(), 1, audit.Event{}); !errors.As(err, &no) || no.Code != "igloo_limit" {
		t.Errorf("keeping it beside a full quota = %v", err)
	}
	kept, err := f.KeepPR(ctx, ig.ID.String(), 2, audit.Event{})
	if err != nil || kept.Kind != "normal" {
		t.Fatalf("kept as %s, %v", kept.Kind, err)
	}
	if _, err := f.KeepPR(ctx, ig.ID.String(), 9, audit.Event{}); !errors.As(err, &no) || no.Code != "no_pr" {
		t.Errorf("keeping it twice = %v", err)
	}
	if n := f.audits(t, "igloo.pr_keep", "success"); n != 1 {
		t.Errorf("%d records of keeping it", n)
	}
}
