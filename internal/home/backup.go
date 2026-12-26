package home

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/backup"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Carried are the variables of the server's environment that a backup takes
// along: those that have no setting, and that mean the same on another server.
// One that names a file or a port does not, nor do those that need such a file:
// of a secrets store and of iglu-hostd.
var Carried = []string{"IGLU_BASE_URL", "IGLU_WORKSPACE_DOMAIN", "IGLU_ENTRA_CLIENT_SECRET", "IGLU_ENTRA_PUSH_CLIENT_SECRET", "IGLU_OIDC_CLIENT_SECRET",
	"IGLU_GITHUB_CLIENT_SECRET", "IGLU_PVE_TOKEN_SECRET", "IGLU_PVE_CA", "IGLU_DATA_AWS_ACCESS_KEY_ID", "IGLU_DATA_AWS_SECRET_ACCESS_KEY",
	"IGLU_BOOTSTRAP_ADMIN_UPNS", "IGLU_ALERT_WEBHOOK_SECRET", "IGLU_COLLAB_KEY", "METRICS_TOKEN", "METRICS_ALLOW_CIDRS"}

// BackUp writes a backup of this Iglu to w (§49.1).
func (s *Service) BackUp(ctx context.Context, w io.Writer, passphrase string) (backup.Manifest, error) {
	keys, err := Keys(s.Getenv, false)
	if err != nil {
		return backup.Manifest{}, err
	}
	src := backup.Source{Pool: s.pool, Version: release.Version(), Keys: keys, Environment: map[string]string{}}
	for _, name := range Carried {
		if v := s.Getenv(name); v != "" {
			src.Environment[name] = v
		}
	}
	now, err := s.Installation(ctx)
	if err != nil {
		return backup.Manifest{}, err
	}
	switch {
	case now == nil:
		if src.Of = s.Getenv("IGLU_BASE_URL"); src.Of == "" {
			return backup.Manifest{}, errors.New("IGLU_BASE_URL is not set. Load the environment of iglu-server first: the backup needs it to configure another server")
		}
	case now.Home:
		owner, err := s.Owner(ctx)
		if err != nil {
			return backup.Manifest{}, err
		}
		src.Home, src.Of = true, owner.Name
	default:
		src.Of = With(s.Getenv, now.Values)("IGLU_BASE_URL")
	}
	return backup.Write(ctx, w, passphrase, src)
}

// keptBackups is how many the owner's folder holds.
const keptBackups = 14

// backupLayout names a backup by the time it was made.
const backupLayout = "iglu-backup-20060102-150405.tar.gz.age"

// halfBackup names one that is being written.
const halfBackup = "iglu-backup-*.part"

// BackupName is the name of a backup that is made now.
func (s *Service) BackupName() string { return s.now().UTC().Format(backupLayout) }

// passphraseContext binds the sealed passphrase to its column.
var passphraseContext = []byte("installation.backup_passphrase_enc")

// Backups is what the owner of a home set for them.
type Backups struct {
	// Passphrase says that there is one.
	Passphrase bool
	// Folder gets a backup every day, unless it is empty.
	Folder string
	// At is when the last daily one was made, and Problem why a later one was not.
	At      time.Time
	Problem string
}

// Backups returns what the owner set.
func (s *Service) Backups(ctx context.Context) (Backups, error) {
	row, err := s.backups(ctx)
	return Backups{Passphrase: len(row.BackupPassphraseEnc) > 0, Folder: row.BackupFolder, At: row.BackupAt.Time, Problem: row.BackupProblem}, err
}

func (s *Service) backups(ctx context.Context) (store.HomeBackupsRow, error) {
	row, err := store.New(s.db).HomeBackups(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrNotHome
	}
	if err != nil {
		return row, fmt.Errorf("home: %w", err)
	}
	return row, nil
}

// SetBackupPassphrase has the backups from now on open with passphrase.
func (s *Service) SetBackupPassphrase(ctx context.Context, passphrase string) error {
	if err := backup.CheckPassphrase(passphrase); err != nil {
		return &WrongError{"backup", "Use a passphrase of at least 12 characters."}
	}
	sealed, err := s.keys.Seal([]byte(passphrase), passphraseContext)
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}
	n, err := store.New(s.db).SetBackupPassphrase(ctx, sealed)
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}
	if n == 0 {
		return ErrNotHome
	}
	return nil
}

// SetBackupFolder has folder, which BackUpTo just filled, get a backup every
// day. An empty one ends that.
func (s *Service) SetBackupFolder(ctx context.Context, folder string) error {
	at := pgtype.Timestamptz{Time: s.now(), Valid: folder != ""}
	if err := store.New(s.db).SetBackupFolder(ctx, store.SetBackupFolderParams{Folder: folder, At: at}); err != nil {
		return fmt.Errorf("home: %w", err)
	}
	return nil
}

