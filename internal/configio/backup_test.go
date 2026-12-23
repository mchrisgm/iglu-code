package configio

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTheNightlyBackupWritesASignedBundleAndPrunesOldOnes(t *testing.T) {
	e, _ := newExporter(t)
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "backups")

	if _, err := e.BackUp(ctx, "relative/dir", 90); err == nil {
		t.Fatal("a relative folder was taken")
	}
	if path, err := e.BackUpDaily(ctx, "", 90); err != nil || path != "" {
		t.Fatalf("no folder set = %q, %v", path, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "iglu-config-20260101-010101.zip")
	mine := filepath.Join(dir, "notes.txt")
	for _, f := range []string{old, mine} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	path, err := e.BackUpDaily(ctx, dir, 90)
	if err != nil || path != filepath.Join(dir, "iglu-config-20261220-120000.zip") {
		t.Fatalf("backup = %q, %v", path, err)
	}
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary folder
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", info.Mode())
	}
	m, files, signed, err := Read(raw)
	if err != nil || !signed || m.Exporter.Name != "Iglu (nightly backup)" || files["settings/01-general.yaml"] == nil {
		t.Fatalf("bundle: signed %v, %v, %+v", signed, err, m)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the old backup is still there: %v", err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Fatalf("a file Iglu did not write was removed: %v", err)
	}
	list, err := e.Backups(ctx)
	if err != nil || len(list) != 1 || list[0].Path != path {
		t.Fatalf("backups = %+v, %v", list, err)
	}

	// Within a day nothing more is made; a day later the next one is.
	if again, err := e.BackUpDaily(ctx, dir, 90); err != nil || again != "" {
		t.Fatalf("a second backup the same day = %q, %v", again, err)
	}
	// An upgrade wants one that is newer than itself (spec §15.4).
	if _, err := e.Pool.Exec(ctx, `INSERT INTO upgrades (host, from_version, version, bundle_asked_at) VALUES ('iglu-1', 'v1.4.0', 'v1.5.0', clock_timestamp())`); err != nil {
		t.Fatal(err)
	}
	noon := e.Now()
	e.Now = func() time.Time { return noon.Add(time.Minute) }
	if asked, err := e.BackUpDaily(ctx, dir, 90); err != nil || asked == "" {
		t.Fatalf("the backup an upgrade asked for = %q, %v", asked, err)
	}
	if again, err := e.BackUpDaily(ctx, dir, 90); err != nil || again != "" {
		t.Fatalf("a second backup for the same upgrade = %q, %v", again, err)
	}
	later := time.Now().Add(25 * time.Hour) // the record's time is the database's
	e.Now = func() time.Time { return later }
	if next, err := e.BackUpDaily(ctx, dir, 90); err != nil || next == "" || next == path {
		t.Fatalf("the next day's backup = %q, %v", next, err)
	}
}
