package main

import (
	"context"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestEmergencyStopStopsEveryIglooAfterTheTypedConfirmation(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	fake := proxmox.NewFake(9000)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-x"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		_, err = fake.Start(ctx, proxmox.FakeNode, 20001)
	}
	if err != nil {
		t.Fatal(err)
	}
	was := openProxmox
	openProxmox = func(func(string, any) error, func(string) string) (proxmox.API, error) { return fake, nil }
	t.Cleanup(func() { openProxmox = was })
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var igloo string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, vmid, node) SELECT id, 'alices-box', 'running', 20001, $1 FROM users LIMIT 1 RETURNING id::text`, proxmox.FakeNode).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey, "stdin": "stop all\n"}
	args := []string{"emergency-stop", "--scope", "all", "--mode", "hard_stop", "--reason", "Ransomware"}

	if code, _, errs := admin(env, "emergency-stop", "--scope", "all", "--reason", "x"); code != 2 || !strings.Contains(errs, "--mode") {
		t.Errorf("no mode = %d %q", code, errs)
	}
	if code, out, errs := admin(env, args...); code != 2 || !strings.Contains(out, "1 igloo(s) of 1 person(s)") || !strings.Contains(errs, "nothing was stopped") {
		t.Fatalf("wrong confirmation = %d %q %q", code, out, errs)
	}
	// The spec's command has no --reason: it is asked for, then the phrase.
	env["stdin"] = "Ransomware on a laptop\nSTOP ALL\n"
	code, out, errs := admin(env, args[:len(args)-2]...)
	if code != 0 || !strings.Contains(out, "Finished: 1 done, 0 skipped, 0 failed.") {
		t.Fatalf("stop = %d %q %q", code, out, errs)
	}
	if c, _ := fake.Container(20001); c.Status != "stopped" {
		t.Errorf("container %s", c.Status)
	}
	var status, host string
	if err := pool.QueryRow(ctx, `SELECT status FROM igloos WHERE id = $1`, igloo).Scan(&status); err != nil || status != "stopped" {
		t.Errorf("igloo %s %v", status, err)
	}
	if err := pool.QueryRow(ctx, `SELECT details_json->>'via' FROM audit_events WHERE action = 'ops.emergency_stop'`).Scan(&host); err != nil || host != "iglu-admin" {
		t.Errorf("audit %q %v", host, err)
	}
}
