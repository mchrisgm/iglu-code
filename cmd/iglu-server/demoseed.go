package main

// The demo story of spec §30, which IGLU_DEMO=1 adds to mock mode's lean
// seed (mockseed.go). Playwright runs on the lean seed, so what is only there
// to be looked at belongs here.

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/jobs"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/status"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The demo's extra template containers in the mock Proxmox, beside
// mockTemplate.
const (
	demoPythonTemplate  = mockTemplate + 1 // python-data
	demoBlockedTemplate = mockTemplate - 2 // the blocked base version
)

// demo is what the demo story is written through.
type demo struct {
	pool   *pgxpool.Pool
	igloos *igloos.Service
	sites  *hosting.Service
	access *roles.Service
	jobs   *jobs.Service
}

// seedDemo writes the demo story the first time it runs on a database; after
// that every part of it is the user's, so a deleted thing is not made again.
// It returns a function that publishes the snapshot site, archives the old
// backtest and makes the team template once their igloos run, or nil when there
// is nothing to do.
//
// shortcut: the marker is set first and the parts are not one transaction: a
// start that fails half way leaves a partial story, so use a new database.
func seedDemo(ctx context.Context, d demo) (func(context.Context) error, error) {
	first, err := store.New(d.pool).MarkImported(ctx, "demo_story")
	if err != nil || first == 0 {
		return nil, err
	}
	s := &demoStory{demo: d, people: map[string]string{}, groups: map[string]string{}}
	for _, step := range []struct {
		name string
		run  func(context.Context) error
	}{
		{"people", s.signedIn}, {"catalogues", s.catalogues}, {"templates", s.templates}, {"learning", s.learning},
		{"policies", s.policies}, {"roles", s.roles}, {"igloos", s.igloosOf}, {"sites", s.hosted}, {"jobs", s.scheduled},
		{"projects", s.projects}, {"status", s.status}, {"privacy", s.privacy}, {"shares", s.shares},
	} {
		if err := step.run(ctx); err != nil {
			return nil, fmt.Errorf("demo %s: %w", step.name, err)
		}
	}
	return func(ctx context.Context) error {
		return errors.Join(s.publish(ctx), s.archive(ctx), s.teamTemplate(ctx))
	}, nil
}

// demoStory carries what one seeding run made to the steps after.
type demoStory struct {
	demo
	people, groups  map[string]string // code or name to id
	snapshot        struct{ site, igloo, owner string }
	archived, setup string
}

// signedIn records what signing in would for the people the story is about,
// so their groups, policies and roles count before they first sign in.
func (s *demoStory) signedIn(ctx context.Context) error {
	for _, code := range []string{"alice", "bob", "kim", "maya", "carol", "nina", "mila"} {
		id, err := mockPerson(ctx, s.pool, code)
		if err != nil {
			return err
		}
		s.people[code] = id
		if err := s.signIn(ctx, code, code); err != nil {
			return err
		}
	}
	all, err := groups.New(s.pool).List(ctx)
	for _, g := range all {
		s.groups[g.Name] = g.ID
	}
	return err
}

