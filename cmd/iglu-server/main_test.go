package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/api"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

func TestServeAnswersAndStopsCleanlyOnCancel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, api.New(api.Config{})) }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/healthz")
	if err != nil {
		t.Fatalf("server not answering: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET /healthz = %d, want %d", resp.StatusCode, http.StatusOK)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve returned %v after cancel, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not stop after its context was cancelled")
	}
}

// testKeys is a well-formed IGLU_ENC_KEYS value: one key, 32 bytes of 0x01.
const testKeys = "test:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="

func TestLoadConfigReportsEveryMissingValueAtOnce(t *testing.T) {
	_, problems := loadConfig(false, func(string) string { return "" })
	all := strings.Join(problems, "\n")
	if len(problems) != 4 || !strings.Contains(all, "IGLU_WORKSPACE_DOMAIN") || !strings.Contains(all, "IGLU_DATABASE_URL") || !strings.Contains(all, "IGLU_ENC_KEYS") || !strings.Contains(all, "IGLU_BASE_URL") {
		t.Errorf("problems = %q, want one each for IGLU_DATABASE_URL, IGLU_ENC_KEYS, IGLU_BASE_URL and IGLU_WORKSPACE_DOMAIN", problems)
	}
}

func TestLoadConfigRefusesBadEncryptionKeysWithoutRepeatingThem(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_ENC_KEYS": "test:c2hvcnQ=", "IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example", "IGLU_BASE_URL": "https://iglu.firm.example"}
	cfg, problems := loadConfig(false, func(k string) string { return env[k] })
	if len(problems) != 1 || !strings.Contains(problems[0], "IGLU_ENC_KEYS") || cfg.keys != nil {
		t.Fatalf("problems = %q, keys = %v; want one problem naming IGLU_ENC_KEYS", problems, cfg.keys)
	}
	if strings.Contains(problems[0], "c2hvcnQ=") {
		t.Errorf("the problem repeats key material: %q", problems[0])
	}
}

func TestLoadConfigUsesAFixedKeyInMockModeOnly(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_MOCK": "1"}
	cfg, problems := loadConfig(false, func(k string) string { return env[k] })
	if len(problems) != 0 || cfg.keys == nil {
		t.Fatalf("mock mode without keys: problems = %q, keys = %v", problems, cfg.keys)
	}
	sealed, err := cfg.keys.Seal([]byte("x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.keys.Open(sealed, nil); err != nil {
		t.Errorf("the mock key cannot open what it sealed: %v", err)
	}
	// The database outlives the process, so the next run must open what this one sealed.
	again, _ := loadConfig(false, func(k string) string { return env[k] })
	if _, err := again.keys.Open(sealed, nil); err != nil {
		t.Errorf("a second start cannot open what the first sealed: %v", err)
	}
}

func TestLoadConfigAcceptsACompleteEnvironment(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://iglu@db/iglu", "IGLU_ENC_KEYS": testKeys, "IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example", "IGLU_BASE_URL": "https://iglu.firm.example"}
	cfg, problems := loadConfig(false, func(k string) string { return env[k] })
	if len(problems) != 0 {
		t.Fatalf("unexpected problems: %q", problems)
	}
	if cfg.databaseURL != env["IGLU_DATABASE_URL"] || cfg.keys == nil {
		t.Errorf("databaseURL = %q, keys = %v", cfg.databaseURL, cfg.keys)
	}
}

func TestLoadConfigReadsMockMode(t *testing.T) {
	env := func(mock string) func(string) string {
		return func(k string) string {
			return map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_ENC_KEYS": testKeys, "IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example", "IGLU_BASE_URL": "https://iglu.firm.example", "IGLU_MOCK": mock}[k]
		}
	}
	for value, want := range map[string]bool{"": false, "0": false, "1": true} {
		cfg, problems := loadConfig(false, env(value))
		if len(problems) != 0 || cfg.mock != want {
			t.Errorf("IGLU_MOCK=%q: mock = %v, problems = %v; want mock = %v", value, cfg.mock, problems, want)
		}
	}
	// A typo must not silently run against real systems, or silently mock them.
	if _, problems := loadConfig(false, env("true")); len(problems) != 1 || !strings.Contains(problems[0], "IGLU_MOCK") {
		t.Errorf("IGLU_MOCK=true: problems = %v, want one naming IGLU_MOCK", problems)
	}
}

func TestLoadConfigReadsIgluDemo(t *testing.T) {
	for _, c := range []struct {
		mock, demo, want string
		refused          bool
	}{
		{"1", "", "", false}, {"1", "1", "1", false}, {"1", "fresh", "fresh", false}, {"1", "oidc", "oidc", false},
		{"1", "yes", "", true}, {"", "1", "", true},
	} {
		env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_ENC_KEYS": testKeys, "IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example",
			"IGLU_BASE_URL": "https://iglu.firm.example", "IGLU_MOCK": c.mock, "IGLU_DEMO": c.demo}
		cfg, problems := loadConfig(false, func(k string) string { return env[k] })
		if cfg.demo != c.want || (len(problems) == 1 && strings.Contains(problems[0], "IGLU_DEMO")) != c.refused {
			t.Errorf("IGLU_MOCK=%q IGLU_DEMO=%q: demo = %q, problems = %q", c.mock, c.demo, cfg.demo, problems)
		}
	}
}

