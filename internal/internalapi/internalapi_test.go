package internalapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/commandaudit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/jobs"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// TestRoutesMatchOpenAPI is the spec §3 route check for the internal
// listener: exactly the routes tagged internal.
func TestRoutesMatchOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Tags []string `yaml:"tags"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var inSpec []string
	for path, item := range doc.Paths {
		for method, op := range item {
			if slices.Contains(op.Tags, "internal") {
				inSpec = append(inSpec, strings.ToUpper(method)+" "+path)
			}
		}
	}
	s, _ := New(nil)
	inCode := slices.Clone(s.routes)
	slices.Sort(inSpec)
	slices.Sort(inCode)
	if len(inSpec) == 0 || !slices.Equal(inSpec, inCode) {
		t.Errorf("routes differ\n in api/openapi.yaml: %q\n in code:             %q", inSpec, inCode)
	}
}

var testNetwork = network.Config{
	Subnet: netip.MustParsePrefix("10.77.0.0/24"), Bridge: "vmbr1", Gateway: netip.MustParseAddr("10.77.0.1"),
	Internal: netip.MustParseAddr("10.77.0.2"), DNS: netip.MustParseAddr("10.77.0.1"),
}

const enrolKey = "a-template-build-enrolment-key-of-enough-length"

// startingIgloo builds one igloo on the mock Proxmox up to starting, from a
// template registered with enrolKey, and returns the service and its MAC.
func startingIgloo(t *testing.T) (*igloos.Service, string, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	svc := igloos.New(pool, proxmox.NewFake(9000), audit.New(pool, keys), keys, 20000, 20099)
	if err := igloos.RegisterTemplate(ctx, pool, igloos.Template{ID: "base", Version: "1", Name: "Base", Flavour: "base", VMID: 9000, BuildID: "b1"}, enrolKey); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	var id string
	err = pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, template_id, template_version, settings_json)
		VALUES ($1, 'enrol-me', 'base', '1', '{"igloos.cores":1,"igloos.memory_mb":1024,"igloos.disk_gb":8}') RETURNING id::text`, owner).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := igloos.NewProvisioner(svc, testNetwork, "", "").Next(ctx); err != nil {
		t.Fatal(err)
	}
	var mac string
	if err := pool.QueryRow(ctx, "SELECT mac::text FROM igloos WHERE id = $1", id).Scan(&mac); err != nil {
		t.Fatal(err)
	}
	return svc, mac, pool
}

func enrol(h http.Handler, from, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/internal/enrol", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = from + ":40000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAnIglooEnrolsOverTheInternalListener(t *testing.T) {
	svc, mac, _ := startingIgloo(t)
	_, h := New(svc)
	// The agent's own request type, so the two sides cannot drift apart.
	raw, _ := json.Marshal(agentapi.EnrolRequest{MAC: mac, EnrolKey: enrolKey, TemplateBuildID: "b1", CertSHA256: strings.Repeat("ab", 32)})
	body := string(raw)

	if rec := enrol(h, "10.77.0.4", body); rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "address") {
		t.Errorf("from another address: %d %s", rec.Code, rec.Body)
	}
	rec := enrol(h, "10.77.0.3", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var out agentapi.Credentials
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Token) != 43 || len(out.Control) != 43 || out.Token == out.Control {
		t.Errorf("credentials %+v, %v", out, err)
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Error("no request id: the standard chain is missing")
	}
	if rec := enrol(h, "10.77.0.3", `{"mac":`); rec.Code != http.StatusBadRequest {
		t.Errorf("a broken body gave %d", rec.Code)
	}
}

// Spec §15.3: an agent learns here which addresses to take calls from, and
// needs no token for it.
func TestAnAgentLearnsWhichAddressesIgluCallsFrom(t *testing.T) {
	svc := &igloos.Service{Internal: netip.MustParseAddr("10.77.0.2"), Servers: []netip.Addr{netip.MustParseAddr("10.77.0.4"), netip.MustParseAddr("10.77.0.5")}}
	_, h := New(svc)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/internal/servers", nil))
	if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != `{"addresses":["10.77.0.2","10.77.0.4","10.77.0.5"]}` {
		t.Fatalf("answer = %d %s", rec.Code, got)
	}
}