// signIn gives account the provider groups that person as holds, beside what
// it has.
func (s *demoStory) signIn(ctx context.Context, account, as string) error {
	profile, err := mock.IdP(identity.Microsoft).Exchange(ctx, as, "")
	if err != nil {
		return err
	}
	arg := store.AddExternalGroupsParams{Provider: string(identity.Microsoft), Subject: "mock-oid-" + account}
	for _, g := range profile.Groups {
		var held bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM external_groups WHERE provider = $1 AND subject = $2 AND group_id = $3)`,
			arg.Provider, arg.Subject, g.ID).Scan(&held); err != nil {
			return err
		}
		if !held {
			arg.Ids, arg.Names = append(arg.Ids, g.ID), append(arg.Names, g.Name)
		}
	}
	return store.New(s.pool).AddExternalGroups(ctx, arg)
}

// catalogues are the registries and profiles, egress sets and naming rules.
func (s *demoStory) catalogues(ctx context.Context) error {
	registries := packages.NewRegistries(s.pool)
	for _, r := range []struct{ id, name, eco, url string }{
		{"firm-pypi", "Firm PyPI", "pip", "https://packages.firm.example/repository/pypi/simple"},
		{"firm-npm", "Firm npm", "npm", "https://packages.firm.example/repository/npm/"},
		{"apt-mirror", "Debian mirror", "apt", "https://packages.firm.example/repository/debian"},
		{"openvsx-mirror", "Open VSX mirror", "openvsx", "https://packages.firm.example/repository/openvsx"},
	} {
		if _, err := registries.Create(ctx, r.id, packages.RegistryDraft{Name: r.name, Ecosystem: r.eco, URL: r.url, Auth: "none", Enabled: true}); err != nil {
			return err
		}
	}
	profiles := packages.NewProfiles(s.pool)
	if _, err := profiles.Create(ctx, "firm-python", packages.ProfileDraft{Name: "Firm Python",
		Description: "Python packages from the firm's mirror only.", Entries: map[string][]string{"pip": {"firm-pypi"}}}); err != nil {
		return err
	}
	if _, err := profiles.Create(ctx, "firm-web", packages.ProfileDraft{Name: "Firm web",
		Description: "npm, system packages and editor extensions from the firm's mirrors.",
		Entries:     map[string][]string{"npm": {"firm-npm"}, "apt": {"apt-mirror"}, "openvsx": {"openvsx-mirror"}}}); err != nil {
		return err
	}
	sets := egress.NewSets(s.pool)
	review := time.Now().AddDate(0, 6, 0)
	for _, e := range []struct {
		id, name, description string
		domains               []string
	}{
		{"research-references", "Research references", "Papers and public statistics.", []string{"arxiv.org", "*.arxiv.org", "data.ecb.europa.eu"}},
		{"python-docs", "Python documentation", "Language and library documentation.", []string{"docs.python.org", "pandas.pydata.org", "numpy.org"}},
		{"market-vendor", "Market data vendor", "The vendor feed's API.", []string{"api.marketdata.example"}},
	} {
		if _, err := sets.Create(ctx, e.id, egress.SetDraft{Name: e.name, Description: e.description, Domains: e.domains,
			Owner: s.people["carol"], ReviewDue: review}); err != nil {
			return err
		}
	}
	// The default repository rule, {group|kebab}-{project|kebab}, is mockseed's
	// team-repos. No seed group is a Quant group, so no policy offers quant's.
	rules := naming.NewRules(s.pool)
	for _, r := range []struct{ id, name, applies, template, description string }{
		{"quant-repos", "Quant repositories", "repo", "quant-{project|kebab}", "For a quant team's repositories."},
		{"site-names", "Site names", "site", "{name}", "A site is called what its owner calls it."},
	} {
		if _, err := rules.Create(ctx, r.id, naming.Draft{Name: r.name, Description: r.description,
			Rule: naming.Rule{AppliesTo: r.applies, Template: r.template}}); err != nil {
			return err
		}
	}
	return nil
}

// templates adds the python-data template and a blocked base version. Their
// containers are added to the mock Proxmox at every start (main.go).
func (s *demoStory) templates(ctx context.Context) error {
	q := store.New(s.pool)
	if err := q.UpsertTemplate(ctx, store.UpsertTemplateParams{ID: "python-data", Version: "2026.12.1", Name: "Python data",
		Description: "Base with JupyterLab, RStudio Server and the data libraries.", Flavour: "python-data", Status: "current",
		Vmid: demoPythonTemplate, Apps: []string{"jupyterlab", "rstudio", "vscode", "terminal"}}); err != nil {
		return err
	}
	// The mock agent enrols with this, as for base.
	if err := q.SetTemplateEnrolKey(ctx, store.SetTemplateEnrolKeyParams{ID: "python-data", Version: "2026.12.1",
		BuildID: "python-data-2026.12.1-mock", EnrolKeyHash: agentapi.Hash(mockEnrolKey)}); err != nil {
		return err
	}
	if err := setMockPackages(ctx, s.pool, "python-data"); err != nil {
		return err
	}
	if err := q.UpsertTemplate(ctx, store.UpsertTemplateParams{ID: "base", Version: "2026.10.1", Name: "Base",
		Description: "Withdrawn: its OpenSSH allows a known bypass.", Flavour: "base", Status: "deprecated", Vmid: demoBlockedTemplate,
		BuiltAt: pgtype.Timestamptz{Time: time.Now().AddDate(0, -2, 0), Valid: true}}); err != nil {
		return err
	}
	_, err := q.SetTemplateStatus(ctx, store.SetTemplateStatusParams{ID: "base", Version: "2026.10.1", Status: "blocked"})
	return err
}

// demoTutorial is spec §30's custom data-handling tutorial.
const demoTutorial = `
id: data-handling
version: 1
title: Data handling for trading data
summary: What you may do with the live trade store, before you are given it.
audience: [analyst]
duration_min: 5
pass_mark: 80
steps:
  - title: Live trades are restricted
    body: "Trades PROD holds client orders. You read it only with the owner's approval and your own sign-in, and what you take out is logged."
  - title: Check 1
    quiz:
      question: "You need yesterday's trades for a chart. What do you do first?"
      options: ["Ask whether the UAT copy is enough", "Ask a colleague for their password", "Export the table to your laptop"]
      answer: 0
  - title: Check 2
    quiz:
      question: "Who may see a site built on live trades?"
      options: ["Anyone with the link", "Only the people the data's owner agreed to", "The whole firm"]
      answer: 1
`

// learning adds the custom tutorial and puts bob halfway along the analyst
// path. nina has started nothing.
func (s *demoStory) learning(ctx context.Context) error {
	progress := learning.NewProgress(s.pool)
	if _, err := progress.Create(ctx, []byte(demoTutorial)); err != nil {
		return err
	}
	cat, err := progress.Catalogue(ctx)
	if err != nil {
		return err
	}
	var bob pgtype.UUID
	if err := bob.Scan(s.people["bob"]); err != nil {
		return err
	}
	for _, p := range []struct {
		id, status string
		step       int
	}{
		{"handling-firm-data", "completed", 0}, {"first-igloo", "completed", 0}, {"notebook-basics", "completed", 0},
		{"query-demo-data", "in_progress", 1},
	} {
		t := cat[p.id]
		passed := p.status == "completed"
		if passed {
			p.step = len(t.Steps) - 1
		}
		if _, err := progress.Save(ctx, store.SaveTutorialProgressParams{UserID: bob, TutorialID: p.id, Version: int32(t.Version), //nolint:gosec // G115: a small counter
			Status: p.status, Step: int32(p.step), Answers: []byte(`{}`), Passed: passed, //nolint:gosec // G115: at most 50 steps
			Score: pgtype.Int4{Int32: 100, Valid: passed}}); err != nil {
			return err
		}
	}
	return nil
}

// policies gives Analysts python-data, the firm's Python packages, an egress
// set and the data-handling tutorial, which also gates trades PROD.
func (s *demoStory) policies(ctx context.Context) error {
	svc := policies.New(s.pool)
	all, err := svc.List(ctx)
	if err != nil {
		return err
	}
	for _, p := range all {
		if p.Name != "Analyst-Notebook" {
			continue
		}
		var rules []map[string]any
		if err := json.Unmarshal(p.Fields["data.data_access"], &rules); err != nil {
			return err
		}
		for _, r := range rules {
			if r["source"] == "slug:trades-prod" {
				r["conditions"] = map[string]any{"require_tutorials": []string{"data-handling"}}
			}
		}
		for key, v := range map[string]any{
			"data.data_access": rules, "igloos.allowed_templates": []string{"base", "python-data"},
			"network.egress_sets": []string{"research-references"}, "packages.package_profiles": []string{"firm-python"},
			"learning.required_tutorials": []map[string]any{{"id": "data-handling", "due_days": 14}},
		} {
			raw, err := json.Marshal(v)
			if err != nil {
				return err
			}
			p.Fields[key] = raw
		}
		_, err := svc.Change(ctx, p.ID, p.Version, policies.Draft{Name: p.Name, Description: p.Description, Kind: p.Kind, Fields: p.Fields})
		return err
	}
	return errors.New("the seed policy Analyst-Notebook is gone")
}

// roles adds spec §5's two custom roles; maya leads Analysts.
func (s *demoStory) roles(ctx context.Context) error {
	// data_steward reads the data report, which admins do not hold (spec
	// §4.1) and nobody can give what they lack. Carol makes both roles with
	// the auditor's group for the moment.
	if err := s.signIn(ctx, "carol", "erin"); err != nil {
		return err
	}
	defer func() {
		err := store.New(s.pool).DeleteExternalGroups(context.WithoutCancel(ctx), store.DeleteExternalGroupsParams{Provider: string(identity.Microsoft), Subject: "mock-oid-carol"})
		if err = errors.Join(err, s.signIn(context.WithoutCancel(ctx), "carol", "carol")); err != nil {
			slog.Error("the demo could not put carol's groups back", "event", "mock.demo_roles_failed", "error", err.Error())
		}
	}()
	carol, err := s.access.Effective(ctx, s.people["carol"], true)
	if err != nil {
		return err
	}
	var viewer string
	if err := s.pool.QueryRow(ctx, `SELECT id::text FROM roles WHERE name = 'viewer'`).Scan(&viewer); err != nil {
		return err
	}
	lead, err := s.access.Create(ctx, carol, roles.Draft{Name: "team_lead", Description: "Looks after one team's members, access and downloads.",
		Parents: []string{viewer}, Permissions: []roles.Permission{"groups.members.manage", "access_requests.decide", "downloads.approve_any"}})
	if err != nil {
		return err
	}
	if _, err := s.access.Create(ctx, carol, roles.Draft{Name: "data_steward", Description: "Approves data access and reads its reports.",
		Parents: []string{viewer}, Permissions: []roles.Permission{"data.grants.approve", "data.report.read"}}); err != nil {
		return err
	}
	_, err = s.access.Assign(ctx, s.people["carol"], carol, roles.NewAssignment{RoleID: lead.ID, PrincipalType: roles.PrincipalUser,
		PrincipalID: s.people["maya"], Scope: roles.Scope{Type: roles.ScopeGroups, GroupIDs: []string{s.groups["Analysts"]}, IncludeDescendants: true},
		Reason: "Leads the Analysts."})
	return err
}

// archivedIgloo is alice's igloo that has been moved to the archive.
const archivedIgloo = "q3-backtest"

// setupIgloo is the igloo that kim saved as a team template.
const setupIgloo = "quant-setup"

// demoIgloos are the demo's igloos beside old-python: one for each app, one
// that is archived, one that became a team template and one with a slice of a
// graphics card.
var demoIgloos = []struct{ owner, name, template, app, description, slice string }{
	{"alice", "risk-app", "base", "vscode", "The risk dashboard and the pages around it.", ""},
	{"alice", archivedIgloo, "python-data", "jupyterlab", "The backtest behind the third quarter's review.", ""},
	{"bob", "risk-notebook", "python-data", "jupyterlab", "Position notebooks.", ""},
	{"kim", "rates-models", "python-data", "rstudio", "Rates models in R.", ""},
	{"kim", setupIgloo, "python-data", "jupyterlab", "The desk's libraries and notebook settings.", ""},
	{"mila", "vol-forecast", "gpu", "jupyterlab", "A volatility model that trains on a slice of a graphics card.", mockSplitCard + " " + mockSlice},
}

// igloosOf queues an igloo for each; the provisioner builds them in the mock
// Proxmox and the mock agent enrols, as for any igloo.
func (s *demoStory) igloosOf(ctx context.Context) error {
	for _, ig := range demoIgloos {
		config := map[string]json.RawMessage{
			"igloos.cores": json.RawMessage(`1`), "igloos.memory_mb": json.RawMessage(`2048`), "igloos.disk_gb": json.RawMessage(`10`),
			"workspace.apps": json.RawMessage(`["` + ig.app + `","terminal"]`), "workspace.default_app": json.RawMessage(`"` + ig.app + `"`),
			"network.network_mode": json.RawMessage(`"allowlist"`), "features.file_download": json.RawMessage(`"on"`),
			"hosting.max_exposure": json.RawMessage(`"firm"`),
		}
		if ig.slice != "" {
			config["gpu.mode"], config["gpu.models"], config["gpu.max_per_igloo"] = json.RawMessage(`"mig"`), json.RawMessage(`["`+ig.slice+`"]`), json.RawMessage(`1`)
		}
		made, err := s.igloos.Create(ctx, audit.Event{Actor: audit.Actor{UserID: s.people[ig.owner], Display: ig.owner}}, igloos.NewIgloo{
			Owner: s.people[ig.owner], Name: ig.name, Template: ig.template, Description: ig.description, MaxIgloos: 10, MaxRunning: 10, Settings: config})
		if err != nil {
			return fmt.Errorf("%s: %w", ig.name, err)
		}
		switch {
		case ig.name == archivedIgloo:
			s.archived = made.ID.String()
		case ig.name == setupIgloo:
			s.setup = made.ID.String()
		case ig.owner == "alice":
			s.snapshot.igloo, s.snapshot.owner = made.ID.String(), s.people["alice"]
		}
	}
	return nil
}

// hosted puts spec §30's sites on alice's igloo, and ends one more so that
// its name is on cooldown.
func (s *demoStory) hosted(ctx context.Context) error {
	var igloo pgtype.UUID
	if err := igloo.Scan(s.snapshot.igloo); err != nil {
		return err
	}
	by := audit.Actor{UserID: s.snapshot.owner, Display: "Alice Adams"}
	for _, d := range []hosting.Draft{
		{Name: "myriskapp", Type: "live_port", Port: 8501, Exposure: "private"},
		{Name: "fx-dash", Type: "live_port", Port: 8050, Exposure: "firm",
			Process: &hosting.Process{Argv: []string{"python", "app.py"}, Workdir: "/home/dev/work/fx-dash"}},
		{Name: "ops-docs", Type: "static_snapshot", Folder: "ops-docs", Exposure: "firm"},
		{Name: "old-report", Type: "live_port", Port: 8000, Exposure: "private"},
	} {
		site, err := s.sites.Create(ctx, by, igloo, d)
		if err != nil {
			return fmt.Errorf("%s: %w", d.Name, err)
		}
		switch d.Name {
		case "ops-docs":
			s.snapshot.site = site.ID.String()
		case "old-report":
			if err := s.sites.Revoke(ctx, by, site.ID.String(), "Replaced by the dashboard."); err != nil {
				return fmt.Errorf("%s: %w", d.Name, err)
			}
		}
	}
	return nil
}

// scheduled gives alice's igloo a job of each kind (spec §23), with runs of
// the last nights to look at.
func (s *demoStory) scheduled(ctx context.Context) error {
	ig, err := s.igloos.Get(ctx, s.snapshot.igloo)
	if err != nil {
		return err
	}
	by := audit.Actor{UserID: s.snapshot.owner, Display: "Alice Adams"}
	for _, d := range []jobs.Draft{
		{Name: "Nightly risk report", Type: jobs.Scheduled, Argv: []string{"python", "report.py", "--desk", "fx"}, Cron: "0 2 * * 1-5", TZ: "Europe/London",
			AfterRun: "return_to_previous", Outputs: []string{"results/*.csv"}},
		{Name: "Weekly research notebook", Type: jobs.Notebook, Notebook: agentapi.JobWork + "/notebooks/analysis.ipynb", Params: map[string]any{"desk": "fx", "days": 7.0},
			Cron: "30 6 * * 1", TZ: "Europe/London", AfterRun: "save_and_stop"},
		{Name: "Load trades", Type: jobs.RunNow, Argv: []string{"python", "load.py"}, TZ: "UTC", AfterRun: "keep_running", Env: map[string]string{agentapi.FakeJobExit: "2"}},
	} {
		d.Enabled, d.TimeoutMinutes, d.Concurrency, d.NotifyOn = true, 60, "skip", []string{"failure"}
		j, err := s.jobs.Create(ctx, by, ig, d)
		if err != nil {
			return fmt.Errorf("%s: %w", d.Name, err)
		}
		if d.Type != jobs.Scheduled {
			continue
		}
		for night, went := range []struct {
			status, reason string
			exit           any
		}{{"succeeded", "", 0}, {"failed", "The program ended with exit code 1.", 1}, {"succeeded", "", 0}} {
			at := time.Now().Add(-time.Duration(night+1) * 24 * time.Hour)
			if _, err := s.pool.Exec(ctx, `INSERT INTO job_runs (job_id, igloo_id, owner_id, status, reason, trigger, queued_at, started_at, ended_at, settled_at, exit_code, igloo_was)
				VALUES ($1, $2, $3, $4, $5, 'schedule', $6, $6, $7, $7, $8, 'saved')`, j.ID, ig.ID, ig.OwnerID, went.status, went.reason, at, at.Add(4*time.Minute), went.exit); err != nil {
				return err
			}
		}
	}
	return nil
}

// until waits for an igloo to reach a status.
func (s *demoStory) until(ctx context.Context, igloo, status string) (igloos.Igloo, error) {
	for {
		ig, err := s.igloos.Get(ctx, igloo)
		if err != nil || ig.Status == status {
			return ig, err
		}
		select {
		case <-ctx.Done():
			return ig, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// archive saves alice's old igloo and lets the days pass after which it is
// archived (spec §12.8): first the warning, then the move.
// shortcut: the fake cluster forgets its archives when the server restarts, so
// this one resumes only until then; keep them on disk if the demo must.
func (s *demoStory) archive(ctx context.Context) error {
	if _, err := s.until(ctx, s.archived, "running"); err != nil {
		return err
	}
	if _, err := s.igloos.Finish(ctx, s.archived, igloos.Finish{Keep: 1, Anyway: true}, audit.Event{Actor: audit.Actor{UserID: s.snapshot.owner, Display: "Alice Adams"}}); err != nil {
		return err
	}
	ig, err := s.until(ctx, s.archived, "saved")
	for _, days := range []int{20, 4} {
		if err == nil {
			err = s.igloos.Age(ctx, ig, days)
		}
	}
	if err == nil {
		_, err = s.until(ctx, s.archived, "archived")
	}
	return err
}

// teamTemplate makes a team template for Analysts of kim's igloo (spec §12.16).
// jane, who owns the group, has approved the first version and has the second
// to answer.
func (s *demoStory) teamTemplate(ctx context.Context) error {
	kim, group := audit.Event{Actor: audit.Actor{UserID: s.people["kim"], Display: "Kim Khan"}}, s.groups["Analysts"]
	if _, err := s.until(ctx, s.setup, "running"); err != nil {
		return err
	}
	if _, err := s.igloos.Finish(ctx, s.setup, igloos.Finish{Keep: 1, Anyway: true}, kim); err != nil {
		return err
	}
	ig, err := s.until(ctx, s.setup, "saved")
	if err != nil {
		return err
	}
	draft := igloos.TemplateDraft{Name: "quant-base", Description: "Python data with the desk's libraries and notebook settings.", Note: "The first version.",
		OwnerGroup: group, Groups: []string{group}, Mode: "owner_approval", Most: 3}
	x, err := s.igloos.SaveAsTemplate(ctx, ig, draft, kim)
	for err == nil && x.Status != "waiting" {
		if x.EndedAt.Valid {
			return fmt.Errorf("%s was not made: %s", x.Name, x.Detail)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
			x, err = s.igloos.Publishing(ctx, x.ID.String())
		}
	}
	if err != nil {
		return err
	}
	jane, err := mockPerson(ctx, s.pool, "jane")
	if err != nil {
		return err
	}
	if x, err = s.igloos.DecidePublishing(ctx, x.ID.String(), true, "", false, audit.Event{Actor: audit.Actor{UserID: jane, Display: "Jane Jones"}}); err != nil {
		return err
	}
	draft.Template, draft.Note, draft.Name, draft.OwnerGroup, draft.Groups = x.TemplateID, "Adds the time series libraries.", "", "", nil
	_, err = s.igloos.SaveAsTemplate(ctx, ig, draft, kim)
	return err
}

// publish puts the first version on ops-docs once its igloo runs.
func (s *demoStory) publish(ctx context.Context) error {
	if _, err := s.until(ctx, s.snapshot.igloo, "running"); err != nil {
		return err
	}
	page := []byte("<!doctype html><html lang=\"en\"><meta charset=\"utf-8\"><title>Operations notes</title>" +
		"<h1>Operations notes</h1><p>A published snapshot: it stays up while the igloo is stopped.</p></html>\n")
	_, _, err := s.sites.Publish(ctx, audit.Actor{UserID: s.snapshot.owner, Display: "Alice Adams"}, s.snapshot.site, "",
		func(context.Context, string, int64, int) (io.ReadCloser, error) {
			var buf bytes.Buffer
			w := tar.NewWriter(&buf)
			if err := w.WriteHeader(&tar.Header{Name: "index.html", Mode: 0o600, Size: int64(len(page)), Typeflag: tar.TypeReg}); err != nil {
				return nil, err
			}
			if _, err := w.Write(page); err != nil {
				return nil, err
			}
			return io.NopCloser(&buf), w.Close()
		})
	return err
}

// projects makes alice's two: one as if with a new repository from the
// Streamlit starter, one around repositories that were there.
func (s *demoStory) projects(ctx context.Context) error {
	svc := projects.New(s.pool)
	alice, developers := s.people["alice"], s.groups["Developers"]
	fresh, err := svc.Create(ctx, alice, projects.Draft{Name: "FX exposure", Description: "A Streamlit view of currency exposure.", GroupID: developers}, 5)
	if err != nil {
		return err
	}
	const repo = "firm/developers-fx-exposure"
	if err := svc.SaveSetup(ctx, fresh.ID, projects.Setup{LocationID: "firm-github", NamingRuleID: "team-repos", TemplateID: "streamlit-app",
		Provider: "github", FullName: repo, Visibility: "private", DefaultBranch: "main", RepoStep: "done", TeamStep: "done", CommitStep: "done",
		ProtectionID: "reviewed-main", ProtectStep: "done"}); err != nil {
		return err
	}
	if _, err := svc.AddRepo(ctx, fresh.ID, projects.Repo{Provider: "github", FullName: repo, Created: true,
		WebURL: "https://git.mock.invalid/" + repo, CloneURL: "https://git.mock.invalid/" + repo + ".git"}, alice); err != nil {
		return err
	}
	existing, err := svc.Create(ctx, alice, projects.Draft{Name: "Risk dashboard", Description: "The dashboard and the demo it grew from.", GroupID: developers}, 5)
	if err != nil {
		return err
	}
	for _, name := range []string{"firm/risk-dashboard", "firm/iglu-demo"} {
		if _, err := svc.AddRepo(ctx, existing.ID, projects.Repo{Provider: "github", FullName: name,
			WebURL: "https://git.mock.invalid/" + name, CloneURL: "https://git.mock.invalid/" + name + ".git"}, alice); err != nil {
			return err
		}
	}
	return nil
}

// status posts one incident some weeks old and maintenance for the coming
// weekend.
func (s *demoStory) status(ctx context.Context) error {
	posts := status.NewStore(s.pool)
	now := time.Now().UTC()
	start := now.AddDate(0, 0, -24).Truncate(time.Hour)
	id, err := posts.CreateIncident(ctx, status.Incident{Kind: status.KindIncident, Title: "Igloos were slow to start",
		Body: "New and stopped igloos took several minutes to start.", Impact: status.Degraded, StartsAt: start}, s.people["carol"])
	if err != nil {
		return err
	}
	past, err := posts.Incident(ctx, id)
	if err != nil {
		return err
	}
	resolved := start.Add(2 * time.Hour)
	past.ResolvedAt = &resolved
	if err := posts.ChangeIncident(ctx, past, past.Version, "A full storage pool was cleared. Starts are back to normal.", s.people["carol"]); err != nil {
		return err
	}
	saturday := now.Truncate(24*time.Hour).AddDate(0, 0, (int(time.Saturday)-int(now.Weekday())+7)%7).Add(22 * time.Hour)
	if !saturday.After(now) {
		saturday = saturday.AddDate(0, 0, 7)
	}
	end := saturday.Add(3 * time.Hour)
	_, err = posts.CreateIncident(ctx, status.Incident{Kind: status.KindMaintenance, Title: "Proxmox updates",
		Body: "Nodes are updated one at a time. Running igloos move and may pause for a minute.", Impact: status.Maintenance,
		StartsAt: saturday, EndsAt: &end}, s.people["carol"])
	return err
}

// privacy leaves gina a request to answer: rita asks for hugo's recorded
// commands, for an export of what Iglu holds about them (spec §21.1).
func (s *demoStory) privacy(ctx context.Context) error {
	rita, err := mockPerson(ctx, s.pool, "rita")
	if err != nil {
		return err
	}
	hugo, err := mockPerson(ctx, s.pool, "hugo")
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO command_export_requests (subject_id, requested_by, reason) VALUES ($1, $2, 'Hugo asked for everything Iglu holds about them, commands too.')`, hugo, rita)
	return err
}

