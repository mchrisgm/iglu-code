package main

import (
	"strings"
	"testing"
)

func TestAHomeNeedsNoDomainAndNoHTTPS(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://iglu@db/iglu", "IGLU_ENC_KEYS": testKeys, "IGLU_BASE_URL": "http://192.168.1.20:8787", "IGLU_PVE_CA": "pem"}
	read := func(k string) string { return env[k] }
	if cfg, problems := loadConfig(true, read); len(problems) != 0 || !cfg.home || cfg.baseURL != env["IGLU_BASE_URL"] || cfg.pveCA != "pem" {
		t.Errorf("a home: %+v, problems %q", cfg, problems)
	}
	_, problems := loadConfig(false, read)
	if all := strings.Join(problems, "\n"); len(problems) != 2 || !strings.Contains(all, "IGLU_BASE_URL") || !strings.Contains(all, "IGLU_WORKSPACE_DOMAIN") {
		t.Errorf("a company: %q", problems)
	}
	// Path workspaces share the main origin, so a home does not get them either.
	env["IGLU_ALLOW_PATH_WORKSPACES"] = "1"
	if _, problems := loadConfig(true, read); len(problems) != 1 || !strings.Contains(problems[0], "IGLU_ALLOW_PATH_WORKSPACES") {
		t.Errorf("path workspaces at home: %q", problems)
	}
}

func TestTheHomeDemos(t *testing.T) {
	for _, demo := range []string{"home", "first-start"} {
		env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_MOCK": "1", "IGLU_DEMO": demo}
		if cfg, problems := loadConfig(demo == "home", func(k string) string { return env[k] }); len(problems) != 0 || cfg.demo != demo || demo == "home" && len(cfg.roleMap) != 0 {
			t.Errorf("IGLU_DEMO=%s: demo %q, role map %v, problems %q", demo, cfg.demo, cfg.roleMap, problems)
		}
	}
}
