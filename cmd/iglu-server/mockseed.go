package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/codequality"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/quotas"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

// mockGroup is a seed group of spec §30: its parent and its policies.
type mockGroup struct {
	name, parent, costCentre, owner string
	policies                        []string
}

// The seed organisation of spec §30, parents before children. Members come
// from mock.Teams through their Entra group or GitHub team.
var mockGroups = []mockGroup{
	{name: "All Staff", owner: "carol", policies: []string{"Firm-Ceilings"}},
	{name: "Technology", owner: "carol", parent: "All Staff", costCentre: "CC-300"},
	{name: "Developers", owner: "carol", parent: "Technology", costCentre: "CC-300", policies: []string{"Dev-Standard", "AI-Pilot", "Jobs-Scheduled", "Hosting-Firm", "Projects-Dev"}},
	{name: "Systems", owner: "carol", parent: "Technology", costCentre: "CC-300", policies: []string{"VM-Workspaces"}},
	{name: "Machine Learning", owner: "carol", parent: "Technology", costCentre: "CC-300", policies: []string{"GPU-Workspaces"}},
	{name: "Research", owner: "fiona", parent: "All Staff", costCentre: "CC-100"},
	{name: "Analysts", owner: "jane", parent: "Research", costCentre: "CC-100", policies: []string{"Analyst-Notebook"}},
	{name: "Excel Modelling", owner: "jane", parent: "Research", costCentre: "CC-100", policies: []string{"Windows-Workspaces"}},
	{name: "Trading", owner: "carol", parent: "All Staff", costCentre: "CC-110"},
	{name: "Contractors", owner: "carol", costCentre: "CC-900", policies: []string{"Contractor-Basic", "No-Download-No-AI"}},
}

