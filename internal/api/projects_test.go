package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/privacy"
	"github.com/mchrisgm/iglu-code/internal/source"
)

func TestProjects(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "erin")
	carol := signIn(t, s, "microsoft", "carol") // admin: manages every project
	aliceID, daveID, erinID := userID(t, pool, "Alice Adams"), userID(t, pool, "Dave Diaz"), userID(t, pool, "Erin Evans")
	tokens := func(_ context.Context, user, _ string) (string, error) {
		if user == erinID {
			return "", source.ErrSignIn
		}
		return "tok", nil
	}
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok"}}, tokens, sourceEnts{})
	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) []byte {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
		return rec.Body.Bytes()
	}

	create := `{"name":"Risk Dashboard","repos":[{"provider":"github","full_name":"firm/risk-dashboard"}]}`
	expect("projects off", http.MethodPost, "/api/projects", create, alice, http.StatusForbidden, "forbidden")
	if _, err := pool.Exec(t.Context(), `INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 2, "projects.collaborators": true}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	expect("a repository outside the patterns", http.MethodPost, "/api/projects", `{"name":"X","repos":[{"provider":"github","full_name":"firm-ds/notebooks"}]}`, alice, http.StatusUnprocessableEntity, "invalid")
	rec := send(s, http.MethodPost, "/api/projects", create, alice)
	p := decode[ProjectDetail](t, rec)
	if rec.Code != http.StatusCreated || p.Slug != "risk-dashboard" || len(p.Repos) != 1 || !p.Mine || !p.CanManage || !p.CanShare {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	if again := decode[ProjectDetail](t, send(s, http.MethodPost, "/api/projects", `{"name":"Risk Dashboard"}`, alice)); again.Slug != "risk-dashboard-2" {
		t.Errorf("second slug = %q", again.Slug)
	}
	expect("past the limit", http.MethodPost, "/api/projects", `{"name":"Third"}`, alice, http.StatusConflict, "limit")

	path := "/api/projects/" + p.Id.String()
	expect("someone else's project", http.MethodGet, path, "", dave, http.StatusNotFound, "not_found")
	expect("a stranger exports", http.MethodGet, path+"/export", "", dave, http.StatusNotFound, "not_found")
	rec = send(s, http.MethodPut, path+"/members", `{"members":["`+daveID+`","`+erinID+`","`+aliceID+`"]}`, alice)
	shared := decode[SetProjectMembers200JSONResponse](t, rec)
	if rec.Code != http.StatusOK || len(shared.Members) != 2 || len(shared.Warnings) != 1 || shared.Warnings[0].Member.Name != "Erin Evans" {
		t.Fatalf("members = %d %s", rec.Code, rec.Body)
	}
	// Opened later, the page still warns; only those who may change the
	// project are told about a collaborator's access.
	warned := func(p ProjectDetail) int {
		if p.AccessWarnings == nil {
			return 0
		}
		return len(*p.AccessWarnings)
	}
	if got := decode[ProjectDetail](t, send(s, http.MethodGet, path, "", alice)); warned(got) != 1 {
		t.Errorf("the owner's page warns %d times", warned(got))
	}
	got := decode[ProjectDetail](t, send(s, http.MethodGet, path, "", dave))
	if got.Mine || got.CanManage || len(got.Repos) != 1 || warned(got) != 0 {
		t.Errorf("a collaborator sees %+v", got)
	}
	if list := decode[ListProjects200JSONResponse](t, send(s, http.MethodGet, "/api/projects", "", dave)); len(list.Projects) != 1 {
		t.Errorf("shared with dave = %+v", list.Projects)
	}
	expect("a collaborator links", http.MethodPost, path+"/repos", `{"provider":"github","full_name":"firm/iglu-demo"}`, dave, http.StatusForbidden, "forbidden")
	if got := decode[ProjectDetail](t, send(s, http.MethodPost, path+"/repos", `{"provider":"github","full_name":"firm/iglu-demo"}`, alice)); len(got.Repos) != 2 || warned(got) != 2 {
		t.Errorf("after linking = %+v, %d warnings", got.Repos, warned(got))
	}
	expect("unlink", http.MethodDelete, path+"/repos?provider=github&full_name=firm/iglu-demo", "", alice, http.StatusOK, "")
	expect("every project without the right", http.MethodGet, "/api/projects?all=true", "", alice, http.StatusForbidden, "forbidden")
	if list := decode[ListProjects200JSONResponse](t, send(s, http.MethodGet, "/api/projects?all=true", "", carol)); len(list.Projects) != 2 {
		t.Errorf("a manager sees %d projects", len(list.Projects))
	}

	file := send(s, http.MethodGet, path+"/export", "", alice)
	for _, want := range []string{"name: ", "full_name: ", "collaborators:", "name: Dave Diaz", "igloos:", "sites:"} {
		if !strings.Contains(file.Body.String(), want) {
			t.Errorf("export lacks %q: %d %s", want, file.Code, file.Body)
		}
	}
	if d := file.Header().Get("Content-Disposition"); !strings.HasPrefix(d, "attachment; filename=") {
		t.Errorf("Content-Disposition = %q", d)
	}
	if got := decode[ProjectDetail](t, send(s, http.MethodPost, path+"/archive", "", alice)); got.ArchivedAt == nil || got.CanManage || len(got.Activity) < 3 {
		t.Errorf("archived = %+v", got)
	}
	expect("change an archived project", http.MethodPost, path+"/repos", `{"provider":"github","full_name":"firm/iglu-demo"}`, alice, http.StatusConflict, "archived")
	if rec := send(s, http.MethodPost, "/api/projects", `{"name":"Third"}`, alice); rec.Code != http.StatusCreated {
		t.Errorf("archived projects do not count: %d %s", rec.Code, rec.Body)
	}

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE target_id = $1`, p.Id.String()).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "project.create,project.members_change,project.repo_add,project.repo_remove,project.export_settings,project.archive" {
		t.Errorf("audited %q", actions)
	}
}

