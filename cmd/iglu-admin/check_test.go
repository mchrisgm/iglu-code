package main

import (
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// §21, §32: the chain can be checked from the host, without the dashboard.
func TestVerifyAuditFindsAChangedRow(t *testing.T) {
	url := databaseWithToken(t)
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey}
	pool, err := store.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	keys, err := keyring.Parse(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := audit.New(pool, keys).Write(t.Context(), audit.Event{Action: "settings.change", Outcome: audit.Success},
		audit.Event{Action: "settings.change", Outcome: audit.Success}); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := admin(env, "verify-audit"); code != 0 || !strings.Contains(out, "2 events, chain intact") {
		t.Fatalf("exit %d, out %q, err %q", code, out, errs)
	}
	// Someone with the owner's rights edits a row behind the triggers.
	if _, err := pool.Exec(t.Context(), "ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_update"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "UPDATE audit_events SET action = 'nothing.happened' WHERE id = (SELECT max(id) FROM audit_events)"); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := admin(env, "verify-audit"); code != 1 || !strings.Contains(out, "after 1 good events") {
		t.Errorf("exit %d, out %q; want 1 and the break", code, out)
	}
	if code, _, errs := admin(map[string]string{"IGLU_DATABASE_URL": url}, "verify-audit"); code != 2 || !strings.Contains(errs, "IGLU_ENC_KEYS") {
		t.Errorf("without keys: exit %d, err %q", code, errs)
	}
}

// §12.1, §32: containers tagged iglu that no igloo owns.
func TestOrphansListsWhatTheLastStartFound(t *testing.T) {
	url := databaseWithToken(t)
	env := map[string]string{"IGLU_DATABASE_URL": url}
	if code, out, errs := admin(env, "orphans"); code != 0 || !strings.Contains(out, "No orphans") {
		t.Fatalf("exit %d, out %q, err %q", code, out, errs)
	}
	pool, err := store.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := store.New(pool).UpsertIglooOrphan(t.Context(), store.UpsertIglooOrphanParams{Vmid: 20017, Node: "pve2", Name: "lost", Tags: "iglu"}); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := admin(env, "orphans"); code != 0 || !strings.Contains(out, "20017  pve2  lost") {
		t.Errorf("exit %d, out %q, err %q", code, out, errs)
	}
}