func TestLoadConfigChecksTheBaseURL(t *testing.T) {
	load := func(extra map[string]string) (config, []string) {
		env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_ENC_KEYS": testKeys, "IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example"}
		for k, v := range extra {
			env[k] = v
		}
		return loadConfig(false, func(k string) string { return env[k] })
	}

	cfg, problems := load(map[string]string{"IGLU_BASE_URL": "https://iglu.firm.example/"})
	if len(problems) != 0 || cfg.baseURL != "https://iglu.firm.example" {
		t.Errorf("https origin: baseURL = %q, problems = %q", cfg.baseURL, problems)
	}
	for name, value := range map[string]string{ //nolint:gosec // G101: a made-up address the loader must refuse
		"plain http":   "http://iglu.firm.example",
		"with a path":  "https://firm.example/iglu",
		"with a query": "https://iglu.firm.example?x=1",
		"with a login": "https://user:pw@iglu.firm.example",
		"no scheme":    "iglu.firm.example",
		"not a URL":    "https://%zz",
	} {
		if _, problems := load(map[string]string{"IGLU_BASE_URL": value}); len(problems) != 1 || !strings.Contains(problems[0], "IGLU_BASE_URL") {
			t.Errorf("%s (%q): problems = %q, want one naming IGLU_BASE_URL", name, value, problems)
		}
	}

	// Plain HTTP needs the loud opt-in of spec §31.
	cfg, problems = load(map[string]string{"IGLU_BASE_URL": "http://localhost:8787", "IGLU_ALLOW_INSECURE_DEV": "1"})
	if len(problems) != 0 || cfg.baseURL != "http://localhost:8787" || !cfg.insecureDev {
		t.Errorf("insecure dev: baseURL = %q, insecureDev = %v, problems = %q", cfg.baseURL, cfg.insecureDev, problems)
	}
	// Mock mode needs no address: it is the demo on this machine.
	cfg, problems = load(map[string]string{"IGLU_MOCK": "1"})
	if len(problems) != 0 || cfg.baseURL != "http://localhost:8787" {
		t.Errorf("mock mode: baseURL = %q, problems = %q", cfg.baseURL, problems)
	}
}

