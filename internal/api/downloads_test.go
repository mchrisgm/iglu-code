package api

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// approvalRules is a download_approval object as an igloo holds it.
const approvalRules = `{"approvers":["line_manager"],"min_approvals":1,"self_approve_below_kb":0,"max_file_mb":50,
	"allowed_extensions":[".csv",".md",".py"],"blocked_extensions":[".env",".pem"],"dlp_scan":"secrets","dlp_patterns":[],
	"justification_required":true,"link_expiry_hours":24,"link_max_uses":1,"notify_owner_on_download":false}`

// downloadIgloo is Bob's running igloo on the mock agent, with downloads at
// level and rules, and a staging store in a temporary folder.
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
	s.downloads = downloads.New(pool, staging, 72*time.Hour)
	s.downloads.Notify = notify.New(pool)
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, ip, settings_json)
		SELECT id, 'bobs-' || $1, 'running', '10.77.0.9', jsonb_build_object('features.file_download', $1::text, 'features.download_approval', $2::jsonb)
		FROM users WHERE display_name = 'Bob Brown' RETURNING id::text`, level, rules).Scan(&id); err != nil {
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
	if top.Path != "." || len(top.Entries) != 3 || top.Entries[0].Name != "config" || top.Entries[1].Name != "notes.md" {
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
	if body, err := os.ReadFile(filepath.Join(staging, got.Id.String(), "1")); err != nil || !strings.HasPrefix(string(body), "desk,trades,pnl") {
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
	if rec := call(s, http.MethodGet, "/api/downloads/"+got.Id.String(), dave); rec.Code != http.StatusOK {
		t.Errorf("the approver reads = %d", rec.Code)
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
