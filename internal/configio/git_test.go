package configio

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/policies"
)

// TestCompareNeverWritesOverAnEdit is the rule of configuration as code, a
// file at a time (spec §13.4).
func TestCompareNeverWritesOverAnEdit(t *testing.T) {
	file := func(name string) []byte { return []byte("slug: g\nname: " + name + "\n") }
	const path = "groups/g.yaml"
	for name, tc := range map[string]struct {
		ours, theirs, agreed []byte // nil for none
		writes               bool
		drift                string
	}{
		"new in Iglu":                       {ours: file("A"), writes: true},
		"the same":                          {ours: file("A"), theirs: file("A"), agreed: file("A")},
		"the same, laid out otherwise":      {ours: file("A"), theirs: []byte("# ours\nname: 'A'\nslug: g\n"), agreed: file("Old")},
		"changed in Iglu":                   {ours: file("B"), theirs: file("A"), agreed: file("A"), writes: true},
		"deleted in Iglu":                   {theirs: file("A"), agreed: file("A"), writes: true},
		"edited in git":                     {ours: file("A"), theirs: file("B"), agreed: file("A"), drift: "edited"},
		"changed on both sides":             {ours: file("C"), theirs: file("B"), agreed: file("A"), drift: "edited"},
		"changed alike on both sides":       {ours: file("B"), theirs: file("B"), agreed: file("A")},
		"edited in git, deleted in Iglu":    {theirs: file("B"), agreed: file("A"), drift: "edited"},
		"broken in git":                     {ours: file("A"), theirs: []byte("slug: [\n"), agreed: file("A"), drift: "edited"},
		"added in git":                      {theirs: file("A"), drift: "added"},
		"removed in git":                    {ours: file("A"), agreed: file("A"), drift: "removed"},
		"there before Iglu first looked":    {ours: file("A"), theirs: file("B"), drift: "edited"},
		"removed in git and deleted by now": {agreed: file("A")},
	} {
		t.Run(name, func(t *testing.T) {
			at := func(b []byte) map[string][]byte {
				if b == nil {
					return map[string][]byte{}
				}
				return map[string][]byte{path: b}
			}
			agreed := map[string]string{}
			if tc.agreed != nil {
				agreed[path] = digest(tc.agreed)
			}
			got := compare(at(tc.ours), at(tc.theirs), agreed)
			body, writes := got.files[path]
			if writes != tc.writes || string(body) != string(tc.ours) && writes {
				t.Errorf("writes %v %q", writes, body)
			}
			if drift := slices.Collect(func(yield func(string) bool) {
				for _, d := range got.drift {
					yield(d.Change)
				}
			}); strings.Join(drift, ",") != tc.drift {
				t.Errorf("drift = %v, want %q", drift, tc.drift)
			}
			// Whatever is settled now is settled at the next look too.
			after := at(tc.theirs)
			for p, b := range got.files {
				if after[p] = b; b == nil {
					delete(after, p)
				}
			}
			if again := compare(at(tc.ours), after, got.agreed); len(again.files) > 0 || len(again.drift) != len(got.drift) {
				t.Errorf("the next look: %+v", again)
			}
		})
	}
}

