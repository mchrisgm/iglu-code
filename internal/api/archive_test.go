package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/source"
)

func TestAnArchivedIglooShowsItsArchiveAndResumesWithinTheRunningLimit(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	dave, alice := signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "alice")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.igloos.Entitlements = s.entitlements
	exec(t, pool, `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant',
			'{"igloos.max_igloos": 2, "igloos.max_running_igloos": 1, "igloos.cores": 2, "igloos.allowed_templates": ["base"], "saving.archive_retention_days": 90}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`)
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, template_id, template_version, status, archive_ref, archived_at, archive_bytes, node)
		VALUES ($1, 'old-model', 'base', '1', 'archived', 'cold:backup/ct/20000/x', now() - interval '10 days', 3221225472, 'pve-mock') RETURNING id::text`,
		userID(t, pool, "Dave Diaz")).Scan(&id); err != nil {
		t.Fatal(err)
	}
	one := func() Igloo {
		t.Helper()
		return decode[Igloo](t, call(s, http.MethodGet, "/api/igloos/"+id, dave))
	}
	want := time.Now().AddDate(0, 0, 80)
	listed := decode[ListIgloos200JSONResponse](t, call(s, http.MethodGet, "/api/igloos", dave)).Igloos
	for where, ig := range map[string]Igloo{"the list": listed[0], "its page": one()} {
		if a := ig.Archive; a == nil || a.SizeBytes != 3<<30 || a.DeletesAt == nil || a.DeletesAt.Sub(want).Abs() > 2*time.Hour {
			t.Errorf("in %s: %+v", where, a)
		}
	}
	exec(t, pool, "UPDATE igloos SET legal_hold = true")
	if a := one().Archive; a == nil || a.DeletesAt != nil {
		t.Errorf("on legal hold: %+v", a)
	}

	// It counts toward the igloos a person may have, and resuming it toward those that run.
	create := `{"name":"%s","template_id":"base","settings":{"igloos.cores":1}}`
	if rec := sendJSONKeyed(s, "/api/igloos", "", fmt.Sprintf(create, "new-one"), dave); rec.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if rec := sendJSONKeyed(s, "/api/igloos", "", fmt.Sprintf(create, "too-many"), dave); !strings.Contains(rec.Body.String(), "igloo_limit") {
		t.Errorf("a third igloo = %d %s", rec.Code, rec.Body)
	}
	start := "/api/igloos/" + id + "/start"
	if rec := call(s, http.MethodPost, start, dave); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "running_limit") {
		t.Errorf("resuming past the limit = %d %s", rec.Code, rec.Body)
	}
	exec(t, pool, "UPDATE igloos SET status = 'stopped' WHERE name = 'new-one'")
	if rec := call(s, http.MethodPost, start, dave); rec.Code != http.StatusAccepted || decode[Igloo](t, rec).Status != "queued" {
		t.Errorf("resume = %d %s", rec.Code, rec.Body)
	}

	// Only mock mode lets days pass, and only for one's own.
	age := `{"igloo":"` + id + `","days":20}`
	if rec := sendJSONKeyed(s, "/api/mock/igloo-age", "", age, dave); rec.Code != http.StatusNotFound {
		t.Errorf("ageing outside mock mode = %d", rec.Code)
	}
	s.mockPulls = &source.MockPulls{}
	exec(t, pool, "UPDATE igloos SET status = 'archived', legal_hold = false WHERE name = 'old-model'")
	if rec := sendJSONKeyed(s, "/api/mock/igloo-age", "", age, alice); rec.Code != http.StatusNotFound {
		t.Errorf("ageing another person's igloo = %d", rec.Code)
	}
	if rec := sendJSONKeyed(s, "/api/mock/igloo-age", "", age, dave); rec.Code != http.StatusNoContent {
		t.Fatalf("ageing = %d %s", rec.Code, rec.Body)
	}
	if got := one().Archive.DeletesAt.Sub(want.AddDate(0, 0, -20)).Abs(); got > 2*time.Hour {
		t.Errorf("20 days later it is deleted %s off", got)
	}
}
