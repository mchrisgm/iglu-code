package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// values is a settings store for tests: JSON by key.
type values map[string]string

func (v values) Decode(key string, into any) error {
	raw, ok := v[key]
	if !ok {
		return errors.New("no setting " + key)
	}
	return json.Unmarshal([]byte(raw), into)
}

type fixture struct {
	pool   *pgxpool.Pool
	svc    *Service
	owner  string
	other  string
	igloo  pgtype.UUID
	ents   map[string]map[string]json.RawMessage
	groups map[string][]GroupRef
	now    time.Time
}

func newFixture(t *testing.T) *fixture {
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
	f := &fixture{pool: pool, ents: map[string]map[string]json.RawMessage{}, groups: map[string][]GroupRef{}, now: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}
	f.owner = f.row(t, `INSERT INTO users (display_name) VALUES ('Alice') RETURNING id::text`)
	f.other = f.row(t, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, settings_json) VALUES ($1, 'risk', 'running',
		'{"hosting.max_exposure": "iglu_users", "hosting.audience": "any_user", "hosting.keep_awake": "while_shared"}') RETURNING id::text`, f.owner).Scan(&id); err != nil {
		t.Fatal(err)
	}
	_ = f.igloo.Scan(id)
	entitled := map[string]json.RawMessage{
		"hosting.enabled": json.RawMessage(`true`), "hosting.site_types": json.RawMessage(`["live_port","static_live","static_snapshot"]`),
		"hosting.max_exposure": json.RawMessage(`"firm"`), "hosting.audience": json.RawMessage(`"same_group"`), "hosting.ports": json.RawMessage(`["1024-65535"]`),
		"hosting.max_sites": json.RawMessage(`3`), "hosting.max_days": json.RawMessage(`{"iglu_users": 30}`), "hosting.keep_awake": json.RawMessage(`"always_on"`),
		"hosting.managed_processes": json.RawMessage(`true`),
	}
	f.ents[f.owner], f.ents[f.other] = entitled, entitled
	f.svc = New(pool, values{"hosting.web_zone": `"apps.firm.internal"`, "hosting.reserved_names": `["risk"]`, "hosting.name_cooldown_days": `7`,
		"hosting.default_exposure": `"private"`, "hosting.static_csp_sources": `["cdn.firm.internal"]`, "hosting.health_check_interval": `"30s"`})
	f.svc.Now = func() time.Time { return f.now }
	f.svc.Entitlements = func(_ context.Context, user string) (map[string]json.RawMessage, error) { return f.ents[user], nil }
	f.svc.Groups = func(_ context.Context, user string) ([]GroupRef, error) { return f.groups[user], nil }
	return f
}

func (f *fixture) row(t *testing.T, sql string, args ...any) (id string) {
	t.Helper()
	if err := f.pool.QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func code(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

var alice = audit.Actor{UserID: "alice"}

func TestCreateFollowsTheIgloosRules(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	for _, c := range []struct {
		name string
		d    Draft
		want string
	}{
		{"too short", Draft{Name: "ab", Type: "live_port", Port: 8501}, "name"},
		{"upper case", Draft{Name: "MyApp", Type: "live_port", Port: 8501}, "name"},
		{"built-in reserved", Draft{Name: "admin", Type: "live_port", Port: 8501}, "name"},
		{"reserved by setting", Draft{Name: "risk", Type: "live_port", Port: 8501}, "name"},
		{"agent port", Draft{Name: "myapp", Type: "live_port", Port: 8081}, "port"},
		{"relay range", Draft{Name: "myapp", Type: "live_port", Port: 40001}, "port"},
		{"ssh", Draft{Name: "myapp", Type: "live_port", Port: 22}, "port"},
		{"below the policy's ports", Draft{Name: "myapp", Type: "live_port", Port: 80}, "port"},
		{"wider than the igloo", Draft{Name: "myapp", Type: "live_port", Port: 8501, Exposure: "firm"}, "exposure"},
		{"folder outside work", Draft{Name: "myapp", Type: "static_live", Folder: "/etc"}, "folder"},
		{"folder escaping work", Draft{Name: "myapp", Type: "static_live", Folder: "/home/dev/work/../.ssh"}, "folder"},
		{"process as a shell line", Draft{Name: "myapp", Type: "live_port", Port: 8501, Process: &Process{}}, "process"},
		{"a program the agent refuses", Draft{Name: "myapp", Type: "live_port", Port: 8501, Process: &Process{Argv: []string{"-S", "sh"}}}, "process"},
		{"lines in the folder", Draft{Name: "myapp", Type: "live_port", Port: 8501, Process: &Process{Argv: []string{"a"}, Workdir: "/home/dev/work/x\nExecStartPre=+/bin/id"}}, "process"},
		{"folder of the process outside work", Draft{Name: "myapp", Type: "live_port", Port: 8501, Process: &Process{Argv: []string{"a"}, Workdir: "/etc"}}, "process"},
		{"csp source not allowed", Draft{Name: "myapp", Type: "static_live", Folder: "site", CSPSources: []string{"evil.example"}}, "csp"},
		{"end past the share's longest", Draft{Name: "myapp", Type: "live_port", Port: 8501, Exposure: "iglu_users", ExpiresAt: new(f.now.AddDate(0, 0, 31))}, "expiry"},
	} {
		if _, err := f.svc.Create(ctx, alice, f.igloo, c.d); code(err) != c.want {
			t.Errorf("%s: %v, want %s", c.name, err, c.want)
		}
	}
	a, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myriskapp", Type: "live_port", Port: 8501, Exposure: "iglu_users",
		Process: &Process{Argv: []string{"python3", "app.py", "--prefix", ""}}})
	if err != nil {
		t.Fatal(err)
	}
	if a.Address != "https://myriskapp.apps.firm.internal/" || a.RelayPort.Int32 != 40000 || a.State != "starting" {
		t.Errorf("site = %s relay %d %s", a.Address, a.RelayPort.Int32, a.State)
	}
	if want := f.now.AddDate(0, 0, 30); !a.ExpiresAt.Time.Equal(want) {
		t.Errorf("expires %v, want the longest share %v", a.ExpiresAt.Time, want)
	}
	b, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "docs-site", Type: "static_live", Folder: "site/public"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Folder.String != "/home/dev/work/site/public" || b.StaticPort.Int32 != 41000 || b.Exposure != "private" || b.ExpiresAt.Valid {
		t.Errorf("static site = %s %d %s %v", b.Folder.String, b.StaticPort.Int32, b.Exposure, b.ExpiresAt)
	}
	if _, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myriskapp", Type: "live_port", Port: 8502}); code(err) != "name" {
		t.Errorf("a taken name: %v", err)
	}
	if _, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "third", Type: "static_snapshot", Folder: "out"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "fourth", Type: "live_port", Port: 9000}); code(err) != "max_sites" {
		t.Errorf("past max_sites: %v", err)
	}
	f.ents[f.owner] = map[string]json.RawMessage{}
	if _, err := f.svc.Update(ctx, alice, a.ID.String(), Draft{Name: "myriskapp", Port: 8502}); code(err) != "not_entitled" {
		t.Errorf("without hosting: %v", err)
	}
}

func TestRenameRedirectsAndEndingHoldsTheName(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	a, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myriskapp", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	if a, err = f.svc.Update(ctx, alice, a.ID.String(), Draft{Name: "riskboard", Port: 8502}); err != nil {
		t.Fatal(err)
	}
	if a.Port.Int32 != 8502 || a.RelayPort.Int32 != 40000 {
		t.Errorf("moved to %d via %d; the relay port stays", a.Port.Int32, a.RelayPort.Int32)
	}
	n, _ := f.svc.CheckName(ctx, f.other, "", "myriskapp")
	if n.Available {
		t.Error("an old name is free while it redirects")
	}
	n, _ = f.svc.CheckName(ctx, f.owner, a.ID.String(), "myriskapp")
	if !n.Available {
		t.Errorf("renaming back: %s", n.Problem)
	}
	if err := f.svc.Revoke(ctx, alice, a.ID.String(), "done"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Get(ctx, a.ID.String()); !errors.Is(err, ErrNotFound) {
		t.Errorf("a revoked site: %v", err)
	}
	if n, _ = f.svc.CheckName(ctx, f.other, "", "riskboard"); n.Available {
		t.Error("an ended site's name is free during its cooldown")
	}
	f.now = f.now.AddDate(0, 0, 8)
	if n, _ = f.svc.CheckName(ctx, f.other, "", "riskboard"); !n.Available {
		t.Errorf("after the cooldown: %s", n.Problem)
	}
}

func TestARenamedSitesOldNameIsFreeAfterThirtyDays(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	a, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myriskapp", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.svc.Update(ctx, alice, a.ID.String(), Draft{Name: "riskboard", Port: 8501}); err != nil {
		t.Fatal(err)
	}
	redirects := func() int {
		rows, err := store.New(f.pool).Redirects(ctx, at(f.now))
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	f.now = f.now.AddDate(0, 0, 29)
	if n, _ := f.svc.CheckName(ctx, f.other, "", "myriskapp"); n.Available || redirects() != 1 {
		t.Errorf("after 29 days: free %v, %d redirects", n.Available, redirects())
	}
	f.now = f.now.AddDate(0, 0, 2)
	if n, _ := f.svc.CheckName(ctx, f.other, "", "myriskapp"); !n.Available || redirects() != 0 {
		t.Errorf("after 31 days: free %v (%s), %d redirects", n.Available, n.Problem, redirects())
	}
}

// Spec §24.3: firm means every member of the tenant, never a guest, a GitHub
// account or someone suspended.
func TestAFirmSiteIsForMembersOfTheFirmOnly(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"hosting.max_exposure": "firm"}'`); err != nil {
		t.Fatal(err)
	}
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501, Exposure: "firm"})
	if err != nil {
		t.Fatal(err)
	}
	person := func(name, provider, login, status string) string {
		id := f.row(t, `INSERT INTO users (display_name, status, suspended_reason)
			VALUES ($1, $2, CASE WHEN $2 = 'suspended' THEN 'manual' END) RETURNING id::text`, name, status)
		f.row(t, `INSERT INTO identities (user_id, provider, subject, login) VALUES ($1, $2, $3, $3) RETURNING user_id::text`, id, provider, login)
		return id
	}
	for _, c := range []struct {
		who, id string
		want    bool
	}{
		{"a member who has no igloos", person("Vera", "microsoft", "vera@firm.example", "active"), true},
		{"a guest", person("Gus", "microsoft", "gus_other.example#EXT#@firm.onmicrosoft.com", "active"), false},
		{"a GitHub account", person("Hal", "github", "hal", "active"), false},
		{"a suspended member", person("Sue", "microsoft", "sue@firm.example", "suspended"), false},
	} {
		if got, err := f.svc.MayView(ctx, site.Site, c.id); err != nil || got != c.want {
			t.Errorf("%s: %v %v", c.who, got, err)
		}
	}
	// Who works at the firm is what the company sign-in says (spec §35.1).
	if _, err := f.pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', '"oidc"')`); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{person("Ola", "oidc", "ola", "active"): true, person("Mia", "microsoft", "mia@firm.example", "active"): false} {
		if got, err := f.svc.MayView(ctx, site.Site, id); err != nil || got != want {
			t.Errorf("with another company sign-in: %v %v, want %v", got, err, want)
		}
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM settings`); err != nil {
		t.Fatal(err)
	}
	// The igloo's own limit still narrows it.
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"hosting.max_exposure": "private"}'`); err != nil {
		t.Fatal(err)
	}
	if got, err := f.svc.MayView(ctx, site.Site, person("Max", "microsoft", "max@firm.example", "active")); err != nil || got {
		t.Errorf("a member, once the igloo allows private only: %v %v", got, err)
	}
}