func TestTheRepositoryFollowsIgluAndShowsEdits(t *testing.T) {
	e, _ := newExporter(t)
	ctx := t.Context()
	var olga string
	if err := e.Pool.QueryRow(ctx, `INSERT INTO users (display_name, email) VALUES ('Olga', 'olga@firm.example') RETURNING id::text`).Scan(&olga); err != nil {
		t.Fatal(err)
	}
	quants, err := e.Groups.Create(ctx, groups.Draft{Name: "Quants", Description: "Models", Owners: []string{olga}})
	if err != nil {
		t.Fatal(err)
	}
	repo := GitRepo{URL: "https://git.example.com/config", Branch: "main"}
	host := &MockGit{}
	g := &GitSync{Exporter: e, Host: host, Repo: func(context.Context) (GitRepo, error) { return repo, nil }}
	open := func() *mockBranch {
		t.Helper()
		b, err := host.Open(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		return b.(*mockBranch)
	}
	push := func(path string, body []byte) {
		t.Helper()
		if _, err := open().Commit(ctx, "Theirs", map[string][]byte{path: body}); err != nil {
			t.Fatal(err)
		}
	}
	tick := func() GitStatus {
		t.Helper()
		if err := g.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		s, err := g.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	last := func() string { return host.branches[repo.URL+" main"].message }
	// applied stands for a change request that applied just now.
	applied := func() string {
		t.Helper()
		var id string
		if err := e.Pool.QueryRow(ctx, `INSERT INTO change_requests (author_provider, kind, operation, method, path, status, expires_at, applied_at)
			VALUES ('microsoft', 'group', 'UpdateGroup', 'PUT', '/x', 'applied', now(), now()) RETURNING id::text`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	describe := func(text string) {
		t.Helper()
		if _, err := e.Pool.Exec(ctx, `UPDATE groups SET description = $1 WHERE id = $2`, text, quants.ID); err != nil {
			t.Fatal(err)
		}
	}
	const file = "groups/quants.yaml"

	applied() // before the repository was named: no message lists it
	s := tick()
	if s.Commit == "" || s.Problem != "" || len(s.Drift) != 0 || last() != "Add Iglu's configuration\n" {
		t.Fatalf("after the first pass: %+v, %q", s, last())
	}
	files := open().files
	for _, path := range []string{"manifest.yaml", "manifest.sig", "settings/01-general.yaml", file} {
		if files[path] == nil {
			t.Errorf("%s was not committed (%v)", path, slices.Sorted(maps.Keys(files)))
		}
	}

	// Nothing applied, nothing due: the repository is left alone.
	describe("Changed without a request")
	if again := tick(); again.Commit != s.Commit {
		t.Fatal("a pass with nothing due made a commit")
	}
	one := applied()
	s = tick()
	if last() != "Apply change request "+one+"\n" || !strings.Contains(string(open().files[file]), "Changed without a request") {
		t.Fatalf("message = %q", last())
	}
	two, three := applied(), applied()
	describe("Twice")
	if tick(); !strings.Contains(last(), two) || !strings.Contains(last(), three) || strings.Contains(last(), one) {
		t.Fatalf("message = %q", last())
	}

	// An edit there is drift, and Iglu's own later change does not bury it.
	edited := []byte(strings.Replace(string(open().files[file]), "Twice", "From git", 1))
	push(file, edited)
	push("groups/new-team.yaml", []byte("slug: new-team\nname: New team\n"))
	held := applied()
	describe("From Iglu")
	s = tick()
	if !slices.Equal(s.Drift, []GitDrift{{"groups/new-team.yaml", "added"}, {file, "edited"}}) || string(open().files[file]) != string(edited) {
		t.Fatalf("drift = %+v, file %q", s.Drift, open().files[file])
	}

	// Proposing it checks the repository's files as an unsigned bundle.
	v, commit, err := g.Propose(ctx, olga)
	if err != nil {
		t.Fatal(err)
	}
	if commit != open().head || v.ID == "" || v.Signature.Status != "unsigned" || len(v.Problems) > 0 || !strings.Contains(v.Manifest.Exporter.Name, commit[:12]) {
		t.Fatalf("proposal of %s = %+v", commit, v)
	}
	changed := map[string]string{}
	for path, action := range actions(v) {
		if action != "unchanged" {
			changed[path] = action
		}
	}
	if !maps.Equal(changed, map[string]string{"groups/quants": "update", "groups/new-team": "create"}) {
		t.Fatalf("the proposal changes %v", changed)
	}

	// Once the edit is taken back, Iglu's change goes in under its request.
	push("groups/new-team.yaml", nil)
	push(file, []byte(strings.Replace(string(edited), "From git", "Twice", 1)))
	if s = tick(); len(s.Drift) != 0 || last() != "Apply change request "+held+"\n" || !strings.Contains(string(open().files[file]), "From Iglu") {
		t.Fatalf("after the edit was reverted: %+v, %q", s, last())
	}

	// Another repository starts afresh.
	repo.Branch = "other"
	if s, err := g.Status(ctx); err != nil || s.Commit != "" || !s.CheckedAt.IsZero() {
		t.Fatalf("status of a repository not looked at = %+v, %v", s, err)
	}
	if tick(); host.branches[repo.URL+" other"].message != "Add Iglu's configuration\n" {
		t.Fatal("the second repository did not start afresh")
	}
	var requests int
	if err := e.Pool.QueryRow(ctx, `SELECT count(*) FROM change_requests WHERE git_commit = ''`).Scan(&requests); err != nil || requests != 0 {
		t.Fatalf("%d requests left without a commit, %v", requests, err)
	}
}

func TestARepositoryProblemIsKeptForTheAdmins(t *testing.T) {
	e, p := newExporter(t)
	ctx := t.Context()
	if _, err := p.Create(ctx, policies.Draft{Name: "Dev", Kind: policies.Grant, Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`3`)}}); err != nil {
		t.Fatal(err)
	}
	var trouble error = &Problem{"The repository refused Iglu's token."}
	repo := GitRepo{URL: "https://git.example.com/config", Branch: "main"}
	g := &GitSync{Exporter: e, Host: refusing{}, Repo: func(context.Context) (GitRepo, error) { return repo, trouble }}
	see := func() string {
		t.Helper()
		if err := g.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		s, err := g.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s.Problem
	}
	if got := see(); got != "The repository refused Iglu's token." {
		t.Fatalf("a token that cannot be read: %q", got)
	}
	trouble = nil
	if _, _, err := g.Propose(ctx, ""); err == nil || err.Error() != "configio: No such host." {
		t.Fatalf("proposing: %v", err)
	}
	if got := see(); got != "No such host." {
		t.Fatalf("a host that cannot be reached: %q", got)
	}
	repo.URL = ""
	if _, _, err := g.Propose(ctx, ""); err == nil {
		t.Fatal("proposing without a repository worked")
	}
	if err := g.Tick(ctx); err != nil {
		t.Fatal(err)
	}
}

type refusing struct{}

func (refusing) Open(context.Context, GitRepo) (GitBranch, error) {
	return nil, &Problem{"No such host."}
}
