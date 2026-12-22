package igloos

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
)

func TestAnOwnerUpgradesALanguageAfterASavePoint(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	e := ents{"runtimes.allowed": `{"python": ["3.*"]}`}
	maps.Copy(e, generous)
	id, d, _ := f.running(t, e)
	sum := strings.Repeat("c", 64)
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at, eol_date) VALUES
		('python', '3.12.8', 'deprecated', '`+sum+`', '`+sum+`', false, now(), '2028-10-31'),
		('python', '3.12.10', 'current', '`+sum+`', '`+sum+`', false, now(), NULL),
		('python', '3.13.1', 'supported', '`+sum+`', '`+sum+`', false, now(), NULL),
		('python', '3.14.0', 'supported', '`+sum+`', '`+sum+`', false, now(), NULL)`)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"runtimes.allowed": {"python": ["3.*"]}}',
		runtimes_json = '{"python": {"version": "3.12.8", "source": "policy"}}' WHERE id = $1`, id)
	f.exec(t, `INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES ($1, 'python', '3.12.8', 'policy')`, id)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	ig, _ := f.Get(ctx, id.String())
	langs, err := f.Languages(ctx, ig)
	if err != nil || len(langs) != 1 || langs[0].Status != "deprecated" || !langs[0].EOL.Valid || !slices.Equal(langs[0].Upgrades, []string{"3.14.0", "3.13.1"}) {
		t.Fatalf("languages %+v, %v", langs, err)
	}

	// A patch is not an upgrade; unpushed work needs a yes.
	var no *Refusal
	if _, err := f.UpgradeRuntime(ctx, id.String(), "python", "3.12.10", false, by); !errors.As(err, &no) || no.Code != "not_offered" {
		t.Errorf("a patch as an upgrade: %v", err)
	}
	d.repos = []agentapi.RepoStatus{{Dir: "app", Branch: "main", Unpushed: 2}}
	var unsaved *UnsavedWork
	if _, err := f.UpgradeRuntime(ctx, id.String(), "python", "3.13.1", false, by); !errors.As(err, &unsaved) {
		t.Errorf("with unpushed work: %v", err)
	}

	if _, err := f.UpgradeRuntime(ctx, id.String(), "python", "3.13.1", true, by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("after the upgrade: %s (%s)", status, reason)
	}
	ig, _ = f.Get(ctx, id.String())
	if autos := f.autosaves(t, ig); len(autos) != 1 {
		t.Errorf("autosaves %v, want the one before the upgrade", autos)
	}
	last := d.runtimes[len(d.runtimes)-1]
	if len(last.Runtimes) != 2 || last.Defaults["python"] != "3.13.1" || len(last.Remove) != 0 {
		t.Errorf("the agent was asked %+v", last)
	}
	rows, err := f.pool.Query(ctx, "SELECT lang || '@' || version || ' ' || source FROM igloo_runtimes WHERE igloo_id = $1 ORDER BY 1", id)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := pgx.CollectRows(rows, pgx.RowTo[string]); err != nil || !slices.Equal(got, []string{"python@3.12.8 policy", "python@3.13.1 user"}) {
		t.Errorf("recorded %v, %v", got, err)
	}
	if langs, _ := f.Languages(ctx, ig); len(langs) != 1 || langs[0].Version != "3.13.1" || langs[0].Source != "user" || !slices.Equal(langs[0].Upgrades, []string{"3.14.0"}) {
		t.Errorf("after the upgrade %+v", langs)
	}
	if f.audits(t, "igloo.runtime.upgrade", "success") != 1 {
		t.Error("the upgrade was not audited once")
	}
}

// The set of languages changes on a running igloo, within its policy
// (spec §12.22, PUT /api/igloos/{id}/runtimes).
func TestAnOwnerChangesAnIgloosLanguages(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	e := ents{"runtimes.allowed": `{"python": ["3.*"], "node": ["22"], "java": ["21"]}`}
	maps.Copy(e, generous)
	id, d, _ := f.running(t, e)
	sum := strings.Repeat("c", 64)
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, published_at) VALUES
		('python', '3.12.8', 'current', '`+sum+`', '`+sum+`', now()), ('node', '22.12.0', 'current', '`+sum+`', '`+sum+`', now()),
		('java', '21.0.1', 'current', '`+sum+`', '`+sum+`', now())`)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"runtimes.allowed": {"python": ["3.*"], "node": ["22"], "java": ["21"]}}',
		runtimes_json = '{"python": {"version": "3.12.8", "source": "policy"}, "java": {"version": "21.0.1", "source": "user"}}' WHERE id = $1`, id)
	f.exec(t, `INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES ($1, 'python', '3.12.8', 'policy'), ($1, 'java', '21.0.1', 'user')`, id)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	var no *Refusal
	if _, err := f.SetLanguages(ctx, id.String(), map[string]string{"python": "2.7"}, by); !errors.As(err, &no) || no.Code != "not_entitled" {
		t.Errorf("a version not offered: %v", err)
	}
	if _, err := f.SetLanguages(ctx, id.String(), map[string]string{"python": "3.12.8", "node": "22.12.0"}, by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("after the change: %s (%s)", status, reason)
	}
	last := d.runtimes[len(d.runtimes)-1]
	if len(last.Runtimes) != 2 || last.Defaults["node"] != "22.12.0" || last.Defaults["python"] != "3.12.8" ||
		!slices.Equal(last.Remove, []agentapi.Runtime{{Lang: "java", Version: "21.0.1", SHA256: sum}}) {
		t.Errorf("the agent was asked %+v", last)
	}
	ig, _ := f.Get(ctx, id.String())
	langs, err := f.Languages(ctx, ig)
	if err != nil || len(langs) != 2 || langs[0].Lang != "node" || langs[0].Source != "user" || langs[1].Source != "policy" {
		t.Errorf("languages %+v, %v", langs, err)
	}
	if f.audits(t, "igloo.runtime.set", "success") != 1 {
		t.Error("the change was not audited")
	}
}
