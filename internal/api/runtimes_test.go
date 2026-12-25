package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
)

func TestTheRuntimeCatalogueIsListedAndPublishedByCatalogueAdmins(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin: settings.manage
	frank := signIn(t, s, "microsoft", "frank") // policy admin: reads, publishes nothing
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	dave := signIn(t, s, "microsoft", "dave")   // no role
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO runtimes (lang, version, sha256, eol_date, scan_json, scanned_at) VALUES
			('python', '3.12.8', repeat('a', 64), '2028-10-31', '{"scanner":"trivy","counts":{"low":1},"fixable":{},"top":[]}', now()),
			('python', '3.13.1', '', NULL, NULL, NULL),
			('ruff', '0.8.4', '', NULL, '{"scanner":"trivy","counts":{"high":1},"fixable":{"high":1},"top":[{"id":"CVE-1","package":"x","installed":"1","fixed":"2","severity":"high"}]}', now())`); err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/runtimes"
	const py = path + "/python/3.12.8/status"
	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	expect("no role", http.MethodGet, path, "", dave, http.StatusForbidden, "forbidden")
	if list := decode[ListRuntimes200JSONResponse](t, send(s, http.MethodGet, path, "", erin)); list.Runtimes == nil || len(list.Runtimes) != 0 {
		t.Errorf("without a catalogue %+v", list)
	}
	s.runtimes = runtimes.New(pool)
	expect("an auditor publishes", http.MethodPut, py, `{"status":"current"}`, erin, http.StatusForbidden, "forbidden")
	expect("a policy admin publishes", http.MethodPut, py, `{"status":"current"}`, frank, http.StatusForbidden, "forbidden")

	list := decode[ListRuntimes200JSONResponse](t, send(s, http.MethodGet, path, "", erin)).Runtimes
	if len(list) != 3 || list[0].Version != "3.13.1" || list[1].Kind != Language || list[1].Published ||
		list[1].EolDate == nil || list[1].EolDate.String() != "2028-10-31" || list[2].Kind != Tool {
		t.Fatalf("an auditor lists %+v", list)
	}

	expect("publish without a scan", http.MethodPut, path+"/python/3.13.1/status", `{"status":"supported"}`, carol, http.StatusConflict, "not_scanned")
	expect("publish under the threshold", http.MethodPut, path+"/ruff/0.8.4/status", `{"status":"supported"}`, carol, http.StatusOK, "")
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"templates.vuln_block_severity","value":"high"}]}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("threshold = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO runtimes (lang, version, scan_json, scanned_at) SELECT 'ruff', '0.9.0', scan_json, now() FROM runtimes WHERE version = '0.8.4'`); err != nil {
		t.Fatal(err)
	}
	expect("publish over the threshold", http.MethodPut, path+"/ruff/0.9.0/status", `{"status":"current"}`, carol, http.StatusConflict, "vulnerable")
	expect("deprecating needs no scan", http.MethodPut, path+"/python/3.13.1/status", `{"status":"deprecated"}`, carol, http.StatusOK, "")
	expect("a published version is not refused again", http.MethodPut, path+"/ruff/0.8.4/status", `{"status":"current"}`, carol, http.StatusOK, "")
	rec := send(s, http.MethodPut, py, `{"status":"current"}`, carol)
	got := decode[RuntimeVersion](t, rec)
	if rec.Code != http.StatusOK || got.Status != RuntimeStatusCurrent || !got.Published || got.PublishedAt == nil || got.PublishedBy == nil {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body)
	}
	expect("block", http.MethodPut, py, `{"status":"blocked"}`, carol, http.StatusOK, "")
	expect("deprecate", http.MethodPut, py, `{"status":"deprecated"}`, carol, http.StatusOK, "")
	expect("an unknown status", http.MethodPut, py, `{"status":"gone"}`, carol, http.StatusUnprocessableEntity, "invalid")
	expect("a missing version", http.MethodPut, path+"/python/2.7/status", `{"status":"blocked"}`, carol, http.StatusNotFound, "not_found")

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE target_type = 'runtime'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "runtime.publish,runtime.status,runtime.status,runtime.publish,runtime.block,runtime.status" {
		t.Errorf("audit %s", actions)
	}
}