func TestMicrosoftSignInNeedsAllThreeValues(t *testing.T) {
	const tenant, client = "0f0f0f0f-1111-2222-3333-444444444444", "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

	got, missing := entraConfig(tenant, client, "s3cret", "https://iglu.firm.example")
	if len(missing) != 0 || got.TenantID != tenant || got.ClientID != client || got.ClientSecret != "s3cret" ||
		got.RedirectURL != "https://iglu.firm.example/auth/callback/microsoft" {
		t.Errorf("complete: %+v, missing %q", got, missing)
	}
	// Nothing set is "off", not a mistake.
	if _, missing := entraConfig("", "", "", "https://iglu.firm.example"); len(missing) != 3 {
		t.Errorf("nothing set: missing = %q, want all three", missing)
	}
	_, missing = entraConfig(tenant, "", "s3cret", "https://iglu.firm.example")
	if len(missing) != 1 || !strings.Contains(missing[0], "identity.entra_client_id") {
		t.Errorf("no client ID: missing = %q", missing)
	}
	_, missing = entraConfig(tenant, client, "", "https://iglu.firm.example")
	if len(missing) != 1 || !strings.Contains(missing[0], "IGLU_ENTRA_CLIENT_SECRET") {
		t.Errorf("no secret: missing = %q", missing)
	}
}

// Azure DevOps and Entra tokens need Microsoft sign-in (extension spec §38).
func TestWithoutMicrosoftMeansThatItsSignInIsNotComplete(t *testing.T) {
	const id = "0f0f0f0f-1111-2222-3333-444444444444"
	for _, c := range []struct {
		name           string
		cfg            config
		tenant, client string
		want           bool
	}{
		{"set up", config{entraClientSecret: "s3cret"}, id, id, false},
		{"nothing set", config{}, "", "", true},
		{"no secret", config{}, id, id, true},
		{"mock mode", config{mock: true}, "", "", false},
		{"the demo without Microsoft", config{mock: true, demo: demoOIDC}, id, id, true},
	} {
		c.cfg.baseURL = "https://iglu.firm.example"
		got, err := withoutMicrosoft(c.cfg, func(key string, into any) error {
			raw, err := json.Marshal(map[string]string{"identity.entra_tenant_id": c.tenant, "identity.entra_client_id": c.client, "identity.company_provider": "oidc"}[key])
			return errors.Join(err, json.Unmarshal(raw, into))
		})
		if err != nil || got != c.want {
			t.Errorf("%s: without Microsoft = %v, %v", c.name, got, err)
		}
	}
	if _, err := withoutMicrosoft(config{}, func(string, any) error { return errors.New("unread") }); err == nil {
		t.Error("an unreadable setting was taken for a missing one")
	}
	_, err := withoutMicrosoft(config{mock: true, demo: demoOIDC}, func(_ string, into any) error { return json.Unmarshal([]byte(`"microsoft"`), into) })
	if err == nil || !strings.Contains(err.Error(), "COMPANY_PROVIDER=oidc") {
		t.Errorf("the demo without Microsoft, with Microsoft as the company sign-in: %v", err)
	}
}

func TestGitHubSignInNeedsAllThreeValues(t *testing.T) {
	orgs := []string{"firm", "firm-ds"}

	got, missing := githubConfig("Iv23liAbC", "s3cret", orgs, "https://iglu.firm.example")
	if len(missing) != 0 || got.ClientID != "Iv23liAbC" || got.ClientSecret != "s3cret" || len(got.Orgs) != 2 ||
		got.RedirectURL != "https://iglu.firm.example/auth/callback/github" || got.WebURL != "" || got.APIURL != "" {
		t.Errorf("complete: %+v, missing %q", got, missing)
	}
	// Nothing set is "off", not a mistake.
	if _, missing := githubConfig("", "", nil, "https://iglu.firm.example"); len(missing) != 3 {
		t.Errorf("nothing set: missing = %q, want all three", missing)
	}
	_, missing = githubConfig("", "s3cret", orgs, "https://iglu.firm.example")
	if len(missing) != 1 || !strings.Contains(missing[0], "identity.github_client_id") {
		t.Errorf("no client ID: missing = %q", missing)
	}
	_, missing = githubConfig("Iv23liAbC", "", orgs, "https://iglu.firm.example")
	if len(missing) != 1 || !strings.Contains(missing[0], "IGLU_GITHUB_CLIENT_SECRET") {
		t.Errorf("no secret: missing = %q", missing)
	}
	// Without an organisation everyone would be refused, so it counts as missing.
	_, missing = githubConfig("Iv23liAbC", "s3cret", nil, "https://iglu.firm.example")
	if len(missing) != 1 || !strings.Contains(missing[0], "identity.github_orgs") {
		t.Errorf("no orgs: missing = %q", missing)
	}
}

