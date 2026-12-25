package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/netip"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// A mock igloo goes from queued to running with nothing but the mock parts.
func TestMockIgloosEnrolAndRun(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	svc := igloos.New(pool, proxmox.NewFake(mockTemplate), audit.New(pool, keys), keys, 20000, 20099)
	if err := registerMockTemplate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := registerMockTemplate(ctx, pool); err != nil {
		t.Fatalf("a restart cannot register the mock template again: %v", err)
	}
	if _, err := mockPerson(ctx, pool, "alice"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := seedMockRuntimes(ctx, pool); err != nil {
			t.Fatalf("the mock runtime catalogue: %v", err)
		}
	}
	var published, blocked int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE published_at IS NOT NULL), count(*) FILTER (WHERE status = 'blocked' AND published_at IS NOT NULL)
		FROM runtimes`).Scan(&published, &blocked); err != nil || published != len(mockRuntimes)-1 || blocked != 1 {
		t.Errorf("mock runtimes: %d published, %d blocked, %v", published, blocked, err)
	}
	subnet := network.Config{
		Subnet: netip.MustParsePrefix("10.77.0.0/24"), Bridge: "vmbr1", Gateway: netip.MustParseAddr("10.77.0.1"),
		Internal: netip.MustParseAddr("10.77.0.2"), DNS: netip.MustParseAddr("10.77.0.1"),
	}
	p := igloos.NewProvisioner(svc, subnet, "", "")
	svc.Dial = mockDial
	// The demo's igloo inside a blocked version's grace period (spec §30) builds too.
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if err := bootMockAgents(ctx, pool, svc); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	var demo string
	if err := pool.QueryRow(ctx, `SELECT i.status || ' ' || ir.version || i.error FROM igloos i
		JOIN igloo_runtimes ir ON ir.igloo_id = i.id JOIN runtimes r ON r.lang = ir.lang AND r.version = ir.version
		WHERE r.status = 'blocked' AND r.blocked_at BETWEEN now() - interval '7 days' AND now() - interval '1 day'`).Scan(&demo); err != nil || demo != "running 3.12.7" {
		t.Errorf("the demo igloo on a blocked version = %q, %v; want running 3.12.7", demo, err)
	}
	var id string
	err = pool.QueryRow(ctx, `WITH u AS (INSERT INTO users (display_name) VALUES ('Olga') RETURNING id)
		INSERT INTO igloos (owner_id, name, template_id, template_version, settings_json)
		SELECT id, 'mock-one', 'base', '2026.12.1', '{"igloos.cores":1,"igloos.memory_mb":1024,"igloos.disk_gb":8}' FROM u
		RETURNING id::text`).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	status := func() string {
		var s, reason string
		if err := pool.QueryRow(ctx, "SELECT status, error FROM igloos WHERE id = $1", id).Scan(&s, &reason); err != nil {
			t.Fatal(err)
		}
		if reason != "" {
			t.Fatalf("%s: %s", s, reason)
		}
		return s
	}

	if _, err := p.Next(ctx); err != nil || status() != "starting" {
		t.Fatalf("build: %v, status %s", err, status())
	}
	if err := bootMockAgents(ctx, pool, svc); err != nil || status() != "configuring" {
		t.Fatalf("boot: %v, status %s", err, status())
	}
	if _, err := p.Next(ctx); err != nil || status() != "running" {
		t.Fatalf("configure: %v, status %s", err, status())
	}

	// A backup that a restore drill started still answers when its igloo is
	// deleted meanwhile.
	var answered bool
	if _, err := pool.Exec(ctx, `WITH d AS (INSERT INTO restore_drills (scheduled) VALUES (true) RETURNING id)
		INSERT INTO restore_drill_samples (drill_id, position, igloo_id, igloo_name, backup, backup_at, ip, mac, booted_at)
		SELECT id, 0, NULL, 'mock-one', 'pbs:backup/ct/20000/x', now(), '10.77.0.99', '02:00:00:00:00:99', now() FROM d`); err != nil {
		t.Fatal(err)
	}
	if err := bootMockAgents(ctx, pool, svc); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT control_sealed IS NOT NULL FROM restore_drill_samples").Scan(&answered); err != nil || !answered {
		t.Errorf("the drill's agent answered: %v, %v", answered, err)
	}
}
