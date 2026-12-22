package api

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

func TestPersonalSecretsAreThePersonsOwnAndNeverShown(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	erin := signIn(t, s, "microsoft", "erin")
	const path = "/api/me/secrets"
	const value = "sk-dave-very-secret"
	draft := `{"name":"OPENAI_KEY","value":"` + value + `","description":"My key","delivery":"env"}`

	if list := decode[ListPersonalSecrets200JSONResponse](t, send(s, http.MethodGet, path, "", dave)); list.Allowed || list.Max != 10 || len(list.Secrets) != 0 {
		t.Fatalf("before any policy %+v", list)
	}
	if rec := send(s, http.MethodPost, path, draft, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("without secrets.personal = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Mine', 'grant', '{"secrets.personal": true, "secrets.max_personal": 2}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}

	rec := send(s, http.MethodPost, path, draft, dave)
	made := decode[PersonalSecret](t, rec)
	if rec.Code != http.StatusCreated || made.Name != "OPENAI_KEY" || made.IglooIds != nil || strings.Contains(rec.Body.String(), value) {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		what, body string
		status     int
		code       string
	}{
		{"the same name", draft, http.StatusConflict, "name_taken"},
		{"a variable the igloo sets", `{"name":"PATH","value":"x","delivery":"env"}`, http.StatusUnprocessableEntity, "invalid"},
		{"no value", `{"name":"EMPTY","delivery":"env"}`, http.StatusUnprocessableEntity, "invalid"},
		{"someone else's igloo", `{"name":"SCOPED","value":"x","delivery":"file","igloo_ids":["8f1e3a52-7c61-4b1e-9a55-0f3d2c1b4a90"]}`, http.StatusUnprocessableEntity, "invalid"},
	} {
		if rec := send(s, http.MethodPost, path, c.body, dave); rec.Code != c.status || decode[Error](t, rec).Error != c.code {
			t.Errorf("%s = %d %s", c.what, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodPost, path, `{"name":"SECOND","value":"second-dave-secret","delivery":"file"}`, dave); rec.Code != http.StatusCreated {
		t.Fatalf("second = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path, `{"name":"THIRD","value":"x","delivery":"env"}`, dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "too_many" {
		t.Errorf("beyond the limit = %d %s", rec.Code, rec.Body)
	}

	one := path + "/" + made.Id.String()
	if rec := send(s, http.MethodPut, one, `{"name":"IGNORED","value":"rotated","delivery":"file"}`, erin); rec.Code != http.StatusNotFound {
		t.Errorf("Erin changing Dave's = %d", rec.Code)
	}
	rec = send(s, http.MethodPut, one, `{"name":"IGNORED","value":"rotated-value","description":"Rotated","delivery":"file"}`, dave)
	if got := decode[PersonalSecret](t, rec); rec.Code != http.StatusOK || got.Name != "OPENAI_KEY" || got.Delivery != PersonalSecretFile || !got.RotatedAt.After(made.RotatedAt) {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, one, "", erin); rec.Code != http.StatusNotFound {
		t.Errorf("Erin deleting Dave's = %d", rec.Code)
	}
	if rec := send(s, http.MethodDelete, one, "", dave); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE = %d %s", rec.Code, rec.Body)
	}

	// The value is sealed in the database, and no audit record holds it.
	var sealed []byte
	if err := pool.QueryRow(t.Context(), `SELECT value_enc FROM personal_secrets WHERE name = 'SECOND'`).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte("second-dave-secret")) || len(sealed) < 20 {
		t.Errorf("stored %q %v", sealed, err)
	}
	var actions, details string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id), string_agg(details_json::text, ' ') FROM audit_events WHERE action LIKE 'personal_secret.%'`).Scan(&actions, &details); err != nil {
		t.Fatal(err)
	}
	if actions != "personal_secret.create,personal_secret.create,personal_secret.change,personal_secret.rotate,personal_secret.delete" ||
		strings.Contains(details, value) || strings.Contains(details, "rotated-value") {
		t.Errorf("audited %q %s", actions, details)
	}
}
