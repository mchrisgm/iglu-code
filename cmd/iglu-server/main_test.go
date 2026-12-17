package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/api"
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

func TestLoadConfigReportsMissingDatabaseURL(t *testing.T) {
	_, problems := loadConfig(func(string) string { return "" })
	if len(problems) != 1 || !strings.Contains(problems[0], "IGLU_DATABASE_URL") {
		t.Errorf("problems = %q, want one naming IGLU_DATABASE_URL", problems)
	}
}

func TestLoadConfigAcceptsACompleteEnvironment(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://iglu@db/iglu"}
	cfg, problems := loadConfig(func(k string) string { return env[k] })
	if len(problems) != 0 {
		t.Fatalf("unexpected problems: %q", problems)
	}
	if cfg.databaseURL != env["IGLU_DATABASE_URL"] {
		t.Errorf("databaseURL = %q", cfg.databaseURL)
	}
}

func TestLoadConfigReadsMockMode(t *testing.T) {
	env := func(mock string) func(string) string {
		return func(k string) string {
			return map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_MOCK": mock}[k]
		}
	}
	for value, want := range map[string]bool{"": false, "0": false, "1": true} {
		cfg, problems := loadConfig(env(value))
		if len(problems) != 0 || cfg.mock != want {
			t.Errorf("IGLU_MOCK=%q: mock = %v, problems = %v; want mock = %v", value, cfg.mock, problems, want)
		}
	}
	// A typo must not silently run against real systems, or silently mock them.
	if _, problems := loadConfig(env("true")); len(problems) != 1 || !strings.Contains(problems[0], "IGLU_MOCK") {
		t.Errorf("IGLU_MOCK=true: problems = %v, want one naming IGLU_MOCK", problems)
	}
}