// shares lets bob look into alice's igloo and kim into bob's (spec §12.14).
func (s *demoStory) shares(ctx context.Context) error {
	for _, sh := range []struct{ igloo, with, message string }{
		{"risk-app", "bob", "The limits page is in results. Does the summary match your notebook?"},
		{"risk-notebook", "kim", "The curve rebuild we talked about."},
	} {
		if _, err := s.pool.Exec(ctx, `INSERT INTO shares (igloo_id, grantee_user_id, message, created_by, created_at, expires_at)
			SELECT id, $2, $3, owner_id, now(), now() + interval '7 days' FROM igloos WHERE name = $1`, sh.igloo, s.people[sh.with], sh.message); err != nil {
			return err
		}
	}
	return nil
}

// writeDemoBundle writes the bundle the import wizard can be tried with: this
// instance's configuration plus a group and a policy it does not have, signed
// with its key. It does nothing outside a checkout (no deploy/demo).
func writeDemoBundle(ctx context.Context, e *configio.Exporter, dir string) error {
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	bundle, err := e.ExportWith(ctx, configio.Selection{
		Kinds: []string{"policies", "groups", "roles", "egress_sets", "package_registries", "package_profiles", "naming_rules"},
	}, "yaml", configio.Person{Name: "Iglu demo"}, map[string]any{
		"policies/data-science-sandbox": map[string]any{"slug": "data-science-sandbox", "name": "Data-Science-Sandbox", "kind": "grant",
			"description": "A larger igloo for model work.", "version": 1, "fields": map[string]any{"igloos.cores": 8, "igloos.memory_mb": 32768}},
		"groups/data-science": map[string]any{"slug": "data-science", "name": "Data Science", "description": "Model builders in Research.",
			"cost_centre": "CC-100", "owners": []string{"fiona@firm.example"}, "parents": []string{"research"},
			"external_links": []any{}, "policies": []string{"data-science-sandbox"}, "quotas": nil},
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "iglu-demo-config.zip"), bundle, 0o600)
}

