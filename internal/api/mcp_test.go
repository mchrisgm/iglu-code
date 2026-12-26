package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// everyone gives every person these policy values, as the fields' global
// values, and sets these settings.
func everyone(t *testing.T, s *Server, pool *pgxpool.Pool, values map[string]string) {
	t.Helper()
	for key, value := range values {
		if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ($1, $2::jsonb) ON CONFLICT (key) DO UPDATE SET value_json = excluded.value_json`, key, value); err != nil {
			t.Fatal(err)
		}
	}
	config := settings.New(pool)
	if err := config.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.settings, s.entitlements = config, entitlements.NewService(pool, config)
}

// useTool calls a tool as iglu mcp does.
func useTool(s *Server, token, tool, arguments string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/mcp/tools/"+tool, strings.NewReader(`{"arguments":`+arguments+`}`))
	req.Host = "iglu.firm.example"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// toolResult is a tool's answer, which has to be one.
func toolResult[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("the tool answered %d %s", rec.Code, rec.Body)
	}
	return decode[struct{ Result T }](t, rec).Result
}

type toolPreview struct {
	Preview struct {
		Does     string
		Unpushed []map[string]any `json:"unpushed_repos"`
		Running  []map[string]any `json:"running_jobs"`
	}
	Token string `json:"preview_token"`
	Next  string
}

func refusedWith(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status || decode[Error](t, rec).Error != code {
		t.Errorf("answer = %d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
}

func TestMcpNeedsItsScopeAndTheLevelOfThePolicy(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	hostingIgloo(t, s, pool)
	plain, token := cliSignIn(t, s, alice, "").Access, cliSignIn(t, s, alice, "igloos:read tunnel mcp").Access

	list := func(token string) *httptest.ResponseRecorder { return withToken(s, http.MethodGet, "/api/mcp", token) }
	refusedWith(t, list(plain), http.StatusForbidden, "insufficient_scope")
	refusedWith(t, useTool(s, plain, "list_igloos", `{}`), http.StatusForbidden, "insufficient_scope")
	// A browser's session can hold roles, so it opens nothing here.
	refusedWith(t, call(s, http.MethodGet, "/api/mcp", alice), http.StatusForbidden, "cli_only")
	refusedWith(t, send(s, http.MethodPost, "/api/mcp/tools/list_igloos", `{"arguments":{}}`, alice), http.StatusForbidden, "cli_only")

	refusedWith(t, list(token), http.StatusForbidden, "mcp_off")
	refusedWith(t, useTool(s, token, "list_igloos", `{}`), http.StatusForbidden, "mcp_off")

	reads := []string{"list_igloos", "igloo_status", "list_sites", "list_jobs", "list_data_sources", "my_quota", "search", "list_tutorials"}
	acts := []string{"start_igloo", "finish_igloo", "run_job", "request_access"}
	for _, c := range []struct {
		level, logs string
		want        []string
	}{
		{`"read"`, "false", reads},
		{`"actions"`, "false", slices.Concat(reads, acts)},
		{`"read"`, "true", slices.Concat(reads, []string{"job_log_tail"})},
		{`"actions"`, "true", slices.Concat(reads, acts, []string{"job_log_tail"})},
	} {
		everyone(t, s, pool, map[string]string{"ai.mcp": c.level, "ai.mcp_logs": c.logs})
		got := decode[GetMcpTools200JSONResponse](t, list(token))
		var offered []string
		for _, tool := range got.Tools {
			offered = append(offered, tool.Name)
			if tool.InputSchema["type"] != "object" || tool.Description == "" || tool.Action != slices.Contains(acts, tool.Name) {
				t.Errorf("%s = %+v", tool.Name, tool)
			}
		}
		if !slices.Equal(offered, c.want) || !strings.Contains(got.Instructions, "preview_token") {
			t.Errorf("at %s with logs %s: %v, want %v", c.level, c.logs, offered, c.want)
		}
	}
	// What is not offered is refused all the same.
	everyone(t, s, pool, map[string]string{"ai.mcp": `"read"`, "ai.mcp_logs": "false"})
	refusedWith(t, useTool(s, token, "start_igloo", `{"igloo":"risk"}`), http.StatusForbidden, "read_only")
	refusedWith(t, useTool(s, token, "job_log_tail", `{"job":"x"}`), http.StatusForbidden, "logs_off")
	refusedWith(t, useTool(s, token, "run_anything", `{}`), http.StatusNotFound, "unknown_tool")
	refusedWith(t, useTool(s, token, "read_file", `{"igloo":"risk","path":"x"}`), http.StatusForbidden, "not_full")
	refusedWith(t, useTool(s, token, "igloo_status", `{}`), http.StatusBadRequest, "bad_arguments")
	refusedWith(t, useTool(s, token, "list_igloos", `{"owner":"bob"}`), http.StatusBadRequest, "bad_arguments")

	// Only the person's own igloos are there.
	got := toolResult[struct {
		Igloos []struct{ Name, Status string }
	}](t, useTool(s, token, "list_igloos", `{}`))
	if len(got.Igloos) != 1 || got.Igloos[0].Name != "risk" || got.Igloos[0].Status != "running" {
		t.Errorf("igloos = %+v", got)
	}
	bob := cliSignIn(t, s, signIn(t, s, "microsoft", "bob"), "mcp").Access
	refusedWith(t, useTool(s, bob, "igloo_status", `{"igloo":"risk"}`), http.StatusNotFound, "not_found")
}

func TestAnMcpActionNeedsItsPreviewConfirmed(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	id := jobIglooOf(t, s, pool, "on")
	dial := s.igloos.Dial
	s.igloos.Dial = func(a netip.AddrPort, b, c string) igloos.Agent {
		fake := dial(a, b, c).(agentapi.Fake)
		fake.Repos = []agentapi.RepoStatus{{Dir: "risk-model", Branch: "main", Changed: 1, Unpushed: 2, Files: []string{"salaries.csv"}}}
		return fake
	}
	everyone(t, s, pool, map[string]string{"ai.mcp": `"actions"`, "igloos.max_running_igloos": "0"})
	job := decode[Job](t, send(s, http.MethodPost, "/api/igloos/"+id+"/jobs", `{"name":"Train","type":"run_now","argv":["python"],"timeout_minutes":5,"env":{"IGLU_MOCK_SECONDS":"120"}}`, bob))
	token := cliSignIn(t, s, bob, "mcp").Access
	status := func() string {
		return string(decode[Igloo](t, call(s, http.MethodGet, "/api/igloos/"+id, bob)).Status)
	}
	runs := func() (n int) {
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM job_runs").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	first := toolResult[toolPreview](t, useTool(s, token, "run_job", `{"job":"train"}`))
	if first.Token == "" || first.Preview.Does != "Run the job Train in bobs-on now." || runs() != 0 {
		t.Fatalf("preview = %+v, runs %d", first, runs())
	}
	refusedWith(t, useTool(s, token, "run_job", `{"job":"train","confirm":true}`), http.StatusBadRequest, "preview_needed")
	refusedWith(t, useTool(s, token, "run_job", `{"job":"train","confirm":true,"preview_token":"x"}`), http.StatusConflict, "bad_preview")
	refusedWith(t, useTool(s, token, "finish_igloo", `{"igloo":"bobs-on","confirm":true,"preview_token":"`+first.Token+`"}`), http.StatusConflict, "bad_preview")
	other := cliSignIn(t, s, signIn(t, s, "microsoft", "dave"), "mcp").Access
	refusedWith(t, useTool(s, other, "run_job", `{"job":"train","confirm":true,"preview_token":"`+first.Token+`"}`), http.StatusConflict, "bad_preview")
	if runs() != 0 {
		t.Fatalf("%d runs before anybody agreed", runs())
	}
	confirm := `{"job":"train","confirm":true,"preview_token":"` + first.Token + `"}`
	type ran struct{ Run struct{ ID, Status string } }
	done := toolResult[ran](t, useTool(s, token, "run_job", confirm))
	if done.Run.Status != "queued" || runs() != 1 {
		t.Fatalf("confirmed = %+v, runs %d", done, runs())
	}
	if again := toolResult[ran](t, useTool(s, token, "run_job", confirm)); again != done || runs() != 1 {
		t.Errorf("confirmed twice = %+v, runs %d", again, runs())
	}
	runTo(t, s, job.Id.String(), "running", bob)

	// Finish says what stands in the way, without naming the person's files.
	refusedWith(t, useTool(s, token, "finish_igloo", `{"igloo":"bobs-on"}`), http.StatusConflict, "jobs_running")
	rec := useTool(s, token, "finish_igloo", `{"igloo":"bobs-on","jobs":"cancel"}`)
	finish := toolResult[toolPreview](t, rec)
	if len(finish.Preview.Unpushed) != 1 || finish.Preview.Unpushed[0]["dir"] != "risk-model" || len(finish.Preview.Running) != 1 || finish.Preview.Running[0]["name"] != "Train" {
		t.Errorf("preview = %s", rec.Body)
	}
	if strings.Contains(rec.Body.String(), "salaries") {
		t.Errorf("the preview names a file: %s", rec.Body)
	}
	if status() != "running" {
		t.Fatalf("after the preview the igloo is %s", status())
	}

	// Something the person has not seen: the preview counts no longer.
	if rec := send(s, http.MethodPost, "/api/jobs/"+job.Id.String()+"/cancel", "{}", bob); rec.Code != http.StatusOK {
		t.Fatalf("cancel = %d %s", rec.Code, rec.Body)
	}
	changed := toolResult[toolPreview](t, useTool(s, token, "finish_igloo", `{"igloo":"bobs-on","jobs":"cancel","confirm":true,"preview_token":"`+finish.Token+`"}`))
	if changed.Token == "" || changed.Token == finish.Token || len(changed.Preview.Running) != 0 || !strings.Contains(changed.Next, "changed") || status() != "running" {
		t.Fatalf("a changed preview = %+v, and the igloo is %s", changed, status())
	}
	saved := toolResult[struct{ Igloo struct{ Status string } }](t, useTool(s, token, "finish_igloo", `{"igloo":"bobs-on","jobs":"cancel","confirm":true,"preview_token":"`+changed.Token+`"}`))
	if saved.Igloo.Status != "saving" {
		t.Errorf("finished = %+v", saved)
	}
	settled(t, pool, id, "saving")

	// An old preview does nothing, whatever it says.
	raw, err := json.Marshal(mcpToken{Asked: mcpDigest([]byte("run_job"), []byte(`{"job":"train"}`)), Expires: time.Now().Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	var user string
	if err := pool.QueryRow(t.Context(), "SELECT id::text FROM users WHERE display_name = 'Bob Brown'").Scan(&user); err != nil {
		t.Fatal(err)
	}
	sealed, err := s.keys.Seal(raw, mcpContext(user))
	if err != nil {
		t.Fatal(err)
	}
	refusedWith(t, useTool(s, token, "run_job", `{"job":"train","confirm":true,"preview_token":"`+base64.RawURLEncoding.EncodeToString(sealed)+`"}`), http.StatusConflict, "preview_expired")
}

func TestAnMcpActionStaysWithinThePersonsPolicies(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	jobIglooOf(t, s, pool, "on")
	everyone(t, s, pool, map[string]string{"ai.mcp": `"actions"`, "igloos.max_running_igloos": "0"})
	token := cliSignIn(t, s, bob, "mcp").Access
	refusedWith(t, useTool(s, token, "start_igloo", `{"igloo":"bobs-on"}`), http.StatusConflict, "busy")
	if _, err := pool.Exec(t.Context(), "UPDATE igloos SET status = 'stopped'"); err != nil {
		t.Fatal(err)
	}
	p := toolResult[toolPreview](t, useTool(s, token, "start_igloo", `{"igloo":"bobs-on"}`))
	// The same limit as the button on the Dashboard.
	refusedWith(t, useTool(s, token, "start_igloo", `{"igloo":"bobs-on","confirm":true,"preview_token":"`+p.Token+`"}`), http.StatusConflict, "running_limit")

	refusedWith(t, useTool(s, token, "request_access", `{"days":7,"justification":"x"}`), http.StatusBadRequest, "bad_arguments")
	refusedWith(t, useTool(s, token, "request_access", `{"feature":"nope","value":1,"days":7,"justification":"x"}`), http.StatusNotFound, "unknown_feature")
	refusedWith(t, useTool(s, token, "request_access", `{"feature":"igloos.max_running_igloos","days":7,"justification":"x"}`), http.StatusBadRequest, "bad_arguments")
	ask := `{"feature":"igloos.max_running_igloos","value":2,"days":7,"justification":"Two models at once"`
	p = toolResult[toolPreview](t, useTool(s, token, "request_access", ask+`}`))
	got := toolResult[struct{ Request struct{ Status string } }](t, useTool(s, token, "request_access", ask+`,"confirm":true,"preview_token":"`+p.Token+`"}`))
	mine := decode[ListMyAccessRequests200JSONResponse](t, call(s, http.MethodGet, "/api/me/access-requests", bob))
	if got.Request.Status != "pending" || len(mine.Requests) != 1 || mine.Requests[0].Field != "igloos.max_running_igloos" || mine.Requests[0].Value != 2.0 {
		t.Errorf("asked = %+v, and Iglu has %+v", got, mine)
	}
	// The policy counts on every call, also between the two of an action.
	p = toolResult[toolPreview](t, useTool(s, token, "start_igloo", `{"igloo":"bobs-on"}`))
	everyone(t, s, pool, map[string]string{"ai.mcp": `"read"`, "igloos.max_running_igloos": "1"})
	refusedWith(t, useTool(s, token, "start_igloo", `{"igloo":"bobs-on","confirm":true,"preview_token":"`+p.Token+`"}`), http.StatusForbidden, "read_only")
}

// Nothing a tool answers holds a job's command or variables, a file's name or
// contents, or a credential (spec §26.4).
func TestMcpToolsKeepSecretsAndLogsBack(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	id := jobIglooOf(t, s, pool, "on")
	everyone(t, s, pool, map[string]string{"ai.mcp": `"actions"`, "ai.mcp_logs": "true"})
	job := decode[Job](t, send(s, http.MethodPost, "/api/igloos/"+id+"/jobs",
		`{"name":"Load","type":"run_now","argv":["python","load.py","postgres://etl:argv-secret@db/x"],"timeout_minutes":5,"env":{"DB_TOKEN":"env-secret","IGLU_MOCK_SECONDS":"0"}}`, bob))
	token := cliSignIn(t, s, bob, "mcp").Access
	refusedWith(t, useTool(s, token, "job_log_tail", `{"job":"Load"}`), http.StatusNotFound, "no_log")
	if rec := send(s, http.MethodPost, "/api/jobs/"+job.Id.String()+"/run", "", bob); rec.Code != http.StatusAccepted {
		t.Fatalf("run = %d %s", rec.Code, rec.Body)
	}
	run := runTo(t, s, job.Id.String(), "succeeded", bob)

	answers := map[string]string{}
	for tool, arguments := range map[string]string{"list_igloos": `{}`, "igloo_status": `{"igloo":"bobs-on"}`, "list_sites": `{}`, "list_jobs": `{}`, "list_data_sources": `{}`,
		"my_quota": `{}`, "search": `{"query":"load"}`, "list_tutorials": `{}`, "run_job": `{"job":"Load"}`, "finish_igloo": `{"igloo":"bobs-on"}`, "job_log_tail": `{"job":"Load"}`} {
		rec := useTool(s, token, tool, arguments)
		if rec.Code != http.StatusOK {
			if s.hosting == nil && tool == "list_sites" || s.search == nil && tool == "search" {
				continue
			}
			t.Errorf("%s = %d %s", tool, rec.Code, rec.Body)
		}
		answers[tool] = rec.Body.String()
		for _, secret := range []string{"argv-secret", "env-secret", "DB_TOKEN", "results/", "summary.csv", "control"} {
			if strings.Contains(answers[tool], secret) {
				t.Errorf("%s gives away %q: %s", tool, secret, answers[tool])
			}
		}
	}
	// The log has the command, its password masked.
	if log := answers["job_log_tail"]; !strings.Contains(log, "postgres://etl:[masked]@db/x") || !strings.Contains(log, run.Id.String()) {
		t.Errorf("log = %s", log)
	}
	refusedWith(t, useTool(s, token, "job_log_tail", `{"job":"Load","run":"00000000-0000-4000-8000-000000000001"}`), http.StatusNotFound, "not_found")
	dave := cliSignIn(t, s, signIn(t, s, "microsoft", "dave"), "mcp").Access
	refusedWith(t, useTool(s, dave, "job_log_tail", `{"job":"`+job.Id.String()+`","run":"`+run.Id.String()+`"}`), http.StatusNotFound, "not_found")
	// A log that may not be saved to the computer does not go to an AI service.
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET settings_json = '{"features.file_download": "approval"}'`); err != nil {
		t.Fatal(err)
	}
	refusedWith(t, useTool(s, token, "job_log_tail", `{"job":"Load"}`), http.StatusForbidden, "download_off")
}

