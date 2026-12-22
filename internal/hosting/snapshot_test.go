package hosting

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// folder is a Fetch that sends these files.
func folder(files map[string]string) Fetch {
	return func(context.Context, string, int64, int) (io.ReadCloser, error) {
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for name, body := range files {
			_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
			_, _ = tw.Write([]byte(body))
		}
		_ = tw.Close()
		return io.NopCloser(&buf), nil
	}
}

func TestAPublishedSnapshotIsServedFromSiteStorage(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Keys = keys
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "ops-docs", Type: "static_snapshot", Folder: "docs/site"})
	if err != nil {
		t.Fatal(err)
	}
	id := site.ID.String()
	v1 := map[string]string{"index.html": "<h1>v1</h1>", "style.css": "body{}", "guide/index.html": "guide"}
	if _, _, err := f.svc.Publish(ctx, alice, id, "", folder(v1)); code(err) != "download_off" {
		t.Errorf("downloads off: %v", err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"features.file_download": "approval"}'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Publish(ctx, alice, id, "", folder(v1)); code(err) != "igloo_unavailable" {
		t.Errorf("approval without download approval set up: %v", err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"features.file_download": "on"}'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Publish(ctx, alice, id, "", folder(map[string]string{"index.html": "x", ".env": "TOKEN=1"})); code(err) != "folder" {
		t.Errorf("a dotfile from the agent: %v", err)
	}
	f.svc.Audit = audit.New(f.pool, nil)
	f.svc.DLP = func(context.Context, string) (func(string, []byte) []downloads.Finding, error) {
		return func(name string, body []byte) []downloads.Finding {
			if bytes.Contains(body, []byte("v1")) {
				return []downloads.Finding{{File: name, Rule: "test-rule", Line: 1, Masked: "v•"}}
			}
			return nil
		}, nil
	}
	got, _, err := f.svc.Publish(ctx, audit.Actor{Display: "Alice"}, id, "", folder(v1))
	if err == nil {
		var matches int
		qerr := f.pool.QueryRow(ctx, `SELECT (details_json->>'dlp_matches')::int FROM audit_events WHERE action = 'site.publish'`).Scan(&matches)
		if len(got.Warnings) != 1 || got.Warnings[0].File != "index.html" || matches != 1 || qerr != nil {
			t.Errorf("a DLP match: warnings %+v, audited %d (%v)", got.Warnings, matches, qerr)
		}
	}
	f.svc.Audit = nil
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "live" || got.LiveVersion.Int32 != 1 {
		t.Errorf("after publishing: %s v%d", got.State, got.LiveVersion.Int32)
	}
	var sealed []byte
	if err := f.pool.QueryRow(ctx, `SELECT sealed FROM site_blobs WHERE site_id = $1 LIMIT 1`, site.ID).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte("body{}")) || bytes.Contains(sealed, []byte("v1")) {
		t.Errorf("stored in the clear: %v", err)
	}

	row, _ := store.New(f.pool).SiteByID(ctx, site.ID)
	serve := func(path string) (int, string, string) {
		w := httptest.NewRecorder()
		f.svc.Snapshot(row).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://ops-docs.apps.firm.internal"+path, nil))
		return w.Code, w.Body.String(), w.Header().Get("Content-Type")
	}
	for path, want := range map[string]string{"/": "<h1>v1</h1>", "/style.css": "body{}", "/guide/": "guide", "/reports/q3": "<h1>v1</h1>"} {
		if c, body, _ := serve(path); c != 200 || body != want {
			t.Errorf("%s: %d %q", path, c, body)
		}
	}
	if c, _, ct := serve("/style.css"); c != 200 || !strings.HasPrefix(ct, "text/css") {
		t.Errorf("css type %q", ct)
	}
	if c, _, _ := serve("/missing.js"); c != 404 {
		t.Errorf("a missing file: %d", c)
	}

	if _, _, err := f.svc.Publish(ctx, alice, id, "", folder(map[string]string{"index.html": "<h1>v2</h1>", "style.css": "body{}", "new.txt": "n"})); err != nil {
		t.Fatal(err)
	}
	detail, err := f.svc.Detail(ctx, Site{Site: mustSite(t, f, site.ID.String())})
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Versions) != 2 || detail.Versions[0].Added != 1 || detail.Versions[0].Changed != 1 || detail.Versions[0].Removed != 1 {
		t.Errorf("versions = %+v", detail.Versions)
	}
	back, err := f.svc.Rollback(ctx, alice, id, 1)
	if err != nil || back.LiveVersion.Int32 != 1 {
		t.Fatalf("rollback: %v %v", err, back.LiveVersion)
	}
	row, _ = store.New(f.pool).SiteByID(ctx, site.ID)
	if c, body, _ := serve("/"); c != 200 || body != "<h1>v1</h1>" {
		t.Errorf("after rollback: %d %q", c, body)
	}
	if _, err := f.svc.Rollback(ctx, alice, id, 9); code(err) != "version" {
		t.Errorf("an unknown version: %v", err)
	}
	// A browser that already has the file costs no read of it: it is answered
	// with the stored file gone.
	w := httptest.NewRecorder()
	f.svc.Snapshot(row).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://ops-docs.apps.firm.internal/", nil))
	etag := w.Header().Get("ETag")
	if _, err := f.pool.Exec(ctx, `DELETE FROM site_blobs WHERE site_id = $1`, site.ID); err != nil {
		t.Fatal(err)
	}
	for _, have := range []string{etag, `"other", W/` + etag} {
		r := httptest.NewRequest(http.MethodGet, "https://ops-docs.apps.firm.internal/", nil)
		r.Header.Set("If-None-Match", have)
		w = httptest.NewRecorder()
		f.svc.Snapshot(row).ServeHTTP(w, r)
		if w.Code != http.StatusNotModified || w.Header().Get("ETag") != etag || w.Body.Len() != 0 {
			t.Errorf("If-None-Match %s: %d %q", have, w.Code, w.Header().Get("ETag"))
		}
	}
	if err := f.svc.Revoke(ctx, alice, id, "done"); err != nil {
		t.Fatal(err)
	}
	var left int
	_ = f.pool.QueryRow(ctx, `SELECT count(*) FROM site_blobs WHERE site_id = $1`, site.ID).Scan(&left)
	if left != 0 {
		t.Errorf("%d files kept after the site ended", left)
	}
}