// demoUpstream makes proxy answer for every destination itself, so mock
// traffic goes nowhere.
func demoUpstream(ctx context.Context, proxy *egress.Proxy) {
	proxy.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	up := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "iglu mock upstream\n")
	})}
	conns := make(chanListener)
	go func() { _ = up.Serve(conns) }()
	context.AfterFunc(ctx, func() { _ = up.Close() })
	proxy.Dial = func(dctx context.Context, _, _ string) (net.Conn, error) {
		near, far := net.Pipe()
		select {
		case conns <- far:
			return near, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-dctx.Done():
			return nil, dctx.Err()
		}
	}
}

// chanListener serves the connections sent on it.
type chanListener chan net.Conn

func (l chanListener) Accept() (net.Conn, error) {
	c, ok := <-l
	if !ok {
		return nil, net.ErrClosed
	}
	return c, nil
}
func (l chanListener) Close() error   { return nil }
func (l chanListener) Addr() net.Addr { return &net.TCPAddr{} }

// demoRequests is what the mock igloos ask the egress proxy for, in turn:
// mostly allowed, with a few the rules refuse.
var demoRequests = []string{
	"http://github.com:443/", "http://dev.azure.com:443/", "http://paste.example.net:443/",
	"http://login.microsoftonline.com:443/", "http://pypi.org:443/",
}