func TestLoadConfigReadsTheProviderSecrets(t *testing.T) {
	cfg, problems := loadConfig(false, func(k string) string {
		return map[string]string{
			"IGLU_MOCK": "1", "IGLU_DATABASE_URL": "postgres://x",
			"IGLU_ENTRA_CLIENT_SECRET": "entra-secret", "IGLU_GITHUB_CLIENT_SECRET": "github-secret", "IGLU_OIDC_CLIENT_SECRET": "oidc-secret",
		}[k]
	})
	if len(problems) != 0 || cfg.entraClientSecret != "entra-secret" || cfg.githubClientSecret != "github-secret" || cfg.oidcClientSecret != "oidc-secret" {
		t.Errorf("secrets not read: problems = %q", problems)
	}
}

func TestLoadConfigReadsTheRoleMap(t *testing.T) {
	load := func(extra map[string]string) (config, []string) {
		env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_ENC_KEYS": testKeys, "IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example", "IGLU_BASE_URL": "https://iglu.firm.example"}
		for k, v := range extra {
			env[k] = v
		}
		return loadConfig(false, func(k string) string { return env[k] })
	}
	const group = "0f1e2d3c-0000-4000-8000-000000000001"
	cfg, problems := load(map[string]string{"ROLE_MAP": "admin=" + group})
	if len(problems) != 0 || len(cfg.roleMap) != 1 || cfg.roleMap[0].Role != "admin" || cfg.roleMap[0].GroupID != group {
		t.Errorf("ROLE_MAP: roleMap = %+v, problems = %q", cfg.roleMap, problems)
	}
	if cfg, problems := load(nil); len(problems) != 0 || len(cfg.roleMap) != 0 {
		t.Errorf("without ROLE_MAP: roleMap = %+v, problems = %q; want nobody given a role", cfg.roleMap, problems)
	}
	if _, problems := load(map[string]string{"ROLE_MAP": "admin=SG-Iglu-Admins"}); len(problems) != 1 || !strings.Contains(problems[0], "ROLE_MAP") {
		t.Errorf("a group name in ROLE_MAP: problems = %q, want one naming ROLE_MAP", problems)
	}
	// Mock mode gives its cast their roles, unless told otherwise.
	if cfg, _ := load(map[string]string{"IGLU_MOCK": "1"}); len(cfg.roleMap) != 11 {
		t.Errorf("mock mode: %d role map entries, want one for each built-in role", len(cfg.roleMap))
	}
	if cfg, _ := load(map[string]string{"IGLU_MOCK": "1", "ROLE_MAP": "admin=" + group}); len(cfg.roleMap) != 1 {
		t.Errorf("mock mode with its own ROLE_MAP: %+v", cfg.roleMap)
	}
}

func TestLoadConfigReadsTheBootstrapAdmins(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_ENC_KEYS": testKeys, "IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example", "IGLU_BASE_URL": "https://iglu.firm.example",
		"IGLU_BOOTSTRAP_ADMIN_UPNS": " adm-lucy@firm.example, ,carol@firm.example,"}
	cfg, problems := loadConfig(false, func(k string) string { return env[k] })
	if len(problems) != 0 || !slices.Equal(cfg.bootstrapAdmins, []string{"adm-lucy@firm.example", "carol@firm.example"}) {
		t.Errorf("bootstrapAdmins = %q, problems = %q", cfg.bootstrapAdmins, problems)
	}
	delete(env, "IGLU_BOOTSTRAP_ADMIN_UPNS")
	if cfg, _ := loadConfig(false, func(k string) string { return env[k] }); len(cfg.bootstrapAdmins) != 0 {
		t.Errorf("without the variable: %q, want nobody", cfg.bootstrapAdmins)
	}
}

