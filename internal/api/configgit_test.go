package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/policies"
)

// TestAnEditInGitComesBackAsAnApprovedImport is spec §13.4's "propose from
// git" end to end: an edit shows as drift, waits for a second person, and is
// settled once it has applied.
func TestAnEditInGitComesBackAsAnApprovedImport(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin: config.import
	lucy := signIn(t, s, "microsoft", "lucy")   // a second approver
	erin := signIn(t, s, "microsoft", "erin")   // auditor: config.export only
	bob := signIn(t, s, "microsoft", "bob")
	ctx := t.Context()
	trading, err := s.policies.Create(ctx, policies.Draft{Name: "Trading", Kind: policies.Grant, Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`3`)}})
	if err != nil {
		t.Fatal(err)
	}
	const file = "policies/trading.yaml"
	repo := configio.GitRepo{}
	host := &configio.MockGit{Edit: func(files map[string][]byte) {
		files[file] = []byte(strings.Replace(string(files[file]), "igloos.max_igloos: 3", "igloos.max_igloos: 5", 1))
	}}
	s.configGit = &configio.GitSync{Exporter: s.export, Host: host, Repo: func(context.Context) (configio.GitRepo, error) { return repo, nil }}

	if got := decode[ConfigGit](t, call(s, http.MethodGet, "/api/admin/config-git", erin)); got.Repo != "" || got.Drift == nil {
		t.Fatalf("without a repository = %+v", got)
	}
	if rec := send(s, http.MethodPost, "/api/admin/config-git/propose", "", carol); rec.Code != http.StatusConflict {
		t.Fatalf("proposing without a repository = %d %s", rec.Code, rec.Body)
	}
	repo = configio.GitRepo{URL: "https://git.example.com/config", Branch: "main"}
	for range 2 { // the edit comes right after Iglu's first commit
		if _, err := pool.Exec(ctx, `UPDATE config_git SET checked_at = NULL`); err != nil {
			t.Fatal(err)
		}
		if err := s.configGit.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	got := decode[ConfigGit](t, call(s, http.MethodGet, "/api/admin/config-git", erin))
	if got.Repo != repo.URL || got.Commit == "" || got.CommittedAt == nil || got.CheckedAt == nil || len(got.Drift) != 1 || got.Drift[0].Path != file || got.Drift[0].Change != "edited" {
		t.Fatalf("status = %+v", got)
	}
	if rec := call(s, http.MethodGet, "/api/admin/config-git", bob); rec.Code != http.StatusForbidden {
		t.Fatalf("someone without config.export = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, "/api/admin/config-git/propose", "", erin); rec.Code != http.StatusForbidden {
		t.Fatalf("someone without config.import = %d", rec.Code)
	}

	v := decode[ImportValidation](t, send(s, http.MethodPost, "/api/admin/config-git/propose", "", carol))
	if v.Id == nil || v.Signature.Status != "unsigned" || len(v.Problems) > 0 {
		t.Fatalf("proposal = %+v", v)
	}
	for _, o := range v.Objects {
		if want := (map[bool]string{true: "update", false: "unchanged"})[o.Path == "policies/trading"]; string(o.Action) != want {
			t.Errorf("%s: %s, want %s", o.Path, o.Action, want)
		}
	}
	body := `{"import_id":"` + v.Id.String() + `","strategy":"overwrite","objects":["policies/trading"]`
	if rec := propose(s, http.MethodPost, "/api/admin/import", body+`}`, "From git", carol); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("without saying it is trusted = %d %s", rec.Code, rec.Body)
	}
	cr := decode[proposed](t, propose(s, http.MethodPost, "/api/admin/import", body+`,"accept_untrusted":true}`, "From git", carol)).ChangeRequest
	if p, err := s.policies.Get(ctx, trading.ID); err != nil || string(p.Fields["igloos.max_igloos"]) != "3" {
		t.Fatalf("before approval: %s, %v", p.Fields, err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+cr.Id.String()+"/approve", `{}`, lucy); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if p, err := s.policies.Get(ctx, trading.ID); err != nil || string(p.Fields["igloos.max_igloos"]) != "5" {
		t.Fatalf("after approval: %s, %v", p.Fields, err)
	}
	if err := s.configGit.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := decode[ConfigGit](t, call(s, http.MethodGet, "/api/admin/config-git", erin)); len(got.Drift) != 0 || got.Problem != "" {
		t.Fatalf("after the import = %+v", got)
	}
	audited := map[string]int{}
	rows, err := pool.Query(ctx, `SELECT action FROM audit_events WHERE action LIKE 'config.git%' OR action = 'config.import_validate' AND details_json->>'git_commit' <> ''`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		audited[a]++
	}
	var paths int // they can name a person, and the audit log cannot forget one
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action LIKE 'config.git%' AND (details_json->'counts' IS NULL OR details_json::text LIKE '%.yaml%')`).Scan(&paths); err != nil || paths != 0 {
		t.Fatalf("%d audit events without counts, or with file paths (%v)", paths, err)
	}
	if audited["config.git_commit"] != 1 || audited["config.git_drift"] != 1 || audited["config.import_validate"] != 1 {
		t.Fatalf("audited %v", audited)
	}
}