func TestAudienceStaysWithinTheEntitlement(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	quant := f.row(t, `INSERT INTO groups (name) VALUES ('Quant') RETURNING id::text`)
	ops := f.row(t, `INSERT INTO groups (name) VALUES ('Ops') RETURNING id::text`)
	f.groups[f.owner] = []GroupRef{{ID: "e", Name: everyone}, {ID: quant, Name: "Quant"}}
	f.groups[f.other] = []GroupRef{{ID: "e", Name: everyone}, {ID: ops, Name: "Ops"}}
	draft := Draft{Name: "myapp", Type: "live_port", Port: 8501, Exposure: "iglu_users", Audience: Audience{Groups: []string{ops}}}
	if _, err := f.svc.Create(ctx, alice, f.igloo, draft); code(err) != "audience" {
		t.Errorf("a group the owner is not in: %v", err)
	}
	draft.Audience = Audience{Users: []string{f.other}}
	if _, err := f.svc.Create(ctx, alice, f.igloo, draft); code(err) != "audience" {
		t.Errorf("someone sharing only Everyone: %v", err)
	}
	draft.Audience = Audience{Groups: []string{quant}}
	if _, err := f.svc.Create(ctx, alice, f.igloo, draft); err != nil {
		t.Errorf("the owner's own group: %v", err)
	}
	f.ents[f.owner]["hosting.audience"] = json.RawMessage(`"any_user"`)
	draft.Name, draft.Audience = "myapp2", Audience{Users: []string{f.other}}
	if _, err := f.svc.Create(ctx, alice, f.igloo, draft); err != nil {
		t.Errorf("any user: %v", err)
	}
}

