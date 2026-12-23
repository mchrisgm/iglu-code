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
	// A job leads to its igloo's Jobs tab, and only its owner finds it.
	var job string
	if err := pool.QueryRow(ctx, `INSERT INTO jobs (igloo_id, owner_id, name, type, workdir, timeout_minutes, argv_json)
		SELECT id, owner_id, 'Nightly VaR', 'run_now', '/home/dev/work', 60, '["python","var.py"]' FROM igloos RETURNING id::text`).Scan(&job); err != nil {
		t.Fatal(err)
	}
	if got := find(dave, "nightly")["job"]; len(got) != 1 || got[0].Subtitle != "Job" {
		t.Errorf("Dave's jobs for nightly = %+v (only his own)", got)
	} else if want := "/igloos/" + mine + "?tab=jobs&job=" + got[0].Id; got[0].Link == nil || *got[0].Link != want {
		t.Errorf("the job links to %v, want %s", got[0].Link, want)
	}
	if got := find(quinn, "nightly")["job"]; len(got) != 0 {
		t.Errorf("compliance finds other people's jobs: %+v", got)
	}
	// Alerts are for security, and never for whom they are about.
	harry := signIn(t, s, "microsoft", "harry")
	if _, err := pool.Exec(ctx, `INSERT INTO alerts (rule_id, rule_name, severity, user_id, subject_key, subject_json, evidence_json, evidence_at, status_at, first_at, last_at)
		SELECT 'storm', 'Denied-connection storm', 'medium', u::uuid, u, '{"igloo_name": "risk-other"}', '{}', now(), now(), now(), now() FROM unnest($1::text[]) AS u`,
		[]string{peteID, daveID, userID(t, pool, "Harry Hill")}); err != nil {
		t.Fatal(err)
	}
	if got := find(harry, "storm")["alert"]; len(got) != 2 || got[0].Link == nil || *got[0].Link != "/admin/alerts/"+got[0].Id || got[0].Subtitle != "Medium alert · open · risk-other" {
		t.Errorf("Harry's alerts for storm = %+v (not the one about Harry)", got)
	}
	if got := find(dave, "storm")["alert"]; len(got) != 0 {
		t.Errorf("Dave finds alerts: %+v", got)
	}
	// Projects and their repos: Dave's as a member, not Pete's own.
	var shared, own string
	if err := pool.QueryRow(ctx, `INSERT INTO projects (name, slug, owner_id) VALUES ('Pricing engine', 'pricing-engine', $1) RETURNING id::text`, peteID).Scan(&shared); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO projects (name, slug, owner_id) VALUES ('Pricing secret', 'pricing-secret', $1) RETURNING id::text`, peteID).Scan(&own); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO project_members (project_id, user_id) VALUES ($1, $2)`, shared, daveID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO project_repos (project_id, provider, full_name) VALUES ($1, 'github', 'acme/pricing'), ($2, 'github', 'acme/pricing-secret')`, shared, own); err != nil {
		t.Fatal(err)
	}
	if got := find(dave, "pricing"); len(got["project"]) != 1 || got["project"][0].Id != shared || len(got["repo"]) != 1 || *got["repo"][0].Link != "/projects/"+shared {
		t.Errorf("Dave's projects and repos for pricing = %+v", got)
	}
	if _, err := pool.Exec(ctx, `UPDATE projects SET archived_at = now() WHERE id = $1`, shared); err != nil {
		t.Fatal(err)
	}
	if got := find(dave, "pricing"); len(got["project"])+len(got["repo"]) != 0 {
		t.Errorf("an archived project and its repos are still found: %+v", got)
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
