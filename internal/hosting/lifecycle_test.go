package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// told collects what the service sends, as the server does: each notice has to
// arrive in the person's notifications.
func (f *fixture) told(t *testing.T) *[]Notice {
	t.Helper()
	var notes []Notice
	notices := notify.New(f.pool)
	f.svc.Notify = func(ctx context.Context, users []string, n Notice) {
		notes = append(notes, n)
		if sent, err := notices.Send(ctx, users, notify.Notice{Kind: n.Kind, Title: n.Title, Body: n.Body, Link: n.Link}); err != nil || sent != len(users) {
			t.Errorf("%q reached %d of %d people: %v", n.Title, sent, len(users), err)
		}
	}
	return &notes
}

func TestTheRulesFollowTheIglooAndThePolicies(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	notes := f.told(t)
	quant := f.row(t, `INSERT INTO groups (name) VALUES ('Quant') RETURNING id::text`)
	f.groups[f.owner] = []GroupRef{{ID: quant, Name: "Quant"}}
	a, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myriskapp", Type: "live_port", Port: 8501, Exposure: "iglu_users",
		Audience: Audience{Groups: []string{quant}}, KeepAwake: true})
	if err != nil {
		t.Fatal(err)
	}
	tend := func() {
		t.Helper()
		if err := f.svc.Tend(ctx); err != nil {
			t.Fatal(err)
		}
	}
	tend()
	if len(*notes) != 0 {
		t.Errorf("a site within the rules was changed: %v", *notes)
	}
	if kept, _ := f.svc.KeptAwake(ctx, f.igloo); !kept {
		t.Error("a shared keep-awake site does not keep its igloo awake")
	}

	// The owner leaves the group the site is shared with.
	f.groups[f.owner] = nil
	tend()
	if s := mustSite(t, f, a.ID.String()); s.Exposure != "private" || len(*notes) != 1 {
		t.Errorf("after leaving the group: %s, told %v", s.Exposure, *notes)
	}
	if kept, _ := f.svc.KeptAwake(ctx, f.igloo); kept {
		t.Error("a private site keeps its igloo awake")
	}

	// Quarantine suspends; release brings it back. An admin's suspension stays.
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'quarantined' WHERE id = $1`, f.igloo); err != nil {
		t.Fatal(err)
	}
	tend()
	if s := mustSite(t, f, a.ID.String()); s.State != "suspended" {
		t.Errorf("in a quarantined igloo: %s", s.State)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'running' WHERE id = $1`, f.igloo); err != nil {
		t.Fatal(err)
	}
	tend()
	if s := mustSite(t, f, a.ID.String()); s.State != "starting" {
		t.Errorf("after release: %s", s.State)
	}
	if err := f.svc.Suspend(ctx, alice, a.ID.String(), "looks off", true); err != nil {
		t.Fatal(err)
	}
	tend()
	if s := mustSite(t, f, a.ID.String()); s.State != "suspended" {
		t.Errorf("the rules lifted an admin's suspension: %s", s.State)
	}

	// Losing hosting suspends.
	b, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "docs-site", Type: "static_live", Folder: "site", ExpiresAt: new(f.now.Add(12 * time.Hour))})
	if err != nil {
		t.Fatal(err)
	}
	ents := f.ents[f.owner]
	f.ents[f.owner] = map[string]json.RawMessage{}
	tend()
	if s := mustSite(t, f, b.ID.String()); s.State != "suspended" {
		t.Errorf("without hosting: %s", s.State)
	}
	f.ents[f.owner] = ents
	tend()

	// A day before the end the owner is warned, once; at the end the site expires.
	*notes = nil
	tend()
	tend()
	if len(*notes) != 1 || (*notes)[0].Kind != NoticeExpiring {
		t.Errorf("not warned just once: %v", *notes)
	}
	if s := mustSite(t, f, b.ID.String()); !s.WarnedAt.Valid || s.State != "starting" {
		t.Errorf("not warned or not back: %v %s", s.WarnedAt, s.State)
	}
	f.now = f.now.Add(13 * time.Hour)
	tend()
	if _, _, err := f.svc.Get(ctx, b.ID.String()); !errors.Is(err, ErrNotFound) {
		t.Errorf("an expired site: %v", err)
	}
	if n, _ := f.svc.CheckName(ctx, f.other, "", "docs-site"); n.Available {
		t.Error("an expired site's name is free at once")
	}

	// Deleting the igloo revokes the rest, with their names on cooldown.
	if err := f.svc.EndIgloo(ctx, f.igloo, "Its igloo was deleted."); err != nil {
		t.Fatal(err)
	}
	if s, err := store.New(f.pool).SiteByID(ctx, a.ID); err != nil || s.State != "revoked" || !s.EndedAt.Valid {
		t.Errorf("after the igloo's deletion: %s", s.State)
	}
	if n, _ := f.svc.CheckName(ctx, f.other, "", "myriskapp"); n.Available {
		t.Error("a deleted igloo's site name is free at once")
	}
}

