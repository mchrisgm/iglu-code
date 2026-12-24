package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// approvalRules is a download_approval object as Bob's policies give it.
const approvalRules = `{"approvers":["line_manager"],"min_approvals":1,"self_approve_below_kb":0,"max_file_mb":50,
	"allowed_extensions":[".csv",".md",".py"],"blocked_extensions":[".env",".pem"],"dlp_scan":"secrets","dlp_patterns":[],
	"justification_required":true,"link_expiry_hours":24,"link_max_uses":1,"notify_owner_on_download":false}`

// downloadIgloo is Bob's running igloo on the mock agent, with downloads at
// level and Bob's rules, and a staging store in a temporary folder.
func downloadIgloo(t *testing.T, s *Server, pool *pgxpool.Pool, level, rules string) (id, staging string) {
	t.Helper()
	ctx := t.Context()
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, keys, 20000, 29999)
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return agentapi.Fake{} }
	staging = t.TempDir()
	s.downloads = downloads.New(pool, staging, func() time.Duration { return 72 * time.Hour })
	s.downloads.Holders, s.downloads.Audit = s.roles.HoldersOver, s.audit
	s.downloads.Notify = s.notify
	var r downloads.Rules
	if err := json.Unmarshal([]byte(rules), &r); err != nil {
		t.Fatal(err)
	}
	s.downloads.Policy = func(context.Context, string, string) (downloads.Rules, []string, error) { return r, nil, nil }
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, ip, settings_json)
		SELECT id, 'bobs-' || $1, 'running', '10.77.0.9', jsonb_build_object('features.file_download', $1::text)
		FROM users WHERE display_name = 'Bob Brown' RETURNING id::text`, level).Scan(&id); err != nil {
		t.Fatal(err)
	}
	sealed, err := keys.Seal([]byte("control"), []byte("igloos.agent_control_sealed:"+id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET agent_control_sealed = $2 WHERE id = $1", id, sealed); err != nil {
		t.Fatal(err)
	}
	return id, staging
}

func TestTheOwnerBrowsesTheWorkFolderAndAsksForFiles(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	dave := signIn(t, s, "microsoft", "dave")
	id, staging := downloadIgloo(t, s, pool, "approval", approvalRules)
	base := "/api/igloos/" + id + "/downloads"
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}

	top := decode[IglooFolder](t, call(s, http.MethodGet, base+"/files", bob))
	if top.Path != "." || len(top.Entries) != 4 || top.Entries[0].Name != "config" || top.Entries[2].Name != "notes.md" {
		t.Fatalf("work folder %+v", top)
	}
	if rec := call(s, http.MethodGet, base+"/files", dave); rec.Code != http.StatusNotFound {
		t.Errorf("someone else's igloo = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, base+"/files?path=nothing", bob); rec.Code != http.StatusNotFound {
		t.Errorf("no folder = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, base, `{"paths":["notes.md"]}`, bob); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "justification") {
		t.Errorf("no reason = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, base, `{"paths":["missing.txt"],"justification":"x"}`, bob); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a missing file = %d %s", rec.Code, rec.Body)
	}
	rec := send(s, http.MethodPost, base, `{"paths":["notes.md","results/summary.csv"],"justification":"Board pack"}`, bob)
	got := decode[DownloadRequest](t, rec)
	if rec.Code != http.StatusCreated || got.Status != "pending" || len(got.Files) != 2 || got.RequesterName != "Bob Brown" || got.Justification != "Board pack" {
		t.Fatalf("request = %d %s", rec.Code, rec.Body)
	}
	if f := got.Files[1]; f.Path != "results/summary.csv" || f.Size != 65 || len(f.Sha256) != 64 || f.Mime != "text/plain; charset=utf-8" {
		t.Errorf("staged file %+v", f)
	}
	if body, err := os.ReadFile(filepath.Join(staging, got.Id.String(), "1")); err != nil || !strings.HasPrefix(string(body), "desk,trades,pnl") { //nolint:gosec // G304: the test's own temporary folder
		t.Errorf("staging store holds %q %v", body, err)
	}
	if info, err := os.Stat(filepath.Join(staging, got.Id.String(), "0")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("staged mode %v %v", info, err)
	}
	rec = send(s, http.MethodPost, base, `{"paths":["config/.env","notes.md"],"justification":"x"}`, bob)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Error != "blocked" || e.Details == nil || (*e.Details)["blocked"] == nil {
		t.Errorf("a blocked type = %d %s", rec.Code, rec.Body)
	}
	if entries, _ := os.ReadDir(staging); len(entries) != 1 {
		t.Errorf("a blocked request left %d folders staged", len(entries))
	}
	secret := decode[DownloadRequest](t, send(s, http.MethodPost, base, `{"paths":["results/curve.py"],"justification":"x"}`, bob))
	if len(secret.Findings) != 1 || secret.Findings[0].Rule != "github-pat" || secret.Findings[0].Line != 4 || strings.Contains(secret.Findings[0].Masked, "8kQ2") {
		t.Errorf("findings %+v", secret.Findings)
	}
	if mine := decode[ListMyDownloads200JSONResponse](t, call(s, http.MethodGet, "/api/downloads", bob)); len(mine.Requests) != 2 {
		t.Errorf("mine %+v", mine)
	}
	erin := signIn(t, s, "microsoft", "erin")
	if rec := call(s, http.MethodGet, "/api/downloads/"+got.Id.String(), erin); rec.Code != http.StatusNotFound {
		t.Errorf("someone else's request = %d", rec.Code)
	}
	// Dave is Bob's line manager: the request waits in his approvals, with a notice.
	if me := decode[Me](t, call(s, http.MethodGet, "/api/me", dave)); me.Approvals != 2 {
		t.Errorf("Dave has %d to decide", me.Approvals)
	}
	if rec := call(s, http.MethodGet, "/api/downloads/"+got.Id.String(), dave); rec.Code != http.StatusOK {
		t.Errorf("the approver reads = %d", rec.Code)
	}
	// The approver sees what the scan found, without the secret itself.
	rec = call(s, http.MethodGet, "/api/downloads/"+secret.Id.String(), dave)
	if seen := decode[DownloadRequest](t, rec); len(seen.Findings) != 1 || seen.Findings[0].Rule != "github-pat" || seen.Findings[0].Masked == "" || strings.Contains(rec.Body.String(), "8kQ2") {
		t.Errorf("findings as the approver sees them: %+v", seen.Findings)
	}
	if todo := decode[ListDownloadApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals/downloads", dave)); len(todo.Requests) != 2 || todo.Requests[0].DecidedByMe == nil || *todo.Requests[0].DecidedByMe {
		t.Errorf("Dave's approvals %+v", todo)
	}
	if todo := decode[ListDownloadApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals/downloads", bob)); len(todo.Requests) != 0 {
		t.Errorf("Bob approves his own: %+v", todo)
	}
	var notices int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id WHERE n.kind = 'download.pending' AND u.display_name LIKE 'Dave%'`).Scan(&notices); err != nil || notices != 2 {
		t.Errorf("notices %d %v", notices, err)
	}
	var blockedEvents int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'download.blocked' AND outcome = 'denied'`).Scan(&blockedEvents); err != nil || blockedEvents != 1 {
		t.Errorf("blocked audited %d %v", blockedEvents, err)
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'download.request' AND details_json->'files'->0->>'path' = 'notes.md'`).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("audited %d %v", audited, err)
	}

	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET settings_json = settings_json || '{"features.file_download":"off"}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, base+"/files", bob); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "download_off" {
		t.Errorf("downloads off = %d %s", rec.Code, rec.Body)
	}
}

