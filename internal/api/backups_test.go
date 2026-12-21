package api

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

func TestBackupsAreListedAndRestoredInPlaceOrAsNew(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: igloos.control
	fake := proxmox.NewFake(9000)
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-alpha"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		_, err = fake.Snapshot(ctx, proxmox.FakeNode, 20001, "base", "first configure")
	}
	var id string
	if err == nil {
		_, err = pool.Exec(ctx, `
			INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
			WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant',
				'{"igloos.max_igloos": 5, "igloos.max_running_igloos": 5, "igloos.allowed_templates": ["base"], "backup.schedule": "daily"}') RETURNING id)
			INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`)
	}
	if err == nil {
		err = pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, node, vmid, template_id, template_version)
			SELECT id, 'alpha', 'stopped', $1, 20001, 'base', '1' FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`, proxmox.FakeNode).Scan(&id)
	}
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/igloos/" + id
	type listed struct {
		Backups  []IglooBackup `json:"backups"`
		Schedule string        `json:"schedule"`
	}
	list := func() listed {
		t.Helper()
		rec := call(s, http.MethodGet, base+"/backups", alice)
		if rec.Code != http.StatusOK {
			t.Fatalf("list = %d %s", rec.Code, rec.Body)
		}
		return decode[listed](t, rec)
	}
	if got := list(); len(got.Backups) != 0 || got.Schedule != "off" {
		t.Errorf("with no backup storage: %+v", got)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('backup.storage', '"pbs"')`); err != nil {
		t.Fatal(err)
	}
	config := settings.New(pool)
	if err := config.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s.settings, s.igloos.Settings = config, config
	s.entitlements = entitlements.NewService(pool, config)
	s.igloos.Entitlements = s.entitlements
	if err := s.igloos.SyncBackupJobs(ctx); err != nil {
		t.Fatal(err)
	}
	got := list()
	if len(got.Backups) != 1 || got.Schedule != "daily" || got.Backups[0].SizeBytes == 0 {
		t.Fatalf("after the backup job: %+v", got)
	}
	volid := got.Backups[0].Volid
	if rec := call(s, http.MethodGet, base+"/backups", dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave listing = %d", rec.Code)
	}

	rec := sendJSONKeyed(s, base+"/backups/restore", "", `{"volid":"`+volid+`"}`, alice)
	if e := decode[Error](t, rec); rec.Code != http.StatusBadRequest || e.Error != "confirmation_required" || fmt.Sprint((*e.Details)["discards"]) != "[base]" {
		t.Errorf("unconfirmed restore = %d %+v", rec.Code, e)
	}
	if rec := sendJSONKeyed(s, base+"/backups/restore", "", `{"volid":"pbs:backup/ct/1/x","confirm":true}`, alice); rec.Code == http.StatusAccepted {
		t.Errorf("restoring another guest's backup = %d", rec.Code)
	}

	// As new: the owner only, checked as a create.
	asNew := fmt.Sprintf(`{"volid":%q,"name":"alpha-restored"}`, volid)
	if rec := sendJSONKeyed(s, base+"/backups/restore-as-new", "", asNew, jane); rec.Code != http.StatusForbidden {
		t.Errorf("Jane restoring as new = %d %s", rec.Code, rec.Body)
	}
	rec = sendJSONKeyed(s, base+"/backups/restore-as-new", "", asNew, alice)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("restore as new = %d %s", rec.Code, rec.Body)
	}
	fresh := decode[Igloo](t, rec)
	var from string
	if err := pool.QueryRow(ctx, "SELECT restore_from FROM igloos WHERE id = $1", fresh.Id).Scan(&from); err != nil || from != volid || fresh.Name != "alpha-restored" {
		t.Errorf("new igloo %s from %q, %v", fresh.Name, from, err)
	}

	if rec := sendJSONKeyed(s, base+"/backups/restore", "", `{"volid":`+fmt.Sprintf("%q", volid)+`,"confirm":true}`, alice); rec.Code != http.StatusAccepted {
		t.Fatalf("confirmed restore = %d %s", rec.Code, rec.Body)
	}
	settled(t, pool, id, "restoring")
	var status string
	if err := pool.QueryRow(ctx, "SELECT status FROM igloos WHERE id = $1", id).Scan(&status); err != nil || status != "starting" {
		t.Errorf("after the restore: %s, %v", status, err)
	}
}