func TestATeamsReservedName(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	quant := f.row(t, `INSERT INTO groups (name) VALUES ('Quant') RETURNING id::text`)
	if _, err := f.pool.Exec(ctx, `INSERT INTO site_names (name, kind, owner_group) VALUES ('quant-tools', 'reserved', $1)`, quant); err != nil {
		t.Fatal(err)
	}
	if n, _ := f.svc.CheckName(ctx, f.owner, "", "quant-tools"); n.Available {
		t.Error("someone outside the team took its name")
	}
	f.groups[f.owner] = []GroupRef{{ID: quant, Name: "Quant"}}
	if n, _ := f.svc.CheckName(ctx, f.owner, "", "quant-tools"); !n.Available {
		t.Errorf("the team's own: %s", n.Problem)
	}
	// Using the name, leaving it and ending the site keep the reservation.
	reserved := func(after string) {
		t.Helper()
		var kind string
		var group pgtype.UUID
		if err := f.pool.QueryRow(ctx, `SELECT kind, owner_group FROM site_names WHERE name = 'quant-tools'`).Scan(&kind, &group); err != nil ||
			kind != "reserved" || group.String() != quant {
			t.Fatalf("after %s the reservation is %q for %q: %v", after, kind, group.String(), err)
		}
	}
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "quant-tools", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	reserved("creating the site")
	if _, err := f.svc.Update(ctx, alice, site.ID.String(), Draft{Name: "elsewhere", Port: 8501}); err != nil {
		t.Fatal(err)
	}
	reserved("renaming away")
	if _, err := f.svc.Update(ctx, alice, site.ID.String(), Draft{Name: "quant-tools", Port: 8501}); err != nil {
		t.Fatal(err)
	}
	reserved("renaming back")
	if err := f.svc.Revoke(ctx, alice, site.ID.String(), "done"); err != nil {
		t.Fatal(err)
	}
	reserved("ending the site")
}

