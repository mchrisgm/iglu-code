package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/backup"
	"github.com/mchrisgm/iglu-code/internal/home"
)

// backUp runs "backup FILE", which puts everything that Iglu knows into one
// encrypted file (extension spec §49.2). env is the environment without what the
// first start saved, because that is in the database already.
func backUp(ctx context.Context, path string, env func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	say := func(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }
	pool, keys, code := connect(ctx, home.Environment(ctx, env), stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	say(stdout, "A passphrase for the backup, at least 12 characters, then Enter. Nobody can open the backup without it:")
	passphrase, err := readLine(stdin)
	if err == nil {
		err = backup.CheckPassphrase(passphrase)
	}
	if err != nil {
		say(stderr, "%v", err)
		return 1
	}
	service := home.New(pool, keys)
	service.Getenv = env
	made, err := writeNew(path, func(w io.Writer) (backup.Manifest, error) { return service.BackUp(ctx, w, passphrase) })
	if err != nil {
		say(stderr, "%v", err)
		return 1
	}
	if full, err := filepath.Abs(path); err == nil {
		path = full
	}
	host, _ := os.Hostname()
	if err := audit.New(pool, keys).Write(ctx, audit.Event{Action: "home.backup", TargetType: "home", Outcome: audit.Success,
		Details: map[string]any{"to": path, "host": host}}); err != nil {
		say(stderr, "The backup is made, but the audit log could not say so: %v", err)
		return 1
	}
	say(stdout, "%s holds a backup of this Iglu, with %d igloos. Keep it, and its passphrase, somewhere other than on this server.", path, made.Igloos)
	return 0
}

// writeNew has write fill a new file at path, and leaves none if it fails.
func writeNew(path string, write func(io.Writer) (backup.Manifest, error)) (backup.Manifest, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: whoever runs this names the file
	if err != nil {
		return backup.Manifest{}, err
	}
	made, err := write(f)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return made, errors.Join(err, os.Remove(path))
	}
	return made, nil
}