func TestHealthChecksMarkASiteDownAndAsleep(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	notes := f.told(t)
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET ip = '10.20.0.5' WHERE id = $1`, f.igloo); err != nil {
		t.Fatal(err)
	}
	a, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myriskapp", Type: "live_port", Port: 8501, HealthPath: "/healthz"})
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	healthy := true
	f.svc.Health = func(_ context.Context, s store.Site, _ store.Igloo) error {
		asked = append(asked, s.HealthPath)
		if !healthy {
			return errors.New("refused")
		}
		return nil
	}
	pass := func() string {
		t.Helper()
		f.now = f.now.Add(30 * time.Second)
		if err := f.svc.CheckHealth(ctx); err != nil {
			t.Fatal(err)
		}
		return mustSite(t, f, a.ID.String()).State
	}
	if s := pass(); s != "live" || len(asked) != 1 || asked[0] != "/healthz" {
		t.Errorf("a healthy site: %s, asked %v", s, asked)
	}
	if err := f.svc.CheckHealth(ctx); err != nil || len(asked) != 1 {
		t.Errorf("checked again before the interval: %v %d", err, len(asked))
	}
	healthy = false
	for range downAfter - 1 {
		if s := pass(); s != "live" {
			t.Errorf("down before %d failures: %s", downAfter, s)
		}
	}
	if s := pass(); s != "down" || len(*notes) != 1 {
		t.Errorf("after %d failures: %s, told %v", downAfter, s, *notes)
	}
	healthy = true
	if s := pass(); s != "live" {
		t.Errorf("answering again: %s", s)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, f.igloo); err != nil {
		t.Fatal(err)
	}
	if s := pass(); s != "asleep" {
		t.Errorf("in a stopped igloo: %s", s)
	}
	if _, err := f.svc.Pause(ctx, alice, a.ID.String(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'running' WHERE id = $1`, f.igloo); err != nil {
		t.Fatal(err)
	}
	if s := pass(); s != "paused" {
		t.Errorf("the health check undid a pause: %s", s)
	}
}

