package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// exportAll asks for everything a bundle can hold.
func exportAll(t *testing.T, s *Server, who *http.Cookie) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{"settings": []string{"all"}, "kinds": configio.Kinds, "group_members": true})
	if err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/admin/export", string(body), who)
	if rec.Code != http.StatusOK {
		t.Fatalf("export = %d %s", rec.Code, rec.Body)
	}
	return rec.Body.Bytes()
}

// Spec §13.4, §32.6: no value of a secret, sealed or plain, is in a bundle
// of everything.
func TestABundleOfEverythingHoldsNoSecretsValue(t *testing.T) {
	s, pool := authServer(t)
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave")
	const value = "s3cr3t-of-daves"
	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Mine', 'grant', '{"secrets.personal": true, "secrets.max_personal": 2}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{ //nolint:gosec // G101: a secret's name, no value
		"/api/admin/secrets":      `{"id":"market-key","name":"Market key","keyvault_secret_name":"market-data-api-key","env_var":"MARKET_KEY"}`,
		"/api/admin/data-sources": fmt.Sprintf(`{"slug":"legacy","name":"Legacy","type":"postgres","environment":"uat","classification":"internal","discoverable":true,"owners":[%q],"config":{"host":"legacy.db.firm.example","database":"l"},"auth_modes":["user_password"]}`, userID(t, pool, "Carol Clark")),
	} {
		if rec := send(s, http.MethodPost, path, body, carol); rec.Code/100 != 2 {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodPost, "/api/me/secrets", `{"name":"OPENAI_KEY","value":"`+value+`","delivery":"env"}`, dave); rec.Code != http.StatusCreated {
		t.Fatalf("personal secret = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, "/api/me/data-credentials/legacy", `{"username":"dave","password":"`+value+`"}`, dave); rec.Code/100 != 2 {
		t.Fatalf("data password = %d %s", rec.Code, rec.Body)
	}

	_, files, _, err := configio.Read(exportAll(t, s, carol))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(files["secrets/market-key.yaml"]), "market-data-api-key") || files["data-sources/legacy.yaml"] == nil {
		t.Fatalf("the bundle lacks the secret's name or the source: %d files", len(files))
	}
	// What Iglu keeps sealed must not travel either, the bundle's own signing
	// key least of all.
	needles := []string{value}
	rows, err := pool.Query(t.Context(), `SELECT encode(b, f) FROM (SELECT value_enc AS b FROM personal_secrets
		UNION ALL SELECT secret_enc FROM data_credentials UNION ALL SELECT private_key_sealed FROM config_signing_keys) s, (VALUES ('base64'), ('hex')) v (f)`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var sealed string
		if err := rows.Scan(&sealed); err != nil {
			t.Fatal(err)
		}
		needles = append(needles, strings.Split(sealed, "\n")[0]) // base64 comes in lines
	}
	if rows.Err() != nil || len(needles) != 7 {
		t.Fatalf("sealed values: %v %v", needles, rows.Err())
	}
	for name, content := range files {
		for _, n := range needles {
			if strings.Contains(string(content), n) {
				t.Errorf("%s holds a secret's value", name)
			}
		}
	}
}

// groupEntitlements is what a member of each group gets, by the group's name.
func groupEntitlements(t *testing.T, s *Server, pool *pgxpool.Pool) map[string]string {
	t.Helper()
	list, err := s.groups.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, g := range list {
		fields, err := s.entitlements.ForGroup(t.Context(), g.ID)
		if err != nil {
			t.Fatal(err)
		}
		for key, f := range fields {
			out[g.Name+" "+key] = string(f.Value)
		}
	}
	return out
}

// Spec §13.4, §32.6: a full export put into an empty Iglu gives everyone the
// same effective entitlements, and exporting that Iglu gives the same bundle.
func TestAFullExportMovesToAnEmptyIglu(t *testing.T) {
	from, fromDB := authServer(t)
	carol := signIn(t, from, "microsoft", "carol")
	signIn(t, from, "microsoft", "dave")
	owner := userID(t, fromDB, "Carol Clark")
	do := func(method, path, body string) string {
		t.Helper()
		rec := send(from, method, path, body, carol)
		if rec.Code/100 != 2 {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
		}
		var made struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &made)
		return made.ID
	}
	desk := do(http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Desk","owners":[%q]}`, owner))
	rates := do(http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Rates","owners":[%q]}`, owner))
	do(http.MethodPatch, "/api/admin/groups/"+rates, fmt.Sprintf(`{"version":1,"parents":[%q]}`, desk))
	do(http.MethodPost, "/api/admin/groups/"+rates+"/members", fmt.Sprintf(`{"users":[%q]}`, userID(t, fromDB, "Dave Diaz")))
	for group, policy := range map[string]string{
		desk:  `{"name":"Desk igloos","kind":"grant","fields":{"igloos.max_igloos":6,"igloos.cores":8,"igloos.allowed_templates":["base"]}}`,
		rates: `{"name":"Rates limits","kind":"restrict","fields":{"igloos.cores":4,"network.network_mode":"allowlist"}}`,
	} {
		p := do(http.MethodPost, "/api/admin/policies", policy)
		do(http.MethodPut, "/api/admin/groups/"+group+"/policies", fmt.Sprintf(`{"policies":[%q]}`, p))
	}
	do(http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"igloos.memory_mb","value":3072},{"key":"igloos.max_igloos","value":5,"ceiling":true}]}`)
	bundle := exportAll(t, from, carol)

	to, toDB := changeServer(t) // Carol alone can approve there: it applies at once
	carolThere := signIn(t, to, "microsoft", "carol")
	signIn(t, to, "microsoft", "dave")
	v := decode[ImportValidation](t, upload(to, "/api/admin/import/validate", bundle, carolThere))
	if len(v.Problems) != 0 || len(v.Mappings) != 0 {
		t.Fatalf("validation: problems %+v, mappings %+v", v.Problems, v.Mappings)
	}
	if rec := send(to, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite","accept_untrusted":true}`, carolThere); rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}

	want, got := groupEntitlements(t, from, fromDB), groupEntitlements(t, to, toDB)
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s = %s, was %s", key, got[key], value)
		}
	}
	if len(got) != len(want) || want["Rates igloos.cores"] != "4" || want["Desk igloos.max_igloos"] != "5" {
		t.Errorf("%d fields there, %d here; Rates' cores %s, Desk's igloos %s", len(got), len(want), want["Rates igloos.cores"], want["Desk igloos.max_igloos"])
	}
	dave, err := to.entitlements.For(t.Context(), userID(t, toDB, "Dave Diaz"))
	if err != nil || string(dave["igloos.cores"].Value) != "4" {
		t.Errorf("Dave's cores there = %s, %v", dave["igloos.cores"].Value, err)
	}

	_, before, _, err := configio.Read(bundle)
	if err != nil {
		t.Fatal(err)
	}
	_, after, _, err := configio.Read(exportAll(t, to, carolThere))
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range before {
		if !strings.HasPrefix(name, "manifest.") && string(after[name]) != string(content) {
			t.Errorf("%s differs:\n%s\nwas\n%s", name, after[name], content)
		}
	}
}