// demoTraffic sends one request from each running igloo's address through the
// proxy, as the n-th round.
func demoTraffic(ctx context.Context, pool *pgxpool.Pool, proxy http.Handler, n int) error {
	rows, err := pool.Query(ctx, `SELECT ip FROM igloos WHERE status = 'running' AND ip IS NOT NULL ORDER BY name`)
	if err != nil {
		return err
	}
	var from []netip.Addr
	for rows.Next() {
		var ip netip.Addr
		if err := rows.Scan(&ip); err != nil {
			return err
		}
		from = append(from, ip)
	}
	for i, ip := range from {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, demoRequests[(n+i)%len(demoRequests)], nil)
		if err != nil {
			return err
		}
		req.RemoteAddr = netip.AddrPortFrom(ip, 40000).String()
		proxy.ServeHTTP(discarded{http.Header{}}, req)
	}
	return rows.Err()
}

// discarded is a response nobody reads.
type discarded struct{ header http.Header }

func (d discarded) Header() http.Header         { return d.header }
func (d discarded) Write(b []byte) (int, error) { return len(b), nil }
func (d discarded) WriteHeader(int)             {}

// runDemoTraffic keeps a trickle going until ctx ends.
func runDemoTraffic(ctx context.Context, pool *pgxpool.Pool, proxy http.Handler) {
	for n := 0; ; n++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
		if err := demoTraffic(ctx, pool, proxy, n); err != nil && ctx.Err() == nil {
			slog.Warn("the demo traffic could not be sent", "event", "mock.demo_traffic_failed", "error", err.Error())
		}
	}
}

