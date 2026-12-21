package api

import (
	"net/http"
	"strings"
	"testing"
	"time"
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
	if rec := send(s, http.MethodPost, path, `{"id":"report","name":"Report","hooks":[]}`, carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a reserved id = %d %s", rec.Code, rec.Body)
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

func TestTheBlockedCommitReportCountsByGroupAndWeek(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin") // auditor: viewer's igloos.read_all, firm-wide
	dave := signIn(t, s, "microsoft", "dave") // no role
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO groups (name) VALUES ('Quant');
		INSERT INTO group_members (group_id, user_id) SELECT g.id, u.id FROM groups g, users u WHERE g.name = 'Quant' AND u.display_name LIKE 'Dave%';
		INSERT INTO code_quality_blocks (igloo_id, owner_id, day, blocks)
			SELECT gen_random_uuid(), id, d, 2 FROM users, (VALUES (current_date), (current_date - 1), (current_date - 200)) AS v(d)
			WHERE display_name LIKE 'Dave%'`); err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/code-quality/report"
	if rec := send(s, http.MethodGet, path, "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("no role: %d %s", rec.Code, rec.Body)
	}
	got := decode[GetCodeQualityReport200JSONResponse](t, send(s, http.MethodGet, path, "", erin))
	total := 0
	for _, r := range got.Rows {
		if r.GroupName != "Quant" || r.Week.Weekday() != time.Monday {
			t.Errorf("row %+v", r)
		}
		total += r.Blocks
	}
	if total != 4 { // the block 200 days ago is outside the report
		t.Errorf("report %+v", got)
	}
}
