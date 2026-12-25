package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// exportRuntimes writes the artifacts of the default language versions into
// a folder for a template build to bake in (spec §12.7, §12.22): for each
// runtimes.defaults an attached policy sets, the newest version it matches.
func exportRuntimes(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("runtimes export", flag.ContinueOnError)
	flags.SetOutput(stderr)
	windows := flags.Bool("windows", false, "the builds for a Windows template")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		_, _ = fmt.Fprintln(stderr, "runtimes export needs the folder to write to")
		return 2
	}
	dir := flags.Arg(0)
	pool, _, code := connect(ctx, getenv, stderr, false)
	if code != 0 {
		return code
	}
	defer pool.Close()
	fail := func(err error) int {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	config := settings.New(pool)
	var from string
	if err := config.Load(ctx); err != nil {
		return fail(err)
	}
	if err := config.Decode("runtimes.store_dir", &from); err != nil {
		return fail(err)
	}
	if from == "" {
		return fail(errors.New("the runtime store folder (runtimes.store_dir) is not set"))
	}
	defaults, err := store.New(pool).PolicyRuntimeDefaults(ctx)
	if err != nil {
		return fail(err)
	}
	all, err := runtimes.New(pool).Installable(ctx, *windows)
	if err != nil {
		return fail(err)
	}
	var picked []runtimes.Installable
	for _, d := range defaults {
		var best runtimes.Installable
		for _, r := range all {
			if r.Lang == d.Lang && runtimes.Matches(d.Pattern, r.Version) && (best.Version == "" || runtimes.Compare(r.Version, best.Version) > 0) {
				best = r
			}
		}
		if best.Version != "" && !slices.ContainsFunc(picked, func(p runtimes.Installable) bool { return p.Lang == best.Lang && p.Version == best.Version }) {
			picked = append(picked, best)
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fail(err)
	}
	var list strings.Builder
	for _, r := range picked {
		if err := copyArtifact(filepath.Join(from, filepath.Base(r.Sha256)), filepath.Join(dir, filepath.Base(r.Sha256)), r.Sha256); err != nil {
			return fail(fmt.Errorf("%s %s: %w", r.Lang, r.Version, err))
		}
		fmt.Fprintf(&list, "%s %s %s\n", r.Lang, r.Version, r.Sha256)
		_, _ = fmt.Fprintf(stdout, "%s %s\n", r.Lang, r.Version)
	}
	if err := os.WriteFile(filepath.Join(dir, agentapi.RuntimesList), []byte(list.String()), 0o600); err != nil {
		return fail(err)
	}
	_, _ = fmt.Fprintf(stdout, "Wrote %d default versions to %s.\n", len(picked), dir)
	return 0
}

// copyArtifact copies one artifact and refuses it unless it hashes to want.
func copyArtifact(from, to, want string) (err error) {
	in, err := os.Open(from) //nolint:gosec // the runtime store, by checksum
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.Create(to) //nolint:gosec // the folder the operator named
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && hex.EncodeToString(h.Sum(nil)) != want {
		err = errors.New("the stored artifact does not match its SHA-256")
	}
	if err != nil {
		_ = os.Remove(to)
	}
	return err
}
