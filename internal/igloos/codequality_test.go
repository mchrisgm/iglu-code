package igloos

import (
	"context"
	"maps"
	"strings"
	"testing"
	"time"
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
}
