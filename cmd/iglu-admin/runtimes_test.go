package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestRuntimesExportWritesTheDefaultVersions(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "out")
	add := func(version, body string) string {
		h := sha256.Sum256([]byte(body))
		sum := hex.EncodeToString(h[:])
		if err := os.WriteFile(filepath.Join(from, sum), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, published_at)
			VALUES ('python', $1, 'current', $2, $2, now())`, version, sum); err != nil {
			t.Fatal(err)
		}
		return sum
	}
	add("3.12.7", "old")
	want := add("3.12.8", "new")
	add("3.13.1", "not a default")
	if _, err := pool.Exec(ctx, `WITH p AS (INSERT INTO policies (name, kind, fields)
			VALUES ('defaults', 'grant', '{"runtimes.defaults": {"python": "3.12"}}') RETURNING id),
		g AS (INSERT INTO groups (name) VALUES ('Quants') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM g, p`); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(from)
	if err := settings.New(pool).Set(ctx, "runtimes.store_dir", raw); err != nil {
		t.Fatal(err)
	}
	forWindows := add("3.12.6", "for Windows")
	if _, err := pool.Exec(ctx, `UPDATE runtimes SET windows_sha256 = $1, windows_published_at = now() WHERE version = '3.12.6'`, forWindows); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"IGLU_DATABASE_URL": url}
	if code, out, errs := admin(env, "runtimes", "export", "--windows", to); code != 0 || !strings.HasPrefix(out, "python 3.12.6\nWrote 1 ") || !exists(filepath.Join(to, forWindows)) {
		t.Fatalf("for Windows: exit %d: %s%s", code, out, errs)
	}
	code, out, errs := admin(env, "runtimes", "export", to)
	if code != 0 {
		t.Fatalf("exit %d: %s%s", code, out, errs)
	}
	list, err := os.ReadFile(filepath.Join(to, agentapi.RuntimesList)) //nolint:gosec // G304: the test's own temp dir
	if err != nil || string(list) != "python 3.12.8 "+want+"\n" {
		t.Fatalf("list %q %v", list, err)
	}
	if body, err := os.ReadFile(filepath.Join(to, want)); err != nil || string(body) != "new" { //nolint:gosec // G304: the test's own temp dir
		t.Fatalf("artifact %q %v", body, err)
	}
}
