package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestTheDLPLibraryIsManagedByDLPAdmins(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin: holds catalog.dlp.manage
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	const path = "/api/admin/dlp-patterns"

	list := decode[ListDLPPatterns200JSONResponse](t, send(s, http.MethodGet, path, "", erin))
	if len(list.Patterns) != 2 || list.Patterns[0].Id != "card-number" || list.Patterns[1].Id != "isin" {
		t.Fatalf("an auditor lists %+v", list)
	}
	draft := `{"id":"client-id","name":"Client id","regex":"\\bCL-[0-9]{6}\\b"}`
	if rec := send(s, http.MethodPost, path, draft, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor creates: %d", rec.Code)
	}
	rec := send(s, http.MethodPost, path, draft, carol)
	if got := decode[DLPPattern](t, rec); rec.Code != http.StatusCreated || got.Version != 1 || got.Regex != `\bCL-[0-9]{6}\b` {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	for body, field := range map[string]string{
		`{"id":"bad","name":"Bad","regex":"(unclosed"}`: "regex",
		`{"id":"empty","name":"Empty","regex":"a*"}`:    "regex",
		`{"id":"Bad_Id","name":"Upper","regex":"x"}`:    "id",
		`{"id":"again","name":"client ID","regex":"x"}`: "name",
	} {
		rec := send(s, http.MethodPost, path, body, carol)
		if e := decode[Error](t, rec); e.Details == nil || (*e.Details)["field"] != field {
			t.Errorf("%s = %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodPost, path, draft, carol); rec.Code != http.StatusConflict {
		t.Errorf("a taken id = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, path+"/client-id", `{"name":"Client id","regex":"\\bCL-[0-9]{7}\\b","version":1}`, carol); rec.Code != http.StatusOK {
		t.Errorf("change = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, path+"/client-id", `{"name":"Client id","regex":"x","version":1}`, carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "stale" {
		t.Errorf("a stale version = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodGet, path+"/gone", "", erin); rec.Code != http.StatusNotFound {
		t.Errorf("no pattern = %d", rec.Code)
	}
	if rec := send(s, http.MethodGet, path+"/client-id/export", "", carol); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "CL-[0-9]{7}") {
		t.Errorf("Export as YAML = %d %s", rec.Code, rec.Body)
	}

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'dlp_pattern.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "dlp_pattern.create,dlp_pattern.change" {
		t.Errorf("audited %q", actions)
	}
}
