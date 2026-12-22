package api

import (
	"net/http"
	"strings"
	"testing"
)

// Sites others share with a person are listed and found by search (spec §29
// "Shared with me"); what is not shared with them is neither.
func TestSitesSharedWithMe(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave")
	id := hostingIgloo(t, s, pool)
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET settings_json = '{"hosting.max_exposure": "iglu_users", "hosting.audience": "any_user"}'`); err != nil {
		t.Fatal(err)
	}
	create := func(name, extra string) {
		rec := send(s, http.MethodPost, "/api/igloos/"+id+"/sites", `{"name":"`+name+`","type":"live_port","port":8501,`+extra+`}`, alice)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", name, rec.Code, rec.Body)
		}
	}
	me := decode[Me](t, call(s, http.MethodGet, "/api/me", carol))
	create("sharedboard", `"exposure":"iglu_users","audience":{"users":["`+me.Id.String()+`"]}`)
	create("mineonly", `"exposure":"private"`)
	list := func() string {
		rec := call(s, http.MethodGet, "/api/sites/shared", carol)
		if rec.Code != http.StatusOK {
			t.Fatalf("shared = %d %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	if body := list(); !strings.Contains(body, `"sharedboard"`) || strings.Contains(body, "mineonly") || !strings.Contains(body, "Alice") {
		t.Errorf("shared with carol = %s", body)
	}
	if rec := call(s, http.MethodGet, "/api/sites/shared", alice); strings.Contains(rec.Body.String(), "sharedboard") {
		t.Errorf("her own site is listed: %s", rec.Body)
	}
	find := func(who *http.Cookie) []SearchResult {
		for _, g := range decode[SearchResults](t, call(s, http.MethodGet, "/api/search?q=sharedboard", who)).Groups {
			if g.Type == "site" {
				return g.Results
			}
		}
		return nil
	}
	// Found with its address to open, not the owner's page for it.
	if got := find(carol); len(got) != 1 || got[0].Address == nil || got[0].Link != nil && *got[0].Link != "/admin/hosting" {
		t.Errorf("carol finds %+v", got)
	}
	if got := find(dave); len(got) != 0 {
		t.Errorf("dave finds %+v", got)
	}
}