// mockPolicies are the seed policies of spec §30, with the fields whose
// features exist so far; each policy grows as its features land.
var mockPolicies = []struct {
	name, description string
	kind              policies.Kind
	fields            map[string]any
}{
	{"Firm-Ceilings", "The most any igloo may have, firm-wide.", policies.Restrict, map[string]any{
		"igloos.cores": 16, "igloos.memory_mb": 65536, "igloos.disk_gb": 500, "igloos.max_lifetime_days": 90}},
	{"Dev-Standard", "What developers work with every day.", policies.Grant, map[string]any{
		"igloos.max_igloos": 4, "igloos.max_running_igloos": 2, "igloos.cores": 8, "igloos.memory_mb": 16384, "igloos.disk_gb": 100,
		"igloos.allowed_templates": []string{"base"}, "network.network_mode": "allowlist",
		"features.terminal": true, "features.sudo": true, "features.docker": true, "features.snapshots": true, "features.reset": true,
		"features.file_upload": "on", "features.file_download": "on", "features.duplicate": "approval", "features.transfer": "approval", "features.export": "approval", "saving.save_points_max": 5, "sync.local_ide": "ssh_gateway",
		"sync.settings_sync": true, "sync.dotfiles": true,
		"sharing.share_view": true, "sharing.share_scope": "any_user", "sharing.share_max_days": 30,
		"collab.collaboration": "pair", "collab.audience": "any_user", "collab.pair_terminal": true,
		"features.extensions": "allowlist", "features.extension_allowlist": []string{"charliermarsh.ruff", "ms-python.python", "redhat.vscode-yaml"},
		"source.providers": []string{"github", "azure_devops"}, "source.git_push": true, "source.repo_config": "trusted_only",
		"source.pr_environments": true, "igloos.max_pr_igloos": 2,
		"runtimes.allowed":  map[string][]string{"python": {"3.12.*", "3.13.*"}, "node": {"22", "20"}, "ruff": {"0.8.*"}},
		"runtimes.defaults": map[string]string{"python": "3.12", "node": "22", "ruff": "0.8"}, "secrets.personal": true,
		"data.data_access": []map[string]any{
			{"source": "slug:team-share", "mode": "read_write", "auth_mode": "service"},
			{"source": "slug:reference-db", "mode": "read", "auth_mode": "service", "conditions": map[string]any{"require_command_audit": true}},
			{"source": "slug:risk-azure-sql", "mode": "read", "auth_mode": "entra_token"},
			{"source": "slug:research-bucket", "mode": "read", "auth_mode": "service"},
			{"source": "slug:market-data-api", "mode": "read", "auth_mode": "service"}},
		"workspace.apps": []string{"vscode", "terminal"}, "code_quality.mode": "enforce", "hygiene.secret_scanning": "block",
		"backup.schedule": "daily", "backup.retention": map[string]int{"keep_daily": 7, "keep_weekly": 4}}},
	{"Projects-Dev", "Projects with new repositories (spec §10.1).", policies.Grant, map[string]any{
		"projects.enabled": true, "projects.max_projects": 5, "projects.create_repos": true, "projects.collaborators": true,
		"projects.repo_locations": []string{"firm-github", "quant-ado"}, "projects.naming_rules": []string{"team-repos", "personal-repos"},
		"projects.repo_templates":     []string{"blank", "python-package", "data-analysis", "streamlit-app", "fastapi-service", "react-vite"},
		"projects.allowed_visibility": "internal"}},
	{"AI-Pilot", "The AI assistant pilot.", policies.Grant, map[string]any{"ai.ai_providers": []string{"firm-gateway"}, "ai.mcp": "actions", "ai.mcp_logs": true}},
	{"Jobs-Scheduled", "Scheduled jobs.", policies.Grant, map[string]any{"jobs.jobs": "scheduled", "jobs.max_schedules": 5,
		"jobs.max_concurrent_jobs": 2, "jobs.max_job_runtime_hours": 8}},
	{"Hosting-Firm", "Sites visible across the firm.", policies.Grant, map[string]any{"hosting.enabled": true, "hosting.max_exposure": "firm",
		"hosting.site_types": []string{"live_port", "static_live", "static_snapshot"}, "hosting.managed_processes": true, "hosting.audience": "any_user",
		"hosting.ports": []string{"1024-65535"}, "hosting.max_sites": 5, "hosting.max_days": map[string]int{"firm": 90}, "hosting.keep_awake": "while_shared",
		"hosting.wake_on_request": true, "hosting.local_forward": true}},
	{"VM-Workspaces", "Linux virtual machines, saved with their programs running.", policies.Grant, map[string]any{
		"workspace.kinds": []string{"lxc", "vm_linux"}, "workspace.vm_sizes": map[string]int{"cores": 8, "memory_mb": 32768, "disk_gb": 200},
		"igloos.allowed_templates": []string{"linux-vm"}, "saving.vm_ram_snapshots": true,
		"data.data_access": []map[string]any{{"source": "slug:build-share", "mode": "read", "auth_mode": "service"}}}},
	{"GPU-Workspaces", "A graphics card of any kind, for 12 hours at a time.", policies.Grant, map[string]any{
		"gpu.mode": "dedicated", "gpu.models": []string{"*"}, "gpu.max_per_igloo": 1, "gpu.max_running_hours": 12,
		"workspace.kinds": []string{"lxc", "vm_linux"}, "workspace.apps": []string{"jupyterlab"},
		"igloos.allowed_templates": []string{"gpu", "linux-vm"}}},
	{"Windows-Workspaces", "A Windows desktop, with every session recorded.", policies.Grant, map[string]any{
		"igloos.max_igloos": 4, "igloos.max_running_igloos": 2, "workspace.kinds": []string{"lxc", "vm_windows"}, "workspace.windows_templates": []string{"windows-11"},
		"runtimes.allowed": map[string][]string{"python": {"3.13.*", "3.12.*"}, "node": {"22.*"}}, "runtimes.defaults": map[string]string{"python": "3.12"},
		"workspace.vm_sizes":   map[string]int{"cores": 4, "memory_mb": 16384, "disk_gb": 120},
		"features.file_upload": "on", "features.file_download": "on", "audit.session_recording": "on",
		"sync.settings_sync": true, "sync.dotfiles": true, "sync.local_ide": "ssh_gateway",
		"jobs.jobs": "scheduled", "jobs.max_schedules": 2, "jobs.max_concurrent_jobs": 1, "jobs.max_job_runtime_hours": 4,
		"hosting.enabled": true, "hosting.max_exposure": "iglu_users", "hosting.site_types": []string{"live_port", "static_live"},
		"hosting.managed_processes": true, "hosting.ports": []string{"1024-65535"}, "hosting.max_sites": 2, "hosting.max_days": map[string]int{"iglu_users": 30}}},
	{"Analyst-Notebook", "Notebooks for analysts.", policies.Grant, map[string]any{
		"igloos.max_igloos": 2, "igloos.max_running_igloos": 1, "igloos.cores": 4, "igloos.memory_mb": 8192, "igloos.disk_gb": 50,
		"igloos.allowed_templates": []string{"base"}, "network.network_mode": "allowlist",
		"features.terminal": true, "features.snapshots": true, "features.reset": true, "features.file_upload": "on",
		"features.file_download": "approval", "features.duplicate": "admin_only", "features.transfer": "admin_only", "saving.save_points_max": 3, "source.providers": []string{"azure_devops"},
		"templates.publish_team": "owner_approval", "templates.max_team_templates": 3,
		"source.repo_config": "trusted_only",
		"runtimes.allowed":   map[string][]string{"python": {"3.11.*", "3.12.*"}}, "runtimes.defaults": map[string]string{"python": "3.12"},
		"secrets.secret_names": []string{"market-*"}, "sharing.share_view": true, "sharing.share_max_days": 14, "collab.collaboration": "watch",
		"data.data_access": []map[string]any{
			{"source": "slug:research-drive", "mode": "read", "auth_mode": "service", "auto_attach": true},
			{"source": "slug:trades-uat", "mode": "read", "auth_mode": "service"},
			{"source": "slug:trades-prod", "mode": "read", "auth_mode": "user_password", "requires_approval": "owner", "max_grant_days": 30}},
		"hosting.enabled": true, "hosting.max_exposure": "iglu_users", "hosting.site_types": []string{"live_port", "static_snapshot"},
		"hosting.ports": []string{"1024-65535"}, "hosting.max_sites": 2, "hosting.max_days": map[string]int{"iglu_users": 30},
		"workspace.apps": []string{"jupyterlab", "rstudio", "vscode"}, "workspace.default_app": "jupyterlab",
		"code_quality.profile": "analysts", "code_quality.mode": "warn", "hygiene.secret_scanning": "warn",
		"backup.schedule": "weekly", "backup.retention": map[string]int{"keep_weekly": 4}}},
	{"Contractor-Basic", "A small igloo for contractors, whose terminal commands are recorded.", policies.Grant, map[string]any{
		"igloos.max_igloos": 1, "igloos.max_running_igloos": 1, "igloos.cores": 2, "igloos.memory_mb": 4096, "igloos.disk_gb": 20,
		"igloos.allowed_templates": []string{"base"}, "features.terminal": true, "source.providers": []string{"github"}, "audit.command_audit": "commands"}},
	{"No-Download-No-AI", "Contractors take nothing out and use no AI assistant.", policies.Restrict, map[string]any{
		"features.file_download": "off", "ai.ai_providers": []string{}}},
}