// seedDemoFresh is IGLU_DEMO=fresh: the lean data with the setup wizard half
// done, confirming the one step a demo cannot do, once.
func seedDemoFresh(ctx context.Context, pool *pgxpool.Pool) error {
	first, err := store.New(pool).MarkImported(ctx, "demo_fresh")
	if err != nil || first == 0 {
		return err
	}
	// With the groups and the template the lean seed has, these make four of
	// the wizard's eight steps done.
	entry := []byte(`{"state":"done","at":"` + time.Now().UTC().Format(time.RFC3339) + `"}`)
	for _, step := range []string{"storage", "security"} {
		if err := store.New(pool).SaveSetupStep(ctx, store.SaveSetupStepParams{Step: step, Entry: entry}); err != nil {
			return err
		}
	}
	return nil
}

// demoOIDC is IGLU_DEMO=oidc: the lean data of a firm that signs in with its
// own OpenID Connect provider and has nothing from Microsoft (extension spec
// §41.1).
const demoOIDC = "oidc"

// The demos of the home specification (§51): one person at home, and an Iglu
// that nobody has set up.
const (
	demoHome       = "home"
	demoFirstStart = "first-start"
)

// seedDemoOIDC moves the people and groups of the lean data from the mock Entra
// tenant to the mock OpenID Connect provider at issuer, once.
func seedDemoOIDC(ctx context.Context, pool *pgxpool.Pool, issuer string) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		first, err := store.New(tx).MarkImported(ctx, "demo_oidc")
		if err != nil || first == 0 {
			return err
		}
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`UPDATE identities SET provider = 'oidc', subject = $1 || replace(subject, 'mock-oid-', ' mock-sub-') WHERE provider = 'microsoft'`, []any{issuer}},
			{`UPDATE group_external_links SET provider = 'oidc', group_ref = display_name WHERE provider = 'microsoft'`, nil},
			{`DELETE FROM repo_locations WHERE provider = 'azure_devops'`, nil},
		} {
			if _, err := tx.Exec(ctx, q.sql, q.args...); err != nil {
				return fmt.Errorf("demo without Microsoft: %w", err)
			}
		}
		return nil
	})
}

