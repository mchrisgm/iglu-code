package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestNamingRulesAndPreview(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads rules, changes none
	dave := signIn(t, s, "microsoft", "dave")   // no role
	const path = "/api/admin/naming-rules"
	rule := `{"id":"ops-repos","name":"Ops repositories","applies_to":"repo","template":"ops-{yyyy}-{project|kebab|trunc:30}","user_editable":"editable_within_rules","reserved_words":["admin"]}`

	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) []byte {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
		return rec.Body.Bytes()
	}
	expect("no role", http.MethodGet, path, "", dave, http.StatusForbidden, "forbidden")
	expect("an auditor creates", http.MethodPost, path, rule, erin, http.StatusForbidden, "forbidden")
	expect("a bad template", http.MethodPost, path, `{"id":"bad","name":"Bad","applies_to":"repo","template":"{nope}"}`, carol, http.StatusUnprocessableEntity, "invalid")
	expect("a bad pattern", http.MethodPost, path, `{"id":"bad","name":"Bad","applies_to":"repo","template":"{name}","allowed_pattern":"("}`, carol, http.StatusUnprocessableEntity, "invalid")

	rec := send(s, http.MethodPost, path, rule, carol)
	got := decode[NamingRule](t, rec)
	if rec.Code != http.StatusCreated || got.Prefix != "ops-" || *got.MinLen != 3 || *got.MaxLen != 64 || string(*got.Case) != "lower" || got.Version != 1 {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	expect("the same id", http.MethodPost, path, rule, carol, http.StatusConflict, "id_taken")
	if list := decode[ListNamingRules200JSONResponse](t, send(s, http.MethodGet, path, "", erin)); len(list.Rules) != 1 {
		t.Errorf("an auditor lists %+v", list)
	}

	preview := func(who *http.Cookie, body string) NamePreview {
		t.Helper()
		rec := send(s, http.MethodPost, "/api/naming/preview", body, who)
		if rec.Code != http.StatusOK {
			t.Fatalf("preview %s = %d %s", body, rec.Code, rec.Body)
		}
		return decode[NamePreview](t, rec)
	}
	expect("a rule the person is not given", http.MethodPost, "/api/naming/preview", `{"rule":"ops-repos","project":"Recon Tool"}`, dave, http.StatusForbidden, "forbidden")
	if _, err := pool.Exec(t.Context(), `INSERT INTO policies (name, kind, fields) VALUES ('Ops', 'grant', '{"projects.naming_rules": ["ops-repos"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Ops'`); err != nil {
		t.Fatal(err)
	}
	p := preview(dave, `{"rule":"ops-repos","project":"Recon Tool","provider":"github"}`)
	if !strings.HasPrefix(p.Name, "ops-2") || !strings.HasSuffix(p.Name, "-recon-tool") || len(p.Violations) != 0 || !p.Editable || !p.Available {
		t.Errorf("preview = %+v", p)
	}
	p = preview(dave, `{"rule":"ops-repos","project":"Recon Tool","edited":"admin-tool"}`)
	if codes := violationCodes(p.Violations); codes != "prefix,reserved" || p.Name != "admin-tool" {
		t.Errorf("an edit losing the prefix: %s %+v", codes, p)
	}
	expect("a draft from someone who manages nothing", http.MethodPost, "/api/naming/preview", `{"draft":{"name":"x","applies_to":"igloo","template":"{user}-{name}"}}`, dave, http.StatusForbidden, "forbidden")
	p = preview(carol, `{"draft":{"name":"x","applies_to":"igloo","template":"{user}-{name}"},"name":"box"}`)
	if !strings.HasSuffix(p.Name, "-box") || !p.Available {
		t.Errorf("a draft preview = %+v", p)
	}

	expect("a rule a policy names", http.MethodDelete, path+"/ops-repos", "", carol, http.StatusConflict, "in_use")
	change := `{"name":"Ops repositories","applies_to":"repo","template":"ops-{project|kebab}","version":1}`
	if rec := send(s, http.MethodPut, path+"/ops-repos", change, carol); rec.Code != http.StatusOK || decode[NamingRule](t, rec).Version != 2 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	expect("a stale version", http.MethodPut, path+"/ops-repos", change, carol, http.StatusConflict, "stale")
	if _, err := pool.Exec(t.Context(), `DELETE FROM group_policies WHERE policy_id = (SELECT id FROM policies WHERE name = 'Ops'); DELETE FROM policies WHERE name = 'Ops'`); err != nil {
		t.Fatal(err)
	}
	expect("delete", http.MethodDelete, path+"/ops-repos", "", carol, http.StatusNoContent, "")

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'naming_rule.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "naming_rule.create,naming_rule.change,naming_rule.delete" {
		t.Errorf("audited %q", actions)
	}
}

func violationCodes(vs []NameViolation) string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = string(v.Code)
	}
	return strings.Join(out, ",")
}

// {group} names a group the person is in through a provider link too, as
// people in Entra-linked groups are (spec §10.1, §5.1).
func TestPreviewNamesALinkedGroup(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	if _, err := pool.Exec(t.Context(), `
		WITH g AS (INSERT INTO groups (name) VALUES ('Quant Desk') RETURNING id)
		INSERT INTO group_external_links (group_id, provider, group_ref, display_name) SELECT id, 'github', '4343', 'firm/quant' FROM g`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		WITH account AS (
			INSERT INTO identities (provider, subject, user_id, login) VALUES ('github', 'gh-carol', $1, 'carolc') RETURNING provider, subject)
		INSERT INTO external_groups (provider, subject, group_id, name) SELECT provider, subject, '4343', '' FROM account`,
		userID(t, pool, "Carol Clark")); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/naming/preview", `{"draft":{"name":"x","applies_to":"repo","template":"{group|kebab}-{project|kebab}"},"project":"Risk"}`, carol)
	if p := decode[NamePreview](t, rec); rec.Code != http.StatusOK || p.Name != "quant-desk-risk" {
		t.Errorf("preview = %d %s", rec.Code, rec.Body)
	}
}