func mustSite(t *testing.T, f *fixture, id string) store.Site {
	t.Helper()
	s, _, err := f.svc.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return s.Site
}

// Requests for one large file at the same time hold one copy of it.
func TestRequestsForOneFileShareItsCopy(t *testing.T) {
	var c snapshots
	var loads atomic.Int32
	going := make(chan struct{})
	load := func() ([]byte, error) {
		loads.Add(1)
		<-going
		return []byte("big"), nil
	}
	got := make(chan func(), 3)
	for range 3 {
		go func() {
			body, release, err := c.body("site/sum", true, load)
			if err != nil || string(body) != "big" {
				t.Errorf("%q %v", body, err)
			}
			got <- release
		}()
	}
	for joined := 0; joined < 3; time.Sleep(time.Millisecond) {
		c.mu.Lock()
		if b := c.open["site/sum"]; b != nil {
			joined = b.users
		}
		c.mu.Unlock()
	}
	close(going)
	for range 3 {
		(<-got)()
	}
	if n := loads.Load(); n != 1 || len(c.open) != 0 {
		t.Errorf("%d loads, %d copies still held", n, len(c.open))
	}
}

// Spec §24.2: a snapshot follows the site's index file and fallback too.
func TestASnapshotFollowsTheSitesIndexAndFallback(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Keys = keys
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"features.file_download": "on"}'`); err != nil {
		t.Fatal(err)
	}
	draft := Draft{Name: "ops-docs", Type: "static_snapshot", Folder: "docs", IndexFile: "../x"}
	if _, err := f.svc.Create(ctx, alice, f.igloo, draft); code(err) != "index_file" {
		t.Errorf("a path as the index: %v", err)
	}
	draft.IndexFile, draft.NoFallback = "home.html", true
	site, err := f.svc.Create(ctx, alice, f.igloo, draft)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Publish(ctx, alice, site.ID.String(), "", folder(map[string]string{"home.html": "home", "guide/home.html": "guide"})); err != nil {
		t.Fatal(err)
	}
	h := f.svc.Snapshot(mustSite(t, f, site.ID.String()))
	for path, want := range map[string]string{"/": "200 home", "/guide/": "200 guide", "/reports/q3": "404"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "https://ops-docs.apps.firm.internal"+path, nil))
		if got := fmt.Sprint(w.Code); w.Code == 200 && got+" "+w.Body.String() != want || w.Code != 200 && got != want {
			t.Errorf("%s: %d %q", path, w.Code, w.Body.String())
		}
	}
}
