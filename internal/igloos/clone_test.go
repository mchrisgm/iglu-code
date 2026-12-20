package igloos

import (
	"context"
	"errors"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/source"
)

func (d *dialled) Clone(_ context.Context, req agentapi.CloneRequest) (agentapi.Cloned, error) {
	d.cloned = append(d.cloned, req)
	if d.cloneErr != nil {
		return agentapi.Cloned{}, d.cloneErr
	}
	return agentapi.Cloned{Dir: req.Dir}, nil
}

// repos is what the owner may clone: firm/app on GitHub, with a token.
type repos struct{ signedOut bool }

func (r repos) Repo(_ context.Context, _, provider, fullName string) (source.Repo, error) {
	if r.signedOut {
		return source.Repo{}, source.ErrSignIn
	}
	if provider != source.GitHub || fullName != "firm/app" {
		return source.Repo{}, source.ErrNoRepo
	}
	return source.Repo{Provider: source.GitHub, Org: "firm", Name: "app", FullName: "firm/app", CloneURL: "https://github.com/firm/app.git", CanPush: true}, nil
}

func (r repos) Authorization(context.Context, string, string) (string, error) {
	return "Basic dG9rZW4=", nil
}

func (r repos) GitToken(_ context.Context, _ string, _ source.Repo, write bool) (source.GitToken, error) {
	if write {
		return source.GitToken{Username: "x-access-token", Password: "write-token"}, nil
	}
	return source.GitToken{Username: "x-access-token", Password: "read-token"}, nil
}

func TestCloneIntoARunningIglooWithTheOwnersToken(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	d := &dialled{}
	id := f.built(t, d)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	ig, err := f.Clone(ctx, id.String(), by, RepoRef{Provider: source.GitHub, Repo: "firm/app", Branch: "develop", Shallow: true})
	if err != nil || ig.Status != "cloning" || ig.StatusDetail != "Cloning firm/app" {
		t.Fatalf("Clone = %s %q, %v", ig.Status, ig.StatusDetail, err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("after the clone: %s (%s)", status, reason)
	}
	want := agentapi.CloneRequest{URL: "https://github.com/firm/app.git", Dir: "app", Branch: "develop", Shallow: true, Authorization: "Basic dG9rZW4="}
	if len(d.cloned) != 1 || d.cloned[0] != want {
		t.Errorf("the agent was asked %+v, want %+v", d.cloned, want)
	}
	if n := f.audits(t, "igloo.clone", "success"); n != 1 {
		t.Errorf("%d clone audit records", n)
	}
	if got := f.events(t, id, "clone.done"); len(got) != 1 || got[0]["repo"] != "firm/app" || got[0]["dir"] != "app" {
		t.Errorf("clone.done events %v", got)
	}

	// A repository the owner may not clone, or a provider they are signed
	// out of, is refused before anything changes.
	var no *Refusal
	if _, err := f.Clone(ctx, id.String(), by, RepoRef{Provider: source.GitHub, Repo: "firm/secret"}); !errors.As(err, &no) || no.Code != "no_repo" {
		t.Errorf("Clone of another repository = %v", err)
	}
	f.Repos = repos{signedOut: true}
	if _, err := f.Clone(ctx, id.String(), by, RepoRef{Provider: source.GitHub, Repo: "firm/app"}); !errors.As(err, &no) || no.Code != "sign_in" {
		t.Errorf("Clone signed out = %v", err)
	}
	if n := f.audits(t, "igloo.clone", "success"); n != 1 {
		t.Errorf("refusals were audited: %d records", n)
	}
}

func TestAFailedCloneLeavesTheIglooRunningAndTellsTheOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	f.Notices = notify.New(f.pool)
	d := &dialled{cloneErr: &agentapi.Refused{Status: 422, Message: "fatal: Remote branch nope not found in upstream origin"}}
	id := f.built(t, d)

	if _, err := f.Clone(ctx, id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}, RepoRef{Provider: source.GitHub, Repo: "firm/app", Branch: "nope"}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("after a failed clone: %s (%s)", status, reason)
	}
	if got := f.events(t, id, "clone.failed"); len(got) != 1 || got[0]["error"] != "fatal: Remote branch nope not found in upstream origin" {
		t.Errorf("clone.failed events %v", got)
	}
	var body string
	if err := f.pool.QueryRow(ctx, "SELECT body FROM notifications WHERE kind = $1", notify.IglooCloneFailed).Scan(&body); err != nil ||
		body != "firm/app could not be cloned: fatal: Remote branch nope not found in upstream origin" {
		t.Errorf("notice %q, %v", body, err)
	}
}

func TestTheFirstConfigureClonesTheChosenRepositories(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	d := &dialled{}
	id, _, p := f.enrolled(t, d)
	f.exec(t, `UPDATE igloos SET repo_refs_json = '[{"provider":"github","repo":"firm/app","branch":"main"}]' WHERE id = $1`, id)
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("status %s (%s)", status, reason)
	}
	if len(d.cloned) != 1 || d.cloned[0].Dir != "app" || d.cloned[0].Branch != "main" {
		t.Errorf("the agent was asked %+v", d.cloned)
	}
	steps := []string{}
	for _, e := range f.events(t, id, "provision.step") {
		steps = append(steps, e["step"].(string))
	}
	if len(steps) < 2 || steps[len(steps)-2] != "snapshot" || steps[len(steps)-1] != "clone" {
		t.Errorf("steps %v, want the clone after the base snapshot", steps)
	}
}