func TestEachIglooAddressIsRateLimited(t *testing.T) {
	_, h := New(nil)
	var last int
	for range RatePerMinute + 1 {
		last = enrol(h, "10.77.0.5", `{}`).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("call %d gave %d", RatePerMinute+1, last)
	}
	if code := enrol(h, "10.77.0.6", `{}`).Code; code == http.StatusTooManyRequests {
		t.Error("another igloo was limited too")
	}
}

type adoRepos struct{}

func (adoRepos) Repo(_ context.Context, _, provider, fullName string) (source.Repo, error) {
	if provider != source.AzureDevOps || fullName != "firm/proj/models" {
		return source.Repo{}, source.ErrNoRepo
	}
	return source.Repo{Provider: provider, FullName: fullName}, nil
}

func (adoRepos) Pull(context.Context, string, string, string, int) (source.Repo, source.PullRequest, error) {
	return source.Repo{}, source.PullRequest{}, source.ErrNoPull
}

func (adoRepos) Authorization(context.Context, string, string) (string, error) { return "", nil }

func (adoRepos) GitToken(context.Context, string, source.Repo, bool) (source.GitToken, error) {
	return source.GitToken{Username: "iglu", Password: "entra-token"}, nil
}

func gitCredential(h http.Handler, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/internal/git-credential", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.RemoteAddr = "10.77.0.3:40000"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAnIglooGetsAGitCredentialOverTheInternalListener(t *testing.T) {
	svc, mac, pool := startingIgloo(t)
	svc.Repos = adoRepos{}
	_, h := New(svc)
	raw, _ := json.Marshal(agentapi.EnrolRequest{MAC: mac, EnrolKey: enrolKey, TemplateBuildID: "b1", CertSHA256: strings.Repeat("ab", 32)})
	var creds agentapi.Credentials
	if rec := enrol(h, "10.77.0.3", string(raw)); json.Unmarshal(rec.Body.Bytes(), &creds) != nil {
		t.Fatalf("enrol: %d %s", rec.Code, rec.Body)
	}
	body := `{"protocol":"https","host":"dev.azure.com","path":"firm/proj/_git/models"}`

	if rec := gitCredential(h, "", body); rec.Code != http.StatusBadRequest {
		t.Errorf("no token: %d %s", rec.Code, rec.Body)
	}
	if rec := gitCredential(h, "not-the-token", body); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d %s", rec.Code, rec.Body)
	}
	// Enrolled but still configuring.
	if rec := gitCredential(h, creds.Token, body); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not_running") {
		t.Errorf("configuring: %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(context.Background(), "UPDATE igloos SET status = 'running'"); err != nil {
		t.Fatal(err)
	}
	rec := gitCredential(h, creds.Token, body)
	var got GitCredentialAnswer
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("running: %d %s", rec.Code, rec.Body)
	}
	if got.Username != "iglu" || got.Password != "entra-token" || time.Until(got.ExpiresAt) > igloos.GitCredentialFor {
		t.Errorf("answer %+v", got)
	}
}

