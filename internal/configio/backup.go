package configio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// backupLayout is how a scheduled backup's file is named, so pruning removes
// only files Iglu wrote: iglu-config-YYYYMMDD-HHMMSS.zip.
const backupLayout = "iglu-config-20060102-150405.zip"

// Backup is one scheduled backup Iglu made.
type Backup struct {
	ID, SHA256, Path string
	CreatedAt        time.Time
}

// Backups are the scheduled backups made, newest first.
func (e *Exporter) Backups(ctx context.Context) ([]Backup, error) {
	rows, err := store.New(e.Pool).ConfigBackups(ctx)
	if err != nil {
		return nil, fmt.Errorf("configio: backups: %w", err)
	}
	out := make([]Backup, len(rows))
	for i, r := range rows {
		out[i] = Backup{ID: r.ID.String(), SHA256: r.Sha256, Path: r.Path, CreatedAt: r.CreatedAt.Time}
	}
	return out, nil
}

// BackUp writes a signed bundle of all of Iglu's configuration into dir
// (spec §13.4: `configio.backup_path`), readable by Iglu alone, records it,
// and removes the backups in dir older than keepDays. dir must be an
// absolute, clean path; the storage under it is the deployment's to encrypt.
func (e *Exporter) BackUp(ctx context.Context, dir string, keepDays int) (string, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return "", &Problem{"The backup folder must be an absolute path, such as /var/lib/iglu/config-backups."}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("configio: backup folder: %w", err)
	}
	sel := Selection{Settings: []string{"all"}, Kinds: Kinds, PolicyVersions: "all", GroupMembers: true}
	bundle, m, err := e.export(ctx, sel, "yaml", Person{Name: "Iglu (nightly backup)"}, nil, "")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, m.ExportedAt.Format(backupLayout))
	// Written aside and renamed, so a backup is never half there.
	tmp := path + ".part"
	if err := os.WriteFile(tmp, bundle, 0o600); err != nil {
		return "", fmt.Errorf("configio: backup: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", fmt.Errorf("configio: backup: %w", err)
	}
	sum := sha256.Sum256(bundle)
	if err := e.Record(ctx, m, map[string]string{"type": "global"}, hex.EncodeToString(sum[:]), "", path); err != nil {
		return "", err
	}
	var audited error
	if e.Audit != nil { // every export is audited (spec §13.4); Iglu itself is the actor
		audited = e.Audit.Write(ctx, audit.Event{Action: "config.backup", Outcome: audit.Success, Details: map[string]any{
			"selection": m.Selection, "counts": m.Counts, "sha256": hex.EncodeToString(sum[:]), "key_id": m.Signature.KeyID, "path": path}})
	}
	return path, errors.Join(audited, e.prune(dir, keepDays))
}

// prune removes Iglu's backups in dir made more than keepDays ago, by the
// time in their names; other files, folders and links are left alone.
func (e *Exporter) prune(dir string, keepDays int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("configio: backup folder: %w", err)
	}
	cutoff := e.Now().UTC().AddDate(0, 0, -keepDays)
	for _, entry := range entries {
		made, err := time.Parse(backupLayout, entry.Name())
		if err != nil || !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), "iglu-config-") || !made.Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
			return fmt.Errorf("configio: prune backup: %w", err)
		}
	}
	return nil
}

// BackUpDaily makes the nightly backup (spec §13.4) when dir is set and the
// last one is a day old, or older than when an upgrade asked for one (spec
// §15.4), for a worker that calls it often. Its settings are read each time,
// so a change applies without a restart.
func (e *Exporter) BackUpDaily(ctx context.Context, dir string, keepDays int) (string, error) {
	if dir == "" {
		return "", nil
	}
	last, err := e.Backups(ctx)
	if err != nil {
		return "", err
	}
	asked, err := store.New(e.Pool).BundleAsked(ctx)
	if err != nil {
		return "", err
	}
	if len(last) > 0 && e.Now().Sub(last[0].CreatedAt) < 23*time.Hour && !last[0].CreatedAt.Before(asked.Time) {
		return "", nil
	}
	return e.BackUp(ctx, dir, keepDays)
}