// demoDatabase makes the database of a demo that has one of its own.
func demoDatabase(ctx context.Context, databaseURL string) error {
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return fmt.Errorf("demo: IGLU_DATABASE_URL: %w", err)
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err == nil {
		return conn.Close(ctx)
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "3D000" {
		return nil // store.Open waits for the server, and says what is wrong
	}
	name := cfg.Database
	cfg.Database = "postgres"
	if conn, err = pgx.ConnectConfig(ctx, cfg); err != nil {
		return fmt.Errorf("demo: database %s does not exist: %w", name, err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		return fmt.Errorf("demo: making database %s: %w", name, err)
	}
	return nil
}

// restoreDemoContainers puts back the containers of the team templates and the
// igloos after a restart: mock Proxmox is in memory, and recovery would
// otherwise mark every demo igloo failed. The reconciler then restores their
// firewalls.
func restoreDemoContainers(ctx context.Context, pool *pgxpool.Pool, pve *proxmox.Fake) error {
	rows, err := pool.Query(ctx, `SELECT vmid FROM templates WHERE scope = 'team' AND container_gone_at IS NULL
		UNION SELECT template_vmid FROM template_publishes WHERE template_vmid IS NOT NULL`)
	if err != nil {
		return err
	}
	made, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return err
	}
	for _, vmid := range made {
		pve.AddTemplate(vmid)
	}
	rows, err = pool.Query(ctx, `SELECT i.vmid, t.vmid, i.name, i.node, i.status = 'running'
		FROM igloos i JOIN templates t ON t.id = i.template_id AND t.version = i.template_version
		WHERE i.vmid IS NOT NULL AND i.status IN ('running', 'stopped', 'saved')`)
	if err != nil {
		return err
	}
	type container struct {
		vmid, template int
		name, node     string
		running        bool
	}
	all, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c container, err error) {
		return c, row.Scan(&c.vmid, &c.template, &c.name, &c.node, &c.running)
	})
	if err != nil {
		return err
	}
	for _, c := range all {
		if _, err := pve.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: c.template, NewID: c.vmid, Hostname: "iglu-" + c.name}); err != nil {
			return err
		}
		if err := pve.Configure(ctx, proxmox.FakeNode, c.vmid, url.Values{"tags": {"iglu"}}); err != nil {
			return err
		}
		if c.running {
			if _, err := pve.Start(ctx, proxmox.FakeNode, c.vmid); err != nil {
				return err
			}
		}
		if c.node != "" && c.node != proxmox.FakeNode {
			if err := pve.Adopt(c.vmid, c.node); err != nil {
				return err
			}
		}
	}
	return nil
}