func TestMcpCallsAreAuditedLimitedAndShownOnProfile(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	hostingIgloo(t, s, pool)
	everyone(t, s, pool, map[string]string{"ai.mcp": `"actions"`, "ai.mcp_calls_per_minute": "3"})
	token := cliSignIn(t, s, alice, "mcp").Access
	refusedWith(t, useTool(s, token, "igloo_status", `{"igloo":"password=hunter2 `+strings.Repeat("x", 300)+`"}`), http.StatusNotFound, "not_found")
	refusedWith(t, useTool(s, token, "job_log_tail", `{"job":"x"}`), http.StatusForbidden, "logs_off")
	toolResult[map[string]any](t, useTool(s, token, "list_igloos", `{}`))
	for range 5 {
		rec := useTool(s, token, "list_igloos", `{}`)
		refusedWith(t, rec, http.StatusTooManyRequests, "rate_limited")
		if rec.Header().Get("Retry-After") == "" {
			t.Error("no Retry-After")
		}
	}
	// Somebody else has calls of their own left.
	bob := cliSignIn(t, s, signIn(t, s, "microsoft", "bob"), "mcp").Access
	toolResult[map[string]any](t, useTool(s, bob, "list_igloos", `{}`))

	got := decode[ListMyMcpCalls200JSONResponse](t, call(s, http.MethodGet, "/api/me/mcp-calls", alice))
	var results []string
	for _, c := range got.Calls {
		results = append(results, c.Tool+" "+c.Result)
	}
	// Three of the five refusals: as many as are let through.
	want := []string{"list_igloos rate_limited", "list_igloos rate_limited", "list_igloos rate_limited", "list_igloos ok", "job_log_tail logs_off", "igloo_status not_found"}
	if got.Mcp != McpLevelActions || !slices.Equal(results, want) {
		t.Fatalf("calls = %s %v, want %v", got.Mcp, results, want)
	}
	first := got.Calls[len(got.Calls)-1]
	if a := first.Arguments["igloo"]; !strings.HasPrefix(a, "password=[masked] xxx") || len(a) != 200 || deref(first.Machine) != "test-laptop" || first.Action {
		t.Errorf("the first call = %+v", first)
	}
	var tagged, all int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE details_json->>'client' = 'mcp'), count(*) FROM audit_events WHERE action = 'mcp.call'`).Scan(&tagged, &all); err != nil {
		t.Fatal(err)
	}
	if tagged != all || all != len(want)+1 {
		t.Errorf("%d of %d audited calls say client=mcp", tagged, all)
	}
}

func TestEveryMcpToolHasASchemaAnAssistantCanFollow(t *testing.T) {
	for _, tool := range mcpTools {
		if (tool.read == nil) == (tool.plan == nil) || tool.Action != (tool.plan != nil) {
			t.Errorf("%s is neither a read nor an action", tool.Name)
		}
		for name, p := range tool.params {
			if p.Description == "" {
				t.Errorf("%s does not say what %s is", tool.Name, name)
			}
		}
		if _, ok := tool.InputSchema["additionalProperties"]; !ok {
			t.Errorf("%s takes arguments it does not know: %v", tool.Name, fmt.Sprint(tool.InputSchema))
		}
	}
}
