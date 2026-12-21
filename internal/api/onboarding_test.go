package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

// Spec §29.1: the welcome flow, the getting-started checklist ticked from
// the person's own actions, and "What's new" only after an upgrade.
func TestOnboardingFollowsThePersonsOwnActions(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	dave := signIn(t, s, "microsoft", "dave")
	daveID := userID(t, pool, "Dave Diaz")

	rec := send(s, http.MethodGet, "/api/me/onboarding", "", dave)
	if rec.Code != http.StatusOK {
		t.Fatalf("onboarding = %d %s", rec.Code, rec.Body)
	}
	got := decode[Onboarding](t, rec)
	if got.Welcome != "pending" || got.ChecklistDismissed || len(got.WhatsNew) != 0 {
		t.Errorf("a new person's onboarding = %+v (no What's new for someone new)", got)
	}
	ids := func(o Onboarding) (out []string) {
		for _, st := range o.Steps {
			id := string(st.Id)
			if st.Done {
				id += "✓"
			}
			out = append(out, id)
		}
		return out
	}
	if strings.Join(ids(got), ",") != "create,open,finish" {
		t.Errorf("steps without hosting or data = %v", ids(got))
	}

	// A practice igloo is not the first igloo; a real open is a step done.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	actor := audit.Actor{UserID: daveID, Display: "Dave Diaz"}
	if err := s.audit.Record(ctx, tx,
		audit.Event{Actor: actor, Action: "igloo.create", Outcome: audit.Success, Details: map[string]any{"practice_for": "first-igloo"}},
		audit.Event{Actor: actor, Action: "igloo.open", Outcome: audit.Success},
		audit.Event{Actor: actor, Action: "igloo.finish", Outcome: audit.Failure},
	); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got = decode[Onboarding](t, send(s, http.MethodGet, "/api/me/onboarding", "", dave))
	if strings.Join(ids(got), ",") != "create,open✓,finish" || got.Steps[1].DoneAt == nil {
		t.Errorf("steps after a practice create, an open and a failed finish = %v", ids(got))
	}

	// Hosting brings its step.
	if _, err := pool.Exec(ctx, `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Hosting', 'grant', '{"hosting.enabled": true}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`); err != nil {
		t.Fatal(err)
	}
	got = decode[Onboarding](t, send(s, http.MethodGet, "/api/me/onboarding", "", dave))
	if strings.Join(ids(got), ",") != "create,open✓,finish,site" {
		t.Errorf("steps with hosting = %v", ids(got))
	}

	// An older "seen" brings the notes back, filtered to entitlements.
	if _, err := pool.Exec(ctx, `UPDATE onboarding_progress SET whats_new_seen = '0.0.1'`); err != nil {
		t.Fatal(err)
	}
	got = decode[Onboarding](t, send(s, http.MethodGet, "/api/me/onboarding", "", dave))
	var notes []string
	for _, n := range got.WhatsNew {
		notes = append(notes, n.Id)
	}
	if strings.Join(notes, ",") != "learn,practice-igloos,hosting" {
		t.Errorf("What's new after an upgrade = %v (data sources need data access)", notes)
	}
	got = decode[Onboarding](t, send(s, http.MethodPut, "/api/me/onboarding", `{"whats_new_seen":true,"checklist_dismissed":true}`, dave))
	if len(got.WhatsNew) != 0 || !got.ChecklistDismissed {
		t.Errorf("after seen and dismissed = %+v", got)
	}

	// A mandatory tour cannot be skipped, but can be finished.
	if err := s.settings.Set(ctx, "onboarding.tour_mandatory", json.RawMessage("true")); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPut, "/api/me/onboarding", `{"welcome":"skipped"}`, dave); rec.Code != http.StatusConflict {
		t.Errorf("skip a mandatory tour = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, "/api/me/onboarding", `{}`, dave); rec.Code != http.StatusBadRequest {
		t.Errorf("nothing to save = %d", rec.Code)
	}
	got = decode[Onboarding](t, send(s, http.MethodPut, "/api/me/onboarding", `{"welcome":"done"}`, dave))
	if got.Welcome != "done" || !got.TourMandatory {
		t.Errorf("finished = %+v", got)
	}
	if rec := send(s, http.MethodGet, "/api/me/onboarding", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
}

func TestHelpOpensAtThePagesSection(t *testing.T) {
	s, _ := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	if err := s.settings.Set(t.Context(), "onboarding.help_links", json.RawMessage(`[{"label":"Data policy","url":"https://intranet.example/data"}]`)); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodGet, "/api/help?route=/igloos/abc", "", dave)
	if rec.Code != http.StatusOK {
		t.Fatalf("help = %d %s", rec.Code, rec.Body)
	}
	h := decode[Help](t, rec)
	if h.Section == nil || *h.Section != "an-igloo-s-page" || len(h.Sections) < 5 || len(h.HelpLinks) != 1 || h.SupportUrl != nil {
		t.Errorf("help = section %v, %d sections, links %v, support %v", h.Section, len(h.Sections), h.HelpLinks, h.SupportUrl)
	}
	if rec := send(s, http.MethodGet, "/api/help", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
}