// A project's owner finds collaborators by name without the admin user list
// (spec §10.1): id and name only, active people, for those who may share.
func TestFindProjectPeople(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "dave")
	carol := signIn(t, s, "microsoft", "carol") // admin
	find := func(who *http.Cookie, q string) (int, string) {
		t.Helper()
		rec := send(s, http.MethodGet, "/api/projects/people?q="+q, "", who)
		return rec.Code, rec.Body.String()
	}
	if code, _ := find(alice, "dave"); code != http.StatusForbidden {
		t.Errorf("without projects.collaborators = %d", code)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO policies (name, kind, fields) VALUES ('Share', 'grant', '{"projects.enabled": true, "projects.collaborators": true}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Share'`); err != nil {
		t.Fatal(err)
	}
	code, body := find(alice, "dav")
	if want := `{"people":[{"id":"` + userID(t, pool, "Dave Diaz") + `","name":"Dave Diaz"}]}`; code != http.StatusOK || strings.TrimSpace(body) != want {
		t.Errorf("find dav = %d %s, want %s", code, body, want)
	}
	if code, _ := find(alice, "d"); code != http.StatusUnprocessableEntity {
		t.Errorf("one letter = %d", code)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE display_name = 'Dave Diaz'`); err != nil {
		t.Fatal(err)
	}
	if code, body := find(carol, "dav"); code != http.StatusOK || strings.TrimSpace(body) != `{"people":[]}` {
		t.Errorf("a suspended person = %d %s", code, body)
	}
}