// Daily is how a daily backup went.
type Daily struct {
	Folder string
	// News is true for a failure that comes after a success.
	News bool
}

// BackUpDaily puts a backup into the owner's folder when the last one there is
// a day old, for a worker that calls it often. It returns nil when none is due.
func (s *Service) BackUpDaily(ctx context.Context) (*Daily, error) {
	was, err := s.Backups(ctx)
	if err != nil || was.Folder == "" || s.now().Sub(was.At) < 23*time.Hour {
		return nil, err
	}
	out := &Daily{Folder: was.Folder}
	now := store.SetBackupOutcomeParams{Folder: was.Folder, At: pgtype.Timestamptz{Time: s.now(), Valid: true}}
	// Not made if it is missing: that is a disk that is not there.
	failed := s.writeTo(ctx, was.Folder)
	if failed != nil {
		out.News = was.Problem == ""
		now.At, now.Problem = pgtype.Timestamptz{Time: was.At, Valid: !was.At.IsZero()}, "Something went wrong. The log of the Iglu server says what."
		if wrong, ok := errors.AsType[*WrongError](failed); ok {
			now.Problem = wrong.Message
		}
	}
	if err := store.New(s.db).SetBackupOutcome(context.WithoutCancel(ctx), now); err != nil {
		return out, errors.Join(failed, fmt.Errorf("home: %w", err))
	}
	return out, failed
}

// OwnBackUp writes a backup to w that opens with the owner's passphrase.
func (s *Service) OwnBackUp(ctx context.Context, w io.Writer) (backup.Manifest, error) {
	row, err := s.backups(ctx)
	if err != nil {
		return backup.Manifest{}, err
	}
	if len(row.BackupPassphraseEnc) == 0 {
		return backup.Manifest{}, &WrongError{"backup", "Choose a passphrase for your backups first."}
	}
	passphrase, err := s.keys.Open(row.BackupPassphraseEnc, passphraseContext)
	if err != nil {
		return backup.Manifest{}, fmt.Errorf("home: the passphrase of the backups: %w", err)
	}
	// Each takes 256 MB, so they take turns.
	s.backingUp.Lock()
	defer s.backingUp.Unlock()
	return s.BackUp(ctx, w, string(passphrase))
}

// BackUpTo puts a backup into folder, which it makes if there is none, and
// takes the oldest away.
func (s *Service) BackUpTo(ctx context.Context, folder string) error {
	if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder {
		return &WrongError{"backup", "Enter a folder of the Iglu server that starts with /, such as /mnt/backups/iglu."}
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return unkept(folder, err)
	}
	return s.writeTo(ctx, folder)
}

// unkept is err in words for the owner, if it is about folder.
func unkept(folder string, err error) error {
	path, ok := errors.AsType[*fs.PathError](err)
	if !ok || !strings.HasPrefix(path.Path, folder) && !strings.HasPrefix(folder, path.Path) {
		return err
	}
	if errors.Is(err, syscall.EROFS) { // deploy/iglu-server.service and docker-compose.yml open Iglu's own folder only
		return &WrongError{"backup", "Iglu runs without the right to write to " + folder + ". Let it in, with ReadWritePaths=-" + folder +
			" in its systemd service or a volume in Docker, and start it again. Its guide for a home has the steps, under Backups."}
	}
	return &WrongError{"backup", "Iglu cannot keep a backup in " + folder + ": " + path.Err.Error() + "."}
}

func (s *Service) writeTo(ctx context.Context, folder string) (err error) {
	defer func() { err = unkept(folder, err) }()
	// Written aside and renamed, so that a backup is never half there.
	f, err := os.CreateTemp(folder, halfBackup)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // unless it has its name by then
	_, err = s.OwnBackUp(ctx, f)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(folder, s.BackupName())); err != nil {
		return err
	}
	return prune(folder, s.now())
}

// prune leaves the newest backups in folder, and every file that is not one.
func prune(folder string, now time.Time) error {
	files, err := os.ReadDir(folder) // by name, so by age
	if err != nil {
		return err
	}
	var old []string
	files = slices.DeleteFunc(files, func(f fs.DirEntry) bool {
		if half, _ := filepath.Match(halfBackup, f.Name()); half {
			// A server that stopped left it, unless somebody is writing it.
			if about, err := f.Info(); err == nil && about.Mode().IsRegular() && now.Sub(about.ModTime()) > 24*time.Hour {
				old = append(old, f.Name())
			}
		}
		_, err := time.Parse(backupLayout, f.Name())
		return err != nil || !f.Type().IsRegular()
	})
	for _, f := range files[:max(0, len(files)-keptBackups)] {
		old = append(old, f.Name())
	}
	for _, name := range old {
		if err := os.Remove(filepath.Join(folder, name)); err != nil && !errors.Is(err, fs.ErrNotExist) { // another backup made room too
			return err
		}
	}
	return nil
}
