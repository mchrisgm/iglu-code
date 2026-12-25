package igloos

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/source"
)

func (d *dialled) Clone(_ context.Context, req agentapi.CloneRequest) (agentapi.Cloned, error) {
	d.cloned = append(d.cloned, req)
	if d.onClone != nil {
		d.onClone()
	}
	if d.cloneErr != nil {
		return agentapi.Cloned{}, d.cloneErr
	}
	got := agentapi.Cloned{Dir: req.Dir, Pins: d.pins}
	if req.PR != nil {
		got.Head = "c1"
	}
	return got, nil
}

func (d *dialled) UpdatePR(_ context.Context, req agentapi.PRUpdate) (agentapi.Cloned, error) {
	d.prUpdates = append(d.prUpdates, req)
	return agentapi.Cloned{Dir: req.Dir, Head: "c2"}, d.prErr
}

func (d *dialled) CloneProgress(context.Context, string) (int, error) {
	if d.percent == 0 {
		return 0, &agentapi.Refused{Status: 405, Message: "method not allowed"}
	}
	return d.percent, nil
}

// repos is what the owner may clone: firm/app on GitHub, with a token. pull
// is its one pull request.
type repos struct {
	signedOut bool
	pull      func() (source.PullRequest, error)
}

func (r repos) Pull(ctx context.Context, user, provider, fullName string, _ int) (source.Repo, source.PullRequest, error) {
	repo, err := r.Repo(ctx, user, provider, fullName)
	if err != nil {
		return repo, source.PullRequest{}, err
	}
	pr, err := r.pull()
	return repo, pr, err
}

