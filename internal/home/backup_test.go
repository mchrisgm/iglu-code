package home

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/backup"
)

const backupPassphrase = "a dozen or more" //nolint:gosec // G101: made up

func (f *fixture) folder(t *testing.T, dir string) (names []string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		names = append(names, file.Name())
	}
	return names
}

func wrong(t *testing.T, err error, says string) {
	t.Helper()
	if e, ok := errors.AsType[*WrongError](err); !ok || !strings.Contains(e.Message, says) {
		t.Errorf("%v, want a refusal with %q", err, says)
	}
}

func TestTheOwnersFolderGetsABackupEveryDay(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	f.Getenv = func(name string) string { return map[string]string{"IGLU_ENC_KEYS": testKeys}[name] }
	f.atHome(t, map[string]string{})
	dir := filepath.Join(t.TempDir(), "disk", "iglu")
	wrong(t, f.BackUpTo(ctx, dir), "passphrase")
	wrong(t, f.SetBackupPassphrase(ctx, "too short"), "12")
	if err := f.SetBackupPassphrase(ctx, backupPassphrase); err != nil {
		t.Fatal(err)
	}
	wrong(t, f.BackUpTo(ctx, "backups"), "starts with /")
	if made, err := f.BackUpDaily(ctx); err != nil || made != nil {
		t.Errorf("without a folder: %+v, %v", made, err)
	}

	if err := errors.Join(f.BackUpTo(ctx, dir), f.SetBackupFolder(ctx, dir)); err != nil {
		t.Fatal(err)
	}
	first := f.folder(t, dir)
	if len(first) != 1 {
		t.Fatalf("the folder has %v", first)
	}
	file, err := os.Open(filepath.Join(dir, first[0])) //nolint:gosec // G304: a folder of this test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if got, err := backup.Open(file, backupPassphrase); err != nil || got.Manifest.Of != "Robin" || got.Keys != testKeys {
		t.Errorf("the file is %+v, %v", got, err)
	}
	if made, err := f.BackUpDaily(ctx); err != nil || made != nil {
		t.Errorf("a second one on the same day: %+v, %v", made, err)
	}

	// Only Iglu's own old files make room for a new one.
	others := []string{"iglu-backup-mine.tar.gz.age", "photo.jpg"}
	for i := range 15 {
		others = append(others, f.now.AddDate(0, 0, -20+i).UTC().Format(backupLayout))
	}
	for _, name := range others {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.now = f.now.Add(24 * time.Hour)
	if made, err := f.BackUpDaily(ctx); err != nil || made == nil {
		t.Fatalf("a day later: %+v, %v", made, err)
	}
	left := f.folder(t, dir)
	if len(left) != 2+keptBackups || !slices.Contains(left, others[0]) || !slices.Contains(left, others[1]) || !slices.Contains(left, first[0]) || slices.Contains(left, others[4]) {
		t.Errorf("the folder has %v", left)
	}
	if now, err := f.Backups(ctx); err != nil || !now.Passphrase || now.Folder != dir || now.Problem != "" || now.At.Sub(f.now).Abs() > time.Second {
		t.Errorf("Backups = %+v, %v", now, err)
	}
}

func TestABackupThatFailsSaysWhy(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t)
	f.Getenv = func(name string) string { return map[string]string{"IGLU_ENC_KEYS": testKeys}[name] }
	f.atHome(t, map[string]string{})
	if err := f.SetBackupPassphrase(ctx, backupPassphrase); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "disk")
	if err := errors.Join(f.BackUpTo(ctx, dir), f.SetBackupFolder(ctx, dir)); err != nil {
		t.Fatal(err)
	}
	was := f.now
	f.now = f.now.Add(24 * time.Hour)
	// The disk is not mounted. A new folder in its place would hide that.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	for i, news := range []bool{true, false} {
		made, err := f.BackUpDaily(ctx)
		wrong(t, err, dir)
		if made == nil || made.News != news {
			t.Errorf("failure %d = %+v, want news: %v", i+1, made, news)
		}
	}
	if now, err := f.Backups(ctx); err != nil || !strings.Contains(now.Problem, dir) || now.At.Sub(was).Abs() > time.Second {
		t.Errorf("Backups = %+v, %v", now, err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if made, err := f.BackUpDaily(ctx); err != nil || made == nil {
		t.Fatalf("with the disk back: %+v, %v", made, err)
	}
	if now, err := f.Backups(ctx); err != nil || now.Problem != "" || len(f.folder(t, dir)) != 1 {
		t.Errorf("Backups = %+v, %v", now, err)
	}
}

// The service file lets Iglu write to its own folder only, and the system's
// words for that point at the disk instead.
func TestAFolderThatSystemdForbidsSaysHowToAllowIt(t *testing.T) {
	wrong(t, unkept("/mnt/backups", &fs.PathError{Op: "open", Path: "/mnt/backups/iglu.part", Err: syscall.EROFS}), "ReadWritePaths=-/mnt/backups")
}
