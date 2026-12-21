package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestCodeQualityProfilesAreManagedBySettingsAdmins(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin: manages settings
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	const path = "/api/admin/code-quality-profiles"

	list := decode[ListCodeQualityProfiles200JSONResponse](t, send(s, http.MethodGet, path, "", erin))
	if len(list.Profiles) != 1 || list.Profiles[0].Id != "firm" || len(list.Hooks) != 12 || list.Hooks[0].Fix != "ruff check --fix ." {
		t.Fatalf("an auditor lists %+v", list)
	}
	draft := `{"id":"analysts","name":"Analysts","hooks":["nbstripout","check-added-large-files"],"max_file_kb":1024}`
	if rec := send(s, http.MethodPost, path, draft, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor creates: %d", rec.Code)
	}
	rec := send(s, http.MethodPost, path, draft, carol)
	got := decode[CodeQualityProfile](t, rec)
	if rec.Code != http.StatusCreated || got.MaxFileKb != 1024 || !strings.Contains(got.PreCommitConfig, "check-added-large-files --maxkb=1024") {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, path, `{"id":"bad","name":"Bad","hooks":["fetch-a-hook"]}`, carol)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Details == nil || (*e.Details)["field"] != "hooks" {
		t.Errorf("an unknown check = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, path+"/analysts", `{"name":"Analysts","hooks":["nbstripout"],"version":1}`, carol); rec.Code != http.StatusOK {
		t.Errorf("change = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, path+"/analysts", `{"name":"Analysts","hooks":[],"version":1}`, carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "stale" {
		t.Errorf("a stale version = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodGet, path+"/gone", "", erin); rec.Code != http.StatusNotFound {
		t.Errorf("no profile = %d", rec.Code)
	}
	if rec := send(s, http.MethodGet, path+"/analysts/export", "", carol); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "- nbstripout") {
		t.Errorf("Export as YAML = %d %s", rec.Code, rec.Body)
	}

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'code_quality_profile.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "code_quality_profile.create,code_quality_profile.change" {
		t.Errorf("audited %q", actions)
	}
}