// mockAIProviders is the seed AI provider catalogue: the firm's gateway,
// which AI-Pilot allows, and a direct provider no policy allows yet.
var mockAIProviders = []struct {
	id string
	d  aiproviders.Draft
}{
	{"firm-gateway", aiproviders.Draft{Name: "Firm AI gateway", Description: "The firm's own gateway to approved models, logged and filtered.",
		EgressDomains: []string{"ai-gateway.firm.example"}, ExtensionIDs: []string{"continue.continue"}, ViaGateway: true, Enabled: true,
		DataTermsURL: "https://intranet.firm.example/ai/terms"}},
	{"github-copilot", aiproviders.Draft{Name: "GitHub Copilot", Description: "Code completion and chat from GitHub.",
		EgressDomains: []string{"*.githubcopilot.com", "copilot-proxy.githubusercontent.com"}, ExtensionIDs: []string{"github.copilot", "github.copilot-chat"},
		Enabled: true, DataTermsURL: "https://docs.github.com/en/site-policy/github-terms/github-terms-for-additional-products-and-features"}},
}

// mockVault is mock mode's secrets store (spec §30), holding the values of the
// seed catalogue below. Not secrets: they are published here.
//
//nolint:gosec // G101: mock mode's published fake values
var mockVault = secrets.Fake{"demo-market-data-reader": "mock-demo-reader", "market-data-api-key": "mock-market-data-key", "market-news-api-key": "mock-market-news-key", "trades-uat-password": "mock-trades-uat",
	"research-drive-reader": `{"username":"svc_research","password":"mock-research-drive"}`, "trades-uat-reader": `{"username":"svc_trades_uat","password":"mock-trades-uat-reader"}`,
	"build-share-reader": `{"username":"svc_builds","password":"mock-builds"}`, "refdata-reader": `{"username":"svc_refdata","password":"mock-refdata"}`, "config-repo-token": "mock-config-repo",
	"ticketing-secret": "mock-ticketing", "ticketing-webhooks": "mock-ticketing-webhooks"}