func TestLoadConfigReadsTheAuditFile(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		value, want string
		problem     bool
	}{
		{"", "", false},
		{dir + "/audit.jsonl", dir + "/audit.jsonl", false},
		{"audit.jsonl", "", true},                // relative
		{dir + "/missing/audit.jsonl", "", true}, // no such folder
		{dir, "", true},                          // a folder, not a file
	} {
		env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_MOCK": "1", "AUDIT_LOG_FILE": tc.value}
		cfg, problems := loadConfig(false, func(k string) string { return env[k] })
		if cfg.auditFile != tc.want || (len(problems) > 0) != tc.problem {
			t.Errorf("AUDIT_LOG_FILE=%q: file %q, problems %q", tc.value, cfg.auditFile, problems)
		}
	}
}

func TestLoadConfigReadsTheAuditArchiveFolder(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		dir     string
		problem bool
	}{
		{"", false},
		{dir, false},
		{"relative/dir", true},
		{dir + "/missing", true},
	} {
		env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_MOCK": "1", "AUDIT_ARCHIVE_DIR": tc.dir}
		cfg, problems := loadConfig(false, func(k string) string { return env[k] })
		if cfg.auditArchive != tc.dir || (len(problems) > 0) != tc.problem {
			t.Errorf("dir %q: got %q, problems %q", tc.dir, cfg.auditArchive, problems)
		}
	}
}

func TestWorkspaceConfigNeedsADomainOutsideDevelopment(t *testing.T) {
	load := func(env map[string]string, mock, dev bool) (config, []string) {
		cfg := config{mock: mock, insecureDev: dev, baseURL: "https://iglu.firm.example"}
		problems := workspaceConfig(&cfg, func(k string) string { return env[k] })
		return cfg, problems
	}
	cfg, problems := load(map[string]string{"IGLU_WORKSPACE_DOMAIN": "WS.Iglu.Firm.Example."}, false, false)
	if len(problems) != 0 || cfg.workspace.Domain != "ws.iglu.firm.example" || cfg.workspace.PathMode || cfg.workspace.BaseURL != "https://iglu.firm.example" {
		t.Errorf("domain: %+v %q", cfg.workspace, problems)
	}
	for _, bad := range []string{"ws", "ws..firm.example", "-ws.firm.example", "ws.firm.example/x", "*.ws.firm.example"} {
		if _, problems := load(map[string]string{"IGLU_WORKSPACE_DOMAIN": bad}, false, false); len(problems) != 1 {
			t.Errorf("%q: problems = %q, want one", bad, problems)
		}
	}
	if _, problems := load(nil, false, false); len(problems) != 1 || !strings.Contains(problems[0], "IGLU_WORKSPACE_DOMAIN") {
		t.Errorf("no domain: problems = %q", problems)
	}
	paths := map[string]string{"IGLU_ALLOW_PATH_WORKSPACES": "1"}
	if _, problems := load(paths, false, false); len(problems) != 1 || !strings.Contains(problems[0], "IGLU_ALLOW_PATH_WORKSPACES") {
		t.Errorf("path mode in production: problems = %q", problems)
	}
	for _, c := range []struct{ mock, dev bool }{{true, false}, {false, true}} {
		if cfg, problems := load(paths, c.mock, c.dev); len(problems) != 0 || !cfg.workspace.PathMode {
			t.Errorf("path mode %+v: %+v %q", c, cfg.workspace, problems)
		}
	}
	if cfg, problems := load(nil, true, false); len(problems) != 0 || cfg.workspace.PathMode || cfg.workspace.Domain != "" {
		t.Errorf("mock with neither: %+v %q", cfg.workspace, problems)
	}
}

