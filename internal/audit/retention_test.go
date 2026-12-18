package audit

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// aged writes n events as if made at t.
func aged(t *testing.T, l *Log, at time.Time, n int) {
	t.Helper()
	l.Now = func() time.Time { return at }
	for range n {
		if err := l.Write(context.Background(), Event{Action: "settings.change", Outcome: Success, Details: map[string]any{"key": "a"}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPurgingArchivesOldEventsAndKeepsTheChainVerifiable(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Now().UTC()
	aged(t, l, now.AddDate(0, 0, -100), 5)
	aged(t, l, now.AddDate(0, 0, -10), 2)
	l.Now = time.Now

	purged, err := l.Purge(ctx, 30, dir)
	if err != nil || purged != 5 {
		t.Fatalf("purge = %d %v, want 5", purged, err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&left); err != nil || left != 3 {
		t.Fatalf("left = %d %v, want the 2 recent events and the checkpoint", left, err)
	}
	if v := verify(t, l); v.BrokenAt != 0 || v.Checked != 3 {
		t.Fatalf("verify after purging = %+v", v)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 || filepath.Base(files[0]) != "audit-archive-1-5.jsonl" {
		t.Fatalf("archive files = %v", files)
	}
	if info, _ := os.Stat(files[0]); info.Mode().Perm() != 0o600 {
		t.Errorf("archive mode = %v", info.Mode().Perm())
	}
	archive, err := os.ReadFile(files[0]) // #nosec G304 -- the test's own temporary file
	if err != nil {
		t.Fatal(err)
	}
	if v, err := VerifyArchive(bytes.NewReader(archive)); err != nil || v.Checked != 5 || v.BrokenAt != 0 {
		t.Fatalf("verify archive = %+v %v", v, err)
	}
	// A changed line in the archive breaks its chain.
	changed := bytes.Replace(archive, []byte(`"outcome":"success"`), []byte(`"outcome":"failure"`), 1)
	if v, err := VerifyArchive(bytes.NewReader(changed)); err != nil || v.BrokenAt != 1 {
		t.Fatalf("verify a changed archive = %+v %v, want broken at 1", v, err)
	}

	// Nothing more is old enough: no file, nothing removed.
	if purged, err := l.Purge(ctx, 30, dir); err != nil || purged != 0 {
		t.Fatalf("second purge = %d %v", purged, err)
	}

	// Without its checkpoint, the remaining chain no longer verifies.
	if _, err := pool.Exec(ctx, `DELETE FROM audit_events WHERE action = 'audit.checkpoint'`); err != nil {
		t.Fatal(err)
	}
	if v := verify(t, l); v.BrokenAt != 6 {
		t.Fatalf("verify without the checkpoint = %+v, want broken at 6", v)
	}
}

func TestACheckpointWithAWrongSignatureBreaksTheChain(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	aged(t, l, time.Now().AddDate(0, 0, -100), 2)
	aged(t, l, time.Now(), 1)
	if _, err := l.Purge(ctx, 30, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_update`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE audit_events SET details_json = jsonb_set(details_json, '{count}', '9') WHERE action = 'audit.checkpoint'`); err != nil {
		t.Fatal(err)
	}
	if v := verify(t, l); v.BrokenAt != 3 {
		t.Fatalf("verify = %+v, want broken at the first remaining event", v)
	}
}

func TestThePurgeFunctionRefusesWhatNoCheckpointCovers(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	aged(t, l, time.Now().AddDate(0, 0, -100), 2)
	if _, err := pool.Exec(ctx, `SELECT audit_purge(2)`); err == nil {
		t.Fatal("purged without a checkpoint")
	}
	// A checkpoint for recent events still purges nothing newer than 30 days.
	aged(t, l, time.Now(), 1)
	if err := l.Write(ctx, Event{Action: "audit.checkpoint", Outcome: Success, Details: map[string]any{"last_id": 3}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `SELECT audit_purge(3)`); err == nil {
		t.Fatal("purged an event from today")
	}
}