func TestSmallCleanRequestsApproveThemselvesAndOnModeOnlyWarns(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	self := strings.Replace(approvalRules, `"self_approve_below_kb":0`, `"self_approve_below_kb":1`, 1)
	id, _ := downloadIgloo(t, s, pool, "approval", self)
	base := "/api/igloos/" + id + "/downloads"

	// No line manager, and nobody else named: nobody could decide.
	if rec := send(s, http.MethodPost, base, `{"paths":["results/curve.py"],"justification":"x"}`, bob); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "no_approvers" {
		t.Errorf("no approvers = %d %s", rec.Code, rec.Body)
	}
	got := decode[DownloadRequest](t, send(s, http.MethodPost, base, `{"paths":["notes.md"],"justification":"x"}`, bob))
	if got.Status != "approved" || !got.AutoApproved || got.UsesLeft == nil || *got.UsesLeft != 1 || got.LinkExpiresAt == nil {
		t.Errorf("a small clean file %+v", got)
	}

	on, _ := downloadIgloo(t, s, pool, "on", approvalRules)
	warned := decode[DownloadRequest](t, send(s, http.MethodPost, "/api/igloos/"+on+"/downloads", `{"paths":["results/curve.py"]}`, bob))
	if warned.Status != "approved" || len(warned.Findings) != 1 {
		t.Errorf("on mode %+v", warned)
	}
	if rec := send(s, http.MethodPost, "/api/igloos/"+on+"/downloads", `{"paths":["config/.env"]}`, bob); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("on mode still blocks types = %d", rec.Code)
	}
}

