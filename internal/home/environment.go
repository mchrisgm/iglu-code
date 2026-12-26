package home

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// keysPath is where the encryption keys are when IGLU_ENC_KEYS does not hold
// them (extension spec §45.1).
func keysPath(getenv func(string) string) string { return filepath.Join(dataDir(getenv), "enc-keys") }

func dataDir(getenv func(string) string) string {
	if dir := getenv("IGLU_DATA_DIR"); dir != "" {
		return dir
	}
	return "/var/lib/iglu"
}

// DataDir is Iglu's own folder on the server's disk, which may not exist.
func (s *Service) DataDir() string { return dataDir(s.Getenv) }

// Keys returns the encryption keys in the form of IGLU_ENC_KEYS: from there, or
// from the data folder. It makes them only for an unused database: new keys
// open nothing that old ones sealed.
func Keys(getenv func(string) string, unused bool) (string, error) {
	if keys := getenv("IGLU_ENC_KEYS"); keys != "" {
		return keys, nil
	}
	path := keysPath(getenv)
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a path from the server's own environment
	if err == nil {
		return strings.TrimSpace(string(raw)), nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("the encryption keys: %w", err)
	}
	if !unused {
		return "", fmt.Errorf("IGLU_ENC_KEYS is not set and %s is missing. This database was set up with keys that open the secrets in it: put that file back, from a backup if need be", path)
	}
	key := [32]byte{}
	_, _ = rand.Read(key[:]) // never fails (crypto/rand)
	keys := "k1:" + base64.StdEncoding.EncodeToString(key[:])
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("the encryption keys need a folder that Iglu can write to; name one in IGLU_DATA_DIR: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: as above
	if err != nil {
		return "", fmt.Errorf("the encryption keys need a folder that Iglu can write to; name one in IGLU_DATA_DIR: %w", err)
	}
	_, err = f.WriteString(keys + "\n")
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return "", fmt.Errorf("the encryption keys: %w", err)
	}
	return keys, nil
}

// With returns getenv with saved behind it: a variable that is set wins.
func With(getenv func(string) string, saved map[string]string) func(string) string {
	return func(name string) string {
		if v := getenv(name); v != "" {
			return v
		}
		return saved[name]
	}
}

// Environment returns getenv with what the first start saved behind it, for
// iglu-admin. It asks the database only for a variable that is not set, and
// what cannot be read is as if it were not set.
func Environment(ctx context.Context, getenv func(string) string) func(string) string {
	keys := sync.OnceValue(func() string {
		found, _ := Keys(getenv, false) // the command says that they are not set
		return found
	})
	saved := sync.OnceValue(func() map[string]string {
		url := getenv("IGLU_DATABASE_URL")
		if url == "" || keys() == "" {
			return nil
		}
		values, err := savedValues(ctx, url, keys())
		if err != nil {
			slog.DebugContext(ctx, "what the first start saved cannot be read", "event", "home.values_unread", "error", err.Error())
		}
		return values
	})
	return func(name string) string {
		switch v := getenv(name); {
		case v != "" || name == "IGLU_DATABASE_URL":
			return v
		case name == "IGLU_ENC_KEYS":
			return keys()
		default:
			return saved()[name]
		}
	}
}

func savedValues(ctx context.Context, url, spec string) (map[string]string, error) {
	keys, err := keyring.Parse(spec)
	if err != nil {
		return nil, err
	}
	pool, err := store.Open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	found, err := New(pool, keys).Installation(ctx)
	if err != nil || found == nil {
		return nil, err
	}
	return found.Values, nil
}
