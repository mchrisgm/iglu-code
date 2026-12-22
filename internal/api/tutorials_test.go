package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/learning"
)

// Spec §29.3: tutorials offered by entitlement, steps adapted, progress kept
// and quizzes marked on the server.
func TestTutorialsFollowEntitlementsAndKeepProgress(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	list := func() map[string]TutorialSummary {
		t.Helper()
		out := map[string]TutorialSummary{}
		for _, tu := range decode[struct{ Tutorials []TutorialSummary }](t, send(s, http.MethodGet, "/api/tutorials", "", dave)).Tutorials {
			out[tu.Id] = tu
		}
		return out
	}
	got := list()
	if _, ok := got["welcome"]; !ok {
		t.Fatal("welcome not offered")
	}
	if _, ok := got["first-igloo"]; ok {
		t.Error("first-igloo offered with no igloos allowed")
	}
	if rec := send(s, http.MethodGet, "/api/tutorials/first-igloo", "", dave); rec.Code != http.StatusNotFound {
		t.Errorf("unoffered tutorial = %d", rec.Code)
	}
	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Igloos', 'grant', '{"igloos.max_igloos": 2, "features.snapshots": true}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	if _, ok := list()["finish-and-resume"]; !ok {
		t.Fatal("finish-and-resume not offered once igloos are allowed")
	}
	tu := decode[Tutorial](t, send(s, http.MethodGet, "/api/tutorials/finish-and-resume", "", dave))
	last := tu.StepList[len(tu.StepList)-1]
	if len(tu.StepList) != 4 || last.Quiz == nil || tu.PassMark != 80 || strings.Contains(send(s, http.MethodGet, "/api/tutorials/finish-and-resume", "", dave).Body.String(), `"answer"`) {
		t.Fatalf("tutorial %+v", tu)
	}
	path := "/api/tutorials/finish-and-resume/progress"
	for body, want := range map[string]int{
		`{"step": 99}`:                     http.StatusBadRequest,
		`{"step": 1, "answers": {"0": 0}}`: http.StatusBadRequest, // step 0 is no quiz
		`{"step": 3, "answers": {"3": 9}}`: http.StatusBadRequest,
	} {
		if rec := send(s, http.MethodPut, path, body, dave); rec.Code != want {
			t.Errorf("%s = %d %s", body, rec.Code, rec.Body)
		}
	}
	p := decode[TutorialProgress](t, send(s, http.MethodPut, path, `{"step": 3, "answers": {"3": 0}, "completed": true}`, dave))
	if p.Status != "completed" || p.Score == nil || *p.Score != 100 || p.PassedVersion == nil || *p.PassedVersion != 1 {
		t.Fatalf("passed: %+v", p)
	}
	// A failed retry records its own score and keeps the earlier pass.
	send(s, http.MethodPut, path, `{"step": 0, "restart": true}`, dave)
	p = decode[TutorialProgress](t, send(s, http.MethodPut, path, `{"step": 3, "answers": {"3": 1}, "completed": true}`, dave))
	if *p.Score != 0 || p.PassedVersion == nil || len(p.Answers) != 1 {
		t.Errorf("failed retry: %+v", p)
	}
	if got := list()["finish-and-resume"]; got.Progress == nil || got.Progress.Status != "completed" {
		t.Errorf("listed progress %+v", got.Progress)
	}
}

// The person's own audited actions become the events tutorial steps wait
// for; other people's, and failures, do not.
func TestOwnActionsBecomeTutorialEvents(t *testing.T) {
	s, pool := authServer(t)
	ctx := context.Background()
	p := learning.NewProgress(pool)
	var me, other string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Me') RETURNING id::text`).Scan(&me); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Other') RETURNING id::text`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	start, err := p.LatestActivity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []audit.Event{
		{Actor: audit.Actor{UserID: me}, Action: "igloo.finish", TargetType: "igloo", TargetID: "ig1", Outcome: audit.Success},
		{Actor: audit.Actor{UserID: other}, Action: "igloo.finish", TargetType: "igloo", TargetID: "ig2", Outcome: audit.Success},
		{Actor: audit.Actor{UserID: me}, Action: "igloo.start", TargetType: "igloo", TargetID: "ig1", Outcome: audit.Failure},
		{Actor: audit.Actor{UserID: me}, Action: "igloo.delete", Outcome: audit.Success},
		{Actor: audit.Actor{UserID: me}, Action: "job.create", TargetType: "job", TargetID: "j1", Outcome: audit.Success, Details: map[string]any{"type": "run_now"}},
		{Actor: audit.Actor{UserID: me}, Action: "job.change", TargetType: "job", TargetID: "j1", Outcome: audit.Success, Details: map[string]any{"schedule": map[string]any{"before": nil, "after": "0 6 * * 1-5"}}},
		{Actor: audit.Actor{UserID: me}, Action: "igloo.start", TargetType: "igloo", TargetID: "ig1", Outcome: audit.Success},
	} {
		s.record(ctx, e)
	}
	got, next, err := p.ActivitySince(ctx, me, start)
	if err != nil {
		t.Fatal(err)
	}
	want := []learning.Activity{{Event: "igloo.saved", TargetType: "igloo", TargetID: "ig1"}, {Event: "job.scheduled", TargetType: "job", TargetID: "j1"}, {Event: "igloo.started", TargetType: "igloo", TargetID: "ig1"}, {Event: "igloo.resumed", TargetType: "igloo", TargetID: "ig1"}}
	if !slices.Equal(got, want) {
		t.Fatalf("activity = %+v", got)
	}
	if again, _, _ := p.ActivitySince(ctx, me, next); len(again) != 0 {
		t.Errorf("sent again: %+v", again)
	}
}
