package privacy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// ExportLife is how long an export's link lasts. It works once, as a
// download's does unless its policy says otherwise.
const ExportLife = 24 * time.Hour

// stagedPrefix starts the name of every export in the staging store, which
// download requests share.
const stagedPrefix = "privacy-export-"

var (
	// ErrNoStaging is returned while no download staging store is set up.
	ErrNoStaging = errors.New("privacy: no download staging store")
	// ErrNoExport is returned for a link that was used, has expired or is
	// someone else's.
	ErrNoExport = errors.New("privacy: no such export")
)

// Staged is an export in the staging store, waiting for the one download.
type Staged struct {
	ID, SubjectID, Name string
	ExpiresAt           time.Time
}

func (s *Service) stagedPath(id string) string {
	return filepath.Join(s.Staging, stagedPrefix+id+".zip")
}

// Stage writes a bundle to the download staging store for by alone to
// download (spec §21.1).
func (s *Service) Stage(ctx context.Context, x Export, by, name string) (Staged, error) {
	if s.Staging == "" {
		return Staged{}, ErrNoStaging
	}
	var subject, asker pgtype.UUID
	if err := errors.Join(subject.Scan(x.Subject), asker.Scan(by)); err != nil {
		return Staged{}, ErrNoPerson
	}
	// The row comes first: a file with no row is one the sweep deletes.
	row, err := store.New(s.pool).InsertPrivacyExport(ctx, store.InsertPrivacyExportParams{SubjectID: subject, RequestedBy: asker,
		FileName: name, ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(ExportLife), Valid: true}})
	if err != nil {
		return Staged{}, fmt.Errorf("privacy: stage an export: %w", err)
	}
	err = os.MkdirAll(s.Staging, 0o700)
	var f *os.File
	if err == nil {
		f, err = os.OpenFile(s.stagedPath(row.ID.String()), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	}
	if err == nil {
		err = errors.Join(WriteZip(f, x), f.Close())
	}
	if err != nil {
		return Staged{}, fmt.Errorf("privacy: write an export: %w", err) // the sweep deletes what is left
	}
	return stagedOf(row), nil
}

func stagedOf(r store.PrivacyExport) Staged {
	return Staged{ID: r.ID.String(), SubjectID: r.SubjectID.String(), Name: r.FileName, ExpiresAt: r.ExpiresAt.Time}
}

// Export finds an export that by may still download.
func (s *Service) Export(ctx context.Context, id, by string) (Staged, error) {
	var export, asker pgtype.UUID
	if err := errors.Join(export.Scan(id), asker.Scan(by)); err != nil {
		return Staged{}, ErrNoExport
	}
	row, err := store.New(s.pool).PrivacyExport(ctx, store.PrivacyExportParams{ID: export, RequestedBy: asker, Now: pgtype.Timestamptz{Time: s.now(), Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		return Staged{}, ErrNoExport
	}
	if err != nil {
		return Staged{}, fmt.Errorf("privacy: find an export: %w", err)
	}
	return stagedOf(row), nil
}

// TakeExport spends the link and returns the file, which is gone from the
// store once it is closed. It is opened first, so an instance without it
// fails without spending the link.
func (s *Service) TakeExport(ctx context.Context, e Staged) (*os.File, error) {
	f, err := os.Open(s.stagedPath(e.ID))
	if err != nil {
		return nil, fmt.Errorf("privacy: open an export: %w", err)
	}
	var id pgtype.UUID
	if err := id.Scan(e.ID); err != nil {
		_ = f.Close()
		return nil, err
	}
	n, err := store.New(s.pool).DeletePrivacyExport(ctx, id)
	if err != nil || n == 0 {
		_ = f.Close()
		if err == nil {
			err = ErrNoExport // another download was faster
		}
		return nil, err
	}
	_ = os.Remove(s.stagedPath(e.ID)) // the sweep retries
	return f, nil
}

// SweepExports deletes exports whose link has expired, and files whose
// export is gone: used, or with a person who was erased.
func (s *Service) SweepExports(ctx context.Context) error {
	if s.Staging == "" {
		return nil
	}
	// The files are listed before the rows: one written in between has a row.
	files, err := filepath.Glob(filepath.Join(s.Staging, stagedPrefix+"*.zip"))
	if err != nil {
		return err
	}
	live, err := store.New(s.pool).ExpirePrivacyExports(ctx, pgtype.Timestamptz{Time: s.now(), Valid: true})
	if err != nil {
		return fmt.Errorf("privacy: expire exports: %w", err)
	}
	keep := map[string]bool{}
	for _, id := range live {
		keep[id.String()] = true
	}
	for _, name := range files {
		id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(name), stagedPrefix), ".zip")
		if keep[id] {
			continue
		}
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("privacy: delete an export: %w", err)
		}
	}
	return nil
}