func TestAViewerAcrossABarrierFromTheOwnerMayNotView(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	f.ents[f.owner]["hosting.audience"] = json.RawMessage(`"any_user"`)
	made, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501, Exposure: "iglu_users", Audience: Audience{Users: []string{f.other}}})
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.New(f.pool).SiteByID(ctx, made.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := f.svc.MayView(ctx, site, f.other); err != nil || !ok {
		t.Fatalf("a named viewer with no barrier: %v, %v", ok, err)
	}
	f.svc.Barred = func(_ context.Context, owner, viewer string, _ ...string) (bool, error) {
		return owner == f.owner && viewer == f.other, nil
	}
	var stopped []string
	f.svc.Blocked = func(_ context.Context, actor, other, purpose string) {
		stopped = append(stopped, purpose)
	}
	if _, err := f.svc.Open(ctx, audit.Actor{UserID: f.other}, []byte("key"), "test", "myapp", "/", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("opening across a barrier: %v", err)
	}
	if ok, err := f.svc.MayView(ctx, site, f.other); err != nil || ok {
		t.Errorf("a viewer across a barrier: %v, %v", ok, err)
	}
	// Nor can the owner name them anew, or find them in the picker. Someone
	// already named stays: the edge refuses them, and the site can still be saved.
	draft := Draft{Name: "second", Type: "live_port", Port: 8502, Exposure: "iglu_users", Audience: Audience{Users: []string{f.other}}}
	if _, err := f.svc.Create(ctx, alice, f.igloo, draft); code(err) != "audience" {
		t.Errorf("naming someone across a barrier: %v", err)
	}
	found, err := f.svc.Candidates(ctx, f.igloo, "", nil)
	if err != nil || slices.ContainsFunc(found, func(c Candidate) bool { return c.ID == f.other }) {
		t.Errorf("the picker offers someone across a barrier: %+v, %v", found, err)
	}
	keep := Draft{Name: "myapp", Port: int(site.Port.Int32), Exposure: "iglu_users", Audience: Audience{Users: []string{f.other}}}
	if _, err := f.svc.Update(ctx, alice, site.ID.String(), keep); err != nil {
		t.Errorf("saving a site that already names them: %v", err)
	}
	if !slices.Equal(stopped, []string{"site_view", "site_share"}) {
		t.Errorf("recorded as blocked: %v", stopped)
	}
}

