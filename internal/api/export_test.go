package api

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/klauspost/compress/zstd"
)

// exportIgloo is Bob's running igloo, with this export level in his policies.
func exportIgloo(t *testing.T, s *Server, pool *pgxpool.Pool, level string) (id string) {
	t.Helper()
	id, _ = downloadIgloo(t, s, pool, "on", approvalRules)
	if _, err := pool.Exec(t.Context(), `WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant',
			jsonb_build_object('features.file_download', 'on', 'features.export', $1::text)) RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`, level); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAnOwnerExportsTheirWorkOnceSomeoneApproves(t *testing.T) {
	s, pool := authServer(t)
	bob, dave, erin := signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "erin")
	id := exportIgloo(t, s, pool, "approval")
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	at := "/api/igloos/" + id + "/export"
	if c := decode[ExportChoices](t, call(s, http.MethodGet, at, bob)); !c.May || c.AsAdmin || c.Level != "approval" {
		t.Errorf("Bob's choices: %+v", c)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if rec := send(s, method, at, `{"reason":"mine"}`, dave); rec.Code != http.StatusNotFound {
			t.Errorf("Dave: %s = %d", method, rec.Code)
		}
	}
	if rec := send(s, http.MethodPost, at, `{"reason":" "}`, bob); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("no reason = %d %s", rec.Code, rec.Body)
	}

	rec := send(s, http.MethodPost, at, `{"reason":"Leaving the desk","without":["node_modules"]}`, bob)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("export = %d %s", rec.Code, rec.Body)
	}
	made := decode[DownloadRequest](t, rec)
	if made.Kind != DownloadRequestKindWork || made.Status != DownloadRequestStatusPreparing || made.Export != nil {
		t.Errorf("made %+v", made)
	}
	s.downloads.Wait()
	req := "/api/downloads/" + made.Id.String()
	got := decode[DownloadRequest](t, call(s, http.MethodGet, req, dave))
	if got.Status != DownloadRequestStatusPending || len(got.Files) != 1 || got.Files[0].Path != "igloo-bobs-on-work.tar.zst" || got.Export == nil ||
		got.Export.Files != 4 || got.Export.LeftOut != 1 || got.Export.LeftOutFirst[0].Path != "config/.env" || !slices.Equal(got.Export.Without, []string{"node_modules"}) ||
		len(got.Findings) != 1 || got.Findings[0].File != "results/curve.py" {
		t.Fatalf("ready %+v", got)
	}
	if c := decode[ExportChoices](t, call(s, http.MethodGet, at, bob)); c.May || deref(c.Code) != ExportChoicesCodeAlreadyAsked {
		t.Errorf("Bob's choices while he waits: %+v", c)
	}
	if rec := send(s, http.MethodPost, at, `{"reason":"again"}`, bob); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "already_asked" {
		t.Errorf("again = %d %s", rec.Code, rec.Body)
	}

	if todo := decode[ListApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals", dave)); len(todo.Approvals) != 1 || todo.Approvals[0].Kind != ApprovalKindExport || todo.Approvals[0].Subject != "bobs-on" {
		t.Errorf("Dave's approvals: %+v", todo)
	}
	type manifest struct {
		Files []ManifestFile
		Next  *int64
	}
	if m := decode[manifest](t, call(s, http.MethodGet, req+"/manifest", dave)); len(m.Files) != 5 || m.Next != nil || deref(m.Files[0].LeftOut) == "" || deref(m.Files[1].Sha256) == "" {
		t.Errorf("manifest %+v", m)
	}
	if m := decode[manifest](t, call(s, http.MethodGet, req+"/manifest?left_out=true", bob)); len(m.Files) != 1 || m.Files[0].Path != "config/.env" {
		t.Errorf("left out %+v", m)
	}
	if rec := call(s, http.MethodGet, req+"/manifest?after=1", bob); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("the middle of a line = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, req+"/manifest", erin); rec.Code != http.StatusNotFound {
		t.Errorf("someone else's manifest = %d", rec.Code)
	}

	if rec := send(s, http.MethodPost, req+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	rec = call(s, http.MethodGet, req+"/file", bob)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Disposition"), "igloo-bobs-on-work.tar.zst") {
		t.Fatalf("file = %d %v", rec.Code, rec.Header())
	}
	zr, err := zstd.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var names []string
	for tr := tar.NewReader(zr); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
	if want := []string{"notebooks/analysis.ipynb", "notes.md", "results/curve.py", "results/summary.csv"}; !slices.Equal(names, want) {
		t.Errorf("unpacked %v", names)
	}
	if rec := call(s, http.MethodGet, req+"/file", bob); rec.Code != http.StatusGone {
		t.Errorf("a second time = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, req+"/manifest", dave); rec.Code != http.StatusGone {
		t.Errorf("the manifest after it is deleted = %d", rec.Code)
	}

	for _, action := range []string{"export.request", "export.ready", "export.approve", "export.file"} {
		if d := auditDetails(t, pool, action); d["igloo"] != id || d["justification"] != "Leaving the desk" || action != "export.request" && (d["file_count"] != 4.0 || d["left_out"] != 1.0) {
			t.Errorf("%s: %v", action, d)
		}
	}
}