// A build for Windows igloos has a scan and a publication of its own, and people are
// offered the version for a Windows igloo only once it is published (spec §12.22).
func TestAVersionsBuildForWindowsIsPublishedByItself(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	s.runtimes = runtimes.New(pool)
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, published_at, windows_sha256) VALUES
		('python', '3.12.8', 'supported', repeat('a', 64), repeat('a', 64), now(), repeat('b', 64)),
		('python', '3.12.7', 'supported', repeat('a', 64), repeat('a', 64), now(), '')`)
	exec(`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Python', 'grant', '{"runtimes.allowed": {"python": ["3.12.*"]}}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`)
	offered := func() (linux, windows int) {
		t.Helper()
		got := decode[GetIglooChoices200JSONResponse](t, send(s, http.MethodGet, "/api/igloos/choices", "", carol))
		for _, l := range got.Languages {
			linux += len(l.Versions)
		}
		for _, l := range got.WindowsLanguages {
			windows += len(l.Versions)
		}
		return linux, windows
	}
	publish := func(status int, code string) RuntimeVersion {
		t.Helper()
		rec := send(s, http.MethodPut, "/api/admin/runtimes/python/3.12.8/status", `{"status":"supported"}`, carol)
		if rec.Code != status || code != "" && decode[Error](t, rec).Error != code {
			t.Fatalf("publish = %d %s, want %d %s", rec.Code, rec.Body, status, code)
		}
		return decode[RuntimeVersion](t, rec)
	}

	publish(http.StatusConflict, "not_scanned")
	exec(`UPDATE runtimes SET windows_scanned_at = now(), windows_scan_json = '{"scanner":"trivy","counts":{"critical":1},"fixable":{"critical":1},"top":[]}' WHERE version = '3.12.8'`)
	publish(http.StatusConflict, "vulnerable")
	if linux, windows := offered(); linux != 2 || windows != 0 {
		t.Errorf("before it is published %d versions for Linux and %d for Windows", linux, windows)
	}
	exec(`UPDATE runtimes SET windows_scan_json = '{"scanner":"trivy","counts":{},"fixable":{},"top":[]}' WHERE version = '3.12.8'`)
	if got := publish(http.StatusOK, ""); got.Windows == nil || !got.Windows.Published || got.Windows.PublishedAt == nil {
		t.Errorf("published %+v", got)
	}
	if linux, windows := offered(); linux != 2 || windows != 1 {
		t.Errorf("after it is published %d versions for Linux and %d for Windows", linux, windows)
	}
}

func TestARuntimeImportNeedsTheStoreAndAnAllowedHost(t *testing.T) {
	s, pool := authServer(t)
	s.runtimes = runtimes.New(pool)
	s.runtimes.Scanner = func(context.Context, string) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }
	carol := signIn(t, s, "microsoft", "carol") // admin: settings.manage
	frank := signIn(t, s, "microsoft", "frank") // policy admin
	const path = "/api/admin/runtimes/import"
	sum := strings.Repeat("a", 64)
	body := func(url string) string {
		return `{"lang":"python","version":"3.13.1","url":"` + url + `","sha256":"` + sum + `"}`
	}
	expect := func(what, b string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, http.MethodPost, path, b, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %d %s, want %d %s", what, rec.Code, rec.Body, status, code)
		}
	}
	expect("a policy admin", body("https://nodejs.org/x.tar.gz"), frank, http.StatusForbidden, "forbidden")
	expect("no store", body("https://nodejs.org/x.tar.gz"), carol, http.StatusConflict, "no_store")
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"runtimes.store_dir","value":"`+t.TempDir()+`"}]}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("store_dir = %d %s", rec.Code, rec.Body)
	}
	expect("another host", body("https://evil.example/x.tar.gz"), carol, http.StatusUnprocessableEntity, "host_not_allowed")
	expect("plain HTTP", body("http://nodejs.org/x.tar.gz"), carol, http.StatusUnprocessableEntity, "invalid")
	expect("a missing field", `{"lang":"python"}`, carol, http.StatusUnprocessableEntity, "invalid")
	if n := count(t, pool, "runtimes"); n != 0 {
		t.Errorf("%d runtimes after refused imports", n)
	}
}

func TestCheckingForRuntimeUpdatesNeedsSettingsManage(t *testing.T) {
	s, pool := authServer(t)
	s.runtimes = runtimes.New(pool)
	// Every upstream is down: each language is a problem, and none fails the call.
	s.runtimes.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable", Body: http.NoBody, Request: r}, nil
	})}
	carol := signIn(t, s, "microsoft", "carol")
	frank := signIn(t, s, "microsoft", "frank")
	const path = "/api/admin/runtimes/updates"
	if rec := send(s, http.MethodPost, path, "", frank); rec.Code != http.StatusForbidden {
		t.Errorf("a policy admin checks: %d", rec.Code)
	}
	rec := send(s, http.MethodPost, path, "", carol)
	got := decode[CheckRuntimeUpdates200JSONResponse](t, rec)
	if rec.Code != http.StatusOK || len(got.Available) != 0 || len(got.Problems) != 7 || !strings.Contains(got.Problems[0].Message, "503") {
		t.Errorf("check = %d %s", rec.Code, rec.Body)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTheRuntimeReportNeedsIgloosReadAll(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin") // auditor: viewer's igloos.read_all, firm-wide
	dave := signIn(t, s, "microsoft", "dave") // no role
	s.runtimes = runtimes.New(pool)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO runtimes (lang, version, status, sha256, blocked_at) VALUES ('python', '3.12.7', 'blocked', repeat('b', 64), now());
		INSERT INTO groups (name) VALUES ('Quant');
		INSERT INTO group_members (group_id, user_id) SELECT g.id, u.id FROM groups g, users u WHERE g.name = 'Quant' AND u.display_name LIKE 'Dave%';
		INSERT INTO igloos (owner_id, name, template_id, template_version, settings_json)
			SELECT id, 'dave-one', 'base', '1', '{}' FROM users WHERE display_name LIKE 'Dave%';
		INSERT INTO igloo_runtimes (igloo_id, lang, version, source) SELECT id, 'python', '3.12.7', 'policy' FROM igloos WHERE name = 'dave-one'`); err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/runtimes/report"
	if rec := send(s, http.MethodGet, path, "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("no role: %d %s", rec.Code, rec.Body)
	}
	got := decode[GetRuntimeReport200JSONResponse](t, send(s, http.MethodGet, path, "", erin))
	if len(got.ByGroup) != 1 || got.ByGroup[0].GroupName != "Quant" || got.ByGroup[0].Igloos != 1 ||
		len(got.AtRisk) != 1 || got.AtRisk[0].IglooName != "dave-one" || got.AtRisk[0].Status != RuntimeStatusBlocked || got.AtRisk[0].BlockedAt == nil {
		t.Errorf("report %+v", got)
	}
}