// mockCatalogue is the seed secrets catalogue.
var mockCatalogue = []struct {
	id string
	d  secrets.Draft
}{
	{"market-data", secrets.Draft{Name: "Market data API key", Description: "The vendor feed's key for prices and reference data.", VaultName: "market-data-api-key", EnvVar: "MARKET_DATA_KEY", Classification: "restricted"}},
	{"market-news", secrets.Draft{Name: "Market news API key", Description: "Headlines and research notes.", VaultName: "market-news-api-key", EnvVar: "MARKET_NEWS_KEY", Classification: "confidential"}},
	{"trades-uat", secrets.Draft{Name: "Trades UAT password", Description: "The test trade store, for integration tests.", VaultName: "trades-uat-password", EnvVar: "TRADES_UAT_PASSWORD", Classification: "internal"}},
}

// mockSources is the data source catalogue of spec §30, each with its
// owner. The names resolve nowhere: mockResolve and mockGateway stand in.
var mockSources = []struct {
	slug, owner string
	d           datasources.Draft
}{
	{"research-drive", "fiona", datasources.Draft{Name: "Research drive", Description: "Research notes and shared models.", Type: "smb", Environment: "prod", Classification: "confidential",
		Config: datasources.Config{UNC: `\\files.firm.example\research`, Domain: "FIRM"}, AuthModes: []string{"service"}, Secrets: datasources.SecretRefs{Read: "research-drive-reader"}, Tags: []string{"research"}}},
	{"team-share", "carol", datasources.Draft{Name: "Team share", Description: "Technology's working files.", Type: "nfs", Environment: "dev", Classification: "internal",
		Config: datasources.Config{Server: "nfs.firm.example", Export: "/exports/technology"}, AuthModes: []string{"service"}}},
	{"build-share", "carol", datasources.Draft{Name: "Build share", Description: "Kernels and drivers, as built each night.", Type: "smb", Environment: "dev", Classification: "internal",
		Config: datasources.Config{UNC: `\\files.firm.example\builds`, Domain: "FIRM"}, AuthModes: []string{"service"}, Secrets: datasources.SecretRefs{Read: "build-share-reader"}}},
	{"trades-uat", "fiona", datasources.Draft{Name: "Trades UAT", Description: "The test copy of the trade store.", Type: "mssql", Environment: "uat", Classification: "internal",
		Config: datasources.Config{Host: "trades-uat.firm.example", Port: 1433, Database: "Trades", ReadOnlyIntent: true}, AuthModes: []string{"service"}, Secrets: datasources.SecretRefs{Read: "trades-uat-reader"}, Tags: []string{"trades"}}},
	{"trades-prod", "fiona", datasources.Draft{Name: "Trades PROD", Description: "The live trade store. Owner approval, your own sign-in.", Type: "mssql", Environment: "prod", Classification: "restricted",
		Config: datasources.Config{Host: "trades-prod.firm.example", Port: 1433, Database: "Trades", ReadOnlyIntent: true}, AuthModes: []string{"user_password"}, Tags: []string{"trades"}}},
	{"risk-azure-sql", "carol", datasources.Draft{Name: "Risk (Azure SQL)", Description: "Risk figures, signed in with your Microsoft account.", Type: "mssql", Environment: "prod", Classification: "confidential",
		Config: datasources.Config{Host: "risk.database.windows.net", Port: 1433, Database: "Risk", AzureSQL: true}, AuthModes: []string{"entra_token"}}},
	{"reference-db", "carol", datasources.Draft{Name: "Reference data", Description: "Instruments, calendars and counterparties.", Type: "postgres", Environment: "uat", Classification: "internal",
		Config: datasources.Config{Host: "refdata.firm.example", Port: 5432, Database: "reference"}, AuthModes: []string{"service"}, Secrets: datasources.SecretRefs{Read: "refdata-reader"}}},
	{"research-bucket", "fiona", datasources.Draft{Name: "Research bucket", Description: "Curated research data sets.", Type: "s3", Environment: "prod", Classification: "confidential",
		Config: datasources.Config{Endpoint: "https://minio.firm.example:9000", Bucket: "research", RoleARN: "arn:aws:iam::123456789012:role/research-read"}, AuthModes: []string{"service"}}},
	{"market-data-api", "carol", datasources.Draft{Name: "Market data API", Description: "Prices and reference data from the vendor feed.", Type: "http_api", Environment: "prod", Classification: "confidential",
		Config: datasources.Config{BaseURLs: []string{"https://api.marketdata.example"}}, AuthModes: []string{"service"}, Secrets: datasources.SecretRefs{Read: "market-data-api-key"}, Tags: []string{"market-data"}}},
	// The demo database practice igloos read (spec §29.3, deploy/demo-market-data).
	{datasources.DemoSource, "carol", datasources.Draft{Name: "Demo market data", Description: "Fictional prices and trades for tutorials. Practice igloos only.", Type: "postgres", Environment: "dev", Classification: "public",
		Config: datasources.Config{Host: "demo-market-data", Port: 5432, Database: "market"}, AuthModes: []string{"service"}, Secrets: datasources.SecretRefs{Read: "demo-market-data-reader"}, Tags: []string{"demo", "tutorial-safe"}}},
}