func TestStaffExportSomeonesWorkWithAReason(t *testing.T) {
	s, pool := authServer(t)
	bob, jane, erin := signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "jane"), signIn(t, s, "microsoft", "erin")
	id := exportIgloo(t, s, pool, "admin_only")
	own, admin := "/api/igloos/"+id+"/export", "/api/admin/igloos/"+id+"/export"
	if c := decode[ExportChoices](t, call(s, http.MethodGet, own, bob)); c.May || deref(c.Code) != "export_admin_only" {
		t.Errorf("Bob's choices: %+v", c)
	}
	if rec := send(s, http.MethodPost, own, `{"reason":"mine"}`, bob); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "export_admin_only" {
		t.Errorf("Bob = %d %s", rec.Code, rec.Body)
	}
	if c := decode[ExportChoices](t, call(s, http.MethodGet, own, jane)); !c.May || !c.AsAdmin {
		t.Errorf("Jane's choices: %+v", c)
	}
	if c := decode[ExportChoices](t, call(s, http.MethodGet, own, erin)); c.May { // an auditor sees igloos, and exports none
		t.Errorf("Erin's choices: %+v", c)
	}
	body := `{"reason":"Bob left; Yara takes over"}`
	if rec := send(s, http.MethodPost, own, body, jane); rec.Code != http.StatusForbidden {
		t.Errorf("Jane, as if it were hers = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, admin, body, erin); rec.Code != http.StatusForbidden {
		t.Errorf("Erin = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, admin, body, jane); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "step_up_required" {
		t.Errorf("an old sign-in = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now()`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, admin, body, jane)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("Jane = %d %s", rec.Code, rec.Body)
	}
	s.downloads.Wait()
	req := "/api/downloads/" + decode[DownloadRequest](t, rec).Id.String()
	if got := decode[DownloadRequest](t, call(s, http.MethodGet, req, jane)); got.Status != DownloadRequestStatusApproved || deref(got.UsesLeft) != 1 {
		t.Errorf("ready %+v", got)
	}
	if rec := call(s, http.MethodGet, req+"/file", bob); rec.Code != http.StatusNotFound {
		t.Errorf("Bob takes it = %d", rec.Code)
	}
	if n := notices(t, s, bob, "").Notifications; len(n) != 1 || n[0].Kind != "igloo.exported" || !strings.Contains(n[0].Body, "Bob left; Yara takes over") || n[0].Title != "Jane Jones exported the work of your igloo bobs-on" {
		t.Errorf("Bob was told %+v", n)
	}
	if d := auditDetails(t, pool, "export.request"); d["staff"] != true || d["owner"] != userID(t, pool, "Bob Brown") {
		t.Errorf("export.request: %v", d)
	}
}

// Under approval someone else decides on what staff take out of their own igloo.
func TestStaffDoNotApproveTheirOwnExport(t *testing.T) {
	s, pool := authServer(t)
	jane, _ := signIn(t, s, "microsoft", "jane"), signIn(t, s, "microsoft", "bob")
	id := exportIgloo(t, s, pool, "approval")
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET owner_id = $2 WHERE id = $1`, id, userID(t, pool, "Jane Jones")); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/igloos/"+id+"/export", `{"reason":"mine"}`, jane); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "own_igloo" {
		t.Errorf("Jane, as an admin = %d %s", rec.Code, rec.Body)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM download_requests`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d exports began, %v", n, err)
	}
}

func TestAnExportNeedsPlainDownloadsAndARunningIgloo(t *testing.T) {
	s, pool := authServer(t)
	bob, jane := signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "jane")
	id := exportIgloo(t, s, pool, "approval")
	own, admin := "/api/igloos/"+id+"/export", "/api/admin/igloos/"+id+"/export"
	set := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(why, code string, status int) {
		t.Helper()
		if c := decode[ExportChoices](t, call(s, http.MethodGet, own, bob)); c.May || string(deref(c.Code)) != code {
			t.Errorf("%s: choices %+v", why, c)
		}
		if rec := send(s, http.MethodPost, own, `{"reason":"x"}`, bob); rec.Code != status || decode[Error](t, rec).Error != code {
			t.Errorf("%s: Bob = %d %s", why, rec.Code, rec.Body)
		}
		if rec := send(s, http.MethodPost, admin, `{"reason":"x"}`, jane); rec.Code != status || decode[Error](t, rec).Error != code {
			t.Errorf("%s: Jane = %d %s", why, rec.Code, rec.Body)
		}
	}
	set(`UPDATE igloos SET status = 'stopped'`)
	refused("a stopped igloo", "not_running", http.StatusConflict)
	set(`UPDATE igloos SET status = 'running', network_cut_at = now()`)
	refused("an igloo cut off from the network", "kept", http.StatusConflict)
	set(`UPDATE igloos SET network_cut_at = NULL, settings_json = '{"features.file_download":"approval"}'`)
	refused("an igloo whose downloads need approval", "export_off", http.StatusForbidden)
	set(`UPDATE igloos SET settings_json = '{"features.file_download":"on"}'`)
	set(`UPDATE policies SET fields = fields || '{"features.file_download":"approval"}' WHERE name = 'All'`)
	refused("an owner whose downloads need approval", "export_off", http.StatusForbidden)
	set(`UPDATE policies SET fields = fields || '{"features.file_download":"on","features.export":"off"}' WHERE name = 'All'`)
	refused("exporting is off", "export_off", http.StatusForbidden)
}