func TestADataRuleCapsWhoASiteMayBeShownTo(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	wide := Draft{Name: "myapp", Type: "live_port", Port: 8501, Exposure: "iglu_users"}
	capped := ""
	f.svc.DataCap = func(context.Context, store.Igloo) (string, string, error) { return capped, "trades-prod", nil }
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	capped = "private"
	if _, err := f.svc.Update(ctx, alice, site.ID.String(), Draft{Name: "myapp", Port: 8501, Exposure: "iglu_users"}); code(err) != "exposure" {
		t.Errorf("widened past the data rule: %v", err)
	}
	wide.Name = "other"
	if _, err := f.svc.Create(ctx, alice, f.igloo, wide); code(err) != "exposure" {
		t.Errorf("created past the data rule: %v", err)
	}
	_, l, err := f.svc.Get(ctx, site.ID.String())
	if err != nil || l.MaxExposure != "private" || !strings.Contains(l.ExposureWhy, "trades-prod") {
		t.Errorf("limits %q %q (%v)", l.MaxExposure, l.ExposureWhy, err)
	}
}

func TestAnEndedSitesAccessLogIsForgotten(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	ended, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	kept, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "other-app", Type: "live_port", Port: 8502})
	if err != nil {
		t.Fatal(err)
	}
	var viewer pgtype.UUID
	_ = viewer.Scan(f.other)
	for _, site := range []pgtype.UUID{ended.ID, kept.ID} {
		f.svc.Count(site, viewer, Request{At: f.now, Path: "/", Status: 200, Viewer: f.other})
	}
	if err := f.svc.Revoke(ctx, alice, ended.ID.String(), "done"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n := len(f.svc.logs.tail(ended.ID)); n != 0 {
		t.Errorf("an ended site still keeps %d requests", n)
	}
	if n := len(f.svc.logs.tail(kept.ID)); n != 1 {
		t.Errorf("a live site keeps %d requests, want 1", n)
	}
}