// Spec §24.6: a site is down after three checks an interval apart, however
// many servers run the checker.
func TestServersShareOneHealthCheckPerInterval(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET ip = '10.20.0.5'`); err != nil {
		t.Fatal(err)
	}
	probes := 0
	silent := func(context.Context, store.Site, store.Igloo) error { probes++; return errors.New("no answer") }
	servers := make([]*Service, 3)
	for i := range servers {
		servers[i] = New(f.pool, f.svc.Settings)
		servers[i].Now, servers[i].Health = f.svc.Now, silent
	}
	pass := func() {
		t.Helper()
		for _, s := range servers {
			if err := s.CheckHealth(ctx); err != nil {
				t.Fatal(err)
			}
			f.now = f.now.Add(10 * time.Second)
		}
	}
	row := func() store.Site {
		t.Helper()
		got, err := store.New(f.pool).SiteByID(ctx, site.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	pass() // 0 s, 10 s and 20 s
	if got := row(); probes != 1 || got.HealthFailures != 1 || got.State == "down" {
		t.Errorf("within one interval: %d probes, %d failures, %s", probes, got.HealthFailures, got.State)
	}
	pass()
	pass()
	if got := row(); probes != 3 || got.HealthFailures != 3 || got.State != "down" {
		t.Errorf("after three intervals: %d probes, %d failures, %s", probes, got.HealthFailures, got.State)
	}
}

// Spec §24.4, §24.6: names stay held after the igloo's row, and so its
// sites', are gone, the old names of a renamed site included.
func TestADeletedIglooKeepsItsSitesNamesHeld(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	a, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "old-name", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Update(ctx, alice, a.ID.String(), Draft{Name: "new-name", Port: 8501}); err != nil {
		t.Fatal(err)
	}
	b, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "revoked-earlier", Type: "live_port", Port: 8502})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Revoke(ctx, alice, b.ID.String(), "done"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.EndIgloo(ctx, f.igloo, "Its igloo was deleted."); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM igloos WHERE id = $1`, f.igloo); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"new-name", "old-name", "revoked-earlier"} {
		if n, err := f.svc.CheckName(ctx, f.other, "", name); err != nil || n.Available {
			t.Errorf("%s is free at once after its igloo was deleted (%v)", name, err)
		}
	}
}

// Spec §24.6: an emergency stop suspends the sites of every igloo it covers,
// published snapshots included, until its freeze is lifted.
func TestAnEmergencyStopSuspendsSitesUntilItIsLifted(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "ops-docs", Type: "static_snapshot", Folder: "docs"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE sites SET state = 'live', live_version = 1`); err != nil {
		t.Fatal(err)
	}
	stop := f.row(t, `INSERT INTO ops_stops (scope, mode, reason) VALUES ('all', 'network_cut', 'incident') RETURNING id::text`)
	f.row(t, `INSERT INTO ops_stop_items (stop_id, igloo_id) VALUES ($1, $2) RETURNING igloo_id::text`, stop, f.igloo)
	f.row(t, `INSERT INTO ops_freezes (scope, message, starts_at, reason, stop_id) VALUES ('all', 'paused', now(), 'incident', $1) RETURNING id::text`, stop)
	if err := f.svc.Tend(ctx); err != nil {
		t.Fatal(err)
	}
	if s := mustSite(t, f, site.ID.String()); s.State != "suspended" {
		t.Errorf("under an emergency stop: %s", s.State)
	}
	if err := f.svc.Suspend(ctx, alice, site.ID.String(), "", false); code(err) != "held" {
		t.Errorf("an admin lifted it during the stop: %v", err)
	}
	f.row(t, `UPDATE ops_freezes SET lifted_at = now() RETURNING id::text`)
	if err := f.svc.Tend(ctx); err != nil {
		t.Fatal(err)
	}
	if s := mustSite(t, f, site.ID.String()); s.State != "live" {
		t.Errorf("after the stop is lifted: %s", s.State)
	}
}

// A site its owner paused comes back paused, whatever took it down meanwhile.
func TestAPausedSiteStaysPausedAfterASuspension(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	notes := f.told(t)
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "report", Type: "live_port", Port: 8501})
	if err != nil {
		t.Fatal(err)
	}
	id := site.ID.String()
	if _, err := f.svc.Pause(ctx, alice, id, true); err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	igloo := func(status string) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = $2 WHERE id = $1`, f.igloo, status); err != nil {
			t.Fatal(err)
		}
		must(f.svc.Tend(ctx))
	}
	is := func(when, state string) {
		t.Helper()
		if s := mustSite(t, f, id); s.State != state || state == "paused" && s.StateReason != "Paused by its owner." {
			t.Errorf("%s: %s (%s), want %s", when, s.State, s.StateReason, state)
		}
	}
	igloo("quarantined")
	is("in a quarantined igloo", "suspended")
	*notes = nil
	igloo("running")
	is("after the quarantine", "paused")
	if len(*notes) != 1 || strings.Contains((*notes)[0].Title, "online") {
		t.Errorf("told %v", *notes)
	}

	must(f.svc.Suspend(ctx, alice, id, "looks off", true))
	must(f.svc.Suspend(ctx, alice, id, "still looks off", true)) // a new reason
	is("suspended by an admin", "suspended")
	must(f.svc.Suspend(ctx, alice, id, "", false))
	is("after an admin's suspension", "paused")

	if _, err := f.svc.Pause(ctx, alice, id, false); err != nil {
		t.Fatal(err)
	}
	is("resumed by its owner", "starting")
	igloo("quarantined")
	igloo("running")
	is("after a later quarantine", "starting")
}