// §7.5 with §5.7: the caps are registry settings, seeded from the
// environment at the first start, and a bad seed refuses it.
func TestTheEgressLimitsAreSettingsSeededFromTheEnvironment(t *testing.T) {
	for env, key := range map[string]string{"EGRESS_MBPS_PER_IGLOO": "network.egress_mbps_per_igloo", "EGRESS_MAX_CONNECTIONS_PER_IGLOO": "network.egress_max_connections_per_igloo"} {
		def, ok := registry.Lookup(key)
		if !ok || def.EnvSeed != env || def.Category != "network_egress" {
			t.Fatalf("%s: %+v", key, def)
		}
		if raw, err := def.ParseSeed("100"); err != nil || string(raw) != "100" {
			t.Errorf("%s=100: %s %v", env, raw, err)
		}
		for _, bad := range []string{"0", "-1", "fast"} {
			if _, err := def.ParseSeed(bad); err == nil {
				t.Errorf("%s=%s was accepted", env, bad)
			}
		}
	}
}

func TestLoadConfigReadsMetricsAccess(t *testing.T) {
	token := strings.Repeat("a", 32)
	for _, tc := range []struct {
		mock, token, cidrs string
		wantAllow          []string
		problem            bool
	}{
		{"", "", "", nil, false},
		{"", token, "10.0.5.0/24, fd00::/8", []string{"10.0.5.0/24", "fd00::/8"}, false},
		{"", "short", "", nil, true},
		{"", "", "10.0.5.7", nil, true},
		// Host bits are dropped, so the range is what it reads as.
		{"", "", "10.0.5.7/24", []string{"10.0.5.0/24"}, false},
		// Mock mode opens it to this machine, unless something is set.
		{"1", "", "", []string{"127.0.0.0/8", "::1/128"}, false},
		{"1", token, "", nil, false},
	} {
		env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_MOCK": "1", "METRICS_TOKEN": tc.token, "METRICS_ALLOW_CIDRS": tc.cidrs}
		if tc.mock == "" {
			env["IGLU_MOCK"] = ""
		}
		cfg, problems := loadConfig(false, func(k string) string { return env[k] })
		var allow []string
		for _, p := range cfg.metrics.Allow {
			allow = append(allow, p.String())
		}
		metricsProblem := slices.ContainsFunc(problems, func(p string) bool { return strings.HasPrefix(p, "METRICS_") })
		if !slices.Equal(allow, tc.wantAllow) || metricsProblem != tc.problem {
			t.Errorf("mock %q token %q cidrs %q: allow %v, problems %q", tc.mock, tc.token, tc.cidrs, allow, problems)
		}
	}
}

func TestLoadConfigTakesOneSecretsStore(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_ENC_KEYS": testKeys, "IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example", "IGLU_BASE_URL": "https://iglu.firm.example",
		"AZURE_KEYVAULT_URL": "https://firm-iglu.vault.azure.net/"}
	cfg, problems := loadConfig(false, func(k string) string { return env[k] })
	if _, azure := cfg.vault.(*secrets.KeyVault); len(problems) != 0 || !azure {
		t.Errorf("%q, %T", problems, cfg.vault)
	}
	env["AZURE_KEYVAULT_URL"] = "http://firm-iglu.vault.azure.net"
	if _, problems := loadConfig(false, func(k string) string { return env[k] }); len(problems) != 1 || !strings.Contains(problems[0], "AZURE_KEYVAULT_URL") {
		t.Errorf("plain http: %q", problems)
	}
	env["IGLU_VAULT_ADDR"] = "https://vault.firm.example:8200"
	if _, problems := loadConfig(false, func(k string) string { return env[k] }); len(problems) != 1 || !strings.Contains(problems[0], "AZURE_KEYVAULT_URL and IGLU_VAULT_ADDR") {
		t.Errorf("two stores: %q", problems)
	}
}

