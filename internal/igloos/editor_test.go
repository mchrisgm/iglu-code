package igloos

import (
	"context"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/learning"
)

func TestEditorsAreToldAboutTheIglooAndKeepWorkingCountsAsUse(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.BaseURL = "https://iglu.example"
	e := ents{"igloos.idle_stop_minutes": "60", "features.file_download": `"approval"`}
	maps.Copy(e, generous)
	id, d, r := f.running(t, e)
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"igloos.idle_stop_minutes":60}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.editor) != 1 {
		t.Fatalf("sent %d times", len(d.editor))
	}
	got := d.editor[0]
	page := "https://iglu.example/igloos/" + id.String()
	if got.IglooID != id.String() || got.Name == "" || got.Status != "running" || got.TemplateVersion == "" || len(got.Apps) != 1 || got.Cores == 0 ||
		got.IdleStopAt == nil || got.Links.Finish != page+"?action=finish&source=editor" || got.Links.Igloo != page+"?source=editor" ||
		got.Sources == nil || got.Ports == nil {
		t.Fatalf("editor info %+v", got)
	}
	if got.Links.Help != "https://iglu.example/?help=1&source=editor" {
		t.Errorf("help link %s", got.Links.Help)
	}
	if want := "https://iglu.example/igloos/" + got.IglooID + "?action=report-problem&source=editor"; got.Links.Report != want {
		t.Errorf("report link %s, want %s", got.Links.Report, want)
	}
	for _, link := range []string{got.Links.Settings, got.Links.SavePoints} {
		if !strings.HasPrefix(link, page+"?action=") || !strings.HasSuffix(link, "&source=editor") {
			t.Errorf("link %s", link)
		}
	}

	if got.Links.Downloads != "" {
		t.Errorf("downloads link %q though files may not leave", got.Links.Downloads)
	}

	// Unchanged: not sent again.
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.editor) != 1 {
		t.Errorf("sent again unchanged: %d", len(d.editor))
	}

	// Keep working in the editor moves the last use, and so the idle stop.
	kept := f.Now().Add(5 * time.Minute).Truncate(time.Second)
	d.keptWorking = &kept
	f.Now = func() time.Time { return kept.Add(time.Minute) }
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	var last time.Time
	if err := f.pool.QueryRow(ctx, `SELECT last_active_at FROM igloos WHERE id = $1`, id).Scan(&last); err != nil || !last.Equal(kept) {
		t.Errorf("last active %v, want %v (%v)", last, kept, err)
	}
	if len(d.editor) != 2 || !d.editor[1].IdleStopAt.After(*got.IdleStopAt) {
		t.Errorf("after keep working %d sends", len(d.editor))
	}

	// A hosted site shows in the editor's Hosting panel; shared and kept awake, the idle stop goes.
	if _, err := f.pool.Exec(ctx, `INSERT INTO sites (igloo_id, owner_id, name, type, port, exposure, keep_awake)
		SELECT id, owner_id, 'myriskapp', 'live_port', 8501, 'iglu_users', true FROM igloos WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	shown := d.editor[len(d.editor)-1]
	if len(shown.Sites) != 1 || shown.Sites[0].URL != "https://iglu.example/sites/open?name=myriskapp" || shown.IdleStopAt != nil {
		t.Errorf("with a site: %+v, idle stop %v", shown.Sites, shown.IdleStopAt)
	}

	// Jobs show with how they last went, and a link that asks to run one now.
	job, run := f.jobRunning(t, id.String())
	next := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	f.exec(t, `UPDATE job_runs SET status = 'timed_out', exit_code = 1, ended_at = now() WHERE id = $1`, run)
	f.exec(t, `UPDATE jobs SET type = 'scheduled', schedule_cron = '0 2 * * *', next_run_at = $2 WHERE id = $1`, job, next)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := d.editor[len(d.editor)-1].Jobs; len(got) != 1 || got[0].Name != "train" || got[0].LastResult != "timed out (exit code 1)" ||
		got[0].NextRun == nil || !got[0].NextRun.Equal(next) || got[0].RunURL != page+"?action=run-job&job="+job+"&source=editor" {
		t.Errorf("jobs %+v", got)
	}

	// Where files leave through approval, the editors link the Downloads panel.
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"features.file_download":"approval"}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if link := d.editor[len(d.editor)-1].Links.Downloads; link != page+"?tab=downloads&source=editor" {
		t.Errorf("downloads link %q", link)
	}

	// The editors say so for as long as commands are recorded (spec §12.13).
	if got.CommandsRecorded {
		t.Error("the editors say commands are recorded, and they are not")
	}
	e["audit.command_audit"] = `"commands"`
	f.Entitlements = e
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if !d.editor[len(d.editor)-1].CommandsRecorded {
		t.Error("the editors do not say that commands are recorded")
	}
}

func TestEditorsListTheAttachedSourcesWithSnippetsAndNoCredential(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	f.BaseURL = "https://iglu.example"
	id, d, r := f.running(t, generous)
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	src, err := catalog.Create(ctx, "trades-uat", datasources.Draft{Name: "Trades", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Host: "10.20.1.5", Port: 5432, Database: "trades", SSLMode: "require"},
		AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, id.String(), src, datasources.Use{Mode: "read", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	// Listed for anyone to ask for; one that is not listed stays unnamed.
	for slug, listed := range map[string]bool{"risk-uat": true, "quiet-uat": false} {
		if _, err := catalog.Create(ctx, slug, datasources.Draft{Name: slug, Type: "postgres", Environment: "uat", Classification: "internal",
			Owners: []string{f.owner}, Config: datasources.Config{Host: "10.20.1.6", Database: "x", SSLMode: "require"},
			AuthModes: []string{"user_password"}, Discoverable: &listed, Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	on := false
	r.Data = &datasources.Delivery{Allowed: allowed,
		Checker: &datasources.Checker{Catalog: catalog, Access: access, Fields: dataRules{&on}, Decode: func(string, any) error { return nil }}}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	info := d.editor[len(d.editor)-1]
	page := f.BaseURL + "/igloos/" + id.String()
	ask := agentapi.EditorDiscoverable{Name: "risk-uat", Kind: "postgres", Environment: "uat", URL: page + "?action=request-access&data=risk-uat&source=editor"}
	if len(info.Discoverable) != 1 || info.Discoverable[0] != ask {
		t.Errorf("discoverable %+v", info.Discoverable)
	}
	if info.Links.HostPort != page+"?action=host-port&source=editor" || info.Links.RenameSite != page+"?action=rename-site&source=editor" {
		t.Errorf("links %+v", info.Links)
	}
	got := info.Sources
	if len(got) != 1 {
		t.Fatalf("sources %+v", got)
	}
	s := got[0]
	if s.Slug != "trades-uat" || s.Name != "Trades" || s.Kind != "postgres" || s.Environment != "uat" || s.Mode != "read" || s.Status != "attached" ||
		!slices.Contains(s.EnvVars, "IGLU_DATA_TRADES_UAT_HOST") || !slices.Contains(s.EnvVars, "IGLU_DATA_TRADES_UAT_DSN") {
		t.Errorf("source %+v", s)
	}
	if !strings.Contains(s.Snippets["python"], `iglu_data.read("trades-uat"`) || !strings.Contains(s.Snippets["r"], "DBI::dbConnect") ||
		s.Snippets["sql"] != "iglu-data env trades-uat -- psql service=trades-uat" {
		t.Errorf("snippets %+v", s.Snippets)
	}
}

func TestEditorsListTheOwnersRequiredTutorials(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20200, 20299)
	f.BaseURL = "https://iglu.example"
	e := ents{"learning.required_tutorials": `[{"id":"handling-firm-data","due_days":14},{"id":"gone","due_days":1}]`}
	maps.Copy(e, generous)
	_, d, r := f.running(t, e)
	r.Learning = learning.NewProgress(f.pool)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	want := agentapi.EditorTutorial{ID: "handling-firm-data", Title: "Handling firm data in Iglu", Required: true, URL: "https://iglu.example/learn/handling-firm-data?source=editor"}
	if got := d.editor[len(d.editor)-1].Tutorials; len(got) != 1 || got[0] != want {
		t.Fatalf("tutorials %+v", got)
	}
	// Passing it in Iglu shows it done.
	if _, err := f.pool.Exec(ctx, `INSERT INTO tutorial_progress (user_id, tutorial_id, version, status, passed_version, passed_at, completed_at)
		VALUES ($1, 'handling-firm-data', 1, 'completed', 1, now(), now())`, f.owner); err != nil {
		t.Fatal(err)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := d.editor[len(d.editor)-1].Tutorials; !got[0].Done {
		t.Errorf("after passing %+v", got)
	}
}
