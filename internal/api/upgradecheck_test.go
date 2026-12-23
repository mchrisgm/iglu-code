package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/upgrade"
)

func TestAdminsSeeWhatTheNextReleaseChanges(t *testing.T) {
	s, pool := authServer(t)
	carol, erin := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "erin") // admin; auditor
	const path = "/api/admin/upgrade/check"
	if rec := call(s, http.MethodGet, path, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor = %d", rec.Code)
	}
	if got := decode[UpgradeStatus](t, call(s, http.MethodGet, path, carol)); got.Version == "" || got.Next != nil || len(got.Upgrades) != 0 {
		t.Errorf("before any check: %+v", got)
	}
	unknown := upgrade.Template{ID: "base", Version: "1"}
	r := upgrade.Report{Version: "v9.0.0", CheckedAt: time.Now(), Notes: []upgrade.Note{{Version: "9.0.0", Title: "New", Body: "**It is**"}}, Steps: []upgrade.Step{{Version: "9.0.0", Step: "Do this"}},
		Migrations: []store.Migration{{Name: "1.sql", Needs: "v8.0.0"}}, Agents: []upgrade.Agent{{Version: "v1.0.0", Igloos: 2}}, Templates: []upgrade.Template{unknown}, Problems: []string{}}
	if err := r.Save(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	q := store.New(pool)
	id, err := q.BeginUpgrade(t.Context(), store.BeginUpgradeParams{Host: "iglu-1", FromVersion: "v7.0.0", Version: "v8.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.EndUpgrade(t.Context(), store.EndUpgradeParams{ID: id, State: "rolled_back", Detail: "not ready"}); err != nil {
		t.Fatal(err)
	}
	got := decode[UpgradeStatus](t, call(s, http.MethodGet, path, carol))
	if got.Next == nil || got.Next.Notes[0].Body != "**It is**" || got.Next.Steps[0].Step != "Do this" || got.Next.Migrations[0].Needs != "v8.0.0" || got.Next.Agents[0].Igloos != 2 || got.Next.Templates[0].Supported != nil {
		t.Errorf("the next release: %+v", got.Next)
	}
	if len(got.Upgrades) != 1 || got.Upgrades[0].From != "v7.0.0" || got.Upgrades[0].State != ServerUpgradeStateRolledBack || got.Upgrades[0].EndedAt == nil {
		t.Errorf("the upgrades: %+v", got.Upgrades)
	}
}
