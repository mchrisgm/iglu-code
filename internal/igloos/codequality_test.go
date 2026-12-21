package igloos

import (
	"context"
	"maps"
	"strings"
	"testing"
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
	if len(d.hooks) != 1 || d.hooks[0].Mode != "off" || !strings.Contains(d.hooks[0].PreCommitConfig, "id: gitleaks") {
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
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"code_quality.profile":"analysts","code_quality.mode":"enforce"}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	e["code_quality.profile"], e["code_quality.mode"] = `"analysts"`, `"enforce"`
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.hooks) != 2 {
		t.Fatalf("after the policy changed: %d sends", len(d.hooks))
	}
	got := d.hooks[1]
	if got.Mode != "enforce" || !strings.Contains(got.PreCommitConfig, "--maxkb=2048") || strings.Contains(got.PreCommitConfig, "gitleaks") ||
		got.Fixes != "notebook outputs (nbstripout): git add the notebooks again: nbstripout removed their outputs\nlarge files: keep large files out of git (a data source or a drive)\n" {
		t.Errorf("sent %+v", got)
	}
}