// seedMockOrganisation writes the groups and policies of spec §30 the first
// time mock mode starts on a database; after that they are the admin's.
func seedMockOrganisation(ctx context.Context, pool *pgxpool.Pool, keys *keyring.Keyring) error {
	g, p := groups.New(pool), policies.New(pool)
	existing, err := g.List(ctx)
	if err != nil {
		return err
	}
	for _, e := range existing {
		if e.Name == "All Staff" {
			// Seeded before barriers existed: add the barrier to that organisation.
			ids := map[string]string{}
			for _, e := range existing {
				ids[e.Name] = e.ID
			}
			return errors.Join(seedMockBarrier(ctx, pool, g, ids), seedMockQuotas(ctx, pool, ids), seedMockBackups(ctx, pool), seedMockTrustedRepos(ctx, pool), seedMockPrivacy(ctx, pool), seedMockCommands(ctx, pool), seedMockUsage(ctx, pool, ids), seedMockAlerts(ctx, pool, ids), seedMockGPUs(ctx, pool), seedMockTicketing(ctx, pool))
		}
	}
	// Analysts' lighter code-quality profile (spec §30): notebooks stripped and
	// a smaller large-file limit; developers keep the firm default, enforced.
	if _, err := codequality.NewProfiles(pool).Create(ctx, "analysts", codequality.Draft{Name: "Analysts",
		Description: "Notebooks without outputs, no secrets, no large files.", Hooks: []string{"nbstripout", "gitleaks", "check-added-large-files"},
		MaxFileKB: 2048}); err != nil {
		return fmt.Errorf("mock code-quality profile: %w", err)
	}
	policyIDs := map[string]string{}
	for _, mp := range mockPolicies {
		fields := map[string]json.RawMessage{}
		for k, v := range mp.fields {
			raw, err := json.Marshal(v)
			if err != nil {
				return err
			}
			fields[k] = raw
		}
		made, err := p.Create(ctx, policies.Draft{Name: mp.name, Description: mp.description, Kind: mp.kind, Fields: fields})
		if err != nil {
			return fmt.Errorf("mock policy %s: %w", mp.name, err)
		}
		policyIDs[mp.name] = made.ID
	}
	catalog := secrets.NewCatalog(pool)
	for _, e := range mockCatalogue {
		if _, err := catalog.Create(ctx, e.id, e.d); err != nil {
			return fmt.Errorf("mock secret %s: %w", e.id, err)
		}
	}
	sources := datasources.NewCatalog(pool, func() []netip.Prefix { return nil })
	for _, ms := range mockSources {
		owner, err := mockPerson(ctx, pool, ms.owner)
		if err != nil {
			return err
		}
		d := ms.d
		d.Owners, d.Enabled = []string{owner}, true
		if _, err := sources.Create(ctx, ms.slug, d); err != nil {
			return fmt.Errorf("mock data source %s: %w", ms.slug, err)
		}
	}
	// Where developers' new repositories go and how they are named (spec §10.1).
	if _, err := pool.Exec(ctx, `
		INSERT INTO naming_rules (id, name, description, applies_to, template, user_editable) VALUES
			('team-repos', 'Team repositories', 'The group, then the project.', 'repo', '{group|kebab}-{project|kebab}', 'locked'),
			('personal-repos', 'Personal repositories', 'Your user name, then the project.', 'repo', '{user}-{project|kebab|trunc:40}', 'editable_within_rules');
		INSERT INTO branch_protection_profiles (id, name, description, require_pull_requests, min_reviewers, block_force_push, required_checks) VALUES
			('reviewed-main', 'Reviewed main', 'A second person reads every change.', true, 1, true, '{}'),
			('checked-main', 'Reviewed and checked main', 'Two people and the firm''s code-quality check.', true, 2, true, '{checks}');
		INSERT INTO repo_locations (id, name, description, provider, org, ado_project, allowed_visibilities, branch_protection_profile_id, enabled) VALUES
			('firm-github', 'Firm (GitHub: firm)', 'The firm''s GitHub organisation.', 'github', 'firm', '', '{private,internal}', 'reviewed-main', true),
			('quant-ado', 'Quant Research (ADO: firm / QuantResearch)', 'Quant research code.', 'azure_devops', 'firm', 'QuantResearch', '{private}', 'reviewed-main', true)`); err != nil {
		return fmt.Errorf("mock naming rules and repository locations: %w", err)
	}
	// Two AI providers, one through the firm's gateway (spec §30, §12.11).
	ai := aiproviders.New(pool)
	for _, p := range mockAIProviders {
		if _, err := ai.Create(ctx, p.id, p.d); err != nil {
			return fmt.Errorf("mock AI provider %s: %w", p.id, err)
		}
	}
	// Alice's own key (spec §30): what Profile → My secrets looks like in use.
	alice, err := mockPerson(ctx, pool, "alice")
	if err != nil {
		return err
	}
	// A few weeks of commits the firm's checks stopped (spec §12.21 report).
	if _, err := pool.Exec(ctx, `INSERT INTO code_quality_blocks (igloo_id, owner_id, day, blocks)
		SELECT '00000000-0000-4000-8000-00000000c0de', $1, current_date - d, (d % 3) + 1 FROM generate_series(0, 20, 2) AS d`, alice); err != nil {
		return fmt.Errorf("mock code-quality blocks: %w", err)
	}
	// Two weeks of AI gateway traffic from the same igloo (spec §12.11 usage).
	if _, err := pool.Exec(ctx, `INSERT INTO egress_usage (igloo_id, user_id, host, minute, connections, bytes_up, bytes_down)
		SELECT '00000000-0000-4000-8000-00000000c0de', $1, 'ai-gateway.firm.example', date_trunc('day', now()) - d * interval '1 day' + interval '9 hours',
			20 + (d * 7) % 31, (40 + (d * 13) % 50) * 1024, (900 + (d * 37) % 400) * 1024
		FROM generate_series(0, 13) AS d`, alice); err != nil {
		return fmt.Errorf("mock AI usage: %w", err)
	}
	if _, err := secrets.NewPersonal(pool, keys).Create(ctx, alice, 10, secrets.PersonalDraft{
		Name: "OPENAI_API_KEY", Value: "mock-personal-key", Description: "My own key for model experiments.", Delivery: "env"}); err != nil {
		return fmt.Errorf("mock personal secret: %w", err)
	}
	groupIDs := map[string]string{}
	for _, mg := range mockGroups {
		owner, err := mockPerson(ctx, pool, mg.owner)
		if err != nil {
			return err
		}
		d := groups.Draft{Name: mg.name, CostCentre: mg.costCentre, Owners: []string{owner}, Parents: []string{}}
		if mg.parent != "" {
			d.Parents = []string{groupIDs[mg.parent]}
		}
		made, err := g.Create(ctx, d)
		if err != nil {
			return fmt.Errorf("mock group %s: %w", mg.name, err)
		}
		groupIDs[mg.name] = made.ID
		for _, name := range mg.policies {
			if err := p.Attach(ctx, made.ID, policyIDs[name]); err != nil {
				return fmt.Errorf("mock group %s, policy %s: %w", mg.name, name, err)
			}
		}
	}
	for _, t := range mock.Teams {
		l := groups.Link{Provider: "microsoft", Ref: t.Entra, Name: t.Name}
		if t.GitHub != "" {
			l = groups.Link{Provider: "github", Ref: t.GitHub, Name: "firm/" + t.Name}
		}
		if err := g.AddLink(ctx, groupIDs[t.Name], l); err != nil {
			return fmt.Errorf("mock group %s link: %w", t.Name, err)
		}
	}
	return errors.Join(seedMockBarrier(ctx, pool, g, groupIDs), seedMockQuotas(ctx, pool, groupIDs), seedMockInvitations(ctx, pool, groupIDs), seedMockBackups(ctx, pool), seedMockTrustedRepos(ctx, pool), seedMockPrivacy(ctx, pool), seedMockCommands(ctx, pool), seedMockUsage(ctx, pool, groupIDs), seedMockAlerts(ctx, pool, groupIDs), seedMockUpgrades(ctx, pool), seedMockGPUs(ctx, pool), seedMockTicketing(ctx, pool))
}

