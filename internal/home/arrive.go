package home

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Arrive makes what a backup brought the installation of this server, with the
// values that the environment of its old one had (§49.4). A home is at address
// from now on. Assistants and iglu commands sign in again as every device does:
// one of them may have been signed out since the backup.
func (s *Service) Arrive(ctx context.Context, environment map[string]string, address string) error {
	if err := store.New(s.db).EndTokens(ctx); err != nil {
		return fmt.Errorf("home: %w", err)
	}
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
// that needs them. undo, never nil, puts the old ones back.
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
