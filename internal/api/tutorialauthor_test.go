package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Spec §29.3 authoring: built-ins are duplicated, not edited; custom
// tutorials join the library, are versioned and audited, cannot go while a
// policy requires them, and wait for a second approver when
// learning.publish_needs_approval is on.
func TestAuthorsPublishCustomTutorials(t *testing.T) {
	s, pool := changeServer(t)
	ctx := t.Context()
	frank := signIn(t, s, "microsoft", "frank") // policy_admin: learning.manage
	dave := signIn(t, s, "microsoft", "dave")
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(ctx); err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/tutorials"
	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("the library for someone without learning.manage = %d", rec.Code)
	}
	list := decode[ListAdminTutorials200JSONResponse](t, call(s, http.MethodGet, path, frank))
	if len(list.Tutorials) < 40 || len(list.Events) == 0 || !list.Tutorials[0].Builtin {
		t.Fatalf("library = %d tutorials, %d events", len(list.Tutorials), len(list.Events))
	}

	// Duplicate a built-in under a new id.
	builtin := decode[AdminTutorial](t, call(s, http.MethodGet, path+"/handling-firm-data", frank))
	quiz := -1
	for _, st := range builtin.Document.Steps {
		if st.Quiz != nil {
			quiz = st.Quiz.Answer
		}
	}
	if !builtin.Builtin || builtin.Revision != nil || quiz < 0 {
		t.Fatalf("a built-in to duplicate = %+v (answers included)", builtin)
	}
	doc := builtin.Document
	body := func(d TutorialDocument, extra string) string {
		raw, _ := json.Marshal(d)
		return `{"document":` + string(raw) + extra + `}`
	}
	expect := func(what, method, p, b string, status int, code string) {
		t.Helper()
		rec := send(s, method, p, b, frank)
		if rec.Code != status || code != "" && decode[Error](t, rec).Error != code {
			t.Errorf("%s = %d %s, want %d %s", what, rec.Code, rec.Body, status, code)
		}
	}
	expect("a copy keeping the built-in's id", http.MethodPost, path, body(doc, ""), http.StatusConflict, "id_taken")
	expect("editing a built-in", http.MethodPut, path+"/handling-firm-data", body(doc, `,"revision":1`), http.StatusConflict, "builtin")
	doc.Id, doc.Title = "desk-data-rules", "Desk data rules"
	bad := doc
	bad.Prerequisites = &[]string{"no-such-tutorial"}
	expect("an unknown prerequisite", http.MethodPost, path, body(bad, ""), http.StatusUnprocessableEntity, "invalid")
	rec := send(s, http.MethodPost, path, body(doc, ""), frank)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if got := decode[AdminTutorial](t, rec); got.Builtin || got.Revision == nil || *got.Revision != 1 {
		t.Fatalf("created = %+v", got)
	}
	// It joins the library people take tutorials from.
	if rec := call(s, http.MethodGet, "/api/tutorials/desk-data-rules", dave); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Desk data rules") {
		t.Errorf("the new tutorial for a person = %d %s", rec.Code, rec.Body)
	}

	// A new version, then one from a stale copy.
	doc.Version = 2
	rec = send(s, http.MethodPut, path+"/desk-data-rules", body(doc, `,"revision":1`), frank)
	if rec.Code != http.StatusOK || *decode[AdminTutorial](t, rec).Revision != 2 {
		t.Fatalf("change = %d %s", rec.Code, rec.Body)
	}
	expect("a change from a stale copy", http.MethodPut, path+"/desk-data-rules", body(doc, `,"revision":1`), http.StatusConflict, "stale")
	history := decode[struct {
		Versions []struct{ Number int } `json:"versions"`
	}](t, call(s, http.MethodGet, "/api/admin/history/tutorial/desk-data-rules", frank))
	if len(history.Versions) != 2 {
		t.Errorf("history = %+v", history)
	}
	// Rolling back publishes version 1's document again.
	if rec := propose(s, http.MethodPost, "/api/admin/history/tutorial/desk-data-rules/1/rollback", ``, "Back to the first", frank); rec.Code != http.StatusOK {
		t.Fatalf("roll back = %d %s", rec.Code, rec.Body)
	}
	if got := decode[AdminTutorial](t, call(s, http.MethodGet, path+"/desk-data-rules", frank)); got.Document.Version != 1 || *got.Revision != 3 {
		t.Errorf("after the roll back = version %d revision %d", got.Document.Version, *got.Revision)
	}

	// A policy that requires it keeps it.
	if _, err := pool.Exec(ctx, `INSERT INTO policies (name, kind, fields) VALUES ('Desk training', 'grant', '{"learning.required_tutorials": [{"id": "desk-data-rules", "due_days": 7}]}')`); err != nil {
		t.Fatal(err)
	}
	expect("deleting a required tutorial", http.MethodDelete, path+"/desk-data-rules", "", http.StatusConflict, "in_use")
	if _, err := pool.Exec(ctx, `DELETE FROM policies WHERE name = 'Desk training'`); err != nil {
		t.Fatal(err)
	}
	expect("delete", http.MethodDelete, path+"/desk-data-rules", "", http.StatusNoContent, "")
	expect("delete again", http.MethodDelete, path+"/desk-data-rules", "", http.StatusNotFound, "not_found")

	// Four-eyes publishing, even with change approval off.
	if err := s.settings.Set(ctx, "learning.publish_needs_approval", json.RawMessage("true")); err != nil {
		t.Fatal(err)
	}
	doc.Id = "desk-data-rules-2"
	rec = propose(s, http.MethodPost, path, body(doc, ""), "New desk rules", frank)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create with publish_needs_approval = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, path+"/desk-data-rules-2", frank); rec.Code != http.StatusNotFound {
		t.Errorf("a tutorial waiting for approval is live: %d", rec.Code)
	}
	var actions []string
	if err := pool.QueryRow(ctx, `SELECT array_agg(action ORDER BY id) FROM audit_events WHERE action LIKE 'tutorial.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if strings.Join(actions, ",") != "tutorial.create,tutorial.change,tutorial.change,tutorial.delete" {
		t.Errorf("audit = %v", actions)
	}
}
