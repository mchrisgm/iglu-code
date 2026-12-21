package api

import (
	"net/http"
	"slices"
	"testing"
)

// Spec §29.2: search returns only what the caller may see, filtered before
// ranking: own igloos, people not behind a barrier, help, and settings only
// for admins; recent and pinned results are checked again on every read.
func TestSearchFindsOnlyWhatTheCallerMaySee(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	dave := signIn(t, s, "microsoft", "dave")
	quinn := signIn(t, s, "microsoft", "quinn") // compliance: barriers.manage and exempt
	signIn(t, s, "microsoft", "pete")
	daveID, peteID := userID(t, pool, "Dave Diaz"), userID(t, pool, "Pete Park")
	var mine, petes string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'risk-model', 'stopped') RETURNING id::text`, daveID).Scan(&mine); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'risk-other', 'running') RETURNING id::text`, peteID).Scan(&petes); err != nil {
		t.Fatal(err)
	}
	find := func(who *http.Cookie, q string) map[string][]SearchResult {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/search?q="+q, who)
		if rec.Code != http.StatusOK {
			t.Fatalf("search %q = %d %s", q, rec.Code, rec.Body)
		}
		out := map[string][]SearchResult{}
		for _, g := range decode[SearchResults](t, rec).Groups {
			if g.Total < len(g.Results) {
				t.Errorf("%s: total %d below %d results", g.Type, g.Total, len(g.Results))
			}
			out[string(g.Type)] = g.Results
		}
		return out
	}

	got := find(dave, "risk")["igloo"]
	if len(got) != 1 || got[0].Id != mine || got[0].Status == nil || *got[0].Status != "stopped" || *got[0].Link != "/igloos/"+mine {
		t.Errorf("Dave's igloos for risk = %+v (only his own, with its status)", got)
	}
	if got := find(dave, "rsk%20modl")["igloo"]; len(got) != 1 {
		t.Errorf("a close spelling finds the igloo: %+v", got)
	}
	if got := find(dave, "dashboard")["help"]; len(got) == 0 {
		t.Error("help is searched")
	}
	if _, ok := find(dave, "welcome%20message")["setting"]; ok {
		t.Error("someone without system.read finds settings")
	}
	if got := find(quinn, "pete")["person"]; len(got) != 1 {
		t.Errorf("people = %+v", got)
	}

	// A barrier hides Pete from Dave, but not from compliance.
	research, trading := twoGroups(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, daveID, trading, peteID); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"block","owner":"`+userID(t, pool, "Quinn Quist")+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn); rec.Code != http.StatusCreated {
		t.Fatalf("barrier = %d %s", rec.Code, rec.Body)
	}
	if got := find(dave, "pete")["person"]; len(got) != 0 {
		t.Errorf("Dave finds Pete across a barrier: %+v", got)
	}
	if got := find(quinn, "pete")["person"]; len(got) != 1 {
		t.Errorf("compliance is exempt: %+v", got)
	}

	// Recent and pinned: remembered, but shown only while still visible.
	if rec := send(s, http.MethodPost, "/api/search/recent", `{"type":"igloo","id":"`+mine+`"}`, dave); rec.Code != http.StatusNoContent {
		t.Fatalf("use = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, "/api/search/pins", `{"type":"igloo","id":"`+petes+`"}`, dave); rec.Code != http.StatusNoContent {
		t.Fatalf("pin = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, "/api/search/pins", `{"type":"igloo","id":"nope"}`, dave); rec.Code != http.StatusNotFound {
		t.Errorf("pin of nothing = %d", rec.Code)
	}
	start := decode[SearchResults](t, call(s, http.MethodGet, "/api/search", dave)).Starting
	ids := []string{}
	for _, r := range start {
		ids = append(ids, r.Id)
	}
	if !slices.Equal(ids, []string{mine}) {
		t.Errorf("starting = %v, want only Dave's own igloo (Pete's stays hidden though pinned)", ids)
	}
	if rec := call(s, http.MethodGet, "/api/search?q=x"); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
}