// Two servers run the daily summary at once: each request is summed once.
func TestTheAccessSummaryCountsARequestOnce(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	var viewer pgtype.UUID
	_ = viewer.Scan(f.other)
	f.svc.Count(site.ID, viewer, Request{At: f.now, Status: 200})
	if err := f.svc.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	first, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Rollback(ctx) }()
	if rows, err := store.New(first).TakeSiteSummaries(ctx); err != nil || len(rows) != 1 {
		t.Fatalf("the first server: %v %v", rows, err)
	}
	second := make(chan []store.TakeSiteSummariesRow, 1)
	go func() {
		rows, err := store.New(f.pool).TakeSiteSummaries(ctx)
		if err != nil {
			t.Error(err)
		}
		second <- rows
	}()
	// Commit only once the second server is waiting on the first one's rows.
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := f.pool.QueryRow(ctx, `SELECT count(*) > 0 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if rows := <-second; len(rows) != 0 {
		t.Errorf("the second server summed the same requests again: %+v", rows)
	}
}

// Spec §24.4: site names follow the owner's site naming rules.
func TestASiteNameFollowsTheOwnersNamingRule(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	quant := f.row(t, `INSERT INTO groups (name) VALUES ('Quant Research') RETURNING id::text`)
	f.row(t, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2) RETURNING group_id::text`, quant, f.owner)
	rules := naming.NewRules(f.pool)
	for id, r := range map[string]naming.Rule{
		"team":    {AppliesTo: "site", Template: "{group}-{name}"},
		"desk":    {AppliesTo: "site", Template: "desk-{name}", UserEditable: naming.Editable, ReservedWords: []string{"payroll"}},
		"igloos":  {AppliesTo: "igloo", Template: "ig-{name}"},
		"by-user": {AppliesTo: "site", Template: "{name}-{user}"},
	} {
		if _, err := rules.Create(ctx, id, naming.Draft{Name: id, Rule: r}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		rules string
		name  string
		ok    bool
	}{
		{`[]`, "payroll", true},
		{`["igloos", "gone"]`, "payroll", true},
		{`["team"]`, "payroll", false},
		{`["team"]`, "ops-payroll", false},
		{`["team"]`, "quant-research-payroll", true},
		{`["by-user"]`, "payroll", false},
		{`["by-user"]`, "payroll-alice", true},
		{`["desk"]`, "payroll", false},
		{`["desk"]`, "desk-payroll", false}, // a reserved word
		{`["desk"]`, "desk-prices", true},
		{`["team", "desk"]`, "desk-prices", true}, // any of them
		{`["team", "desk"]`, "prices", false},
	} {
		f.ents[f.owner] = maps.Clone(f.ents[f.other])
		f.ents[f.owner]["hosting.naming_rule"] = json.RawMessage(c.rules)
		n, err := f.svc.CheckName(ctx, f.owner, "", c.name)
		if err != nil || n.Available != c.ok {
			t.Errorf("%s under %s: available %v %q %v, want %v", c.name, c.rules, n.Available, n.Problem, err, c.ok)
		}
	}
	f.ents[f.owner]["hosting.naming_rule"] = json.RawMessage(`["team"]`)
	if _, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "payroll", Type: "live_port", Port: 8501}); code(err) != "name" {
		t.Errorf("creating a name against the rule: %v", err)
	}
	// A site named before the rule keeps its name, but cannot take another against it.
	f.ents[f.owner]["hosting.naming_rule"] = json.RawMessage(`[]`)
	old, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "payroll", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	f.ents[f.owner]["hosting.naming_rule"] = json.RawMessage(`["team"]`)
	if _, err := f.svc.Update(ctx, alice, old.ID.String(), Draft{Name: "payroll", Port: 8502}); err != nil {
		t.Errorf("changing a site's port: %v", err)
	}
	if n, _ := f.svc.CheckName(ctx, f.owner, old.ID.String(), "payroll"); !n.Available {
		t.Errorf("its own name: %s", n.Problem)
	}
	if _, err := f.svc.Update(ctx, alice, old.ID.String(), Draft{Name: "salaries", Port: 8502}); code(err) != "name" {
		t.Errorf("renaming against the rule: %v", err)
	}
}

