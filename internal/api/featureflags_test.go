package api

import (
	"net/http"
	"testing"
)

func TestAdminsHoldAFeatureBackFromAChannel(t *testing.T) {
	s, pool := authServer(t)
	carol, erin := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "erin") // admin; auditor
	const path = "/api/admin/feature-flags"
	if rec := call(s, http.MethodGet, path, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor = %d", rec.Code)
	}
	all := decode[[]FeatureFlag](t, call(s, http.MethodGet, path, carol))
	if len(all) == 0 || all[0].Field != "jobs.jobs" || all[0].Label != "Jobs" || !all[0].Stable || !all[0].Preview || all[0].UpdatedAt != nil {
		t.Fatalf("%+v", all)
	}
	rec := send(s, http.MethodPut, path+"/jobs.jobs", `{"stable": false, "preview": true}`, carol)
	if got := decode[FeatureFlag](t, rec); rec.Code != http.StatusOK || got.Stable || !got.Preview || got.UpdatedBy == "" || got.UpdatedAt == nil {
		t.Errorf("%d %+v", rec.Code, got)
	}
	if rec := send(s, http.MethodPut, path+"/features.terminal", `{"stable": false, "preview": true}`, carol); rec.Code != http.StatusNotFound {
		t.Errorf("a feature without a flag = %d", rec.Code)
	}
	var before, after bool
	if err := pool.QueryRow(t.Context(), `SELECT (details_json->'before'->>'stable')::bool, (details_json->'after'->>'stable')::bool FROM audit_events WHERE action = 'feature_flag.update'`).Scan(&before, &after); err != nil || !before || after {
		t.Errorf("audited %v to %v, %v", before, after, err)
	}
}
