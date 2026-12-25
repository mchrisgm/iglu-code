package igloos

import (
	"context"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestIgloosGetTheirPolicysCodeQualityChecks(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	e := ents{}
	maps.Copy(e, generous)
	id, d, r := f.running(t, e)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.hooks) != 1 || d.hooks[0].Mode != "off" || !strings.Contains(d.hooks[0].PreCommitConfig, "id: gitleaks") ||
		d.hooks[0].SecretMode != "off" || !strings.Contains(d.hooks[0].SecretRules, "useDefault = true") {
		t.Fatalf("sent %+v", d.hooks)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.hooks) != 1 {
		t.Errorf("sent again unchanged: %d", len(d.hooks))
	}

	if _, err := f.pool.Exec(ctx, `INSERT INTO code_quality_profiles (id, name, hooks, max_file_kb) VALUES ('analysts', 'Analysts', '{nbstripout,check-added-large-files}', 2048)`); err != nil {
		t.Fatal(err)
	}
	e["code_quality.profile"], e["code_quality.mode"] = `"analysts"`, `"enforce"`
	e["hygiene.secret_scanning"] = `"block"`
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.hooks) != 2 {
		t.Fatalf("after the policy changed: %d sends", len(d.hooks))
	}
	got := d.hooks[1]
	if got.Mode != "enforce" || got.SecretMode != "block" || !strings.Contains(got.PreCommitConfig, "--maxkb=2048") || strings.Contains(got.PreCommitConfig, "gitleaks") ||
		got.Fixes != "notebook outputs (nbstripout): git add the notebooks again: nbstripout removed their outputs\nlarge files: keep large files out of git (a data source or a drive)\n" {
		t.Errorf("sent %+v", got)
	}

	// Blocked commits: the agent's per-day counts are kept, days outside its
	// window dropped, and a lower count later never lowers the record.
	today := time.Now().UTC().Format(time.DateOnly)
	d.hookBlocks = map[string]int{today: 3, "1999-01-01": 5, "garbage": 1}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	d.hookBlocks = map[string]int{today: 1}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	var days, blocks int
	if err := f.pool.QueryRow(ctx, `SELECT count(*), coalesce(sum(blocks), 0) FROM code_quality_blocks WHERE igloo_id = $1`, id).Scan(&days, &blocks); err != nil {
		t.Fatal(err)
	}
	if days != 1 || blocks != 3 {
		t.Errorf("kept %d days, %d blocks", days, blocks)
	}

	// Secret findings: each is audited once however often the agent repeats
	// it, a malformed one is dropped, and a blocked commit is a denial.
	at := time.Now().UTC().Format(time.RFC3339)
	d.secretEvents = []agentapi.SecretEvent{
		{ID: "1-1-0", At: at, Hook: "pre-commit", Outcome: "blocked", Repo: "https://git.example/app.git", Rule: "aws-access-token", File: "config.py", Line: 3},
		{ID: "2-1-0", At: at, Hook: "pre-push", Outcome: "warned", Repo: "https://git.example/app.git", Rule: "firm-token", File: "a.env", Line: 1, Commit: "abc123"},
		{ID: "3-1-0", At: at, Hook: "post-merge", Outcome: "blocked", Rule: "x"},
		{ID: "", At: at, Hook: "pre-commit", Outcome: "blocked", Rule: "x"},
	}
	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var outcomes, details string
	if err := f.pool.QueryRow(ctx, `SELECT string_agg(outcome, ',' ORDER BY id), string_agg(details_json::text, ' ') FROM audit_events WHERE action = 'igloo.secret_detected'`).Scan(&outcomes, &details); err != nil {
		t.Fatal(err)
	}
	if outcomes != "denied,success" || !strings.Contains(details, "aws-access-token") || !strings.Contains(details, "abc123") {
		t.Errorf("audited %q: %s", outcomes, details)
	}

	// A Windows igloo gets the same, unless its template is from before the checks.
	f.exec(t, `UPDATE igloos SET workspace_kind = 'vm_windows' WHERE id = $1`, id)
	targets, err := store.New(f.pool).ReconcileTargets(ctx, id)
	if err != nil || len(targets) != 1 {
		t.Fatal(targets, err)
	}
	for name, c := range map[string]struct {
		err   error
		sends int
	}{"an old template": {&agentapi.Refused{Status: http.StatusNotFound}, 0}, "this one": {nil, 1}} {
		d.hooks, d.hooksHash, d.hooksErr = nil, "", c.err
		if err := r.one(ctx, targets[0]); err != nil || len(d.hooks) != c.sends {
			t.Errorf("%s: %d sends, %v", name, len(d.hooks), err)
		}
	}
}
