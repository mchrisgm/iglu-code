package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// fullIgloo is Alice's stopped igloo alpha, on a cluster with an export
// storage and with this export level in everyone's policies.
func fullIgloo(t *testing.T, s *Server, pool *pgxpool.Pool, level string) (id string, fake *proxmox.Fake) {
	t.Helper()
	id = copyIgloo(t, s, pool, "off")
	fake = proxmox.NewFake(9000)
	upid, err := fake.Clone(t.Context(), proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-alpha"})
	if err == nil {
		err = fake.Wait(t.Context(), upid)
	}
	if err != nil {
		t.Fatal(err)
	}
	fake.AddBackupStorage("exports", false)
	for _, sql := range []string{
		`UPDATE igloos SET settings_json = settings_json || '{"features.file_download": "on"}'`,
		`UPDATE policies SET fields = fields || jsonb_build_object('features.file_download', 'on', 'features.export', '` + level + `') WHERE name = 'All'`,
		`INSERT INTO settings (key, value_json) VALUES ('igloos.export_storage', '"exports"')`,
		`INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
			VALUES ('` + proxmox.FakeNode + `', true, 64, 262144, 1000, 0, now(), now(), '{exports}', '{}')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	config := settings.New(pool)
	if err := config.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	s.settings, s.igloos.Settings, s.igloos.Notices = config, config, notify.New(pool)
	return id, fake
}

func TestAnAdminExportsAnIglooAndImportsItForSomeoneElse(t *testing.T) {
	s, pool := authServer(t)
	alice, dave, jane, carol := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "jane"), signIn(t, s, "microsoft", "carol")
	id, fake := fullIgloo(t, s, pool, "admin_only")
	daveID := userID(t, pool, "Dave Diaz")

	choices, at := "/api/igloos/"+id+"/export", "/api/admin/igloos/"+id+"/full-export"
	if c := decode[ExportChoices](t, call(s, http.MethodGet, choices, carol)); c.Full == nil || !c.Full.May || c.Full.Stops {
		t.Errorf("Carol's choices: %+v", c)
	}
	if c := decode[ExportChoices](t, call(s, http.MethodGet, choices, jane)); c.Full != nil {
		t.Errorf("Jane, who may export work folders alone: %+v", c.Full)
	}
	for who, cookie := range map[string]*http.Cookie{"Jane": jane, "Alice": alice} {
		if rec := send(s, http.MethodPost, at, `{"reason":"x"}`, cookie); rec.Code != http.StatusForbidden {
			t.Errorf("%s exporting = %d", who, rec.Code)
		}
		if rec := call(s, http.MethodGet, "/api/admin/exports", cookie); rec.Code != http.StatusForbidden {
			t.Errorf("%s listing = %d", who, rec.Code)
		}
	}
	if rec := send(s, http.MethodPost, at, `{"reason":" "}`, carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("no reason = %d %s", rec.Code, rec.Body)
	}
	rec := send(s, http.MethodPost, at, `{"reason":"Alice leaves"}`, carol)
	if rec.Code != http.StatusAccepted || decode[Igloo](t, rec).Status != "saving" {
		t.Fatalf("export = %d %s", rec.Code, rec.Body)
	}
	if status := settled(t, pool, id, "saving"); status != "stopped" {
		t.Errorf("afterwards it is %s", status)
	}
	if n := notices(t, s, alice, "").Notifications; len(n) != 1 || n[0].Title != "Carol Clark is exporting your whole igloo alpha" || !strings.Contains(n[0].Body, "Alice leaves") {
		t.Errorf("Alice was told %+v", n)
	}
	if n := notices(t, s, carol, "").Notifications; len(n) != 1 || n[0].Title != "The export of alpha is ready" || n[0].Link != "/admin/exports" {
		t.Errorf("Carol was told %+v", n)
	}
	if d := auditDetails(t, pool, "igloo.export"); d["reason"] != "Alice leaves" || d["export"] == "" || d["owner"] != userID(t, pool, "Alice Adams") {
		t.Errorf("igloo.export: %v", d)
	}
	list := decode[IglooExports](t, call(s, http.MethodGet, "/api/admin/exports", carol))
	if len(list.Exports) != 1 || list.Storage != "exports" || list.Problem != nil || len(list.UnreachableNodes) != 0 {
		t.Fatalf("exports %+v", list)
	}
	e := list.Exports[0]
	if e.Status != IglooExportStatusReady || deref(e.Igloo) != "alpha" || e.Owner.Name != "Alice Adams" || e.By.Name != "Carol Clark" || deref(e.Template) != "base 1" || deref(e.DiskGb) != 8 || e.Bytes == 0 {
		t.Errorf("export of %q (%s, %d GB, %d bytes) by %s for %s: %s", deref(e.Igloo), deref(e.Template), deref(e.DiskGb), e.Bytes, e.By.Name, e.Owner.Name, e.Status)
	}

	body := func(more string) string {
		return `{"file":"` + e.File + `","node":"` + e.Node + `","owner":"` + daveID + `","name":"alpha-again","reason":"Dave takes over"` + more + `}`
	}
	for what, b := range map[string]string{
		"a file that is not there":         strings.Replace(body(""), e.File, "exports:backup/ct/1/x", 1),
		"another storage's file":           strings.Replace(body(""), e.File, "pbs:backup/ct/20001/2026-12-17T02:14:00Z", 1),
		"a template for a known export":    body(`,"template_id":"base","template_version":"1"`),
		"no reason":                        strings.Replace(body(""), "Dave takes over", " ", 1),
		"a person there is no account for": strings.Replace(body(""), daveID, id, 1),
	} {
		if rec := send(s, http.MethodPost, "/api/admin/exports/import", b, carol); rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("importing with %s = %d %s", what, rec.Code, rec.Body)
		}
	}
	rec = send(s, http.MethodPost, "/api/admin/exports/import", body(""), carol)
	made := decode[Igloo](t, rec)
	if rec.Code != http.StatusAccepted || made.OwnerId.String() != daveID || made.Name != "alpha-again" || fmt.Sprint(made.Settings["igloos.cores"]) != "4" || fmt.Sprint(made.Settings["igloos.disk_gb"]) != "10" {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	if n := notices(t, s, dave, "").Notifications; len(n) != 1 || n[0].Title != "Carol Clark gave you the igloo alpha-again" || !strings.Contains(n[0].Body, "an export of alpha") || !strings.Contains(n[0].Body, "Dave takes over") || n[0].Link != "/igloos/"+made.Id.String() {
		t.Errorf("Dave was told %+v", n)
	}
	if n := notices(t, s, alice, "").Notifications; len(n) != 2 || n[0].Title != "Carol Clark made an igloo for someone else from your igloo alpha" {
		t.Errorf("Alice was told %+v", n)
	}

	// While it is built from the file, that stays.
	gone := "/api/admin/exports/" + e.Id.String()
	if rec := send(s, http.MethodDelete, gone, "", jane); rec.Code != http.StatusForbidden {
		t.Errorf("Jane deleting = %d", rec.Code)
	}
	if rec := send(s, http.MethodDelete, gone, "", carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "in_use" {
		t.Errorf("deleting it while it is used = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET status = 'stopped' WHERE name = 'alpha-again'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodDelete, gone, "", carol); rec.Code != http.StatusNoContent {
		t.Errorf("deleting = %d %s", rec.Code, rec.Body)
	}
	if left, _ := fake.Backups(t.Context(), proxmox.FakeNode, "exports", 0); len(left) != 0 {
		t.Errorf("its file stays: %+v", left)
	}
	if rec := send(s, http.MethodDelete, gone, "", carol); rec.Code != http.StatusNotFound {
		t.Errorf("deleting it again = %d", rec.Code)
	}
}

func TestAWholeIglooStaysWhileExportingIsOff(t *testing.T) {
	s, pool := authServer(t)
	signIn(t, s, "microsoft", "alice")
	carol := signIn(t, s, "microsoft", "carol")
	id, _ := fullIgloo(t, s, pool, "off")
	at := "/api/admin/igloos/" + id + "/full-export"
	if c := decode[ExportChoices](t, call(s, http.MethodGet, "/api/igloos/"+id+"/export", carol)); c.Full == nil || c.Full.May || deref(c.Full.Why) == "" {
		t.Errorf("choices %+v", c.Full)
	}
	if rec := send(s, http.MethodPost, at, `{"reason":"x"}`, carol); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "export_off" {
		t.Errorf("export = %d %s", rec.Code, rec.Body)
	}
	for _, sql := range []string{`UPDATE policies SET fields = fields || '{"features.export": "admin_only"}' WHERE name = 'All'`, `UPDATE settings SET value_json = '""' WHERE key = 'igloos.export_storage'`} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, at, `{"reason":"x"}`, carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "no_export_storage" {
		t.Errorf("with no storage = %d %s", rec.Code, rec.Body)
	}
	if list := decode[IglooExports](t, call(s, http.MethodGet, "/api/admin/exports", carol)); list.Storage != "" || deref(list.Problem) == "" || len(list.Exports) != 0 {
		t.Errorf("the list with no storage: %+v", list)
	}
}

func TestAFileFromElsewhereIsImportedOnceItsTemplateIsNamed(t *testing.T) {
	s, pool := authServer(t)
	signIn(t, s, "microsoft", "alice")
	carol := signIn(t, s, "microsoft", "carol")
	_, fake := fullIgloo(t, s, pool, "off")
	fake.BackUp(20001, "exports", time.Now().Add(-24*time.Hour))
	list := decode[IglooExports](t, call(s, http.MethodGet, "/api/admin/exports", carol))
	if len(list.Exports) != 1 || list.Exports[0].Status != IglooExportStatusFound || list.Exports[0].Id != nil || list.Exports[0].Owner != nil {
		t.Fatalf("exports %+v", list.Exports)
	}
	body := func(more string) string {
		return `{"file":"` + list.Exports[0].File + `","node":"` + list.Exports[0].Node + `","owner":"` + userID(t, pool, "Carol Clark") + `","name":"from-afar","reason":"From the old site"` + more + `}`
	}
	if rec := send(s, http.MethodPost, "/api/admin/exports/import", body(""), carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("with no template = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/exports/import", body(`,"template_id":"base","template_version":"0.9"`), carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "template_gone" {
		t.Errorf("with a version that is not registered = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO templates (id, version, name, flavour, status, vmid, kind) VALUES ('machine', '1', 'Machine', 'linux-vm', 'current', 9001, 'vm_linux')`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/exports/import", body(`,"template_id":"machine","template_version":"1"`), carol); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "This file holds a container, and the template makes Linux virtual machines.") {
		t.Errorf("with a template of the other kind = %d %s", rec.Code, rec.Body)
	}
	rec := send(s, http.MethodPost, "/api/admin/exports/import", body(`,"template_id":"base","template_version":"1","disk_gb":15`), carol)
	if made := decode[Igloo](t, rec); rec.Code != http.StatusAccepted || fmt.Sprint(made.Settings["igloos.disk_gb"]) != "15" {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
}

func TestAnExportStaysOnItsSideOfABarrier(t *testing.T) {
	s, pool := authServer(t)
	signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "dave")
	carol := signIn(t, s, "microsoft", "carol")
	id, _ := fullIgloo(t, s, pool, "admin_only")
	aliceID, daveID, carolID := userID(t, pool, "Alice Adams"), userID(t, pool, "Dave Diaz"), userID(t, pool, "Carol Clark")
	if rec := send(s, http.MethodPost, "/api/admin/igloos/"+id+"/full-export", `{"reason":"x"}`, carol); rec.Code != http.StatusAccepted {
		t.Fatalf("export = %d %s", rec.Code, rec.Body)
	}
	settled(t, pool, id, "saving")
	e := decode[IglooExports](t, call(s, http.MethodGet, "/api/admin/exports", carol)).Exports[0]
	body := func(owner string) string {
		return `{"file":"` + e.File + `","node":"` + e.Node + `","owner":"` + owner + `","name":"crossing","reason":"x"}`
	}
	research, trading := twoGroups(t, pool)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, aliceID, trading, daveID)
	exec(`WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id)
		INSERT INTO barrier_sides (barrier_id, group_id, side) SELECT id, $1::uuid, 'a' FROM b UNION ALL SELECT id, $2::uuid, 'b' FROM b`, research, trading)
	if rec := send(s, http.MethodPost, "/api/admin/exports/import", body(daveID), carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "barrier" {
		t.Errorf("from Alice to Dave = %d %s", rec.Code, rec.Body)
	}
	exec(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, trading, carolID)
	if list := decode[IglooExports](t, call(s, http.MethodGet, "/api/admin/exports", carol)); len(list.Exports) != 0 {
		t.Errorf("Carol sees across the barrier: %+v", list.Exports)
	}
	if rec := send(s, http.MethodPost, "/api/admin/exports/import", body(carolID), carol); rec.Code != http.StatusNotFound {
		t.Errorf("to Carol from across it = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, "/api/admin/exports/"+e.Id.String(), "", carol); rec.Code != http.StatusNotFound {
		t.Errorf("deleting across it = %d %s", rec.Code, rec.Body)
	}
}
