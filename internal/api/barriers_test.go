package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/capacity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// twoGroups makes the Research and Trading groups of the demo barrier.
func twoGroups(t *testing.T, pool *pgxpool.Pool) (research, trading string) {
	t.Helper()
	for name, id := range map[string]*string{"Research": &research, "Trading Desk": &trading} {
		if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ($1) RETURNING id::text`, name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	return research, trading
}

func TestComplianceKeepsInformationBarriers(t *testing.T) {
	s, pool := authServer(t)
	quinn := signIn(t, s, "microsoft", "quinn") // compliance
	carol := signIn(t, s, "microsoft", "carol") // admin: holds no barrier permission
	research, trading := twoGroups(t, pool)
	quinnID := userID(t, pool, "Quinn Quist")
	const path = "/api/admin/barriers"
	draft := `{"name":"Research and Trading","mode":"crossing_required","owner":"` + quinnID + `","enabled":true,"side_a":["` + research + `"],"side_b":["` + trading + `"]}`

	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	expect("an admin without barriers.manage", http.MethodGet, path, "", carol, http.StatusForbidden, "forbidden")
	expect("a group on both sides", http.MethodPost, path, `{"name":"X","mode":"block","owner":"`+quinnID+`","enabled":true,"side_a":["`+research+`"],"side_b":["`+research+`"]}`, quinn, http.StatusUnprocessableEntity, "invalid")
	expect("an empty side", http.MethodPost, path, `{"name":"X","mode":"block","owner":"`+quinnID+`","enabled":true,"side_a":["`+research+`"],"side_b":[]}`, quinn, http.StatusUnprocessableEntity, "invalid")

	rec := send(s, http.MethodPost, path, draft, quinn)
	b := decode[Barrier](t, rec)
	if rec.Code != http.StatusCreated || b.Version != 1 || len(b.SideA) != 1 || b.SideA[0].Name != "Research" || b.SideB[0].Name != "Trading Desk" ||
		b.Owner == nil || b.Owner.Name != "Quinn Quist" {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	expect("the same name", http.MethodPost, path, draft, quinn, http.StatusConflict, "name_taken")

	one := path + "/" + b.Id.String()
	change := `{"name":"Research and Trading","mode":"block","owner":"` + quinnID + `","enabled":false,"side_a":["` + research + `"],"side_b":["` + trading + `"],"version":1}`
	rec = send(s, http.MethodPatch, one, change, quinn)
	if got := decode[Barrier](t, rec); rec.Code != http.StatusOK || got.Version != 2 || got.Mode != BarrierModeBlock || got.Enabled {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	expect("a stale version", http.MethodPatch, one, change, quinn, http.StatusConflict, "stale")
	if list := decode[ListBarriers200JSONResponse](t, send(s, http.MethodGet, path, "", quinn)); len(list.Barriers) != 1 {
		t.Errorf("list = %+v", list)
	}

	// A group on a side cannot be deleted from under the barrier.
	expect("deleting a group a barrier names", http.MethodDelete, "/api/admin/groups/"+trading, "", carol, http.StatusConflict, "in_barrier")

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE target_type = 'barrier'`).Scan(&actions); err != nil || actions != "barrier.create,barrier.change" {
		t.Errorf("audit = %q, %v", actions, err)
	}
}