func TestOnePersonCannotFillTheStagingStore(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	signIn(t, s, "microsoft", "dave")
	id, staging := downloadIgloo(t, s, pool, "approval", approvalRules)
	ctx, base := t.Context(), "/api/igloos/"+id+"/downloads"
	sql := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	sql(`UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Bob Brown'`)
	ask := func() *httptest.ResponseRecorder {
		return send(s, http.MethodPost, base, `{"paths":["notes.md"],"justification":"x"}`, bob)
	}
	refused := func(why string) {
		t.Helper()
		before, _ := os.ReadDir(staging)
		if rec := ask(); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "too_many" {
			t.Errorf("%s = %d %s", why, rec.Code, rec.Body)
		}
		if after, _ := os.ReadDir(staging); len(after) != len(before) {
			t.Errorf("%s left files: %d folders, then %d", why, len(before), len(after))
		}
	}

	for i := range 20 {
		if rec := ask(); rec.Code != http.StatusCreated {
			t.Fatalf("request %d = %d %s", i, rec.Code, rec.Body)
		}
	}
	refused("a 21st that waits")

	// Decided ones do not wait, but their files stay: 5 of the largest
	// requests the rules allow, 20 files of 50 MB each.
	sql(`UPDATE download_requests SET status = 'rejected', decided_at = now(), total_bytes = $1`, int64(5*20*50<<20)/20)
	refused("files past the limit")
	sql(`UPDATE download_requests SET status = 'approved', uses_left = 0, link_expires_at = now() + interval '1 day'`)
	if rec := ask(); rec.Code != http.StatusCreated {
		t.Errorf("after the files were taken = %d %s", rec.Code, rec.Body)
	}

	// Requests whose files are still coming have no row yet.
	bobID := userID(t, pool, "Bob Brown")
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	for range 3 {
		go func() {
			defer func() { done <- struct{}{} }()
			_, _ = s.downloads.Submit(ctx, downloads.Ask{IglooID: id, IglooName: "x", RequesterID: bobID, Settings: []byte(`{"features.file_download":"approval"}`),
				Paths: []string{"notes.md"}, Justification: "x"}, func(context.Context, []string, int64) (io.ReadCloser, error) {
				started <- struct{}{}
				<-release
				return nil, errors.New("gone")
			})
		}()
	}
	for range 3 {
		<-started
	}
	refused("a fourth at once")
	close(release)
	for range 3 {
		<-done
	}
	if rec := ask(); rec.Code != http.StatusCreated {
		t.Errorf("after they ended = %d %s", rec.Code, rec.Body)
	}
}

