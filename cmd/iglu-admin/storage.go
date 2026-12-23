package main

import (
	"context"
	"fmt"
	"io"

	"github.com/mchrisgm/iglu-code/internal/atrest"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// importStorageCheck stores a host's storage encryption check (spec §18):
// the JSON `scripts/check-storage-encryption.sh` prints.
func importStorageCheck(ctx context.Context, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	s := atrest.New(pool, settings.New(pool).Decode)
	s.Audit = audit.New(pool, keys)
	report, err := s.Parse(stdin)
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