func TestAnEnrolledAgentDownloadsPublishedRuntimesAndItsSuccessor(t *testing.T) {
	svc, mac, _ := startingIgloo(t)
	s, h := New(svc)
	raw, _ := json.Marshal(agentapi.EnrolRequest{MAC: mac, EnrolKey: enrolKey, TemplateBuildID: "b1", CertSHA256: strings.Repeat("ab", 32)})
	var creds agentapi.Credentials
	if err := json.Unmarshal(enrol(h, "10.77.0.3", string(raw)).Body.Bytes(), &creds); err != nil {
		t.Fatal(err)
	}
	published := strings.Repeat("1", 64)
	file := t.TempDir() + "/" + published
	if err := os.WriteFile(file, []byte("python build"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Artifact = func(_ context.Context, sha string) (string, error) {
		if sha == published {
			return file, nil
		}
		return "", nil
	}
	s.Release = s.Artifact
	path := "/internal/runtimes/"
	get := func(from, token, sha string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path+sha, nil)
		req.RemoteAddr = from + ":40000"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, path = range []string{"/internal/runtimes/", "/internal/releases/"} { // the agent it is to become (spec §15.4) is served the same way
		if rec := get("10.77.0.3", creds.Token, published); rec.Code != http.StatusOK || rec.Body.String() != "python build" ||
			rec.Header().Get("Content-Type") != "application/octet-stream" {
			t.Errorf("%s: %d %q", path, rec.Code, rec.Body)
		}
		for _, c := range []struct {
			what, from, token, sha string
			want                   int
		}{
			{"no token", "10.77.0.3", "", published, http.StatusForbidden},
			{"the control token", "10.77.0.3", creds.Control, published, http.StatusForbidden},
			{"another address", "10.77.0.4", creds.Token, published, http.StatusForbidden},
			{"not published", "10.77.0.3", creds.Token, strings.Repeat("2", 64), http.StatusNotFound},
			{"not a checksum", "10.77.0.3", creds.Token, "..%2fetc", http.StatusNotFound},
		} {
			if rec := get(c.from, c.token, c.sha); rec.Code != c.want {
				t.Errorf("%s, %s: %d %s, want %d", path, c.what, rec.Code, rec.Body, c.want)
			}
		}
	}
}

// owed owes a built-in starter while on is set.
type owed struct{ on bool }

func (o *owed) OwedStarter(context.Context, string) (projects.Owed, bool, error) {
	return projects.Owed{ProjectID: "p1", Source: "builtin", Ref: "blank", TemplateID: "blank"}, o.on, nil
}
func (o *owed) StarterArchive(_ context.Context, ow projects.Owed) ([]byte, error) {
	return projects.BuiltinArchive(ow.Ref)
}
func (o *owed) SetCommitStep(context.Context, string, string, string) error { return nil }

func TestAnAgentDownloadsTheStarterItsProjectOwes(t *testing.T) {
	svc, mac, _ := startingIgloo(t)
	o := &owed{on: true}
	svc.Starters = o
	_, h := New(svc)
	raw, _ := json.Marshal(agentapi.EnrolRequest{MAC: mac, EnrolKey: enrolKey, TemplateBuildID: "b1", CertSHA256: strings.Repeat("ab", 32)})
	var creds agentapi.Credentials
	if err := json.Unmarshal(enrol(h, "10.77.0.3", string(raw)).Body.Bytes(), &creds); err != nil {
		t.Fatal(err)
	}
	get := func(from, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/internal/starter", nil)
		req.RemoteAddr = from + ":40000"
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := get("10.77.0.3", creds.Token); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/gzip" || rec.Body.Len() < 100 {
		t.Errorf("download: %d %q", rec.Code, rec.Header())
	}
	if rec := get("10.77.0.4", creds.Token); rec.Code != http.StatusForbidden {
		t.Errorf("another address: %d", rec.Code)
	}
	if rec := get("10.77.0.3", creds.Control); rec.Code != http.StatusForbidden {
		t.Errorf("the control token: %d", rec.Code)
	}
	o.on = false
	if rec := get("10.77.0.3", creds.Token); rec.Code != http.StatusNotFound {
		t.Errorf("nothing owed: %d", rec.Code)
	}
}

// Spec §29.3: in-workspace progress is reported by the agent, as the owner's
// action, so the learning centre shows it too.
func TestAnAgentReportsInWorkspaceTutorialSteps(t *testing.T) {
	svc, mac, pool := startingIgloo(t)
	_, h := New(svc)
	raw, _ := json.Marshal(agentapi.EnrolRequest{MAC: mac, EnrolKey: enrolKey, TemplateBuildID: "b1", CertSHA256: strings.Repeat("ab", 32)})
	var creds agentapi.Credentials
	if err := json.Unmarshal(enrol(h, "10.77.0.3", string(raw)).Body.Bytes(), &creds); err != nil {
		t.Fatal(err)
	}
	report := func(from, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/internal/tutorial-events", strings.NewReader(body))
		req.RemoteAddr = from + ":40000"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := report("10.77.0.3", creds.Token, `{"walkthrough":"vscode-start","step":"git"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("report: %d %s", rec.Code, rec.Body)
	}
	if rec := report("10.77.0.3", creds.Token, `{"walkthrough":"vscode-start","step":"rm-rf"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown step: %d", rec.Code)
	}
	if rec := report("10.77.0.4", creds.Token, `{"walkthrough":"vscode-start","step":"git"}`); rec.Code != http.StatusForbidden {
		t.Errorf("another address: %d", rec.Code)
	}
	var owner string
	if err := pool.QueryRow(context.Background(), `SELECT actor_user_id::text FROM audit_events WHERE action = 'tutorial.workspace_step' AND target_id = 'vscode-start/git'`).Scan(&owner); err != nil || owner == "" {
		t.Errorf("audited as the owner: %q (%v)", owner, err)
	}
}

func TestAnAgentReportsOnTheRunsOfItsJobs(t *testing.T) {
	svc, mac, pool := startingIgloo(t)
	s, h := New(svc)
	raw, _ := json.Marshal(agentapi.EnrolRequest{MAC: mac, EnrolKey: enrolKey, TemplateBuildID: "b1", CertSHA256: strings.Repeat("ab", 32)})
	var creds agentapi.Credentials
	if err := json.Unmarshal(enrol(h, "10.77.0.3", string(raw)).Body.Bytes(), &creds); err != nil {
		t.Fatal(err)
	}
	var igloo string
	if err := pool.QueryRow(context.Background(), `SELECT id::text FROM igloos`).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	const run = "0b7d8f0a-3f0e-4c1b-9a55-6f1f2c3d4e5f"
	var got []agentapi.JobEvent
	var answer error
	s.Job = func(_ context.Context, from string, e agentapi.JobEvent) error {
		if from != igloo {
			t.Errorf("reported for %s, want %s", from, igloo)
		}
		got = append(got, e)
		return answer
	}
	report := func(from, token, body string) int {
		req := httptest.NewRequest(http.MethodPost, "/internal/job-events", strings.NewReader(body))
		req.RemoteAddr = from + ":40000"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	// The agent's own type, so the two sides cannot drift apart.
	ended, _ := json.Marshal(agentapi.JobEvent{Run: run, Event: agentapi.JobEnded, Result: "failed", ExitCode: new(7), Reason: "Out of memory",
		Outputs: []agentapi.JobFile{{Path: "out/a.csv", Bytes: 12}}})
	if code := report("10.77.0.3", creds.Token, string(ended)); code != http.StatusNoContent || len(got) != 1 || got[0].Run != run || *got[0].ExitCode != 7 ||
		got[0].Result != "failed" || got[0].Outputs[0].Path != "out/a.csv" {
		t.Fatalf("an end = %d, %+v", code, got)
	}
	begun := `{"run_id":"` + run + `","event":"started"}`
	for _, c := range []struct {
		what, from, token, body string
		want                    int
	}{
		{"another address", "10.77.0.4", creds.Token, begun, http.StatusForbidden},
		{"the control token", "10.77.0.3", creds.Control, begun, http.StatusForbidden},
		{"no such event", "10.77.0.3", creds.Token, `{"run_id":"` + run + `","event":"paused"}`, http.StatusBadRequest},
		{"an end without a result", "10.77.0.3", creds.Token, `{"run_id":"` + run + `","event":"ended"}`, http.StatusBadRequest},
		{"a file outside the work folder", "10.77.0.3", creds.Token, strings.Replace(string(ended), "out/a.csv", "../.ssh/id", 1), http.StatusBadRequest},
		{"a file with a line break", "10.77.0.3", creds.Token, strings.Replace(string(ended), "out/a.csv", `a\nb`, 1), http.StatusBadRequest},
		{"an exit code no program has", "10.77.0.3", creds.Token, strings.Replace(string(ended), ":7", ":256", 1), http.StatusBadRequest},
		{"a long reason", "10.77.0.3", creds.Token, strings.Replace(string(ended), "Out of memory", strings.Repeat("x", 501), 1), http.StatusBadRequest},
	} {
		if code := report(c.from, c.token, c.body); code != c.want {
			t.Errorf("%s = %d, want %d", c.what, code, c.want)
		}
	}
	if len(got) != 1 {
		t.Errorf("a refused report was taken: %+v", got[1:])
	}
	for err, want := range map[error]int{jobs.ErrNotFound: http.StatusNotFound, jobs.ErrOver: http.StatusGone} {
		if answer = err; report("10.77.0.3", creds.Token, begun) != want {
			t.Errorf("%v is not answered %d", err, want)
		}
	}
}

func TestAnAgentReportsTheCommandsTypedInItsIgloo(t *testing.T) {
	svc, mac, pool := startingIgloo(t)
	s, h := New(svc)
	raw, _ := json.Marshal(agentapi.EnrolRequest{MAC: mac, EnrolKey: enrolKey, TemplateBuildID: "b1", CertSHA256: strings.Repeat("ab", 32)})
	var creds agentapi.Credentials
	if err := json.Unmarshal(enrol(h, "10.77.0.3", string(raw)).Body.Bytes(), &creds); err != nil {
		t.Fatal(err)
	}
	var igloo string
	if err := pool.QueryRow(t.Context(), `SELECT id::text FROM igloos`).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	report := func(from, token, body string) int {
		req := httptest.NewRequest(http.MethodPost, "/internal/command-events", strings.NewReader(body))
		req.RemoteAddr = from + ":40000"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	// The agent's own type, so the two sides cannot drift apart.
	want := agentapi.CommandEvents{Lost: 2, Events: []agentapi.CommandEvent{{ID: "0b7d8f0a-3f0e-4c1b-9a55-6f1f2c3d4e5f", At: time.Unix(1700000000, 0).UTC(),
		TTY: "/dev/pts/0", Dir: "/home/dev/work", ExitCode: 2, Command: "make test"}}}
	body, _ := json.Marshal(want)
	if code := report("10.77.0.3", creds.Token, string(body)); code != http.StatusForbidden {
		t.Errorf("with nowhere to keep them = %d, want 403", code)
	}
	var got agentapi.CommandEvents
	var answer error
	s.Commands = func(_ context.Context, from string, b agentapi.CommandEvents) error {
		if from != igloo {
			t.Errorf("reported for %s, want %s", from, igloo)
		}
		got = b
		return answer
	}
	if code := report("10.77.0.3", creds.Token, string(body)); code != http.StatusNoContent || !reflect.DeepEqual(got, want) {
		t.Fatalf("a report = %d, %+v", code, got)
	}
	got = agentapi.CommandEvents{}
	for what, code := range map[string]int{"another address": report("10.77.0.4", creds.Token, string(body)), "the control token": report("10.77.0.3", creds.Control, string(body))} {
		if code != http.StatusForbidden || got.Events != nil {
			t.Errorf("%s = %d, want 403", what, code)
		}
	}
	for err, code := range map[error]int{commandaudit.Invalid("No."): http.StatusBadRequest, commandaudit.ErrOff: http.StatusConflict, commandaudit.ErrTooMany: http.StatusTooManyRequests} {
		if answer = err; report("10.77.0.3", creds.Token, string(body)) != code {
			t.Errorf("%v is not answered %d", err, code)
		}
	}
}