// Spec §13.4, §32.6: an import whose last object fails leaves nothing of the
// first behind.
func TestAnImportThatFailsPartWayChangesNothing(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	ctx := t.Context()
	for path, body := range map[string]string{
		"/api/admin/policies": `{"name":"Trading","kind":"grant","fields":{"igloos.max_igloos":3}}`,
		"/api/admin/groups":   fmt.Sprintf(`{"name":"Desk","owners":[%q]}`, userID(t, pool, "Carol Clark")),
	} {
		if rec := send(s, http.MethodPost, path, body, carol); rec.Code/100 != 2 {
			t.Fatalf("%s = %d %s", path, rec.Code, rec.Body)
		}
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["policies","groups"]}`, carol).Body.Bytes()
	// The policy and the group went; making the group again will fail, after
	// the policy was made.
	if _, err := pool.Exec(ctx, `DELETE FROM policies WHERE name = 'Trading'; DELETE FROM groups WHERE name = 'Desk';
		CREATE FUNCTION refuse_desk() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'the disk is full'; END $$;
		CREATE TRIGGER refuse_desk BEFORE INSERT ON groups FOR EACH ROW WHEN (NEW.name = 'Desk') EXECUTE FUNCTION refuse_desk()`); err != nil {
		t.Fatal(err)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	body := `{"import_id":"` + v.Id.String() + `","strategy":"overwrite"}`
	requests, versions := count(t, pool, "change_requests"), count(t, pool, "object_versions")
	if rec := send(s, http.MethodPost, "/api/admin/import", body, carol); rec.Code < 400 {
		t.Fatalf("an import that cannot finish = %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(strings.Join(policyNames(t, s, carol), ","), "Trading") {
		t.Error("the policy stayed though the import failed")
	}
	if r, n := count(t, pool, "change_requests"), count(t, pool, "object_versions"); r != requests || n != versions {
		t.Errorf("the failed import left %d change requests and %d versions", r-requests, n-versions)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM config_imports WHERE id = $1`, v.Id).Scan(&status); err != nil || status != "validated" {
		t.Errorf("the import is %q (%v), want validated: it can be tried again", status, err)
	}

	if _, err := pool.Exec(ctx, `DROP TRIGGER refuse_desk ON groups`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/import", body, carol); rec.Code != http.StatusOK {
		t.Fatalf("again, once it can = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(strings.Join(policyNames(t, s, carol), ","), "Trading") {
		t.Error("the policy is missing after the second try")
	}
}