func TestPublishingAPatchStartsARolloutThatAdminsPauseAndResume(t *testing.T) {
	s, pool := authServer(t)
	s.runtimes = runtimes.New(pool)
	carol := signIn(t, s, "microsoft", "carol") // admin: settings.manage
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO runtimes (lang, version, sha256, published_at, scan_json, scanned_at) VALUES
			('python', '3.12.7', repeat('a', 64), now(), NULL, NULL),
			('python', '3.12.8', repeat('a', 64), NULL, '{"scanner":"trivy","counts":{},"fixable":{},"top":[]}', now())`); err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/runtimes/rollouts"
	if rec := send(s, http.MethodPut, "/api/admin/runtimes/python/3.12.8/status", `{"status":"current"}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body)
	}
	list := decode[ListRuntimeRollouts200JSONResponse](t, send(s, http.MethodGet, path, "", erin)).Rollouts
	if len(list) != 1 || list[0].Version != "3.12.8" || list[0].Stage != 5 || list[0].NextStageAt == nil || !list[0].NextStageAt.Equal(list[0].StageAt.Add(24*time.Hour)) {
		t.Fatalf("an auditor lists %+v", list)
	}
	for _, c := range []struct {
		what, op, body string
		who            *http.Cookie
		status         int
		code           string
	}{
		{"an auditor pauses", "pause", `{}`, erin, http.StatusForbidden, "forbidden"},
		{"resume a running one", "resume", ``, carol, http.StatusConflict, "not_paused"},
		{"pause", "pause", `{"reason":"Kernels crash"}`, carol, http.StatusOK, ""},
		{"pause again", "pause", `{}`, carol, http.StatusConflict, "not_running"},
		{"resume", "resume", ``, carol, http.StatusOK, ""},
		{"a missing rollout", "pause", `{}`, carol, http.StatusNotFound, "not_found"},
	} {
		p := path + "/python/3.12.8/" + c.op
		if c.what == "a missing rollout" {
			p = path + "/python/3.11.1/pause"
		}
		rec := send(s, http.MethodPost, p, c.body, c.who)
		if rec.Code != c.status || (c.code != "" && decode[Error](t, rec).Error != c.code) {
			t.Errorf("%s = %d %s", c.what, rec.Code, rec.Body)
		}
		if c.what == "pause" && decode[RuntimeRollout](t, rec).PausedReason != "Kernels crash" {
			t.Errorf("pause answered %s", rec.Body)
		}
	}
	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE target_type = 'runtime'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "runtime.publish,runtime.rollout.start,runtime.rollout.pause,runtime.rollout.resume" {
		t.Errorf("audit %s", actions)
	}
}