// A collaborator may not stand across an information barrier from the
// project's owner (spec §5.9): the save is refused and the attempt recorded.
func TestProjectMembersAcrossABarrierAreRefused(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "erin")
	quinn := signIn(t, s, "microsoft", "quinn") // compliance: manages barriers
	aliceID, daveID, erinID, quinnID := userID(t, pool, "Alice Adams"), userID(t, pool, "Dave Diaz"), userID(t, pool, "Erin Evans"), userID(t, pool, "Quinn Quist")
	research, trading := twoGroups(t, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 2, "projects.collaborators": true}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, aliceID, trading, daveID); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"block","owner":"`+quinnID+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn); rec.Code != http.StatusCreated {
		t.Fatalf("barrier = %d %s", rec.Code, rec.Body)
	}
	p := decode[ProjectDetail](t, send(s, http.MethodPost, "/api/projects", `{"name":"Desk"}`, alice))
	path := "/api/projects/" + p.Id.String() + "/members"

	rec := send(s, http.MethodPut, path, `{"members":["`+daveID+`"]}`, alice)
	if e := decode[Error](t, rec); rec.Code != http.StatusForbidden || e.Error != "barrier" {
		t.Fatalf("across the barrier: %d %s", rec.Code, rec.Body)
	}
	var stops int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM barrier_events WHERE actor_id = $1 AND other_id = $2`, aliceID, daveID).Scan(&stops); err != nil || stops != 1 {
		t.Errorf("stopped attempts = %d, %v", stops, err)
	}
	if rec := send(s, http.MethodPut, path, `{"members":["`+erinID+`"]}`, alice); rec.Code != http.StatusOK {
		t.Errorf("someone on no side: %d %s", rec.Code, rec.Body)
	}
	for who, c := range map[string]*http.Cookie{"the owner": alice, "a manager": signIn(t, s, "microsoft", "carol")} {
		rec := send(s, http.MethodPut, "/api/projects/"+p.Id.String()+"/owner", `{"owner":"`+daveID+`"}`, c)
		if e := decode[Error](t, rec); rec.Code != http.StatusForbidden || e.Error != "barrier" {
			t.Errorf("%s giving it across the barrier: %d %s", who, rec.Code, rec.Body)
		}
	}
	// A collaborator already in when a barrier comes to stand between them
	// and the owner keeps no access.
	erin := signIn(t, s, "microsoft", "erin")
	project := "/api/projects/" + p.Id.String()
	if rec := send(s, http.MethodGet, project, "", erin); rec.Code != http.StatusOK {
		t.Fatalf("a collaborator: %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, trading, erinID); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodGet, project, "", erin); rec.Code != http.StatusNotFound {
		t.Errorf("a collaborator across the barrier: %d %s", rec.Code, rec.Body)
	}
	if list := decode[ListProjects200JSONResponse](t, send(s, http.MethodGet, "/api/projects", "", erin)); len(list.Projects) != 0 {
		t.Errorf("still listed: %+v", list.Projects)
	}
}

func TestEditingAProject(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	carol := signIn(t, s, "microsoft", "carol") // admin: manages every project
	daveID := userID(t, pool, "Dave Diaz")
	if _, err := pool.Exec(t.Context(), `INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 2, "projects.collaborators": true}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	p := decode[ProjectDetail](t, send(s, http.MethodPost, "/api/projects", `{"name":"Risk Dashboard"}`, alice))
	path := "/api/projects/" + p.Id.String()
	if rec := send(s, http.MethodPut, path+"/members", `{"members":["`+daveID+`"]}`, alice); rec.Code != http.StatusOK {
		t.Fatalf("members = %d %s", rec.Code, rec.Body)
	}
	var group string
	if err := pool.QueryRow(t.Context(), `WITH g AS (INSERT INTO groups (name) VALUES ('Risk') RETURNING id),
		m AS (INSERT INTO group_members (group_id, user_id) SELECT g.id, u.id FROM g, users u WHERE u.display_name = 'Alice Adams')
		SELECT id::text FROM g`).Scan(&group); err != nil {
		t.Fatal(err)
	}

	rec := send(s, http.MethodPatch, path, `{"name":" Exposure Board ","description":"Daily exposure","group":"`+group+`"}`, alice)
	got := decode[ProjectDetail](t, rec)
	if rec.Code != http.StatusOK || got.Name != "Exposure Board" || got.Description != "Daily exposure" || got.Group == nil || got.Slug != "risk-dashboard" {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	if len(got.Activity) == 0 || got.Activity[0].Action != "project.change" {
		t.Errorf("activity = %+v", got.Activity)
	}
	// What is not sent stays; an empty group clears it.
	got = decode[ProjectDetail](t, send(s, http.MethodPatch, path, `{"group":""}`, carol))
	if got.Name != "Exposure Board" || got.Description != "Daily exposure" || got.Group != nil {
		t.Errorf("after a manager cleared the group = %+v", got)
	}
	for what, c := range map[string]struct {
		body   string
		who    *http.Cookie
		status int
	}{
		"a collaborator":     {`{"name":"Mine now"}`, dave, http.StatusForbidden},
		"an empty name":      {`{"name":"  "}`, alice, http.StatusUnprocessableEntity},
		"a long description": {`{"description":"` + strings.Repeat("x", 501) + `"}`, alice, http.StatusUnprocessableEntity},
		"a group not theirs": {`{"group":"7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11"}`, alice, http.StatusUnprocessableEntity},
	} {
		if rec := send(s, http.MethodPatch, path, c.body, c.who); rec.Code != c.status {
			t.Errorf("%s: %d %s, want %d", what, rec.Code, rec.Body, c.status)
		}
	}
	if rec := send(s, http.MethodPost, path+"/archive", "", alice); rec.Code != http.StatusOK {
		t.Fatalf("archive = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, path, `{"name":"Late"}`, alice); rec.Code != http.StatusConflict {
		t.Errorf("an archived project: %d %s", rec.Code, rec.Body)
	}
}

// Issue #317: a project can be given to someone else, so that erasing its
// first owner is no longer stuck.
func TestChangingAProjectsOwner(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "erin")
	carol := signIn(t, s, "microsoft", "carol") // admin: manages every project
	aliceID, daveID, erinID := userID(t, pool, "Alice Adams"), userID(t, pool, "Dave Diaz"), userID(t, pool, "Erin Evans")
	if _, err := pool.Exec(ctx, `INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 1}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	p := decode[ProjectDetail](t, send(s, http.MethodPost, "/api/projects", `{"name":"Desk"}`, alice))
	path := "/api/projects/" + p.Id.String()
	to := func(who *http.Cookie, user string) *httptest.ResponseRecorder {
		return send(s, http.MethodPut, path+"/owner", `{"owner":"`+user+`"}`, who)
	}
	// An owner who may not add collaborators can still find a successor.
	if rec := send(s, http.MethodGet, "/api/projects/people?q=dav", "", alice); rec.Code != http.StatusOK {
		t.Errorf("the owner looking for a successor = %d %s", rec.Code, rec.Body)
	}
	if rec := to(dave, daveID); rec.Code != http.StatusNotFound {
		t.Errorf("a stranger = %d %s", rec.Code, rec.Body)
	}
	if rec := to(alice, "7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11"); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("to nobody = %d %s", rec.Code, rec.Body)
	}
	other := decode[ProjectDetail](t, send(s, http.MethodPost, "/api/projects", `{"name":"Dave's"}`, dave))
	if rec := to(alice, daveID); rec.Code != http.StatusConflict {
		t.Errorf("to someone at their limit = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/projects/"+other.Id.String()+"/archive", "", dave); rec.Code != http.StatusOK {
		t.Fatalf("archive = %d", rec.Code)
	}

	rec := to(alice, daveID)
	got := decode[ProjectDetail](t, rec)
	if rec.Code != http.StatusOK || got.Owner.Id.String() != daveID || got.Mine || len(got.Members) != 1 || got.Members[0].Id.String() != aliceID ||
		len(got.Activity) == 0 || got.Activity[0].Action != "project.owner_change" || got.CanChangeOwner == nil || *got.CanChangeOwner {
		t.Fatalf("PUT owner = %d %s", rec.Code, rec.Body)
	}
	if rec := to(alice, erinID); rec.Code != http.StatusForbidden {
		t.Errorf("the former owner changing it back = %d %s", rec.Code, rec.Body)
	}
	if blocked, err := privacy.New(pool, s.audit, nil).Blockers(ctx, aliceID); err != nil || len(blocked) != 0 {
		t.Errorf("the former owner's erasure blockers = %+v, %v", blocked, err)
	}

	// A manager moves an archived project from a suspended owner, who is not kept.
	if rec := send(s, http.MethodPost, path+"/archive", "", dave); rec.Code != http.StatusOK {
		t.Fatalf("archive = %d", rec.Code)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, daveID); err != nil {
		t.Fatal(err)
	}
	rec = to(carol, erinID)
	got = decode[ProjectDetail](t, rec)
	if rec.Code != http.StatusOK || got.Owner.Id.String() != erinID || len(got.Members) != 1 || got.Members[0].Id.String() != aliceID {
		t.Fatalf("a manager = %d %s", rec.Code, rec.Body)
	}
	if rec := to(carol, daveID); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("to a suspended person = %d %s", rec.Code, rec.Body)
	}
}
