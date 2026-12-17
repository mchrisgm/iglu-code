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

// testKeys is a well-formed IGLU_ENC_KEYS value: one key, 32 bytes of 0x01.
const testKeys = "test:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="

func TestLoadConfigReportsEveryMissingValueAtOnce(t *testing.T) {
	_, problems := loadConfig(func(string) string { return "" })
	all := strings.Join(problems, "\n")
	if len(problems) != 2 || !strings.Contains(all, "IGLU_DATABASE_URL") || !strings.Contains(all, "IGLU_ENC_KEYS") {
		t.Errorf("problems = %q, want one each for IGLU_DATABASE_URL and IGLU_ENC_KEYS", problems)
	}
}

func TestLoadConfigRefusesBadEncryptionKeysWithoutRepeatingThem(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_ENC_KEYS": "test:c2hvcnQ="}
	cfg, problems := loadConfig(func(k string) string { return env[k] })
	if len(problems) != 1 || !strings.Contains(problems[0], "IGLU_ENC_KEYS") || cfg.keys != nil {
		t.Fatalf("problems = %q, keys = %v; want one problem naming IGLU_ENC_KEYS", problems, cfg.keys)
	}
	if strings.Contains(problems[0], "c2hvcnQ=") {
		t.Errorf("the problem repeats key material: %q", problems[0])
	}
}

func TestLoadConfigMakesAThrowawayKeyInMockModeOnly(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_MOCK": "1"}
	cfg, problems := loadConfig(func(k string) string { return env[k] })
	if len(problems) != 0 || cfg.keys == nil {
		t.Fatalf("mock mode without keys: problems = %q, keys = %v", problems, cfg.keys)
	}
	sealed, err := cfg.keys.Seal([]byte("x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.keys.Open(sealed, nil); err != nil {
		t.Errorf("the throwaway key cannot open what it sealed: %v", err)
	}
}

func TestLoadConfigAcceptsACompleteEnvironment(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://iglu@db/iglu", "IGLU_ENC_KEYS": testKeys}
	cfg, problems := loadConfig(func(k string) string { return env[k] })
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
			return map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_ENC_KEYS": testKeys, "IGLU_MOCK": mock}[k]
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
