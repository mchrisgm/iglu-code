package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func (f *fixture) templates(t *testing.T, rows ...store.UpsertTemplateParams) {
	t.Helper()
	for _, r := range rows {
		if err := store.New(f.pool).UpsertTemplate(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
}

func refusal(err error) string {
	var no *Refusal
	if errors.As(err, &no) {
		return no.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func TestCreateQueuesAnIglooOnTheNewestTemplateVersion(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	f.templates(t,
		store.UpsertTemplateParams{ID: "base", Version: "2026.11.1", Name: "Base", Flavour: "base", Status: "current", Vmid: 9000},
		store.UpsertTemplateParams{ID: "base", Version: "2026.12.1", Name: "Base", Flavour: "base", Status: "current", Vmid: 9001})
	if _, err := f.pool.Exec(ctx, "UPDATE templates SET built_at = built_at - interval '1 day' WHERE version = '2026.11.1'"); err != nil {
		t.Fatal(err)
	}
	woken := 0
	f.Queued = func() { woken++ }
	n := NewIgloo{Owner: f.owner, Name: "risk-model", Template: "base", MaxIgloos: 2, MaxRunning: 1,
		Repos:    []RepoRef{{Provider: "github", Repo: "firm/app", Branch: "main"}},
		Settings: map[string]json.RawMessage{"igloos.cores": json.RawMessage("2")}}

	ig, err := f.Create(ctx, audit.Event{}, n)
	if err != nil {
		t.Fatal(err)
	}
	if ig.Status != "queued" || ig.TemplateVersion != "2026.12.1" || string(ig.SettingsJson) != `{"igloos.cores": 2}` ||
		string(ig.RepoRefsJson) != `[{"repo": "firm/app", "branch": "main", "provider": "github"}]` || woken != 1 {
		t.Fatalf("igloo %+v, woken %d", ig, woken)
	}
	if got := f.audits(t, "igloo.create", "success"); got != 1 {
		t.Fatalf("%d igloo.create events", got)
	}

	// The same name again, and then over the running limit.
	if _, err := f.Create(ctx, audit.Event{}, n); refusal(err) != "running_limit" {
		t.Fatalf("second running igloo: %v", err)
	}
	n.MaxRunning = 2
	if _, err := f.Create(ctx, audit.Event{}, n); refusal(err) != "name_taken" {
		t.Fatalf("same name: %v", err)
	}
	n.Name = "risk-model-2"
	if _, err := f.Create(ctx, audit.Event{}, n); err != nil {
		t.Fatal(err)
	}
	// A move or restore brings the providers of what is already on the disk.
	moved := n
	moved.Name, moved.MaxRunning, moved.MaxIgloos, moved.Providers = "risk-model-m", 9, 9, []string{"github", "azure_devops"}
	if got, err := f.Create(ctx, audit.Event{}, moved); err != nil || !slices.Equal(got.ScmProviders, []string{"azure_devops", "github"}) {
		t.Fatalf("providers %v, %v", got.ScmProviders, err)
	}
	if !slices.Equal(ig.ScmProviders, []string{"github"}) {
		t.Errorf("providers %v", ig.ScmProviders)
	}
	n.Name, n.MaxRunning = "risk-model-3", 9
	if _, err := f.Create(ctx, audit.Event{}, n); refusal(err) != "igloo_limit" {
		t.Fatalf("third igloo: %v", err)
	}
}

func TestCreateRefusesWhatCannotBeBuilt(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	f.templates(t, store.UpsertTemplateParams{ID: "old", Version: "1", Name: "Old", Flavour: "base", Status: "blocked", Vmid: 9000})
	ok := NewIgloo{Owner: f.owner, Name: "risk-model", Template: "old", MaxIgloos: 5, MaxRunning: 5}
	for _, c := range []struct {
		name string
		edit func(*NewIgloo)
		want string
	}{
		{"bad name", func(n *NewIgloo) { n.Name = "Risk Model" }, "bad_name"},
		{"blocked template", func(*NewIgloo) {}, "template_blocked"},
		{"no template", func(n *NewIgloo) { n.Template = "nope" }, "no_template"},
		{"repo they cannot see", func(n *NewIgloo) {
			f.templates(t, store.UpsertTemplateParams{ID: "base", Version: "1", Name: "Base", Flavour: "base", Status: "current", Vmid: 9001})
			n.Template, n.Repos = "base", []RepoRef{{Provider: "github", Repo: "firm/secret"}}
		}, "no_repo"},
		{"app the template lacks", func(n *NewIgloo) {
			n.Template, n.Settings = "base", map[string]json.RawMessage{"workspace.apps": json.RawMessage(`["vscode","rstudio"]`)}
		}, "app_not_shipped"},
		// Last: it leaves f.Frozen set.
		{"frozen", func(n *NewIgloo) {
			f.templates(t, store.UpsertTemplateParams{ID: "base", Version: "1", Name: "Base", Flavour: "base", Status: "current", Vmid: 9001})
			n.Template = "base"
			f.Frozen = func(_ context.Context, owner pgtype.UUID, template string) (string, error) {
				if owner.String() != f.owner || template != "base" {
					t.Errorf("Frozen(%s, %s)", owner, template)
				}
				return "Upgrade until 18:00", nil
			}
		}, "frozen"},
	} {
		n := ok
		c.edit(&n)
		if _, err := f.Create(ctx, audit.Event{}, n); refusal(err) != c.want {
			t.Errorf("%s: %v, want %s", c.name, err, c.want)
		}
	}
	var made int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM igloos").Scan(&made); err != nil || made != 0 {
		t.Fatalf("%d igloos made, %v", made, err)
	}
}
