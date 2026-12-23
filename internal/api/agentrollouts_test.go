package api

import (
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/release"
)

func TestAdminsStartPauseAndResumeAnAgentRollout(t *testing.T) {
	s, pool := authServer(t)
	carol, erin := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "erin") // admin; auditor
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	const path = "/api/admin/agent-rollouts"
	if rec := call(s, http.MethodGet, path, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor = %d", rec.Code)
	}
	if got := decode[AgentRollouts](t, call(s, http.MethodGet, path, carol)); got.Version != "" || got.Agents == nil || got.Rollouts == nil || got.Failures == nil {
		t.Errorf("without a signed agent: %+v", got)
	}
	if rec := send(s, http.MethodPost, path, "", carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "no_agent" {
		t.Errorf("starting without a signed agent = %d %s", rec.Code, rec.Body)
	}

	s.igloos.Updates.Programs = release.Programs{"x": {Program: release.Agent, Version: "v1.5.0", Platform: release.Platform}}
	if _, err := pool.Exec(t.Context(), `INSERT INTO igloos (owner_id, name, status, agent_version) SELECT id, 'alpha', 'stopped', 'v1.4.0' FROM users LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path, body, code string
		want             int
	}{
		{"/v1.5.0/pause", `{}`, "not_found", http.StatusNotFound},
		{"", "", "", http.StatusOK},
		{"", "", "already_started", http.StatusConflict},
		{"/v1.5.0/resume", "", "not_paused", http.StatusConflict},
		{"/v1.5.0/pause", `{"reason": "Month end"}`, "", http.StatusOK},
		{"/v1.5.0/pause", `{}`, "not_running", http.StatusConflict},
	} {
		rec := send(s, http.MethodPost, path+c.path, c.body, carol)
		if rec.Code != c.want || c.code != "" && decode[Error](t, rec).Error != c.code {
			t.Fatalf("%s = %d %s, want %d %s", c.path, rec.Code, rec.Body, c.want, c.code)
		}
	}
	got := decode[AgentRollouts](t, call(s, http.MethodGet, path, carol))
	if got.Version != "v1.5.0" || len(got.Agents) != 1 || !got.Agents[0].Supported || len(got.Rollouts) != 1 {
		t.Fatalf("%+v", got)
	}
	if ro := got.Rollouts[0]; ro.PausedReason != "Month end" || ro.PausedByIglu || ro.Stage != 5 || ro.StartedBy == "" {
		t.Errorf("%+v", ro)
	}
	if rec := send(s, http.MethodPost, path+"/v1.5.0/resume", "", carol); rec.Code != http.StatusOK {
		t.Errorf("resuming = %d %s", rec.Code, rec.Body)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action LIKE 'agent.rollout.%' AND actor_user_id IS NOT NULL`).Scan(&n); err != nil || n != 3 {
		t.Errorf("%d audit events, %v", n, err)
	}
}