// seedMockInvitations is spec §30's pending people: Sam, found in the
// directory and invited into Analysts, and Tess, email only, who starts in
// two weeks and is not in the directory yet.
func seedMockInvitations(ctx context.Context, pool *pgxpool.Pool, groupIDs map[string]string) error {
	jane, err := mockPerson(ctx, pool, "jane")
	if err != nil {
		return err
	}
	// Analysts' first day (spec §4.2): what the preview and welcome screen show.
	if _, err := pool.Exec(ctx, `UPDATE groups SET default_persona = 'analyst', welcome_message = $2,
		onboarding_tutorials = '{handling-firm-data,first-igloo}', tour_mandatory = true WHERE id = $1`,
		groupIDs["Analysts"], "Welcome to Analysts. We work in JupyterLab against the trades UAT database."); err != nil {
		return err
	}
	invites := pending.New(pool)
	sam, err := invites.Create(ctx, jane, pending.Draft{Email: "sam@firm.example", Persona: "analyst",
		WelcomeNote: "Welcome to Analysts, Sam. Your team works in JupyterLab against the trades UAT database.",
		Groups:      []pending.Membership{{GroupID: groupIDs["Analysts"]}}})
	if err != nil {
		return fmt.Errorf("mock invitation for sam: %w", err)
	}
	found, ok, _ := mock.Directory{}.Find(ctx, jane, "sam@firm.example")
	if !ok {
		return errors.New("mock directory has no sam")
	}
	if err := invites.Record(ctx, sam.ID, found, pending.LookupFound); err != nil {
		return err
	}
	y, m, d := time.Now().UTC().AddDate(0, 0, 14).Date()
	starts := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	tess, err := invites.Create(ctx, jane, pending.Draft{Email: "tess@firm.example", ActiveFrom: &starts, Note: "Joins Research from the graduate programme."})
	if err != nil {
		return fmt.Errorf("mock invitation for tess: %w", err)
	}
	if err := invites.Record(ctx, tess.ID, pending.Found{}, pending.LookupNotFound); err != nil {
		return err
	}
	// Invited 64 days ago, so the demo shows the 60-day flag (spec §4.2).
	_, err = pool.Exec(ctx, `UPDATE pending_users SET created_at = now() - interval '64 days' WHERE id = $1`, tess.ID)
	return err
}