// Spec §13.1: with four-eyes on, a version's status changes only when a second
// person approves; the trial that describes the change must leave it alone.
func TestARuntimeStatusChangeWaitsForApproval(t *testing.T) {
	s, pool := changeServer(t)
	s.runtimes = runtimes.New(pool)
	carol := signIn(t, s, "microsoft", "carol")
	fiona := signIn(t, s, "microsoft", "fiona") // approver
	if _, err := pool.Exec(t.Context(), `INSERT INTO runtimes (lang, version) VALUES ('python', '3.12.8')`); err != nil {
		t.Fatal(err)
	}
	status := func() (v string) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), `SELECT status FROM runtimes WHERE version = '3.12.8'`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	was := status()
	rec := propose(s, http.MethodPut, "/api/admin/runtimes/python/3.12.8/status", `{"status":"deprecated"}`, "Past its end of life", carol)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body)
	}
	if got := status(); got != was {
		t.Fatalf("status before approval = %q, was %q", got, was)
	}
	path := "/api/admin/change-requests/" + decode[proposed](t, rec).ChangeRequest.Id.String() + "/approve"
	if rec := send(s, http.MethodPost, path, `{}`, fiona); rec.Code != http.StatusOK || status() != "deprecated" {
		t.Errorf("approve = %d %s, status %q", rec.Code, rec.Body, status())
	}
}

// A published version names the change request that published it (spec §12.22).
func TestAPublishedRuntimeVersionNamesItsChangeRequest(t *testing.T) {
	s, pool := changeServer(t)
	s.runtimes = runtimes.New(pool)
	carol := signIn(t, s, "microsoft", "carol")
	fiona := signIn(t, s, "microsoft", "fiona") // approver
	if _, err := pool.Exec(t.Context(), `INSERT INTO runtimes (lang, version, sha256, scan_json, scanned_at)
		VALUES ('python', '3.12.8', '', '{"scanner":"trivy","counts":{},"fixable":{},"top":[]}', now())`); err != nil {
		t.Fatal(err)
	}
	change := func(status string) string {
		t.Helper()
		rec := propose(s, http.MethodPut, "/api/admin/runtimes/python/3.12.8/status", `{"status":"`+status+`"}`, "Ready", carol)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("propose = %d %s", rec.Code, rec.Body)
		}
		id := decode[proposed](t, rec).ChangeRequest.Id.String()
		if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+id+"/approve", `{}`, fiona); rec.Code != http.StatusOK {
			t.Fatalf("approve = %d %s", rec.Code, rec.Body)
		}
		return id
	}
	published := change("current")
	change("supported") // a later change does not take its place
	list := decode[ListRuntimes200JSONResponse](t, send(s, http.MethodGet, "/api/admin/runtimes", "", carol)).Runtimes
	if len(list) != 1 || list[0].ChangeRequestId == nil || list[0].ChangeRequestId.String() != published {
		t.Fatalf("published by request %s, listed %+v", published, list)
	}
}
