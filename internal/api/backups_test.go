package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"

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

func TestAdminsStartDrillsAndSeeThemWithTheRecoveryTargets(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol, erin := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "erin") // admin; auditor
	fake := proxmox.NewFake(9000)
	fake.AddBackupStorage("pbs", true)
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	run := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	reload := func() {
		t.Helper()
		config := settings.New(pool)
		if err := config.Load(ctx); err != nil {
			t.Fatal(err)
		}
		s.settings, s.igloos.Settings = config, config
		s.entitlements = entitlements.NewService(pool, config)
		s.igloos.Entitlements = s.entitlements
	}
	type report struct {
		Drills     []RestoreDrill `json:"drills"`
		Targets    DrTargets      `json:"targets"`
		VerifiedAt *time.Time     `json:"verified_at"`
	}
	look := func() report {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/admin/backups", carol)
		if rec.Code != http.StatusOK {
			t.Fatalf("backups = %d %s", rec.Code, rec.Body)
		}
		return decode[report](t, rec)
	}
	start := func(who *http.Cookie, want int, code string) {
		t.Helper()
		rec := send(s, http.MethodPost, "/api/admin/backups/drill", "", who)
		if rec.Code != want || code != "" && decode[Error](t, rec).Error != code {
			t.Fatalf("starting a drill = %d %s, want %d %s", rec.Code, rec.Body, want, code)
		}
	}

	start(erin, http.StatusForbidden, "")
	start(carol, http.StatusConflict, "backups_off")
	if got := look(); got.Drills == nil || got.Targets.RpoHours != 24 || got.Targets.RtoHours != 8 || got.Targets.BackupAgeSeconds != nil || got.Targets.RpoMissed || got.Targets.RtoMissed {
		t.Errorf("before anything: %+v", got)
	}

	run(`INSERT INTO settings (key, value_json) VALUES ('backup.storage', '"pbs"')`)
	run(`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant', '{"backup.schedule": "daily"}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`)
	reload()
	start(carol, http.StatusConflict, "no_backup")
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-alpha"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err != nil {
		t.Fatal(err)
	}
	run(`INSERT INTO igloos (owner_id, name, status, node, vmid, created_at, vmid_at) SELECT id, 'alpha', 'stopped', $1, 20001, now() - interval '9 days', now() - interval '9 days' FROM users WHERE display_name LIKE 'Carol%'`, proxmox.FakeNode)
	fake.BackUp(20001, "pbs", time.Now().Add(-30*time.Hour))
	made, err := fake.Backups(ctx, proxmox.FakeNode, "pbs", 20001)
	if err != nil {
		t.Fatal(err)
	}
	fake.Verify(made[0].Volid, "ok")

	start(carol, http.StatusNoContent, "")
	start(carol, http.StatusConflict, "drill_running")
	got := look()
	if len(got.Drills) != 1 || got.Drills[0].Result != RestoreDrillRunning || got.Drills[0].Scheduled || got.Drills[0].RequestedByName == nil || got.VerifiedAt == nil {
		t.Fatalf("a drill asked for: %+v", got)
	}
	if got.Targets.BackupAgeSeconds == nil || *got.Targets.BackupAgeSeconds/3600 != 30 || !got.Targets.RpoMissed || got.Targets.RestoreSeconds != nil {
		t.Errorf("a backup of 30 hours ago, against 24: %+v", got.Targets)
	}

	// It restored two backups: one took nine hours, one did not come back.
	run(`INSERT INTO restore_drill_samples (drill_id, position, igloo_name, backup, backup_at, started_at, finished_at, result, detail)
		SELECT id, 0, 'alpha', 'pbs:a', now(), now() - interval '9 hours', now(), 'passed', '' FROM restore_drills
		UNION ALL SELECT id, 1, 'beta', 'pbs:b', now(), now() - interval '1 minute', now(), 'failed', 'the container did not start' FROM restore_drills`)
	run(`UPDATE restore_drills SET finished_at = now(), result = 'failed'`)
	d := look()
	if x := d.Drills[0]; x.Result != RestoreDrillFailed || len(x.Samples) != 2 || x.Samples[0].Seconds == nil || *x.Samples[0].Seconds != 9*3600 || x.Samples[1].Detail != "the container did not start" {
		t.Fatalf("the finished drill: %+v", x)
	}
	if d.Targets.RestoreSeconds == nil || *d.Targets.RestoreSeconds != 9*3600 || !d.Targets.RtoMissed {
		t.Errorf("a restore of nine hours, against 8: %+v", d.Targets)
	}

	targets := func(who *http.Cookie, body string, want int) DrTargets {
		t.Helper()
		rec := send(s, http.MethodPut, "/api/admin/dr-targets", body, who)
		if rec.Code != want {
			t.Fatalf("targets %s = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
		if want != http.StatusOK {
			return DrTargets{}
		}
		return decode[DrTargets](t, rec)
	}
	targets(erin, `{"rpo_hours":48,"rto_hours":12}`, http.StatusForbidden)
	targets(carol, `{"rpo_hours":0,"rto_hours":12}`, http.StatusUnprocessableEntity)
	if now := targets(carol, `{"rpo_hours":48,"rto_hours":12}`, http.StatusOK); now.RpoHours != 48 || now.RtoHours != 12 || now.RpoMissed || now.RtoMissed {
		t.Errorf("with wider targets: %+v", now)
	}
	if again := decode[DrTargets](t, call(s, http.MethodGet, "/api/admin/dr-targets", carol)); again.RpoHours != 48 {
		t.Errorf("read again: %+v", again)
	}
	var changed, asked int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE action = 'settings.change'), count(*) FILTER (WHERE action = 'backup.drill.start') FROM audit_events`).Scan(&changed, &asked); err != nil || changed != 2 || asked != 1 {
		t.Errorf("audit: %d setting changes and %d drills, %v", changed, asked, err)
	}
}