// seedMockQuotas is spec §30's pooled quotas: 40 cores for Technology and
// 16 for Developers below it.
func seedMockQuotas(ctx context.Context, pool *pgxpool.Pool, groupIDs map[string]string) error {
	var seeded bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM group_quotas)`).Scan(&seeded); err != nil || seeded {
		return err
	}
	pools := quotas.New(pool)
	for name, cores := range map[string]int{"Technology": 40, "Developers": 16} {
		if groupIDs[name] == "" {
			continue // the admin has reshaped the seed organisation
		}
		if _, err := pools.Put(ctx, groupIDs[name], 0, quotas.Limits{RunningCores: &cores}, ""); err != nil {
			return fmt.Errorf("mock quota %s: %w", name, err)
		}
	}
	return nil
}

// seedMockBarrier is spec §30's information barrier between Research and
// Trading, owned by quinn, with one active wall crossing: bob works with
// pete for two weeks, approved by quinn.
func seedMockBarrier(ctx context.Context, pool *pgxpool.Pool, g *groups.Service, groupIDs map[string]string) error {
	var seeded bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM barriers)`).Scan(&seeded); err != nil || seeded {
		return err
	}
	if groupIDs["Research"] == "" || groupIDs["Trading"] == "" {
		return nil // the admin has reshaped the seed organisation
	}
	people := map[string]string{}
	for _, code := range []string{"quinn", "bob", "pete"} {
		id, err := mockPerson(ctx, pool, code)
		if err != nil {
			return err
		}
		people[code] = id
	}
	b, err := barriers.New(pool, g).Create(ctx, barriers.Draft{Name: "Research and Trading", Mode: "crossing_required", Owner: people["quinn"], Enabled: true,
		Description: "Research keeps its views from the trading desk until they are published.",
		SideA:       []string{groupIDs["Research"]}, SideB: []string{groupIDs["Trading"]}})
	if err != nil {
		return fmt.Errorf("mock barrier: %w", err)
	}
	// Written directly: bob and pete have no memberships until they first sign in.
	_, err = pool.Exec(ctx, `INSERT INTO barrier_crossings (barrier_id, user_id, counterpart_json, reason, status, days, approved_by, decided_at, decision_note, expires_at)
		VALUES ($1, $2, jsonb_build_object('type', 'user', 'id', $3::text), 'Reviewing the published rates model with the desk.', 'approved', 14, $4, now(), 'Published material only.', now() + interval '14 days')`,
		b.ID, people["bob"], people["pete"], people["quinn"])
	if err != nil {
		return fmt.Errorf("mock crossing: %w", err)
	}
	return nil
}

