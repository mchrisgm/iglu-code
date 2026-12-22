package privacy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAStagedExportIsTakenOnceAndTheSweepClearsWhatIsLeft(t *testing.T) {
	pool, log := privacyDB(t)
	ctx := context.Background()
	ana := row(t, pool, `INSERT INTO users (display_name) VALUES ('Ana') RETURNING id::text`)
	bob := row(t, pool, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	olga := row(t, pool, `INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text`)
	svc := New(pool, log, defaults{})
	x, err := svc.Collect(ctx, ana, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Stage(ctx, x, olga, "a.zip"); !errors.Is(err, ErrNoStaging) {
		t.Fatalf("without a staging store: %v", err)
	}
	svc.Staging = filepath.Join(t.TempDir(), "staging")
	now := time.Now()
	svc.Now = func() time.Time { return now }
	stage := func(person string) Staged {
		t.Helper()
		x.Subject = person
		e, err := svc.Stage(ctx, x, olga, "a.zip")
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	files := func() int {
		names, _ := filepath.Glob(filepath.Join(svc.Staging, "*"))
		return len(names)
	}

	e := stage(ana)
	if _, err := svc.Export(ctx, e.ID, ana); !errors.Is(err, ErrNoExport) {
		t.Errorf("the person it is about could take it: %v", err)
	}
	found, err := svc.Export(ctx, e.ID, olga)
	if err != nil || found.SubjectID != ana || found.Name != "a.zip" {
		t.Fatalf("found %+v, %v", found, err)
	}
	f, err := svc.TakeExport(ctx, found)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := f.Stat(); err != nil || info.Size() == 0 {
		t.Errorf("the open file: %v, %v", info, err)
	}
	_ = f.Close()
	if _, err := svc.TakeExport(ctx, found); err == nil || files() != 0 {
		t.Errorf("taken twice: %v, %d files left", err, files())
	}

	// One waits, one's person is erased, one is another request's.
	waiting := stage(ana)
	stage(bob)
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, bob); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svc.Staging, "a-download"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := svc.SweepExports(ctx); err != nil || files() != 2 {
		t.Errorf("after the sweep: %v, %d files, want the waiting export and the download", err, files())
	}
	now = now.Add(ExportLife)
	if _, err := svc.Export(ctx, waiting.ID, olga); !errors.Is(err, ErrNoExport) {
		t.Errorf("an expired link: %v", err)
	}
	if err := svc.SweepExports(ctx); err != nil || files() != 1 {
		t.Errorf("after it expired: %v, %d files", err, files())
	}
}