func TestABarrierHidesPeopleAndIgloosAcrossIt(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads igloos and roles
	quinn := signIn(t, s, "microsoft", "quinn") // compliance: barriers.exempt
	signIn(t, s, "microsoft", "pete")
	research, trading := twoGroups(t, pool)
	erinID, peteID, quinnID := userID(t, pool, "Erin Evans"), userID(t, pool, "Pete Park"), userID(t, pool, "Quinn Quist")
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4), ($1, $5)`, research, erinID, trading, peteID, quinnID); err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	var igloo string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'desk', 'saved') RETURNING id::text`, peteID).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	find := func(who *http.Cookie) int {
		t.Helper()
		return len(decode[struct{ People []Person }](t, call(s, http.MethodGet, "/api/admin/role-assignments/people?q=pete", who)).People)
	}
	if rec := call(s, http.MethodGet, "/api/igloos/"+igloo, erin); rec.Code != http.StatusOK || find(erin) != 1 {
		t.Fatalf("before any barrier: igloo %d, found %d", rec.Code, find(erin))
	}

	barrier := decode[Barrier](t, send(s, http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"crossing_required","owner":"`+quinnID+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn))
	if rec := call(s, http.MethodGet, "/api/igloos/"+igloo, erin); rec.Code != http.StatusNotFound {
		t.Errorf("an auditor across the barrier sees the igloo: %d", rec.Code)
	}
	if n := find(erin); n != 0 {
		t.Errorf("an auditor across the barrier finds Pete: %d", n)
	}
	if n := find(quinn); n != 1 {
		t.Errorf("compliance is exempt yet does not find Pete: %d", n)
	}
	var stops int
	var actions string
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM barrier_events WHERE actor_id = $1 AND other_id = $2 AND purpose = 'inspect'`, erinID, peteID).Scan(&stops); err != nil || stops != 1 {
		t.Errorf("stopped attempts = %d, %v", stops, err)
	}
	if err := pool.QueryRow(ctx, `SELECT string_agg(action, ',') FROM audit_events WHERE action = 'barrier.blocked' AND outcome = 'denied'`).Scan(&actions); err != nil || actions != "barrier.blocked" {
		t.Errorf("audit = %q, %v", actions, err)
	}

	// An approved crossing in force lets them meet.
	if _, err := pool.Exec(ctx, `INSERT INTO barrier_crossings (barrier_id, user_id, counterpart_json, reason, status, days, expires_at)
		VALUES ($1, $2, jsonb_build_object('type', 'user', 'id', $3::text), 'Joint review', 'approved', 7, now() + interval '7 days')`, barrier.Id, erinID, peteID); err != nil {
		t.Fatal(err)
	}
	rec := call(s, http.MethodGet, "/api/igloos/"+igloo, erin)
	if got := decode[Igloo](t, rec); rec.Code != http.StatusOK || find(erin) != 1 || got.Crossing == nil || got.Crossing.Barrier.Name != "Research and Trading" {
		t.Errorf("with a crossing: igloo %d %s, found %d", rec.Code, rec.Body, find(erin))
	}
}

func TestJoiningBothSidesOfABarrierIsRefusedUnlessComplianceOverrides(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin: manages members
	lucy := signIn(t, s, "microsoft", "lucy")   // admin, given compliance below
	quinn := signIn(t, s, "microsoft", "quinn")
	signIn(t, s, "microsoft", "kim")
	research, trading := twoGroups(t, pool)
	kimID, quinnID := userID(t, pool, "Kim Khan"), userID(t, pool, "Quinn Quist")
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, research, kimID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT r.id, 'user', u.id::text FROM roles r, users u WHERE r.name = 'compliance' AND u.display_name = 'Lucy Lopez'`); err != nil {
		t.Fatal(err)
	}
	send(s, http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"block","owner":"`+quinnID+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn)

	members := "/api/admin/groups/" + trading + "/members"
	rec := send(s, http.MethodPost, members, `{"users":["`+kimID+`"]}`, carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusConflict || got.Error != "barrier_conflict" || !strings.Contains(got.Message, "Research and Trading") {
		t.Fatalf("joining the other side = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, members, `{"users":["`+kimID+`"],"barrier_override_reason":"Moving to the trading desk"}`, carol); rec.Code != http.StatusForbidden {
		t.Errorf("an override without barriers.manage = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, members, `{"users":["`+kimID+`"],"barrier_override_reason":"short"}`, lucy); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a short reason = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, members, `{"users":["`+kimID+`"],"barrier_override_reason":"Moving to the trading desk"}`, lucy); rec.Code != http.StatusNoContent {
		t.Fatalf("compliance overriding = %d %s", rec.Code, rec.Body)
	}
	var stops, overrides int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM barrier_events WHERE purpose = 'membership'),
		(SELECT count(*) FROM audit_events WHERE action = 'barrier.override')`).Scan(&stops, &overrides); err != nil || stops != 1 || overrides != 1 {
		t.Errorf("stops %d, overrides %d, %v", stops, overrides, err)
	}
	// Kim is now on both sides, so adding Kim again is no new conflict.
	if rec := send(s, http.MethodPost, members, `{"users":["`+kimID+`"]}`, carol); rec.Code != http.StatusNoContent {
		t.Errorf("a person already on both sides = %d %s", rec.Code, rec.Body)
	}
}

// Spec §5.9: an attempt that a barrier stops is kept and audited, also when
// the change would have waited for a second person.
func TestAStopIsKeptWhenTheChangeWouldNeedApproval(t *testing.T) {
	s, pool := changeServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "quinn")
	signIn(t, s, "microsoft", "kim")
	research, trading := twoGroups(t, pool)
	kimID, quinnID := userID(t, pool, "Kim Khan"), userID(t, pool, "Quinn Quist")
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, research, kimID); err != nil {
		t.Fatal(err)
	}
	// Written as compliance would, without approval in the way.
	if _, err := pool.Exec(ctx, `WITH b AS (INSERT INTO barriers (name, mode, owner_id, enabled) VALUES ('Research and Trading', 'block', $1, true) RETURNING id)
		INSERT INTO barrier_sides (barrier_id, side, group_id) SELECT id, 'a', $2::uuid FROM b UNION ALL SELECT id, 'b', $3::uuid FROM b`, quinnID, research, trading); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Set(ctx, "admins.membership_changes_need_approval", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	for i, mode := range []string{"bootstrap", "four eyes"} {
		if mode == "four eyes" {
			signIn(t, s, "microsoft", "lucy")
		}
		if rec := propose(s, http.MethodPost, "/api/admin/groups/"+trading+"/members", `{"users":["`+kimID+`"]}`, "Moving to the desk", carol); rec.Code != http.StatusConflict {
			t.Fatalf("%s: joining the other side = %d %s", mode, rec.Code, rec.Body)
		}
		var stops, audited int
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM barrier_events WHERE purpose = 'membership'),
			(SELECT count(*) FROM audit_events WHERE action = 'barrier.blocked' AND actor_user_id = $1)`, userID(t, pool, "Carol Clark")).Scan(&stops, &audited); err != nil || stops != i+1 || audited != i+1 {
			t.Errorf("%s: stops %d, audited %d, %v; want %d of each", mode, stops, audited, err, i+1)
		}
	}
}

func TestNestingAndLinkingAGroupStopAtABarrier(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin: groups.manage, no barrier permission
	lucy := signIn(t, s, "microsoft", "lucy")   // admin, given compliance below
	quinn := signIn(t, s, "microsoft", "quinn")
	signIn(t, s, "microsoft", "kim")
	signIn(t, s, "microsoft", "erin")
	research, trading := twoGroups(t, pool)
	kimID, erinID, quinnID := userID(t, pool, "Kim Khan"), userID(t, pool, "Erin Evans"), userID(t, pool, "Quinn Quist")
	var desk, linked string
	for name, id := range map[string]*string{"Desk": &desk, "Linked": &linked} {
		if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ($1) RETURNING id::text`, name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	const ref = "0b6f0d0e-1111-4222-8333-944455566677"
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $2), ($1, $4)`, []any{research, kimID, desk, erinID}},
		{`INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, []any{desk, quinnID}},
		{`INSERT INTO external_groups (provider, subject, group_id, name) SELECT provider, subject, $1, '' FROM identities WHERE user_id = $2`, []any{ref, erinID}},
		{`INSERT INTO role_assignments (role_id, principal_type, principal_id)
			SELECT r.id, 'user', u.id::text FROM roles r, users u WHERE r.name = 'compliance' AND u.display_name = 'Lucy Lopez'`, nil},
	} {
		if _, err := pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	if rec := send(s, http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"block","owner":"`+quinnID+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn); rec.Code != http.StatusCreated {
		t.Fatalf("barrier = %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		what, method, path, body string
		done                     int
	}{
		{"nesting", http.MethodPatch, "/api/admin/groups/" + desk, `"version":1,"parents":["` + trading + `"]`, http.StatusOK},
		{"linking", http.MethodPost, "/api/admin/groups/" + trading + "/external-links", `"provider":"microsoft","ref":"` + ref + `","name":""`, http.StatusNoContent},
	} {
		rec := send(s, c.method, c.path, "{"+c.body+"}", carol)
		if got := decode[Error](t, rec); rec.Code != http.StatusConflict || got.Error != "barrier_conflict" || !strings.Contains(got.Message, "Research and Trading") {
			t.Errorf("%s across the barrier = %d %s", c.what, rec.Code, rec.Body)
		}
		if rec := send(s, c.method, c.path, "{"+c.body+`,"barrier_override_reason":"Moving to the trading desk"}`, lucy); rec.Code != c.done {
			t.Errorf("%s with an override = %d %s", c.what, rec.Code, rec.Body)
		}
	}
}

func TestAWallCrossingIsAskedForApprovedAndEnds(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	bob := signIn(t, s, "microsoft", "bob")
	pete := signIn(t, s, "microsoft", "pete")
	quinn := signIn(t, s, "microsoft", "quinn") // compliance: approves crossings
	carol := signIn(t, s, "microsoft", "carol") // admin: may not approve them
	research, trading := twoGroups(t, pool)
	bobID, peteID, quinnID := userID(t, pool, "Bob Brown"), userID(t, pool, "Pete Park"), userID(t, pool, "Quinn Quist")
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, bobID, trading, peteID); err != nil {
		t.Fatal(err)
	}
	mine := "/api/me/barrier-crossings"
	ask := `{"counterpart":"PETE@firm.example","reason":"Joint review of the model","days":7}`
	if rec := send(s, http.MethodPost, mine, ask, bob); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "not_needed" {
		t.Errorf("no barrier yet = %d %s", rec.Code, rec.Body)
	}
	barrier := decode[Barrier](t, send(s, http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"crossing_required","owner":"`+quinnID+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn))
	if rec := send(s, http.MethodPost, mine, `{"counterpart":"nobody@firm.example","reason":"Joint review of the model","days":7}`, bob); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("an unknown person = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, mine, `{"counterpart":"pete@firm.example","reason":"Joint review","days":31}`, bob); rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("31 days = %d", rec.Code)
	}
	rec := send(s, http.MethodPost, mine, ask, bob)
	c := decode[BarrierCrossing](t, rec)
	if rec.Code != http.StatusCreated || c.Status != BarrierCrossingStatusPending || c.Barrier.Id != barrier.Id || c.Counterpart.Name != "Pete Park" {
		t.Fatalf("asking = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, mine, ask, bob); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "duplicate" {
		t.Errorf("asking twice = %d %s", rec.Code, rec.Body)
	}
	if stop, err := s.barriers.Check(ctx, bobID, peteID); err != nil || stop == nil {
		t.Fatalf("a waiting crossing already opens the barrier: %v %v", stop, err)
	}
	// Years of newer crossings push it off the register's page, and neither
	// out of Quinn's approvals nor out of the download.
	if _, err := pool.Exec(ctx, `INSERT INTO barrier_crossings (barrier_id, user_id, counterpart_json, reason, status, days, created_at)
		SELECT $1, $2, jsonb_build_object('type', 'user', 'id', $3::text), 'An older review', 'rejected', 7, now() + make_interval(secs => n) FROM generate_series(1, 510) n`, barrier.Id, bobID, peteID); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, "/api/approvals", quinn); !strings.Contains(rec.Body.String(), "Joint review of the model") {
		t.Errorf("Quinn's approvals leave the waiting crossing out: %s", rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/admin/barrier-crossings/export", quinn); strings.Count(rec.Body.String(), "\n") != 512 {
		t.Errorf("the download has %d lines, want the header and 511 crossings", strings.Count(rec.Body.String(), "\n"))
	}
	if _, err := pool.Exec(ctx, `DELETE FROM barrier_crossings WHERE reason = 'An older review'`); err != nil {
		t.Fatal(err)
	}
	decide := "/api/admin/barrier-crossings/" + c.Id.String() + "/"
	if rec := send(s, http.MethodPost, decide+"approve", `{}`, carol); rec.Code != http.StatusForbidden {
		t.Errorf("an admin approving = %d", rec.Code)
	}
	rec = send(s, http.MethodPost, decide+"approve", `{"note":"Two weeks at most"}`, quinn)
	if got := decode[BarrierCrossing](t, rec); rec.Code != http.StatusOK || got.Status != BarrierCrossingStatusApproved || got.ExpiresAt == nil || got.DecidedBy == nil || got.DecidedBy.Name != "Quinn Quist" {
		t.Fatalf("approving = %d %s", rec.Code, rec.Body)
	}
	if stop, err := s.barriers.Check(ctx, peteID, bobID); err != nil || stop != nil {
		t.Errorf("the crossing does not open the barrier both ways: %v %v", stop, err)
	}
	if rec := send(s, http.MethodPost, decide+"reject", `{}`, quinn); rec.Code != http.StatusConflict {
		t.Errorf("deciding twice = %d", rec.Code)
	}
	// The crossing is badged on what it lets Bob see.
	var project string
	if err := pool.QueryRow(ctx, `INSERT INTO projects (name, slug, owner_id) VALUES ('Model', 'model', $1) RETURNING id::text`, peteID).Scan(&project); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO project_members (project_id, user_id) VALUES ($1, $2)`, project, bobID); err != nil {
		t.Fatal(err)
	}
	s.projects = projects.New(pool)
	for who, want := range map[*http.Cookie]bool{bob: true, pete: false} {
		rec := call(s, http.MethodGet, "/api/projects/"+project, who)
		if got := decode[ProjectDetail](t, rec); rec.Code != http.StatusOK || (got.Crossing != nil) != want {
			t.Errorf("project badge, want %t = %d %s", want, rec.Code, rec.Body)
		}
	}
	if got := decode[ListMyBarrierCrossings200JSONResponse](t, call(s, http.MethodGet, mine, pete)); len(got.Crossings) != 1 {
		t.Errorf("Pete's crossings = %+v", got)
	}
	rec = call(s, http.MethodGet, "/api/admin/barrier-crossings/export", quinn)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Joint review of the model") || !strings.Contains(rec.Body.String(), ",approved,") {
		t.Errorf("export = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, decide+"revoke", `{"note":"Review done"}`, quinn); rec.Code != http.StatusOK || decode[BarrierCrossing](t, rec).Status != BarrierCrossingStatusRevoked {
		t.Errorf("revoking = %d", rec.Code)
	}
	if stop, err := s.barriers.Check(ctx, bobID, peteID); err != nil || stop == nil {
		t.Errorf("a revoked crossing still opens the barrier: %v", err)
	}
	var actions string
	if err := pool.QueryRow(ctx, `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE target_type = 'barrier_crossing'`).Scan(&actions); err != nil ||
		actions != "barrier.crossing_request,barrier.crossing_approve,barrier.crossing_revoke" {
		t.Errorf("audit = %q, %v", actions, err)
	}
}

func TestBarrierStopsAreListedAlertedAndBothSidesReported(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	erin := signIn(t, s, "microsoft", "erin")
	quinn := signIn(t, s, "microsoft", "quinn")
	signIn(t, s, "microsoft", "pete")
	signIn(t, s, "microsoft", "kim")
	research, trading := twoGroups(t, pool)
	erinID, peteID, kimID, quinnID := userID(t, pool, "Erin Evans"), userID(t, pool, "Pete Park"), userID(t, pool, "Kim Khan"), userID(t, pool, "Quinn Quist")
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4), ($1, $5), ($3, $5)`, research, erinID, trading, peteID, kimID); err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	var igloo string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'desk', 'saved') RETURNING id::text`, peteID).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	notices := func(kind string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = $1 AND user_id = $2`, kind, quinnID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Kim is in both groups when the barrier comes into force: compliance hears of it.
	b := decode[Barrier](t, send(s, http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"crossing_required","owner":"`+quinnID+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn))
	if n := notices("barrier.report"); n != 1 {
		t.Errorf("both-sides reports = %d, want 1", n)
	}
	m := decode[GetBarrierMembers200JSONResponse](t, call(s, http.MethodGet, "/api/admin/barriers/"+b.Id.String()+"/members", quinn))
	if len(m.Both) != 1 || m.Both[0].Name != "Kim Khan" || len(m.SideA) != 2 || len(m.SideB) != 2 {
		t.Errorf("members = %+v", m)
	}
	if rec := call(s, http.MethodGet, "/api/admin/barriers/"+b.Id.String()+"/members", erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor reads the members: %d", rec.Code)
	}

	// Directory sync puts Erin on both sides: reported by the timed job, once.
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, trading, erinID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.ReportBarriers(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := notices("barrier.report"); n != 2 {
		t.Errorf("both-sides reports after a sync = %d, want 2", n)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM group_members WHERE group_id = $1 AND user_id = $2`, trading, erinID); err != nil {
		t.Fatal(err)
	}

	// Three stopped attempts in a day are quiet; at the fourth the anomaly
	// rule about them alerts compliance.
	for i := 1; i <= 4; i++ {
		call(s, http.MethodGet, "/api/igloos/"+igloo, erin)
		if err := s.alerts.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		if want := map[bool]int{true: 1, false: 0}[i == 4]; notices("alert.barrier_attempts") != want {
			t.Errorf("after %d attempts: alerts = %d, want %d", i, notices("alert.barrier_attempts"), want)
		}
	}
	events := decode[ListBarrierEvents200JSONResponse](t, call(s, http.MethodGet, "/api/admin/barrier-events?barrier="+b.Id.String(), quinn)).Events
	if len(events) != 4 || events[0].Actor.Name != "Erin Evans" || events[0].Other.Name != "Pete Park" || events[0].Purpose != BarrierEventPurposeInspect ||
		events[0].Barrier.Name != b.Name {
		t.Errorf("events = %+v", events)
	}
}

func TestComplianceReviewsActiveCrossings(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	frank := signIn(t, s, "microsoft", "frank") // policy_admin: reviews.manage
	quinn := signIn(t, s, "microsoft", "quinn")
	lucy := signIn(t, s, "microsoft", "lucy") // given compliance below; she is in the crossing
	signIn(t, s, "microsoft", "erin")
	research, trading := twoGroups(t, pool)
	erinID, lucyID, quinnID := userID(t, pool, "Erin Evans"), userID(t, pool, "Lucy Lopez"), userID(t, pool, "Quinn Quist")
	if _, err := pool.Exec(ctx, `INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT r.id, 'user', $1 FROM roles r WHERE r.name = 'compliance'`, lucyID); err != nil {
		t.Fatal(err)
	}
	b := decode[Barrier](t, send(s, http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"crossing_required","owner":"`+quinnID+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn))
	var crossing string
	if err := pool.QueryRow(ctx, `INSERT INTO barrier_crossings (barrier_id, user_id, counterpart_json, reason, status, days, expires_at)
		VALUES ($1, $2, jsonb_build_object('type', 'user', 'id', $3::text), 'Joint review', 'approved', 7, now() + interval '7 days') RETURNING id::text`,
		b.Id, erinID, lucyID).Scan(&crossing); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	due := time.Now().AddDate(0, 0, 14).UTC().Format(time.RFC3339)
	rec := send(s, http.MethodPost, "/api/admin/access-reviews", fmt.Sprintf(`{"name":"Everything","reviewer_rule":"group_owners","cadence":"one_off",
		"start_at":%q,"due_at":%q,"auto_action_on_no_response":"keep"}`, start, due), frank)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	review := decode[AccessReview](t, rec)

	crossingItem := func(items []AccessReviewItem) *AccessReviewItem {
		for i := range items {
			if items[i].SubjectType == AccessReviewItemSubjectTypeBarrierCrossing {
				return &items[i]
			}
		}
		return nil
	}
	item := crossingItem(decode[ListMyReviews200JSONResponse](t, call(s, http.MethodGet, "/api/reviews/mine", quinn)).Items)
	if item == nil || item.SubjectId != crossing || deref(item.CrossingDetail) != "Lucy Lopez, across Research and Trading" || deref(item.UserName) != "Erin Evans" {
		t.Fatalf("compliance's crossing item = %+v", item)
	}
	if crossingItem(decode[ListMyReviews200JSONResponse](t, call(s, http.MethodGet, "/api/reviews/mine", lucy)).Items) != nil {
		t.Error("the other person in the crossing is given it to review")
	}
	path := "/api/reviews/items/" + item.Id.String() + "/decide"
	if rec := send(s, http.MethodPost, path, `{"decision":"keep"}`, lucy); rec.Code != http.StatusForbidden {
		t.Errorf("the other person deciding = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path, `{"decision":"remove","reason":"The review is over"}`, quinn); rec.Code != http.StatusOK {
		t.Fatalf("remove = %d %s", rec.Code, rec.Body)
	}
	if err := s.reviews.Close(ctx, review.Id.String()); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM barrier_crossings WHERE id = $1`, crossing).Scan(&status); err != nil || status != "revoked" {
		t.Errorf("crossing after the review = %q, %v", status, err)
	}
}

// The admin lists that name people and what they run leave out those across a
// barrier (spec §5.9).
func TestAdminListsLeaveOutOwnersAcrossABarrier(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin
	signIn(t, s, "microsoft", "pete")
	research, trading := twoGroups(t, pool)
	carolID, peteID := userID(t, pool, "Carol Clark"), userID(t, pool, "Pete Park")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.capacity = capacity.New(pool)
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, carolID, trading, peteID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO igloos (owner_id, name, status, settings_json) VALUES ($1, 'desk', 'running', '{"igloos.cores": 2}')`, peteID); err != nil {
		t.Fatal(err)
	}
	seen := func() (int, int) {
		rec := send(s, http.MethodGet, "/api/admin/capacity", "", carol)
		if rec.Code != http.StatusOK {
			t.Fatalf("capacity = %d %s", rec.Code, rec.Body)
		}
		got := decode[CapacityReport](t, rec)
		return len(got.TopPeople), strings.Count(rec.Body.String(), "Pete Park")
	}
	if people, _ := seen(); people != 1 {
		t.Fatalf("top people without a barrier = %d", people)
	}
	if _, err := pool.Exec(ctx, `WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id)
		INSERT INTO barrier_sides (barrier_id, group_id, side) SELECT id, $1::uuid, 'a' FROM b UNION ALL SELECT id, $2::uuid, 'b' FROM b`, research, trading); err != nil {
		t.Fatal(err)
	}
	if people, named := seen(); people != 0 || named != 0 {
		t.Errorf("across the barrier: %d top people, Pete named %d times", people, named)
	}
}

// Someone may cross to one site or project by its link, which opens only
// that; and a new barrier reports what it cuts off (spec §5.9).
func TestACrossingByLinkOpensOneThingAndANewBarrierIsReported(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	signIn(t, s, "microsoft", "alice")
	bob := signIn(t, s, "microsoft", "bob")
	carol := signIn(t, s, "microsoft", "carol") // admin: may inspect sites and see quarantined igloos
	quinn := signIn(t, s, "microsoft", "quinn")
	research, trading := twoGroups(t, pool)
	aliceID, bobID, carolID, quinnID := userID(t, pool, "Alice Adams"), userID(t, pool, "Bob Brown"), userID(t, pool, "Carol Clark"), userID(t, pool, "Quinn Quist")
	igloo := hostingIgloo(t, s, pool) // Alice's
	s.projects = projects.New(pool)
	one := func(sql string, args ...any) (id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return id
	}
	site := one(`INSERT INTO sites (igloo_id, owner_id, name, type, port, exposure, audience_json, state)
		VALUES ($1, $2, 'margins', 'live_port', 8501, 'iglu_users', jsonb_build_object('users', jsonb_build_array($3::text), 'groups', '[]'::jsonb), 'live') RETURNING id::text`, igloo, aliceID, bobID)
	project := one(`INSERT INTO projects (name, slug, owner_id) VALUES ('Model', 'model', $1) RETURNING id::text`, aliceID)
	one(`INSERT INTO project_members (project_id, user_id) VALUES ($1, $2) RETURNING user_id::text`, project, bobID)
	one(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2) RETURNING user_id::text`, trading, aliceID)
	for _, who := range []string{bobID, carolID} {
		one(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2) RETURNING user_id::text`, research, who)
	}

	rec := send(s, http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"crossing_required","owner":"`+quinnID+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn)
	if rec.Code != http.StatusCreated {
		t.Fatalf("barrier = %d %s", rec.Code, rec.Body)
	}
	barrier := decode[Barrier](t, rec).Id.String()
	suspended := func() string {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/admin/barriers/"+barrier+"/suspended", quinn)
		var out []string
		for _, x := range decode[ListBarrierSuspensions200JSONResponse](t, rec).Suspended {
			out = append(out, string(x.Kind)+" "+x.Name+" of "+strings.Join(x.Owners, "+")+" from "+strings.Join(x.People, "+"))
		}
		slices.Sort(out)
		return strings.Join(out, "; ")
	}
	if got := suspended(); got != "project Model of Alice Adams from Bob Brown; site margins of Alice Adams from Bob Brown" {
		t.Errorf("suspended = %q", got)
	}
	if n := one(`SELECT count(*)::text FROM notifications WHERE user_id = $1 AND kind = 'barrier.suspended'`, aliceID); n != "2" {
		t.Errorf("Alice was told %s times, want 2", n)
	}
	if n := one(`SELECT count(*)::text FROM notifications WHERE user_id = $1 AND kind = 'barrier.report'`, quinnID); n != "1" {
		t.Errorf("compliance was told %s times, want 1", n)
	}
	if err := s.ReportBarriers(ctx); err != nil {
		t.Fatal(err)
	}
	if n := one(`SELECT count(*)::text FROM notifications WHERE kind IN ('barrier.suspended', 'barrier.report')`); n != "3" {
		t.Errorf("%s notices after a second look, want 3", n)
	}

	// Bob asks for the site and the project by their links.
	mine := "/api/me/barrier-crossings"
	ask := func(link string) (int, BarrierCrossing) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"counterpart": link, "reason": "We agree the margins together", "days": 7})
		rec := send(s, http.MethodPost, mine, string(body), bob)
		return rec.Code, decode[BarrierCrossing](t, rec)
	}
	for _, link := range []string{"https://nothing.apps.firm.internal/", "https://example.com/margins", "/igloos/" + project, "/projects/not-an-id"} {
		if code, _ := ask(link); code != http.StatusUnprocessableEntity {
			t.Errorf("a link to nothing, %s = %d", link, code)
		}
	}
	code, c := ask("https://margins.apps.firm.internal/today?day=1")
	if code != http.StatusCreated || c.Resource == nil || c.Resource.Kind != BarrierCrossingResourceKindSite || c.Resource.Name != "margins" || c.Counterpart.Name != "Alice Adams" {
		t.Fatalf("asking for the site = %d %+v", code, c)
	}
	see := func() (viewsSite bool, projectCode int) {
		t.Helper()
		row, _, err := s.hosting.Get(ctx, site)
		if err != nil {
			t.Fatal(err)
		}
		if viewsSite, err = s.hosting.MayView(ctx, row.Site, bobID); err != nil {
			t.Fatal(err)
		}
		return viewsSite, call(s, http.MethodGet, "/api/projects/"+project, bob).Code
	}
	s.hosting.Barred = func(ctx context.Context, owner, viewer string, sites ...string) (bool, error) {
		on := make([]barriers.Resource, len(sites))
		for i, id := range sites {
			on[i] = barriers.Resource{Kind: barriers.Site, ID: id}
		}
		stop, err := s.barriers.Check(ctx, viewer, owner, on...)
		return stop != nil, err
	}
	if site, project := see(); site || project != http.StatusNotFound {
		t.Errorf("before the decision: site %t, project %d", site, project)
	}
	if rec := send(s, http.MethodPost, "/api/admin/barrier-crossings/"+c.Id.String()+"/approve", `{}`, quinn); rec.Code != http.StatusOK {
		t.Fatalf("approving = %d %s", rec.Code, rec.Body)
	}
	if site, project := see(); !site || project != http.StatusNotFound {
		t.Errorf("with a crossing to the site: site %t, project %d", site, project)
	}
	if err := s.ReportBarriers(ctx); err != nil {
		t.Fatal(err)
	}
	if got := suspended(); got != "project Model of Alice Adams from Bob Brown" {
		t.Errorf("suspended with the crossing = %q", got)
	}
	code, c = ask("https://iglu.firm.example/projects/" + project)
	if code != http.StatusCreated || c.Resource == nil || c.Resource.Kind != BarrierCrossingResourceKindProject {
		t.Fatalf("asking for the project = %d %+v", code, c)
	}
	if rec := send(s, http.MethodPost, "/api/admin/barrier-crossings/"+c.Id.String()+"/approve", `{}`, quinn); rec.Code != http.StatusOK {
		t.Fatalf("approving = %d %s", rec.Code, rec.Body)
	}
	got := decode[ProjectDetail](t, call(s, http.MethodGet, "/api/projects/"+project, bob))
	if got.Crossing == nil || got.Crossing.Resource == nil || got.Crossing.Resource.Name != "Model" {
		t.Errorf("the project's badge = %+v", got.Crossing)
	}
	if rec := call(s, http.MethodGet, "/api/projects", bob); !strings.Contains(rec.Body.String(), `"Model"`) {
		t.Errorf("Bob's projects = %s", rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/admin/barrier-crossings/export", quinn); !strings.Contains(rec.Body.String(), ",Alice Adams,site,margins,") {
		t.Errorf("export = %s", rec.Body)
	}

	// Carol, on the other side, may not look into the site, and sees a
	// quarantined igloo without whose it is.
	if rec := send(s, http.MethodPost, "/api/admin/sites/"+site+"/inspect", `{"reason":"A complaint about it"}`, carol); rec.Code != http.StatusNotFound {
		t.Errorf("inspecting across the barrier = %d %s", rec.Code, rec.Body)
	}
	one(`UPDATE igloos SET status = 'quarantined', quarantine_json = '{"reason":"odd traffic from Alice"}' WHERE id = $1 RETURNING id::text`, igloo)
	list := call(s, http.MethodGet, "/api/admin/quarantine", carol)
	if q := decode[ListQuarantined200JSONResponse](t, list); len(q.Igloos) != 1 || q.Igloos[0].Name != barrierHidden || strings.Contains(list.Body.String(), "Alice") {
		t.Errorf("quarantined = %d %s", list.Code, list.Body)
	}
}
