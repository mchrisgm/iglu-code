package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/mchrisgm/iglu-code/internal/atrest"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// importStorageCheck stores a host's storage encryption check (spec §18):
// the JSON `scripts/check-storage-encryption.sh` prints.
// With --node it takes a check of that host only, for a key a node sends with.
func importStorageCheck(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("iglu-admin storage import-check", flag.ContinueOnError)
	flags.SetOutput(stderr)
	node := flags.String("node", "", "take a check of this `host` only")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return 2
	}
	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	s := atrest.New(pool, settings.New(pool).Decode)
	s.Audit = audit.New(pool, keys)
	report, err := s.Parse(stdin)
	if err == nil && *node != "" && report.Node != *node {
		err = fmt.Errorf("this is a check of %s, and only one of %s is taken here", report.Node, *node)
	}
	if err == nil {
		err = s.Import(ctx, report)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	all := len(report.Storages) + len(report.Paths)
	open := ""
	encrypted := all
	add := func(name, detail string) {
		encrypted--
		open += "Not encrypted: " + name + " (" + detail + ")\n"
	}
	for _, x := range report.Storages {
		if !x.Encrypted {
			add(x.ID, x.Detail)
		}
	}
	for _, x := range report.Paths {
		if !x.Encrypted {
			add(x.Path, x.Detail)
		}
	}
	_, _ = fmt.Fprintf(stdout, "Stored the check of %s: %d of %d encrypted.\n%s", report.Node, encrypted, all, open)
	return 0
}
