package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// snapshotSite is Bob's snapshot site in his running igloo, whose downloads
// need approval by Dave, his line manager.
func snapshotSite(t *testing.T, s *Server, pool *pgxpool.Pool, bob *http.Cookie, rules string) (site Site, igloo, staging string) {
	t.Helper()
	signIn(t, s, "microsoft", "alice") // whose igloo sets hosting up
	hostingIgloo(t, s, pool)
	if _, err := pool.Exec(t.Context(), `UPDATE settings SET value_json = '["static_snapshot"]' WHERE key = 'hosting.site_types'`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	igloo, staging = downloadIgloo(t, s, pool, "approval", rules)
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.hosting.Keys = keys
	s.hosting.Ask, s.downloads.Publish = s.downloads.Submit, s.hosting.PublishApproved
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name = 'Dave Diaz') WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/igloos/"+igloo+"/sites", `{"name":"ops-docs","type":"static_snapshot","folder":"docs"}`, bob)
	if rec.Code != http.StatusCreated {
		t.Fatalf("site = %d %s", rec.Code, rec.Body)
	}
	return decode[Site](t, rec), igloo, staging
}

func TestPublishingASiteWaitsForDownloadApproval(t *testing.T) {
	s, pool := authServer(t)
	bob, dave := signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "dave")
	// Small clean downloads approve themselves, and .html is not a listed
	// type: neither applies to a site.
	rules := strings.Replace(approvalRules, `"self_approve_below_kb":0`, `"self_approve_below_kb":5000`, 1)
	site, _, staging := snapshotSite(t, s, pool, bob, rules)
	page, publish := "/api/sites/"+site.Id.String(), "/api/sites/"+site.Id.String()+"/publish"

	if rec := send(s, http.MethodPost, publish, "", bob); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "justification") {
		t.Fatalf("no reason = %d %s", rec.Code, rec.Body)
	}
	ask := func(why string) DownloadRequest {
		t.Helper()
		rec := send(s, http.MethodPost, publish, `{"justification":"`+why+`"}`, bob)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("publish = %d %s", rec.Code, rec.Body)
		}
		return decode[DownloadRequest](t, rec)
	}
	first := ask("Docs for the desk")
	if first.Status != "pending" || first.Site == nil || first.Site.Name != "ops-docs" || first.FileCount == 0 || len(first.Files) != first.FileCount {
		t.Fatalf("request = %+v", first)
	}
	if d := decode[SiteDetail](t, call(s, http.MethodGet, page, bob)); d.Waiting == nil || d.Waiting.Id != first.Id || len(d.Versions) != 0 || d.PublishLevel == nil || *d.PublishLevel != "approval" {
		t.Fatalf("the site page = %+v", d)
	}
	// A newer publish takes the place of the one that waits.
	second := ask("Docs again")
	if rec := send(s, http.MethodPost, "/api/downloads/"+first.Id.String()+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusConflict {
		t.Fatalf("approving a replaced request = %d %s", rec.Code, rec.Body)
	}
	todo := decode[ListApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals", dave))
	if len(todo.Approvals) != 1 || todo.Approvals[0].Kind != "publish" || todo.Approvals[0].Subject != "ops-docs" {
		t.Fatalf("Dave's approvals = %+v", todo)
	}
	// Dave sees where the files go, and who can open it.
	seen := decode[DownloadRequest](t, call(s, http.MethodGet, "/api/downloads/"+second.Id.String(), dave))
	if seen.Site == nil || seen.Site.Summary == nil || !strings.Contains(*seen.Site.Summary, "only Bob Brown") {
		t.Fatalf("what Dave reads = %+v", seen)
	}
	if rec := send(s, http.MethodPost, "/api/downloads/"+second.Id.String()+"/decision", `{"approve":true}`, bob); rec.Code == http.StatusOK {
		t.Fatal("Bob approved his own site")
	}
	if rec := send(s, http.MethodPost, "/api/downloads/"+second.Id.String()+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	d := decode[SiteDetail](t, call(s, http.MethodGet, page, bob))
	if d.Waiting != nil || d.Site.State != "live" || len(d.Versions) != 1 || d.Versions[0].Files != second.FileCount || d.Versions[0].CreatedBy != "Bob Brown" {
		t.Fatalf("after approval = %+v", d)
	}
	row, err := store.New(pool).SiteByID(t.Context(), pgtype.UUID{Bytes: site.Id, Valid: true})
	if err != nil {
		t.Fatal(err)
	}
	served := httptest.NewRecorder()
	s.hosting.Snapshot(row).ServeHTTP(served, httptest.NewRequest(http.MethodGet, "https://ops-docs.apps.firm.internal/", nil))
	if served.Code != http.StatusOK {
		t.Fatalf("the site = %d", served.Code)
	}
	// Approval gives no download link, and the staged files are gone.
	if rec := call(s, http.MethodGet, "/api/downloads/"+second.Id.String()+"/file", bob); rec.Code != http.StatusGone {
		t.Fatalf("downloading a site's files = %d", rec.Code)
	}
	if _, err := os.Stat(staging + "/" + second.Id.String()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the staged files are kept: %v", err)
	}
	var published int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'site.publish' AND details_json->>'request' = $1`, second.Id.String()).Scan(&published); err != nil || published != 1 {
		t.Fatalf("site.publish recorded %d times, %v", published, err)
	}
	var told string
	if err := pool.QueryRow(t.Context(), `SELECT title FROM notifications WHERE user_id = $1 AND kind = 'download.decided'`, userID(t, pool, "Bob Brown")).Scan(&told); err != nil || !strings.Contains(told, "is published") {
		t.Fatalf("Bob was told %q, %v", told, err)
	}

	// A rejected version changes nothing.
	third := ask("One more")
	if rec := send(s, http.MethodPost, "/api/downloads/"+third.Id.String()+"/decision", `{"approve":false,"comment":"Too much"}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("reject = %d %s", rec.Code, rec.Body)
	}
	if d := decode[SiteDetail](t, call(s, http.MethodGet, page, bob)); len(d.Versions) != 1 || d.Waiting != nil {
		t.Fatalf("after a rejection = %+v", d)
	}
	// Downloads switched off while it waited: approved, but not put online.
	fourth := ask("And again")
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET settings_json = settings_json || '{"features.file_download": "off"}' WHERE name LIKE 'bobs-%'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/downloads/"+fourth.Id.String()+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if d := decode[SiteDetail](t, call(s, http.MethodGet, page, bob)); len(d.Versions) != 1 {
		t.Fatalf("published although downloads are off = %+v", d)
	}
}

