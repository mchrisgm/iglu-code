package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/status"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// exportedCopy is a static copy as Iglu writes it, with everything working.
func exportedCopy(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	st := status.Status{State: status.Operational, UpdatedAt: time.Now(), Components: []status.Component{
		{ID: "sign-in", Name: "Sign-in", State: status.Operational},
		{ID: "workspaces", Name: "Workspaces", State: status.Operational},
	}}
	if err := status.Export(dir, st, "https://iglu.example"); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestStatusPostWritesTheCopyWhileIgluIsDown(t *testing.T) {
	dir := exportedCopy(t)
	env := map[string]string{"stdin": "Sign-in **fails** for everyone."}
	code, out, errs := admin(env, "status", "post", "--dir", dir, "--title", "Sign-in is down", "--components", "sign-in", "--impact", "outage")
	if code != 0 || !strings.Contains(out, "copy in "+dir+" only") {
		t.Fatalf("post = %d %q %q, want the copy alone (no database)", code, out, errs)
	}
	st, err := status.ReadExport(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != status.Outage || st.Components[0].State != status.Outage || st.Components[1].State != status.Operational {
		t.Errorf("states = %s %+v, want sign-in out", st.State, st.Components)
	}
	if len(st.Active) != 1 || st.Active[0].Title != "Sign-in is down" {
		t.Fatalf("active = %+v", st.Active)
	}
	page, _ := os.ReadFile(filepath.Join(dir, "status.html")) //nolint:gosec // G304: the test's own temp folder
	feed, _ := os.ReadFile(filepath.Join(dir, "feed.atom"))   //nolint:gosec // G304: the test's own temp folder
	if !strings.Contains(string(page), "<strong>fails</strong>") || !strings.Contains(string(feed), "Sign-in is down") {
		t.Error("the page or feed lacks the post")
	}

	for _, bad := range [][]string{
		{"--dir", dir, "--title", "x", "--components", "nope"},
		{"--dir", dir, "--title", "", "--components", "sign-in"},
		{"--dir", dir, "--title", "x", "--impact", "maintenance"},
		{"--dir", dir, "--title", "x", "--maintenance", "--starts", "2030-01-01T10:00:00Z"},
		{"--title", "x"},
	} {
		if code, _, _ := admin(nil, append([]string{"status", "post"}, bad...)...); code != 2 {
			t.Errorf("%v = %d, want 2", bad, code)
		}
	}
}

func TestStatusPostStoresThePostWhenTheDatabaseAnswers(t *testing.T) {
	url := databaseWithToken(t)
	dir := exportedCopy(t)
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey}
	code, out, errs := admin(env, "status", "post", "--dir", dir, "--title", "Patching", "--maintenance", "--components", "workspaces",
		"--starts", time.Now().Add(time.Hour).Format(time.RFC3339), "--ends", time.Now().Add(2*time.Hour).Format(time.RFC3339))
	if code != 0 || strings.Contains(out, "only") {
		t.Fatalf("post = %d %q %q, want it stored", code, out, errs)
	}
	st, _ := status.ReadExport(dir)
	if len(st.Upcoming) != 1 || st.State != status.Operational {
		t.Errorf("upcoming = %+v, state %s; want the maintenance ahead and nothing changed yet", st.Upcoming, st.State)
	}

	ctx := context.Background()
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	posts, err := status.NewStore(pool).Incidents(ctx, time.Now().Add(-time.Hour))
	if err != nil || len(posts) != 1 || posts[0].ID != st.Upcoming[0].ID || posts[0].Impact != status.Maintenance {
		t.Errorf("stored = %+v (%v), want the same post", posts, err)
	}
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'status.incident_create'`).Scan(&events); err != nil || events != 1 {
		t.Errorf("audit events = %d (%v), want 1", events, err)
	}
}