// mockPerson is the user a mock person signs in as with Microsoft, or with
// GitHub when that is all they have, made ahead of their first sign-in so they
// can own a seed group.
func mockPerson(ctx context.Context, pool *pgxpool.Pool, code string) (string, error) {
	p, err := mock.IdP(identity.Microsoft).Exchange(ctx, code, "")
	if err != nil {
		p, err = mock.IdP(identity.GitHub).Exchange(ctx, code, "")
	}
	if err != nil {
		return "", err
	}
	var id string
	// IGLU_DEMO=oidc gave them an account of its provider instead.
	err = pool.QueryRow(ctx, `SELECT user_id::text FROM identities WHERE provider = $1 AND subject = $2 OR provider = 'oidc' AND subject LIKE '% mock-sub-' || $3`,
		string(p.Provider), p.Subject, code).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = pool.QueryRow(ctx, `WITH u AS (INSERT INTO users (display_name) VALUES ($1) RETURNING id)
			INSERT INTO identities (provider, subject, user_id, login) SELECT $2, $3, id, $4 FROM u RETURNING user_id::text`,
			p.DisplayName, string(p.Provider), p.Subject, p.Login).Scan(&id)
	}
	return id, err
}

// seedMockBackups points igloo backups, archives and exports at the Fake's
// backup storages and labels its nodes (spec §15.3, §12.8, §25.3, §30), once: after that both are the admin's.
func seedMockBackups(ctx context.Context, pool *pgxpool.Pool) error {
	// Windows igloos run on the fake's first node, and its second has the
	// graphics cards (spec §15.3); the capacity sampler fills in the rest a
	// minute later.
	_, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('backup.storage', '"pbs-mock"'), ('saving.archive_storage', '"pbs-archive"'), ('igloos.export_storage', '"exports-mock"') ON CONFLICT (key) DO NOTHING;
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, labels)
		VALUES ('pve-mock', true, 32, 131072, 2048, 100, now(), '{windows}'), ('pve-mock-2', true, 16, 65536, 2048, 100, now(), '{gpu,fast-disk}') ON CONFLICT (node) DO NOTHING`)
	return err
}

// seedMockTrustedRepos trusts the firm's own mock repositories, and leaves
// firm-ds/notebooks as one whose settings file is found but not used (spec
// §11.1).
func seedMockTrustedRepos(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('source.trusted_repo_patterns', '["firm/*","firm/QuantResearch/*"]') ON CONFLICT (key) DO NOTHING`)
	return err
}

// seedMockPrivacy fills spec §21.1's records of processing and one finished
// night's purge, so the privacy pages have something to show (spec §30).
func seedMockPrivacy(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES
		('privacy.data_locations', '[{"store":"Database","location":"PostgreSQL on db.firm.example, London"},{"store":"Backups","location":"pbs-mock, London"},{"store":"Logs","location":"Local disk on the Iglu server"}]'),
		('privacy.notice_url', '"https://intranet.firm.example/privacy"')
		ON CONFLICT (key) DO NOTHING;
		INSERT INTO privacy_purge_runs (day, started_at, finished_at, report_json)
		VALUES (current_date - 1, now() - interval '1 day', now() - interval '1 day' + interval '2 minutes',
			jsonb_build_object('day', (current_date - 1)::text, 'counts', '{"platform_logs":1204,"notifications":37,"usage_hourly":12}'::jsonb))
		ON CONFLICT (day) DO NOTHING`)
	return err
}

// mockResolve stands in for the gateway resolver in mock mode: every name
// under firm.example, and the demo database's, gets a fixed address in
// 10.20.0.0/16, the network the demo allows data sources in
// (DATA_ALLOWED_CIDRS), and other names none.
func mockResolve(_ context.Context, host string) ([]netip.Addr, error) {
	// The demo database has a bare name (spec §29.3): without it, practice
	// igloos would be told their data does not resolve.
	if host = strings.ToLower(host); host != datasources.DemoSource && !strings.HasSuffix(host, ".firm.example") {
		return nil, fmt.Errorf("mock mode resolves only names under firm.example, not %q", host)
	}
	return []netip.Addr{mockAddr(host)}, nil
}

// mockAddr is the made-up data-network address of a host.
func mockAddr(host string) netip.Addr {
	sum := sha256.Sum256([]byte(host))
	return netip.AddrFrom4([4]byte{10, 20, sum[0], sum[1]%254 + 1})
}