func TestApproversDecideAndTheLinkWorksOnceForTheRequester(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	dave := signIn(t, s, "microsoft", "dave")
	erin := signIn(t, s, "microsoft", "erin")
	two := strings.Replace(approvalRules, `"approvers":["line_manager"],"min_approvals":1`, `"approvers":["line_manager","user:`+userID(t, pool, "Erin Evans")+`"],"min_approvals":2`, 1)
	id, staging := downloadIgloo(t, s, pool, "approval", two)
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	base := "/api/igloos/" + id + "/downloads"
	req := decode[DownloadRequest](t, send(s, http.MethodPost, base, `{"paths":["notes.md","results/summary.csv"],"justification":"Board pack"}`, bob))
	at := "/api/downloads/" + req.Id.String()

	if rec := send(s, http.MethodPost, at+"/decision", `{"approve":true}`, bob); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "self_approval" {
		t.Errorf("self approval = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, at+"/file", bob); rec.Code != http.StatusGone {
		t.Errorf("a pending link = %d", rec.Code)
	}
	if pv := decode[DownloadPreview](t, call(s, http.MethodGet, at+"/files/1/preview", dave)); pv.Kind != "table" || pv.Rows == nil || len(*pv.Rows) != 4 || (*pv.Rows)[1][0] != "Rates" {
		t.Errorf("an approver's preview %+v", pv)
	}
	if rec := call(s, http.MethodGet, at+"/files/1/preview", signIn(t, s, "microsoft", "alice")); rec.Code != http.StatusNotFound {
		t.Errorf("a stranger's preview = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, at+"/files/7/preview", dave); rec.Code != http.StatusNotFound {
		t.Errorf("no such file = %d", rec.Code)
	}
	first := decode[DownloadRequest](t, send(s, http.MethodPost, at+"/decision", `{"approve":true,"comment":"fine"}`, dave))
	if first.Status != "pending" || first.Decisions == nil || len(*first.Decisions) != 1 {
		t.Errorf("one of two approvals %+v", first)
	}
	if rec := send(s, http.MethodPost, at+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusConflict {
		t.Errorf("the same approver twice = %d", rec.Code)
	}
	second := decode[DownloadRequest](t, send(s, http.MethodPost, at+"/decision", `{"approve":true}`, erin))
	if second.Status != "approved" || second.UsesLeft == nil || *second.UsesLeft != 1 {
		t.Fatalf("two approvals %+v", second)
	}
	if rec := call(s, http.MethodGet, at+"/file", dave); rec.Code != http.StatusNotFound {
		t.Errorf("the link in someone else's session = %d", rec.Code)
	}
	rec := call(s, http.MethodGet, at+"/file", bob)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment; filename=") {
		t.Fatalf("download = %d %v", rec.Code, rec.Header())
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil || len(zr.File) != 2 || zr.File[1].Name != "results/summary.csv" {
		t.Fatalf("zip %v %v", zr, err)
	}
	if rec := call(s, http.MethodGet, at+"/file", bob); rec.Code != http.StatusGone {
		t.Errorf("a used link = %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(staging, req.Id.String())); !os.IsNotExist(err) {
		t.Errorf("staged files kept after the last use: %v", err)
	}
	if rec := call(s, http.MethodGet, at+"/files/0/preview", dave); rec.Code != http.StatusGone {
		t.Errorf("a preview after the files went = %d", rec.Code)
	}

	// A rejection needs a reason and settles the request; files go after 7 days.
	other := decode[DownloadRequest](t, send(s, http.MethodPost, base, `{"paths":["notes.md"],"justification":"again"}`, bob))
	if rec := send(s, http.MethodPost, "/api/downloads/"+other.Id.String()+"/decision", `{"approve":false}`, dave); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a reject without a reason = %d", rec.Code)
	}
	if got := decode[DownloadRequest](t, send(s, http.MethodPost, "/api/downloads/"+other.Id.String()+"/decision", `{"approve":false,"comment":"not this one"}`, dave)); got.Status != "rejected" {
		t.Errorf("rejected %+v", got)
	}
	s.downloads.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	late := decode[DownloadRequest](t, send(s, http.MethodPost, base, `{"paths":["notes.md"],"justification":"late"}`, bob))
	s.downloads.Now = func() time.Time { return time.Now().Add(16 * 24 * time.Hour) }
	if err := s.downloads.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{other.Id.String(), late.Id.String()} {
		if _, err := os.Stat(filepath.Join(staging, r)); !os.IsNotExist(err) {
			t.Errorf("%s still staged: %v", r, err)
		}
	}
	if got := decode[DownloadRequest](t, call(s, http.MethodGet, "/api/downloads/"+late.Id.String(), bob)); got.Status != "expired" {
		t.Errorf("an undecided request after its time = %s", got.Status)
	}
	report := decode[GetDownloadReport200JSONResponse](t, call(s, http.MethodGet, "/api/admin/downloads/report", erin))
	if len(report.Rows) != 1 || report.Rows[0].GroupId != nil || report.Rows[0].Requests != 3 || report.Rows[0].ApprovalRate != 0.5 || report.Rows[0].Expired != 1 {
		t.Errorf("report %+v", report.Rows)
	}
	if rec := call(s, http.MethodGet, "/api/admin/downloads/report", bob); rec.Code != http.StatusForbidden {
		t.Errorf("a report for Bob = %d", rec.Code)
	}
	var events string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action IN ('download.approve','download.reject','download.file')`).Scan(&events); err != nil ||
		events != "download.approve,download.approve,download.file,download.reject" {
		t.Errorf("audited %q %v", events, err)
	}
}

// Staged files live on the instance that staged them. An instance that does
// not have them must not spend the link (spec §16.2 step 7).
func TestAMissingStagedFileDoesNotSpendTheLink(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	dave := signIn(t, s, "microsoft", "dave")
	id, staging := downloadIgloo(t, s, pool, "approval", approvalRules)
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	req := decode[DownloadRequest](t, send(s, http.MethodPost, "/api/igloos/"+id+"/downloads", `{"paths":["notes.md"],"justification":"Board pack"}`, bob))
	at := "/api/downloads/" + req.Id.String()
	if rec := send(s, http.MethodPost, at+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	// Past its time the link is refused, though it was never used (§16.2).
	s.downloads.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if rec := call(s, http.MethodGet, at+"/file", bob); rec.Code != http.StatusGone {
		t.Errorf("an expired link = %d", rec.Code)
	}
	s.downloads.Now = time.Now
	here, away := filepath.Join(staging, req.Id.String()), filepath.Join(staging, "elsewhere")
	if err := os.Rename(here, away); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, at+"/file", bob); rec.Code == http.StatusOK {
		t.Errorf("a download without its files = %d", rec.Code)
	}
	if got := decode[DownloadRequest](t, call(s, http.MethodGet, at, bob)); got.UsesLeft == nil || *got.UsesLeft != 1 {
		t.Errorf("the link was spent: %+v", got.UsesLeft)
	}
	if err := os.Rename(away, here); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, at+"/file", bob); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Errorf("the link on the right instance = %d", rec.Code)
	}
}

// Approvers are fixed when a request is made, so a barrier set up since keeps
// the approver from deciding it (spec §5.9).
func TestAnApproverAcrossABarrierSinceCannotDecide(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	dave := signIn(t, s, "microsoft", "dave")
	id, _ := downloadIgloo(t, s, pool, "approval", approvalRules)
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	req := decode[DownloadRequest](t, send(s, http.MethodPost, "/api/igloos/"+id+"/downloads", `{"paths":["notes.md"],"justification":"Board pack"}`, bob))
	s.downloads.Across = func(context.Context, string, string) (bool, error) { return true, nil }
	if rec := send(s, http.MethodPost, "/api/downloads/"+req.Id.String()+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusNotFound {
		t.Errorf("a barred approver decides: %d %s", rec.Code, rec.Body)
	}
	if todo := decode[ListDownloadApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals/downloads", dave)); len(todo.Requests) != 0 {
		t.Errorf("a barred approver is listed the request: %+v", todo)
	}
	if me := decode[Me](t, call(s, http.MethodGet, "/api/me", dave)); me.Approvals != 0 {
		t.Errorf("a barred approver counts %d to decide", me.Approvals)
	}
	for _, path := range []string{"", "/files/0/preview"} {
		if rec := call(s, http.MethodGet, "/api/downloads/"+req.Id.String()+path, dave); rec.Code != http.StatusNotFound {
			t.Errorf("a barred approver reads %q: %d %s", path, rec.Code, rec.Body)
		}
	}
	s.downloads.Across = nil
	if rec := send(s, http.MethodPost, "/api/downloads/"+req.Id.String()+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK {
		t.Errorf("the same approver without a barrier: %d %s", rec.Code, rec.Body)
	}
}

// downloads.approve_any decides requests whose policy names someone else, for
// the people in its scope and never one's own (spec §4.1).
func TestHelpdeskDecidesAnyDownloadInItsScope(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	jane := signIn(t, s, "microsoft", "jane") // helpdesk
	signIn(t, s, "microsoft", "dave")
	id, _ := downloadIgloo(t, s, pool, "approval", approvalRules)
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	ask := func() string {
		return "/api/downloads/" + decode[DownloadRequest](t, send(s, http.MethodPost, "/api/igloos/"+id+"/downloads", `{"paths":["notes.md"],"justification":"Board pack"}`, bob)).Id.String()
	}
	at := ask()
	if me := decode[Me](t, call(s, http.MethodGet, "/api/me", jane)); me.Approvals != 1 {
		t.Errorf("helpdesk counts %d to decide, want 1", me.Approvals)
	}
	if todo := decode[ListDownloadApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals/downloads", jane)); len(todo.Requests) != 1 {
		t.Errorf("helpdesk's approvals: %+v", todo)
	}
	if rec := call(s, http.MethodGet, at+"/files/0/preview", jane); rec.Code != http.StatusOK {
		t.Errorf("helpdesk's preview = %d", rec.Code)
	}
	if got := decode[DownloadRequest](t, send(s, http.MethodPost, at+"/decision", `{"approve":true}`, jane)); got.Status != "approved" {
		t.Errorf("helpdesk's approval: %+v", got)
	}
	// Held for a cost centre Bob is not in, it reaches nothing of his.
	at = ask()
	if _, err := pool.Exec(t.Context(), `UPDATE role_assignments SET scope_json = '{"type":"cost_centres","values":["CC-none"]}'
		WHERE role_id = (SELECT id FROM roles WHERE name = 'helpdesk')`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, at+"/decision", `{"approve":true}`, jane); rec.Code != http.StatusNotFound {
		t.Errorf("out of scope = %d %s", rec.Code, rec.Body)
	}
	if todo := decode[ListDownloadApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals/downloads", jane)); len(todo.Requests) != 0 {
		t.Errorf("out of scope, helpdesk is listed %+v", todo)
	}
}

// Suspension ends a person's waiting requests and unused links, and deletes
// their staged files (spec §4).
func TestSuspensionEndsAPersonsDownloads(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	dave := signIn(t, s, "microsoft", "dave")
	id, staging := downloadIgloo(t, s, pool, "approval", approvalRules)
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	var asked []string
	for range 2 {
		asked = append(asked, decode[DownloadRequest](t, send(s, http.MethodPost, "/api/igloos/"+id+"/downloads", `{"paths":["notes.md"],"justification":"Board pack"}`, bob)).Id.String())
	}
	if rec := send(s, http.MethodPost, "/api/downloads/"+asked[0]+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if err := s.downloads.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := decode[DownloadRequest](t, call(s, http.MethodGet, "/api/downloads/"+asked[1], dave)); got.Status != "pending" {
		t.Fatalf("before the suspension: %s", got.Status)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	if err := s.downloads.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, r := range asked {
		if got := decode[DownloadRequest](t, call(s, http.MethodGet, "/api/downloads/"+r, dave)); got.Status != "expired" {
			t.Errorf("request %s is %s, want expired", r, got.Status)
		}
		if _, err := os.Stat(filepath.Join(staging, r)); !os.IsNotExist(err) {
			t.Errorf("%s still staged: %v", r, err)
		}
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'download.cancel' AND details_json ->> 'reason' = 'suspended'`).Scan(&audited); err != nil || audited != 2 {
		t.Errorf("audited %d %v", audited, err)
	}
}

func TestARequestNeedingMoreApprovalsThanThereAreApproversIsRefused(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	signIn(t, s, "microsoft", "dave")
	two := strings.Replace(approvalRules, `"min_approvals":1`, `"min_approvals":2`, 1)
	id, staging := downloadIgloo(t, s, pool, "approval", two)
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/igloos/"+id+"/downloads", `{"paths":["notes.md"],"justification":"x"}`, bob)
	if e := decode[Error](t, rec); rec.Code != http.StatusConflict || e.Error != "no_approvers" || !strings.Contains(e.Message, "2 approvals") {
		t.Errorf("one approver for two approvals = %d %s", rec.Code, rec.Body)
	}
	if entries, _ := os.ReadDir(staging); len(entries) != 0 {
		t.Errorf("a refused request left %d folders staged", len(entries))
	}
}

func TestFilesOnDrivesAreTakenOnlyWhereThePolicyAllowsIt(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	signIn(t, s, "microsoft", "dave")
	id, _ := downloadIgloo(t, s, pool, "approval", approvalRules)
	base := "/api/igloos/" + id + "/downloads"
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	const file = "@drives/research/q3.csv"
	ask := `{"paths":["` + file + `"],"justification":"Board pack"}`
	if top := decode[IglooFolder](t, call(s, http.MethodGet, base+"/files", bob)); slices.ContainsFunc(folderNames(top), func(n string) bool { return n == "@drives" }) {
		t.Errorf("drives listed without the policy: %v", folderNames(top))
	}
	for _, p := range []string{"@drives", "./@drives/research", "x/../@drives/research"} {
		if rec := call(s, http.MethodGet, base+"/files?path="+url.QueryEscape(p), bob); rec.Code != http.StatusForbidden {
			t.Errorf("listing %s without the policy = %d %s", p, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodPost, base, ask, bob); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "drives") {
		t.Errorf("asking for a drive's file without the policy = %d %s", rec.Code, rec.Body)
	}

	if _, err := pool.Exec(t.Context(), `WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Drive downloads', 'grant',
		'{"data.download_from_drives": true}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	if top := decode[IglooFolder](t, call(s, http.MethodGet, base+"/files", bob)); !slices.Contains(folderNames(top), "@drives") {
		t.Errorf("drives not listed: %v", folderNames(top))
	}
	if got := decode[IglooFolder](t, call(s, http.MethodGet, base+"/files?path=@drives/research", bob)); !slices.Equal(folderNames(got), []string{"q3.csv"}) {
		t.Errorf("drive folder %+v", got)
	}
	if rec := send(s, http.MethodPost, base, ask, bob); rec.Code != http.StatusCreated || decode[DownloadRequest](t, rec).Files[0].Path != file {
		t.Errorf("asking for a drive's file = %d %s", rec.Code, rec.Body)
	}
}

func folderNames(f IglooFolder) (out []string) {
	for _, e := range f.Entries {
		out = append(out, e.Name)
	}
	return out
}