// A team's pooled sites limit counts its members' sites up the chain (spec §5.8).
func TestANewSitePastTheTeamsPooledLimitIsRefused(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	tech := f.row(t, `INSERT INTO groups (name) VALUES ('Technology') RETURNING id::text`)
	desk := f.row(t, `INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`)
	f.row(t, `INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2) RETURNING group_id::text`, desk, tech)
	f.row(t, `INSERT INTO group_quotas (group_id, sites) VALUES ($1, 1) RETURNING group_id::text`, tech)
	f.row(t, `UPDATE igloos SET billing_group_id = $1 RETURNING id::text`, desk)

	first, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "first", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "second", Type: "live_port", Port: 8502}); code(err) != "team_sites" {
		t.Fatalf("past the team's sites: %v", err)
	}
	// An ended site frees its place.
	f.row(t, `UPDATE sites SET ended_at = now() WHERE id = $1 RETURNING id::text`, first.ID.String())
	if _, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "second", Type: "live_port", Port: 8502}); err != nil {
		t.Errorf("after ending one: %v", err)
	}
}

// Spec §24.3: a private site is also open to the project's collaborators when
// its owner ticks that, and to nobody else.
func TestAPrivateSiteMayIncludeProjectCollaborators(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	draft := Draft{Name: "myapp", Type: "live_port", Port: 8501, IncludeCollaborators: true}
	site, err := f.svc.Create(ctx, alice, f.igloo, draft)
	if err != nil || site.IncludeCollaborators {
		t.Fatalf("outside a project there is nobody to include: %v %v", site.IncludeCollaborators, err)
	}
	project := f.row(t, `INSERT INTO projects (name, slug, owner_id) VALUES ('P', 'pp', $1) RETURNING id::text`, f.owner)
	f.row(t, `INSERT INTO project_members (project_id, user_id) VALUES ($1, $2) RETURNING user_id::text`, project, f.other)
	f.row(t, `UPDATE igloos SET project_id = $1 WHERE id = $2 RETURNING id::text`, project, f.igloo)
	may := func() bool {
		t.Helper()
		ok, err := f.svc.MayView(ctx, mustSite(t, f, site.ID.String()), f.other)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if may() {
		t.Error("a collaborator opens a private site that does not include them")
	}
	if _, l, err := f.svc.Of(ctx, f.igloo); err != nil || !l.InProject {
		t.Errorf("limits do not say the igloo is in a project: %v", err)
	}
	if _, err := f.svc.Update(ctx, alice, site.ID.String(), draft); err != nil {
		t.Fatal(err)
	}
	if !may() {
		t.Error("a ticked collaborator cannot open the site")
	}
	f.row(t, `DELETE FROM project_members WHERE user_id = $1 RETURNING user_id::text`, f.other)
	if may() {
		t.Error("someone no longer in the project still opens the site")
	}
}

// Every change of a site reads its owner's rules while it holds the site. On
// connections of their own, some 20 at once would use up the pool: each waits
// for the site or for a connection, and none gets on.
func TestManyChangesOfOneSiteAtOnceAllFinish(t *testing.T) {
	f := newFixture(t)
	db := store.New(store.Route(f.pool))
	f.svc.DataCap = func(ctx context.Context, ig store.Igloo) (string, string, error) {
		_, err := db.DataAttachmentsOf(ctx, ig.ID)
		return "", "", err
	}
	f.groups[f.owner] = []GroupRef{{ID: f.row(t, `INSERT INTO groups (name) VALUES ('Risk') RETURNING id::text`), Name: "Risk"}}
	f.groups[f.other] = f.groups[f.owner]
	d := Draft{Name: "myriskapp", Type: "live_port", Port: 8501, Exposure: "iglu_users", Audience: Audience{Users: []string{f.other}}}
	site, err := f.svc.Create(t.Context(), alice, f.igloo, d)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	errs := make(chan error, 40)
	for i := range cap(errs) {
		go func() {
			change := d
			change.Port += i
			_, err := f.svc.Update(ctx, alice, site.ID.String(), change)
			errs <- err
		}()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}