// Someone who leaves, or a group that is deleted, does not end a site's
// sharing with the others.
func TestAViewerWhoLeavesDoesNotEndASitesSharing(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	notes := f.told(t)
	quant := f.row(t, `INSERT INTO groups (name) VALUES ('Quant') RETURNING id::text`)
	gone := f.row(t, `INSERT INTO groups (name) VALUES ('Gone') RETURNING id::text`)
	carol := f.row(t, `INSERT INTO users (display_name) VALUES ('Carol') RETURNING id::text`)
	both := []GroupRef{{ID: quant, Name: "Quant"}, {ID: gone, Name: "Gone"}}
	f.groups[f.owner], f.groups[f.other], f.groups[carol] = both, both, both
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "dashboard", Type: "live_port", Port: 8501, Exposure: "iglu_users",
		Audience: Audience{Users: []string{f.other, carol}, Groups: []string{quant, gone}}})
	if err != nil {
		t.Fatal(err)
	}
	before := string(mustSite(t, f, site.ID.String()).AudienceJson)

	if _, err := f.pool.Exec(ctx, `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, carol); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `DELETE FROM groups WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	left := both[:1]
	f.groups[f.owner], f.groups[f.other], f.groups[carol] = left, left, nil
	if err := f.svc.Tend(ctx); err != nil {
		t.Fatal(err)
	}
	if s := mustSite(t, f, site.ID.String()); s.Exposure != "iglu_users" || string(s.AudienceJson) != before || len(*notes) != 0 {
		t.Errorf("after Carol and a group left: %s %s, told %v; want %s unchanged", s.Exposure, s.AudienceJson, *notes, before)
	}

	// Bob no longer shares a group with the owner: the policies do not allow him.
	f.groups[f.other] = nil
	if err := f.svc.Tend(ctx); err != nil {
		t.Fatal(err)
	}
	if s := mustSite(t, f, site.ID.String()); s.Exposure != "private" || len(*notes) != 1 || !strings.Contains((*notes)[0].Body, "let you share with") {
		t.Errorf("after Bob left the owner's group: %s, told %v", s.Exposure, *notes)
	}
}

// Spec §24.8: Admin → Hosting can list the sites of igloos that hold
// confidential or restricted data, and shows each site's project.
func TestAdminListsSitesBySensitiveDataWithTheirProject(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	if _, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501}); err != nil {
		t.Fatal(err)
	}
	list := func(filter string) []AdminSite {
		t.Helper()
		got, err := f.svc.All(ctx, filter, Reach{Everywhere: true})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	source := f.row(t, `INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable)
		VALUES ('trades', 'Trades', 'postgres', 'uat', 'internal', '{anonymous}', true) RETURNING id::text`)
	f.row(t, `INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) VALUES ($1, $2, 'read', 'anonymous') RETURNING igloo_id::text`, f.igloo, source)
	if n := len(list("sensitive_data")); n != 0 {
		t.Errorf("internal data counted as sensitive: %d", n)
	}
	project := f.row(t, `INSERT INTO projects (name, slug, owner_id) VALUES ('Risk models', 'rm', $1) RETURNING id::text`, f.owner)
	f.row(t, `UPDATE igloos SET project_id = $1 RETURNING id::text`, project)
	if got := list(""); got[0].ProjectName != "Risk models" || got[0].CreatedAt.Time.IsZero() {
		t.Errorf("project %q, created %v", got[0].ProjectName, got[0].CreatedAt.Time)
	}
	f.row(t, `UPDATE data_sources SET classification = 'restricted' RETURNING id::text`)
	if n := len(list("sensitive_data")); n != 1 {
		t.Errorf("sites with restricted data: %d", n)
	}
}

