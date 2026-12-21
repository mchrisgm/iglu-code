package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// Spec §29.3: a practice igloo is small, has no network, counts against no
// quota, comes from its own pool and is one a person.
func TestPracticeIgloosStandApart(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	dave := signIn(t, s, "microsoft", "dave")
	daveID := userID(t, pool, "Dave Diaz")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(ctx, `
		INSERT INTO templates (id, version, name, flavour, status, vmid, apps) VALUES ('base', '1', 'Base', 'base', 'current', 9000, '{vscode,jupyterlab}');
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Igloos', 'grant',
			'{"igloos.max_igloos": 1, "igloos.max_running_igloos": 1, "igloos.cores": 8, "network.network_mode": "open",
			  "workspace.apps": ["jupyterlab", "rstudio"], "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`); err != nil {
		t.Fatal(err)
	}
	// Dave's one igloo is made and running, so his own quota is spent.
	if _, err := pool.Exec(ctx, `INSERT INTO igloos (owner_id, name, status, template_id, template_version, settings_json)
		VALUES ($1, 'mine', 'running', 'base', '1', '{"igloos.cores": 8}')`, daveID); err != nil {
		t.Fatal(err)
	}
	// Someone else's practice igloos fill the pool's 8 cores.
	signIn(t, s, "microsoft", "carol")
	carol := userID(t, pool, "Carol Clark")
	if _, err := pool.Exec(ctx, `INSERT INTO igloos (owner_id, name, status, template_id, template_version, settings_json, practice, practice_tutorial)
		VALUES ($1, 'practice-x', 'running', 'base', '1', '{"igloos.cores": 8, "igloos.memory_mb": 2048}', true, 'first-igloo')`, carol); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/practice-igloo", `{"tutorial_id":"welcome"}`, dave); rec.Code != http.StatusConflict {
		t.Errorf("a tutorial without practice = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/practice-igloo", `{"tutorial_id":"first-igloo"}`, dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "practice_full" {
		t.Fatalf("a full pool = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `UPDATE igloos SET status = 'stopped' WHERE name = 'practice-x'`); err != nil {
		t.Fatal(err)
	}

	// Invited with a later start, he practises only if the firm allows it (spec §4.2).
	if _, err := pool.Exec(ctx, `INSERT INTO pending_users (email_normalised, status, claimed_user_id, claimed_at, active_from)
		VALUES ('dave@firm.example', 'claimed', $1, now(), '2099-01-06')`, daveID); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/practice-igloo", `{"tutorial_id":"first-igloo"}`, dave); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "not_started" {
		t.Errorf("before his start = %d %s", rec.Code, rec.Body)
	}
	if err := s.settings.Set(ctx, "learning.practice_before_start", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}

	rec := send(s, http.MethodPost, "/api/practice-igloo", `{"tutorial_id":"first-igloo"}`, dave)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("practice igloo = %d %s", rec.Code, rec.Body)
	}
	ig := decode[Igloo](t, rec)
	if ig.Practice == nil || ig.Practice.TutorialId != "first-igloo" || !ig.Practice.DeletesAt.After(ig.CreatedAt) {
		t.Errorf("practice = %+v", ig.Practice)
	}
	for key, want := range map[string]any{"network.network_mode": "none", "igloos.cores": 1.0, "igloos.memory_mb": 2048.0, "igloos.max_lifetime_days": 1.0} {
		if ig.Settings[key] != want {
			t.Errorf("%s = %v, want %v", key, ig.Settings[key], want)
		}
	}
	if apps, _ := ig.Settings["workspace.apps"].([]any); len(apps) != 1 || apps[0] != "jupyterlab" {
		t.Errorf("apps = %v, want his own as far as the template ships them", ig.Settings["workspace.apps"])
	}
	// One a person: asking again gives the same igloo.
	if again := send(s, http.MethodPost, "/api/practice-igloo", `{"tutorial_id":"finish-and-resume"}`, dave); again.Code != http.StatusOK || decode[Igloo](t, again).Id != ig.Id {
		t.Errorf("again = %d %s", again.Code, again.Body)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM igloos WHERE owner_id = $1 AND practice`, daveID).Scan(&n); err != nil || n != 1 {
		t.Errorf("practice igloos = %d (%v), want 1", n, err)
	}
	// It counts against none of his limits.
	count, err := s.igloos.Count(ctx, daveID)
	if err != nil || count.Total != 1 || count.Running != 1 {
		t.Errorf("count = %+v (%v), want only his own igloo", count, err)
	}
	var details string
	if err := pool.QueryRow(ctx, `SELECT details_json->>'practice_for' FROM audit_events WHERE action = 'igloo.create' AND target_id = $1`, ig.Id.String()).Scan(&details); err != nil || details != "first-igloo" {
		t.Errorf("audit practice_for = %q (%v)", details, err)
	}
}

// Spec §29.3: editing a practice igloo is held to the practice limits, not to
// what its owner may otherwise choose.
func TestEditingAPracticeIglooStaysWithinThePracticeLimits(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(ctx, `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Igloos', 'grant',
			'{"igloos.max_igloos": 1, "igloos.cores": 8, "igloos.memory_mb": 16384, "igloos.disk_gb": 50,
			  "network.network_mode": "open", "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/practice-igloo", `{"tutorial_id":"first-igloo"}`, dave)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("practice igloo = %d %s", rec.Code, rec.Body)
	}
	id := decode[Igloo](t, rec).Id.String()
	if _, err := pool.Exec(ctx, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	rec = send(s, http.MethodPatch, "/api/igloos/"+id, `{"settings":{"igloos.cores":8,"network.network_mode":"open"}}`, dave)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("beyond the practice limits = %d %s", rec.Code, rec.Body)
	}
	var tampered int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = 'settings.tamper' AND outcome = 'denied'").Scan(&tampered); err != nil || tampered != 1 {
		t.Errorf("%d settings.tamper events, %v", tampered, err)
	}
}
