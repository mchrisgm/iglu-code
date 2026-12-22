package api

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func publicKey(t *testing.T) string {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

func TestSSHKeysOnProfile(t *testing.T) {
	s, pool := authServer(t)
	dave, erin := signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "erin")
	const path = "/api/me/ssh-keys"
	draft := `{"label":"Laptop","expires_in_days":90,"public_key":"` + publicKey(t) + `"}`

	if list := decode[ListMySshKeys200JSONResponse](t, call(s, http.MethodGet, path, dave)); list.Allowed || list.Max != 5 || list.MaxDays != 365 || len(list.Keys) != 0 {
		t.Fatalf("before any policy %+v", list)
	}
	if rec := send(s, http.MethodPost, path, draft, dave); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "not_entitled" {
		t.Fatalf("without sync.local_ide = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Own editor', 'grant',
			'{"sync.local_ide": "ssh_gateway", "features.file_upload": "on", "features.file_download": "on"}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, path, draft, dave); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "step_up_required" {
		t.Fatalf("with an old sign-in = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now()`); err != nil {
		t.Fatal(err)
	}

	rec := send(s, http.MethodPost, path, draft, dave)
	made := decode[SshKey](t, rec)
	if rec.Code != http.StatusCreated || made.Label != "Laptop" || made.Type != "ssh-ed25519" || !strings.HasPrefix(made.Fingerprint, "SHA256:") || made.Expired || made.LastUsedAt != nil {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path, draft, erin); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "key_taken" {
		t.Errorf("the same key twice = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, path, `{"label":"Old","expires_in_days":90,"public_key":"ssh-rsa AAAA"}`, dave)
	if got := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || got.Details == nil || (*got.Details)["field"] != "public_key" {
		t.Errorf("not a key = %d %s", rec.Code, rec.Body)
	}

	one := path + "/" + made.Id.String()
	if rec := call(s, http.MethodDelete, one, erin); rec.Code != http.StatusNotFound {
		t.Errorf("Erin removing Dave's = %d", rec.Code)
	}
	if rec := call(s, http.MethodDelete, one, dave); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE = %d %s", rec.Code, rec.Body)
	}
	if n := count(t, pool, "ssh_keys"); n != 0 {
		t.Errorf("%d keys left", n)
	}
	var audited []string
	rows, err := pool.Query(t.Context(), `SELECT action || ' ' || (details_json->>'fingerprint') FROM audit_events WHERE action LIKE 'ssh_key.%' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		audited = append(audited, a)
	}
	if len(audited) != 2 || audited[0] != "ssh_key.add "+made.Fingerprint || audited[1] != "ssh_key.remove "+made.Fingerprint {
		t.Errorf("audited %q", audited)
	}
}