// An always-on igloo stays up for a private site too, as long as a budget
// pays for it; without one it is kept awake only while a site is shared,
// and once the budget's hard stop holds it sleeps (spec §24.5, §24.6).
func TestAlwaysOnNeedsABudget(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	group := f.row(t, `INSERT INTO groups (name) VALUES ('Risk') RETURNING id::text`)
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET billing_group_id = $2, settings_json = settings_json || '{"hosting.keep_awake": "always_on"}' WHERE id = $1`, f.igloo, group); err != nil {
		t.Fatal(err)
	}
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myriskapp", Type: "live_port", Port: 8501, KeepAwake: true})
	if err != nil {
		t.Fatal(err)
	}
	budgeted, usedUp := false, ""
	f.svc.Budgeted = func(_ context.Context, g pgtype.UUID) (bool, error) { return budgeted && g.String() == group, nil }
	f.svc.Budget = func(_ context.Context, owner, g pgtype.UUID) (string, error) {
		if owner.String() != f.owner || g.String() != group {
			t.Errorf("asked about %s and %s", owner, g)
		}
		return usedUp, nil
	}
	want := func(limit string, kept bool) {
		t.Helper()
		_, l, err := f.svc.Of(ctx, f.igloo)
		if err != nil || l.KeepAwake != limit {
			t.Errorf("limit %s, %v; want %s", l.KeepAwake, err, limit)
		}
		if got, err := f.svc.KeptAwake(ctx, f.igloo); got != kept || err != nil {
			t.Errorf("kept awake %v, %v; want %v", got, err, kept)
		}
	}
	want("while_shared", false)
	budgeted = true
	want("always_on", true)
	usedUp = "Your team's budget for December is used up."
	want("always_on", false)
	if _, err := f.pool.Exec(ctx, `UPDATE sites SET keep_awake = false WHERE id = $1`, site.ID); err != nil {
		t.Fatal(err)
	}
	usedUp = ""
	want("always_on", false)
}

// What an administrator does to a site reaches its owner (spec §24.8),
// except a security investigation.
func TestTheOwnerHearsWhatAnAdminDoes(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	notes := f.told(t)
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myriskapp", Type: "live_port", Port: 8501, Exposure: "iglu_users"})
	if err != nil {
		t.Fatal(err)
	}
	id, bob := site.ID.String(), audit.Actor{UserID: f.other, Display: "Bob"}
	if _, err := f.pool.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
		VALUES ('bob', $1, 'microsoft', '', now(), now(), now() + interval '1 hour')`, f.other); err != nil {
		t.Fatal(err)
	}
	for _, security := range []bool{true, false} {
		if _, err := f.svc.Open(ctx, bob, []byte("bob"), browser, "myriskapp", "/", &Inspect{Reason: "a complaint", Security: security}); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(f.svc.Narrow(ctx, bob, id, "private", nil, "too wide"), f.svc.AdminRevoke(ctx, bob, id, "not for this")); err != nil {
		t.Fatal(err)
	}
	var titles, links []string
	for _, n := range *notes {
		titles, links = append(titles, n.Title), append(links, n.Link)
	}
	if want := []string{"Bob opened myriskapp as an administrator", "myriskapp was narrowed by an admin", "myriskapp was taken offline by an admin"}; !slices.Equal(titles, want) {
		t.Errorf("told %q", titles)
	}
	if !slices.Equal(links, []string{"/sites/" + id, "/sites/" + id, ""}) {
		t.Errorf("links %q", links)
	}
}