func TestLoadConfigReadsTheNodeHelpers(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://iglu@db/iglu", "IGLU_ENC_KEYS": testKeys, "IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example", "IGLU_BASE_URL": "https://iglu.firm.example"}
	if cfg, problems := loadConfig(false, func(k string) string { return env[k] }); len(problems) != 0 || cfg.hosts != nil {
		t.Fatalf("without helpers: %q, hosts set %v", problems, cfg.hosts != nil)
	}
	env["IGLU_HOSTD_NODES"] = "pve1=10.0.10.11"
	_, problems := loadConfig(false, func(k string) string { return env[k] })
	if len(problems) != 1 || !strings.Contains(problems[0], "IGLU_HOSTD_CA") {
		t.Errorf("nodes without certificates: %q", problems)
	}
	env["IGLU_HOSTD_NODES"] = "pve1=host.example"
	if _, problems := loadConfig(false, func(k string) string { return env[k] }); len(problems) == 0 || !strings.Contains(problems[0], "IGLU_HOSTD_NODES") {
		t.Errorf("a host name: %q", problems)
	}
	mock := map[string]string{"IGLU_DATABASE_URL": "postgres://iglu@db/iglu", "IGLU_MOCK": "1"}
	if cfg, _ := loadConfig(false, func(k string) string { return mock[k] }); cfg.hosts == nil {
		t.Error("mock mode has no node helpers")
	}
}

// Spec §32: the README lists every environment variable. A variable the
// binaries read and the table leaves out is found here, not by an operator.
// Settings → System lists what Iglu takes from its environment too (spec §5.7).
func TestReadmeAndSystemSettingsNameEveryEnvironmentVariable(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	system := api.Environment(func(string) string { return "" })
	// iglu-admin's own: whether the server has them says nothing.
	notTheServers := []string{"IGLU_TEST_DATABASE_URL", "IGLU_BACKUP_COMMAND", "PGBACKUP_URL"}
	// The first value of a setting, which Settings shows as that setting.
	for _, def := range registry.All() {
		if def.EnvSeed != "" {
			system[def.EnvSeed] = true
		}
	}
	read := regexp.MustCompile(`(?:getenv|Getenv|LookupEnv)\("([A-Z][A-Z0-9_]+)"\)`)
	for _, root := range []string{"..", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path) //nolint:gosec // a test reading this repository's own source
			for _, m := range read.FindAllSubmatch(src, -1) {
				name := string(m[1])
				if name == "PATH" || name == "CI" {
					continue // the machine's, not Iglu's
				}
				if !strings.Contains(string(readme), "`"+name+"`") {
					t.Errorf("%s reads %s, which the README's Environment table does not name", path, name)
				}
				if _, listed := system[name]; !listed && !slices.Contains(notTheServers, name) {
					t.Errorf("%s reads %s, which Settings → System does not list", path, name)
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestTheSecurityChecklistNamesTestsThatExist(t *testing.T) {
	doc, err := os.ReadFile("../../docs/threat-model.md")
	if err != nil {
		t.Fatal(err)
	}
	_, list, _ := strings.Cut(string(doc), "\n## Security checklist\n")
	list, _, _ = strings.Cut(list, "\n## ")
	named := regexp.MustCompile("`(Test[A-Za-z0-9]+)`").FindAllStringSubmatch(list, -1)
	if len(named) < 30 {
		t.Fatalf("the checklist names %d tests", len(named))
	}
	var tests strings.Builder
	for _, root := range []string{"..", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path) //nolint:gosec // a test reading this repository's own source
			tests.Write(src)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range named {
		if !strings.Contains(tests.String(), "\nfunc "+m[1]+"(") {
			t.Errorf("docs/threat-model.md names %s, which does not exist", m[1])
		}
	}
}
