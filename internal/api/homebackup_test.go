package api

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/backup"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestTheOwnerSetsUpBackups(t *testing.T) {
	t.Setenv("IGLU_ENC_KEYS", "k1:QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE=")
	s, pool := homeServer(t)
	device := enter(t, s)
	const path = "/api/home/backup"
	if got := decode[GetHomeBackup200JSONResponse](t, nearby(s, http.MethodGet, path, "", nil, device)); got.Passphrase || got.Folder != "" || got.LastAt != nil || got.Problem != nil {
		t.Errorf("before = %+v", got)
	}
	says(t, nearby(s, http.MethodGet, path+"/file", "", nil, device), http.StatusConflict, "no_passphrase")
	folder := filepath.Join(t.TempDir(), "iglu")
	says(t, nearby(s, http.MethodPut, path, `{"folder":"`+folder+`"}`, nil, device), http.StatusBadRequest, "wrong_folder")

	// A device that was left open is not enough to read every secret.
	says(t, nearby(s, http.MethodPut, path, `{"passphrase":"a dozen or more"}`, nil, device), http.StatusForbidden, "wrong_passcode")
	says(t, nearby(s, http.MethodPut, path, `{"passphrase":"short","passcode":"246810"}`, nil, device), http.StatusBadRequest, "weak_passphrase")
	rec := nearby(s, http.MethodPut, path, `{"passphrase":"a dozen or more","passcode":"246810"}`, nil, device)
	if got := decode[SetHomeBackup200JSONResponse](t, rec); rec.Code != http.StatusOK || !got.Passphrase {
		t.Fatalf("a passphrase = %d %+v", rec.Code, got)
	}

	rec = nearby(s, http.MethodGet, path+"/file", "", nil, device)
	if name := rec.Header().Get("Content-Disposition"); rec.Code != http.StatusOK || !strings.Contains(name, `filename="iglu-backup-`) || !strings.HasSuffix(name, `.tar.gz.age"`) {
		t.Fatalf("the file = %d %v", rec.Code, rec.Header())
	}
	if file, err := backup.Open(bytes.NewReader(rec.Body.Bytes()), "a dozen or more"); err != nil || file.Manifest.Of != "Robin" {
		t.Errorf("the file is %+v, %v", file, err)
	}

	says(t, nearby(s, http.MethodPut, path, `{"folder":"iglu"}`, nil, device), http.StatusBadRequest, "wrong_folder")
	rec = nearby(s, http.MethodPut, path, `{"folder":"`+folder+`"}`, nil, device)
	files, err := os.ReadDir(folder)
	if got := decode[SetHomeBackup200JSONResponse](t, rec); rec.Code != http.StatusOK || got.Folder != folder || got.LastAt == nil || err != nil || len(files) != 1 {
		t.Errorf("a folder = %d %+v, with %v, %v", rec.Code, got, files, err)
	}
	rec = nearby(s, http.MethodPut, path, `{"folder":""}`, nil, device)
	if got := decode[SetHomeBackup200JSONResponse](t, rec); rec.Code != http.StatusOK || got.Folder != "" || got.LastAt != nil || !got.Passphrase {
		t.Errorf("no folder = %d %+v", rec.Code, got)
	}

	var events string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action || ' ' || outcome || ' ' || details_json::text, E'\n' ORDER BY id) FROM audit_events WHERE action LIKE 'home.backup%'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(events, "a dozen") || strings.Count(events, "home.backup ") != 2 || strings.Count(events, "home.backup_setup success") != 3 || strings.Count(events, "home.backup_setup denied") != 1 {
		t.Errorf("the audit log has\n%s", events)
	}
}

func TestTheOwnerBringsBackIgloosThatProxmoxLost(t *testing.T) {
	s, pool := homeServer(t)
	device := enter(t, s)
	const path = "/api/home/backup/igloos"
	list := func(method string) []string {
		t.Helper()
		rec := nearby(s, method, path, "", nil, device)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", method, rec.Code, rec.Body)
		}
		out := []string{}
		for _, ig := range decode[HomeLostIgloos](t, rec).Igloos {
			out = append(out, fmt.Sprint(ig.Name, " ", ig.BackupAt != nil, " ", deref(ig.Why)))
		}
		return out
	}
	s.igloos = nil
	if got := list(http.MethodGet); len(got) != 0 {
		t.Errorf("without a Proxmox server: %q", got)
	}

	fake := proxmox.NewFake(9000)
	fake.AddBackupStorage("disk", true)
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	s.igloos.Settings, s.igloos.Notices = s.settings, notify.New(pool)
	run := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	// The archives were on a storage that this server does not have.
	run(`INSERT INTO settings (key, value_json) VALUES ('backup.storage', '"disk"'), ('saving.archive_storage', '"gone"')`)
	run(`INSERT INTO igloos (name, owner_id, status, error, vmid, vmid_at, last_active_at)
		SELECT v.name, u.id, v.status, v.error, v.vmid, now() - interval '2 days', now() - v.idle * interval '1 hour' FROM users u,
		(VALUES ('ran', 'error', 'container missing', 20001, 1), ('rested', 'stopped', '', 20002, 2), ('no-backup', 'error', 'container missing', 20003, 3), ('is-made', 'creating', '', 20004, 4), ('is-there', 'running', '', 20005, 5), ('archived', 'archived', '', 20006, 6))
		AS v (name, status, error, vmid, idle)`)
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	for vmid := 20001; vmid <= 20005; vmid++ {
		upid, err := fake.Clone(t.Context(), proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: vmid, Hostname: "iglu"})
		if err == nil {
			err = fake.Wait(t.Context(), upid)
		}
		if err == nil {
			err = fake.Configure(t.Context(), proxmox.FakeNode, vmid, url.Values{"tags": {"iglu"}})
		}
		if err == nil && vmid <= 20002 {
			fake.BackUp(vmid, "disk", time.Now().Add(-time.Hour))
		}
		if err == nil && vmid <= 20004 {
			_, err = fake.Delete(t.Context(), proxmox.FakeNode, vmid)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	run(`UPDATE igloos SET archived_at = now(), vmid = NULL, archive_ref = 'gone:backup/old', last_active_at = 'epoch' WHERE name = 'archived'`)
	without := []string{"no-backup false It has no backup on your Proxmox server.", "archived false Its archive gone:backup/old is not on your Proxmox server."}
	if got := list(http.MethodGet); !slices.Equal(got, append([]string{"ran true ", "rested true "}, without...)) {
		t.Errorf("lost = %q", got)
	}
	if got := list(http.MethodPost); !slices.Equal(got, without) {
		t.Errorf("still lost = %q", got)
	}
	var now string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(name || ' ' || status || ' ' || coalesce(wait_action, ''), ', ' ORDER BY name) FROM igloos`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	var who, body string
	if err := errors.Join(
		pool.QueryRow(t.Context(), `SELECT string_agg(DISTINCT u.display_name, ',') FROM audit_events e JOIN users u ON u.id = e.actor_user_id WHERE e.action = 'igloo.site_recovery'`).Scan(&who),
		pool.QueryRow(t.Context(), `SELECT body FROM notifications WHERE kind = 'igloo.moved' LIMIT 1`).Scan(&body)); err != nil {
		t.Fatal(err)
	}
	if now != "archived archived , is-made creating , is-there running , no-backup error , ran archived start, rested archived " || who != "Robin" || !strings.Contains(body, "was lost") {
		t.Errorf("afterwards: %s, by %s, who reads %q", now, who, body)
	}
}