func TestAnApprovedSiteIsPublishedByTheSweepWhenItFailedAtFirst(t *testing.T) {
	s, pool := authServer(t)
	bob, dave := signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "dave")
	site, _, staging := snapshotSite(t, s, pool, bob, approvalRules)
	req := decode[DownloadRequest](t, send(s, http.MethodPost, "/api/sites/"+site.Id.String()+"/publish", `{"justification":"Docs"}`, bob))
	publish := s.downloads.Publish
	s.downloads.Publish = func(context.Context, downloads.Request, io.Reader) (string, error) {
		return "", errors.New("no database")
	}
	if rec := send(s, http.MethodPost, "/api/downloads/"+req.Id.String()+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	versions := func() int {
		t.Helper()
		return len(decode[SiteDetail](t, call(s, http.MethodGet, "/api/sites/"+site.Id.String(), bob)).Versions)
	}
	if versions() != 0 {
		t.Fatal("published although publishing failed")
	}
	s.downloads.Publish = publish
	// Files changed since they were approved never go online.
	kept, err := os.ReadFile(staging + "/" + req.Id.String() + "/0") //nolint:gosec // G304: the test's own temporary folder
	if err != nil {
		t.Fatal(err)
	}
	tamper := func(body []byte) {
		t.Helper()
		if err := os.WriteFile(staging+"/"+req.Id.String()+"/0", body, 0o600); err != nil { //nolint:gosec // G703: the test's own folder
			t.Fatal(err)
		}
		if err := s.downloads.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	tamper([]byte(strings.Repeat("x", len(kept))))
	if versions() != 0 {
		t.Fatal("other files than the approved ones went online")
	}
	tamper(kept)
	if versions() != 1 {
		t.Fatal("the sweep did not publish it")
	}
	s.downloads.Now = func() time.Time { return time.Now().Add(time.Minute) }
	if err := s.downloads.Sweep(t.Context()); err != nil || versions() != 1 {
		t.Fatalf("published twice, or %v", err)
	}
}