func (r repos) Repo(_ context.Context, _, provider, fullName string) (source.Repo, error) {
	if r.signedOut {
		return source.Repo{}, source.ErrSignIn
	}
	// As AzureDevOpsProvider lists it: who may push is not said.
	if provider == source.AzureDevOps && fullName == "firm/proj/models" {
		return source.Repo{Provider: source.AzureDevOps, Org: "firm", Project: "proj", Name: "models", FullName: fullName}, nil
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
	// §7.5: a repository cloned later opens its provider with no network access.
	providers := func() []string {
		ig, err := f.Get(ctx, id.String())
		if err != nil {
			t.Fatal(err)
		}
		return ig.ScmProviders
	}
	if got := providers(); !slices.Equal(got, []string{source.GitHub}) {
		t.Errorf("providers %v", got)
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
	if _, err := f.Clone(ctx, id.String(), by, RepoRef{Provider: source.AzureDevOps, Repo: "firm/app"}); err == nil {
		t.Error("a signed-out clone went ahead")
	}
	if got := providers(); !slices.Equal(got, []string{source.GitHub}) {
		t.Errorf("a refused clone opened a provider: %v", got)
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

func TestARepositorysPinsAreInstalledOrFallBackToTheNearestAllowed(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	f.Notices = notify.New(f.pool)
	sum := strings.Repeat("c", 64)
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at) VALUES
		('python', '3.12.8', 'current', '`+sum+`', '`+sum+`', false, now()), ('python', '3.13.1', 'supported', '`+sum+`', '`+sum+`', false, now()),
		('node', '22.12.0', 'current', '`+sum+`', '`+sum+`', false, now()), ('node', '20.18.1', 'supported', '`+sum+`', '`+sum+`', false, now())`)
	d := &dialled{pins: map[string]string{"python": "3.13", "node": "18", "go": "1.24.3", "dotnet": "10.0.405"}}
	id := f.built(t, d)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"runtimes.allowed": {"python": ["3.*"], "node": ["22", "20"]}}',
		runtimes_json = '{"python": {"version": "3.12.8", "source": "policy"}}' WHERE id = $1`, id)
	f.exec(t, `INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES ($1, 'python', '3.12.8', 'policy')`, id)

	if _, err := f.Clone(ctx, id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}, RepoRef{Provider: source.GitHub, Repo: "firm/app"}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("after the clone: %s (%s)", status, reason)
	}
	// Python 3.13 is allowed: installed beside 3.12.8, which stays the
	// default. Node 18 is not: the nearest allowed (22, newest) is used. Go
	// and .NET are not allowed at all.
	want := agentapi.RuntimesRequest{
		Runtimes:  []agentapi.Runtime{{Lang: "python", Version: "3.12.8", SHA256: sum}, {Lang: "node", Version: "22.12.0", SHA256: sum}, {Lang: "python", Version: "3.13.1", SHA256: sum}},
		Defaults:  map[string]string{"python": "3.12.8"},
		Overrides: []agentapi.Override{{Dir: "app", Lang: "node", Version: "22.12.0", Pinned: "18"}},
	}
	if len(d.runtimes) != 1 || !reflect.DeepEqual(d.runtimes[0], want) {
		t.Errorf("the agent was asked %+v,\nwant %+v", d.runtimes, want)
	}
	rows, err := f.pool.Query(ctx, "SELECT lang || '@' || version || ' ' || source FROM igloo_runtimes WHERE igloo_id = $1 ORDER BY 1", id)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || !slices.Equal(got, []string{"node@22.12.0 repo", "python@3.12.8 policy", "python@3.13.1 repo"}) {
		t.Errorf("recorded %v, %v", got, err)
	}
	var body string
	if err := f.pool.QueryRow(ctx, "SELECT body FROM notifications WHERE kind = $1", notify.IglooRuntimeFallback).Scan(&body); err != nil ||
		body != "dotnet 10.0.405 is pinned, and no version of it is allowed. go 1.24.3 is pinned, and no version of it is allowed. node 18 is pinned but not allowed; 22.12.0 is used instead. To ask for it, request access to Language versions in the igloo's Edit settings." {
		t.Errorf("notice %q, %v", body, err)
	}
	// Pins are read again at each start: the same fallback is not told twice,
	// and a pin changed since the clone is honoured.
	restart := func(pins map[string]string) {
		t.Helper()
		d.repoPins = agentapi.Pins{Repos: map[string]map[string]string{"app": pins}}
		for _, act := range []func(context.Context, string, audit.Event) (Igloo, error){f.Stop, f.Start} {
			if _, err := act(ctx, id.String(), audit.Event{}); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
		}
	}
	notices := func() (n int) {
		t.Helper()
		_ = f.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE kind = $1", notify.IglooRuntimeFallback).Scan(&n)
		return n
	}
	restart(map[string]string{"python": "3.13", "node": "18", "go": "1.24.3", "dotnet": "10.0.405"})
	if len(d.runtimes) != 2 || notices() != 1 {
		t.Errorf("the same pins again: asked %d times, %d notices", len(d.runtimes), notices())
	}
	restart(map[string]string{"node": "20", "go": "1.24.3"})
	if got := d.runtimes[len(d.runtimes)-1].Runtimes; len(d.runtimes) != 3 || got[len(got)-1] != (agentapi.Runtime{Lang: "node", Version: "20.18.1", SHA256: sum}) || notices() != 2 {
		t.Errorf("a changed pin: asked %+v, %d notices", d.runtimes[2:], notices())
	}
	// R and Rust are switched by the agent's wrappers: the version is selected for the folder.
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at) VALUES ('r', '4.4.1', 'current', '`+sum+`', '`+sum+`', false, now()), ('rust', '1.101.0', 'current', '`+sum+`', '`+sum+`', false, now())`)
	f.exec(t, `UPDATE igloos SET settings_json = jsonb_set(settings_json, '{runtimes.allowed}', settings_json->'runtimes.allowed' || '{"r": ["4.4.*"], "rust": ["1.101.*"]}') WHERE id = $1`, id)
	restart(map[string]string{"node": "20", "go": "1.24.3", "r": "4.4", "rust": "1.99"})
	if last := d.runtimes[len(d.runtimes)-1]; !reflect.DeepEqual(last.Selected, []agentapi.Override{{Dir: "app", Lang: "r", Version: "4.4.1"}, {Dir: "app", Lang: "rust", Version: "1.101.0", Pinned: "1.99"}}) {
		t.Errorf("an R and a Rust pin: selected %+v", last.Selected)
	}
	// A pin changed in a running igloo is honoured when the owner asks.
	d.repoPins = agentapi.Pins{Repos: map[string]map[string]string{"app": {"python": "3.13"}}}
	asked := len(d.runtimes)
	f.exec(t, `DELETE FROM igloo_runtimes WHERE igloo_id = $1 AND version = '3.13.1'`, id)
	if _, err := f.RefreshPins(ctx, id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Fatal(err)
	}
	if last := d.runtimes[len(d.runtimes)-1]; len(d.runtimes) != asked+1 || last.Runtimes[len(last.Runtimes)-1].Version != "3.13.1" || f.audits(t, "igloo.refresh_languages", "success") != 1 {
		t.Errorf("after checking the pins %+v", last)
	}
}

// The agent's count shows on the igloo while it clones (spec §10); an agent
// without the call, as in the tests above, clones as before.
func TestAClonesProgressShowsOnTheIgloo(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	d := &dialled{percent: 42}
	id := f.built(t, d)
	f.ProgressEvery = 5 * time.Millisecond
	seen := ""
	d.onClone = func() {
		for i := 0; i < 400 && !strings.Contains(seen, "%"); i++ {
			if err := f.pool.QueryRow(ctx, "SELECT status_detail FROM igloos WHERE id = $1", id).Scan(&seen); err != nil {
				t.Error(err)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if _, err := f.Clone(ctx, id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}, RepoRef{Provider: source.GitHub, Repo: "firm/app", Ref: "v1"}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if seen != "Cloning firm/app (42%)" {
		t.Errorf("status detail = %q", seen)
	}
	if len(d.cloned) != 1 || d.cloned[0].Ref != "v1" {
		t.Errorf("the agent was asked %+v", d.cloned)
	}
}
