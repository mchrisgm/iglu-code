package home

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"

	"github.com/mchrisgm/iglu-code/internal/backup"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Carried are the variables of the server's environment that a backup takes
// along: those that have no setting, and that mean the same on another server.
// One that names a file or a port does not.
var Carried = []string{"IGLU_BASE_URL", "IGLU_WORKSPACE_DOMAIN", "IGLU_ENTRA_CLIENT_SECRET", "IGLU_ENTRA_PUSH_CLIENT_SECRET", "IGLU_OIDC_CLIENT_SECRET",
	"IGLU_GITHUB_CLIENT_SECRET", "IGLU_PVE_TOKEN_SECRET", "IGLU_PVE_CA", "IGLU_DATA_AWS_ACCESS_KEY_ID", "IGLU_DATA_AWS_SECRET_ACCESS_KEY",
	"IGLU_BOOTSTRAP_ADMIN_UPNS", "IGLU_ALERT_WEBHOOK_SECRET", "IGLU_COLLAB_KEY", "METRICS_TOKEN", "METRICS_ALLOW_CIDRS"}

// BackUp writes a backup of this Iglu to w (§49.1). own is the environment of
// the server, without what the first start saved, and keys are in the form of
// IGLU_ENC_KEYS.
func (s *Service) BackUp(ctx context.Context, w io.Writer, passphrase, version, keys string, own func(string) string) (backup.Manifest, error) {
	src := backup.Source{Pool: s.pool, Version: version, Keys: keys, Environment: map[string]string{}}
	for _, name := range Carried {
		if v := own(name); v != "" {
			src.Environment[name] = v
		}
	}
	now, err := s.Installation(ctx)
	if err != nil {
		return backup.Manifest{}, err
	}
	switch {
	case now == nil:
		src.Of = own("IGLU_BASE_URL")
	case now.Home:
		owner, err := s.Owner(ctx)
		if err != nil {
			return backup.Manifest{}, err
		}
		src.Home, src.Of = true, owner.Name
	default:
		src.Of = With(own, now.Values)("IGLU_BASE_URL")
	}
	return backup.Write(ctx, w, passphrase, src)
}

// Arrive makes what a backup brought the installation of this server, with the
// values that the environment of its old one had (§49.4). A home is at address
// from now on.
func (s *Service) Arrive(ctx context.Context, environment map[string]string, address string) error {
	now, err := s.Installation(ctx)
	if err != nil {
		return err
	}
	if now == nil {
		return s.Save(ctx, Setup{Values: environment})
	}
	maps.Copy(now.Values, environment)
	if now.Home {
		now.Values["IGLU_BASE_URL"] = address
		if err := s.keepHTTPS(ctx, address); err != nil {
			return err
		}
	}
	return s.saveValues(ctx, now.Values)
}

// keepHTTPS has Iglu refuse plain HTTP only where the devices that trust its
// certificate can open it.
func (s *Service) keepHTTPS(ctx context.Context, address string) error {
	at, err := url.Parse(address)
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}
	now, err := s.readHTTPS(ctx)
	if err != nil || !now.only || now.Covers(at.Hostname()) {
		return err
	}
	return s.OnlyHTTPS(ctx, false)
}

func (s *Service) saveValues(ctx context.Context, values map[string]string) error {
	sealed, err := s.seal(values)
	if err != nil {
		return err
	}
	if err := store.New(s.db).SetInstallationValues(ctx, sealed); err != nil {
		return fmt.Errorf("home: %w", err)
	}
	return nil
}

// ReplaceKeys puts other encryption keys into the data folder, for a database
// that needs them. undo, never nil, puts
// the old ones back.
func ReplaceKeys(getenv func(string) string, keys string) (undo func() error, err error) {
	undo = func() error { return nil }
	path := keysPath(getenv)
	old, err := os.ReadFile(path) //nolint:gosec // G304: a path from the server's own environment
	if err != nil {
		return undo, fmt.Errorf("the encryption keys: %w", err)
	}
	if err := writeKeys(path, []byte(keys+"\n")); err != nil {
		return undo, fmt.Errorf("the encryption keys: %w", err)
	}
	return func() error { return writeKeys(path, old) }, nil
}

// writeKeys replaces the file in one step: half a key opens nothing.
func writeKeys(path string, content []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*") // only its owner can read it
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
