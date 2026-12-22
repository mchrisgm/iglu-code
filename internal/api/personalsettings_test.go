package api

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// allowSync gives everyone fields.
func allowSync(t *testing.T, pool *pgxpool.Pool, fields string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Sync ' || gen_random_uuid(), 'grant', $1) RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`, fields); err != nil {
		t.Fatal(err)
	}
}

func actionsLike(t *testing.T, pool *pgxpool.Pool, like string) []string {
	t.Helper()
	var got []string
	if err := pool.QueryRow(t.Context(), `SELECT coalesce(array_agg(action ORDER BY id), '{}') FROM audit_events WHERE action LIKE $1`, like).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestEditorSettingsOnProfile(t *testing.T) {
	s, pool := authServer(t)
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, keys, 20000, 29999)
	dave, erin := signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "erin")
	const path = "/api/me/settings-sync"
	keep := func(files string, daysAgo int) string {
		id := uuid.NewString()
		sealed, err := keys.Seal([]byte(files), []byte("user_settings_sync.files_enc:"+id))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), `INSERT INTO user_settings_sync (id, user_id, files_enc, extensions_json, hash, updated_at)
			SELECT $1::uuid, u.id, $2, '["vscodevim.vim"]', '', now() - make_interval(days => $3) FROM users u WHERE u.email LIKE 'dave%'`, id, sealed, daysAgo); err != nil {
			t.Fatal(err)
		}
		return id
	}
	older := keep(`{"settings.json":"{\"editor.fontSize\": 12}","snippets/go.json":"{}"}`, 2)
	newest := keep(`{"settings.json":"{}"}`, 1)

	ids := func(v []EditorSettingsVersion) []string {
		var out []string
		for _, x := range v {
			out = append(out, x.Id.String())
		}
		return out
	}
	got := decode[GetMySettingsSync200JSONResponse](t, call(s, http.MethodGet, path, dave))
	if got.Allowed || got.CanDownload || got.Keeps != 5 || !slices.Equal(ids(got.Versions), []string{newest, older}) {
		t.Fatalf("before any policy %+v", got)
	}
	if v := got.Versions[1]; len(v.Files) != 2 || v.Files[0].Name != "settings.json" || v.Files[0].Text != `{"editor.fontSize": 12}` || v.Files[1].Name != "snippets/go.json" || !slices.Equal(v.Extensions, []string{"vscodevim.vim"}) {
		t.Errorf("version = %+v", v)
	}
	if other := decode[GetMySettingsSync200JSONResponse](t, call(s, http.MethodGet, path, erin)); len(other.Versions) != 0 {
		t.Errorf("Erin sees %+v", other.Versions)
	}

	use := `{"version_id":"` + older + `"}`
	if rec := send(s, http.MethodPut, path, use, dave); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "not_entitled" {
		t.Errorf("without sync.settings_sync = %d %s", rec.Code, rec.Body)
	}
	allowSync(t, pool, `{"sync.settings_sync": true, "features.file_download": "approval"}`)
	if got := decode[GetMySettingsSync200JSONResponse](t, call(s, http.MethodGet, path, dave)); !got.Allowed || got.CanDownload {
		t.Errorf("with downloads after approval %+v", got)
	}
	allowSync(t, pool, `{"features.file_download": "on"}`)
	if rec := send(s, http.MethodPut, path, use, erin); rec.Code != http.StatusNotFound {
		t.Errorf("Erin going back to Dave's version = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, path, use, dave); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if got := decode[GetMySettingsSync200JSONResponse](t, call(s, http.MethodGet, path, dave)); !got.CanDownload || !slices.Equal(ids(got.Versions), []string{older, newest}) {
		t.Errorf("after going back %+v", got)
	}

	for range 2 { // the second has nothing to clear and records nothing
		if rec := call(s, http.MethodDelete, path, dave); rec.Code != http.StatusNoContent {
			t.Errorf("DELETE = %d %s", rec.Code, rec.Body)
		}
	}
	if n := count(t, pool, "user_settings_sync"); n != 0 {
		t.Errorf("%d versions left", n)
	}
	if got := actionsLike(t, pool, "settings_sync.%"); !slices.Equal(got, []string{"settings_sync.restore", "settings_sync.clear"}) {
		t.Errorf("audited %v", got)
	}
}

func TestDotfilesOnProfile(t *testing.T) {
	s, pool := authServer(t)
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.igloos.Repos = oneRepo{}
	dave := signIn(t, s, "microsoft", "dave")
	const path = "/api/me/dotfiles"
	body := `{"provider":"github","repo":"firm/app"}`

	if got := decode[GetMyDotfiles200JSONResponse](t, call(s, http.MethodGet, path, dave)); got.Allowed || got.Dotfiles != nil || got.DefaultScript != "install.sh" {
		t.Fatalf("before any policy %+v", got)
	}
	if rec := send(s, http.MethodPut, path, body, dave); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "not_entitled" {
		t.Errorf("without sync.dotfiles = %d %s", rec.Code, rec.Body)
	}
	allowSync(t, pool, `{"sync.dotfiles": true}`)
	for in, field := range map[string]string{
		`{"provider":"github","repo":"firm/secret"}`:                          "repo",
		`{"provider":"github","repo":"firm/app","script":"../../etc/passwd"}`: "script",
	} {
		rec := send(s, http.MethodPut, path, in, dave)
		if got := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || got.Details == nil || (*got.Details)["field"] != field {
			t.Errorf("%s = %d %s", in, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodPut, path, body, dave); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if got := decode[GetMyDotfiles200JSONResponse](t, call(s, http.MethodGet, path, dave)); !got.Allowed || got.Dotfiles == nil || got.Dotfiles.Repo != "firm/app" || got.Dotfiles.Script != "install.sh" {
		t.Errorf("after choosing %+v", got)
	}
	for range 2 {
		if rec := call(s, http.MethodDelete, path, dave); rec.Code != http.StatusNoContent {
			t.Errorf("DELETE = %d %s", rec.Code, rec.Body)
		}
	}
	if got := actionsLike(t, pool, "dotfiles.%"); !slices.Equal(got, []string{"dotfiles.set", "dotfiles.clear"}) {
		t.Errorf("audited %v", got)
	}
}
