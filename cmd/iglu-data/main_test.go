package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// broker serves the agent's socket in a test, counting the requests.
func broker(t *testing.T, answer func(source string) (int, string)) (socket string, asked *int) {
	t.Helper()
	socket = filepath.Join(t.TempDir(), "agent.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	hs := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Source, Purpose string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		n++
		code, body := answer(req.Source)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	})}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() { _ = hs.Close() })
	return socket, &n
}

func TestEnvRunsTheCommandWithTheCredentialAndCachesIt(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	socket, asked := broker(t, func(string) (int, string) {
		return http.StatusOK, `{"source":"trades-uat","type":"postgres","username":"svc","password":"p\"w\n","expires_at":"2026-12-21T17:00:00Z"}`
	})
	var ran []string
	var env []string
	h := helper{socket: socket, cache: t.TempDir(), now: func() time.Time { return now }, stdout: &bytes.Buffer{},
		become: func(_ string, argv, e []string) error { ran, env = argv, e; return nil }}

	if err := h.run(context.Background(), []string{"env", "trades-uat", "--", "psql", "-c", "select 1"}, []string{"HOME=/home/dev", "PGPASSWORD=old"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ran, []string{"psql", "-c", "select 1"}) {
		t.Errorf("ran %q", ran)
	}
	for _, want := range []string{"HOME=/home/dev", "PGUSER=svc", "PGPASSWORD=p\"w\n", "IGLU_DATA_TRADES_UAT_PASSWORD=p\"w\n", "IGLU_DATA_TRADES_UAT_EXPIRES=2026-12-21T17:00:00Z"} {
		if !slices.Contains(env, want) {
			t.Errorf("environment lacks %q: %q", want, env)
		}
	}
	if slices.Contains(env, "PGPASSWORD=old") {
		t.Error("the old value stayed beside the new one")
	}
	if fi, err := os.Stat(filepath.Join(h.cache, "trades-uat.env")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("cache %v, %v", fi, err)
	}

	// Within its life the cached credential is used; near expiry it is fetched again.
	if err := h.run(context.Background(), []string{"get", "trades-uat"}, nil); err != nil || *asked != 1 {
		t.Errorf("get from the cache: %v after %d requests", err, *asked)
	}
	if !strings.Contains(h.stdout.(*bytes.Buffer).String(), `"PGUSER":"svc"`) {
		t.Errorf("get printed %s", h.stdout)
	}
	now = now.Add(7*time.Hour + 56*time.Minute)
	if err := h.run(context.Background(), []string{"get", "trades-uat"}, nil); err != nil || *asked != 2 {
		t.Errorf("near expiry: %v after %d requests", err, *asked)
	}
}

func TestAWSCredentialsAnswerInTheCredentialProcessFormat(t *testing.T) {
	socket, _ := broker(t, func(string) (int, string) {
		return http.StatusOK, `{"source":"lake","type":"s3","access_key_id":"ASIA1","secret_access_key":"sk","session_token":"tok","expires_at":"2026-12-21T10:00:00Z"}`
	})
	out := &bytes.Buffer{}
	h := helper{socket: socket, cache: t.TempDir(), now: time.Now, stdout: out}
	if err := h.run(context.Background(), []string{"aws-credentials", "lake"}, nil); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["Version"] != float64(1) || got["AccessKeyId"] != "ASIA1" || got["SecretAccessKey"] != "sk" || got["SessionToken"] != "tok" || got["Expiration"] != "2026-12-21T10:00:00Z" {
		t.Errorf("credential_process answer %v", got)
	}
}

func TestRefusalsShowIglusMessageAndBadNamesNeverLeave(t *testing.T) {
	socket, asked := broker(t, func(string) (int, string) {
		return http.StatusForbidden, `{"error":"not_attached","message":"That data source is not attached to this igloo."}`
	})
	h := helper{socket: socket, cache: t.TempDir(), now: time.Now, stdout: &bytes.Buffer{}}
	if err := h.run(context.Background(), []string{"get", "warehouse"}, nil); err == nil || err.Error() != "That data source is not attached to this igloo." {
		t.Errorf("refusal: %v", err)
	}
	if err := h.run(context.Background(), []string{"get", "../../etc/passwd"}, nil); err == nil || *asked != 1 {
		t.Errorf("a path as a name: %v after %d requests", err, *asked)
	}
	if err := h.run(context.Background(), []string{"env", "warehouse", "psql"}, nil); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Errorf("env without --: %v", err)
	}
	if _, err := os.Stat(filepath.Join(h.cache, "warehouse.env")); !os.IsNotExist(err) {
		t.Error("a refusal was cached")
	}
}
