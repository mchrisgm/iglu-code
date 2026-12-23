package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/servers"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

func TestSystemStatusShowsChecksWithCausesVersionsAndWorkers(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	dave := signIn(t, s, "microsoft", "dave")
	s.checks = map[string]Check{
		"database": func(context.Context) error { return nil },
		"entra":    func(context.Context) error { return errors.New("entra: keys: no signing keys (HTTP 503)") },
	}
	s.workers = workers.New()
	s.servers = servers.New(pool, "1.2.3")
	s.servers.Report = func() servers.Report {
		return servers.Report{Workers: []workers.Worker{{Name: "egress", Listening: true}}}
	}
	ctx, leave := context.WithCancel(t.Context())
	left := make(chan struct{})
	go func() { defer close(left); s.servers.Run(ctx) }()
	defer func() { leave(); <-left }()
	for len(s.servers.Known()) == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	s.workers.Beat("reminders", nil)
	s.workers.Register("reconciler")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid, package_manifest_json) VALUES
			('base', '1', 'Base', 'base', 'current', 9000, '{"code-server": "4.96.4"}'), ('base', '2', 'Base', 'base', 'current', 9001, '{}')`); err != nil {
		t.Fatal(err)
	}

	if rec := call(s, http.MethodGet, "/api/admin/system-status", dave); rec.Code != http.StatusForbidden {
		t.Fatalf("without system.read = %d %s", rec.Code, rec.Body)
	}
	rec := call(s, http.MethodGet, "/api/admin/system-status", carol)
	got := decode[SystemStatus](t, rec)
	if rec.Code != http.StatusOK || got.Version == "" || len(got.Checks) != 2 {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	if c := got.Checks[1]; c.Name != "entra" || c.Ok || c.Error != "entra: keys: no signing keys (HTTP 503)" || !got.Checks[0].Ok {
		t.Errorf("checks = %+v", got.Checks)
	}
	if got.DatabaseRole != SystemStatusDatabaseRolePrimary || len(got.Servers) != 1 {
		t.Fatalf("database %s, servers %+v", got.DatabaseRole, got.Servers)
	}
	if one := got.Servers[0]; one.Version != "1.2.3" || one.Role != SystemServerRoleLeader || !one.Here || !slices.Equal(one.Failing, []string{"egress"}) {
		t.Errorf("this server is shown as %+v", one)
	}
	if len(got.Workers) != 2 || got.Workers[0].Name != "reconciler" || got.Workers[0].Alive || !got.Workers[1].Alive || got.Workers[1].OkAt == nil {
		t.Errorf("workers = %+v", got.Workers)
	}
	if len(got.Templates) != 2 || got.Templates[0].CodeServer != "4.96.4" || got.Templates[1].CodeServer != "" || len(got.Agents) != 0 {
		t.Errorf("templates %+v, agents %+v", got.Templates, got.Agents)
	}
}
