package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/store"
)

func (f *fixture) told(t *testing.T) *[]Notice {
	t.Helper()
	var notes []Notice
	f.svc.Notify = func(_ context.Context, _ []string, n Notice) { notes = append(notes, n) }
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
	if err := f.svc.EndIgloo(ctx, f.igloo); err != nil {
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
	if err := f.svc.EndIgloo(ctx, f.igloo); err != nil {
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
