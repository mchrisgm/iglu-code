package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/atrest"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// checkEncryption makes the encryption-at-rest service (spec §18), and
// refuses to start where encrypted storage is required and something Iglu
// keeps was not found so in the last 7 days (spec §31).
func checkEncryption(ctx context.Context, cfg config, getenv func(string) string, pool *pgxpool.Pool, decode atrest.Decode, log *audit.Log) (*atrest.Service, error) {
	s := atrest.New(pool, decode)
	s.Hosts, s.Audit = cfg.hosts, log
	inUse, err := stagingDir(cfg.mock, decode)
	if err != nil {
		return nil, err
	}
	s.Folders = func(decode atrest.Decode) ([]atrest.Folder, error) { return ownFolders(cfg, decode, getenv, inUse) }
	if cfg.mock {
		s.Storage = proxmox.FakeStorage
		return s, nil
	}
	err = s.MayStart(ctx)
	if err != nil && cfg.insecureDev {
		slog.Warn("IGLU_ALLOW_INSECURE_DEV is set: Iglu starts on storage that is not known to be encrypted. Never run this with real users or data.",
			"event", "server.storage_not_encrypted", "error", err.Error())
		return s, nil
	}
	return s, err
}

// ownFolders are the folders Iglu keeps data in. Published sites and
// uploaded starters are not among them: they are sealed in the database.
// inUse is the staging folder this server started with, which it uses until
// it restarts.
func ownFolders(cfg config, decode atrest.Decode, getenv func(string) string, inUse string) ([]atrest.Folder, error) {
	staging, err := stagingDir(cfg.mock, decode)
	folders := []atrest.Folder{{Name: "Download staging", Path: staging, Setting: "storage.staging_path"}}
	if staging != inUse {
		folders = append(folders, atrest.Folder{Name: "Download staging until Iglu restarts", Path: inUse, Setting: "storage.staging_path"})
	}
	var backups, runtimes string
	desktops, notDesktops := desktopDir(cfg.mock, decode)
	err = errors.Join(err, notDesktops, decode("configio.backup_path", &backups), decode("runtimes.store_dir", &runtimes))
	for _, f := range []atrest.Folder{{Name: "Forensic bundles", Path: forensicDir(cfg.mock, getenv)}, {Name: "Configuration backups", Path: backups},
		{Name: "Runtime store", Path: runtimes}, {Name: "Audit archive", Path: cfg.auditArchive}, {Name: "Desktop recordings and files", Path: desktops, Setting: "desktop.shared_path"}} {
		if f.Path != "" {
			folders = append(folders, f)
		}
	}
	return folders, err
}

// stagingDir is the download staging store (spec §16.2):
// storage.staging_path, or in mock mode a folder in the temporary directory.
// Unset otherwise, download requests are refused.
func stagingDir(mock bool, decode atrest.Decode) (dir string, err error) {
	if err = decode("storage.staging_path", &dir); err != nil || dir != "" || !mock {
		return dir, err
	}
	return filepath.Join(os.TempDir(), "iglu-downloads"), nil
}

// seedMockEncryption gives the demo what a check on Iglu's host would find
// for Iglu's own folders. The nodes' storages come from the Fake helper.
func seedMockEncryption(ctx context.Context, s *atrest.Service, decode atrest.Decode) error {
	if _, err := s.Status(ctx); err != nil { // leaves the markers
		return err
	}
	folders, err := s.Folders(decode)
	if err != nil {
		return err
	}
	r := hostapi.EncryptionReport{Version: 1, Node: "iglu-host", CheckedAt: time.Now()}
	for _, f := range folders {
		mark, err := os.ReadFile(filepath.Join(f.Path, ".iglu-volume"))
		if err != nil {
			return err
		}
		r.Paths = append(r.Paths, hostapi.EncryptedPath{Path: f.Path, Marker: strings.TrimSpace(string(mark)),
			Encryption: hostapi.Encryption{Encrypted: true, Cipher: "aes-xts-plain64", KeysLoaded: true, Detail: "LUKS2 volume iglu-data (mock)"}})
	}
	return s.Import(ctx, r)
}
