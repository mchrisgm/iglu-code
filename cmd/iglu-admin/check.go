package main

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// verifyAudit checks the audit chain in the database (spec §21), for when the
// dashboard is down or not to be trusted. The keys check the signed
// checkpoint that stands for purged events.
func verifyAudit(ctx context.Context, getenv func(string) string, stdout, stderr io.Writer) int {
	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	v, err := audit.New(pool, keys).Verify(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	if v.BrokenAt != 0 {
		_, _ = fmt.Fprintf(stdout, "The audit log is broken at event %d, after %d good events.\n", v.BrokenAt, v.Checked)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "%d events, chain intact.\n", v.Checked)
	return 0
}

// orphans prints the containers tagged iglu that no igloo owns, as Iglu's
// last start found them (spec §12.1). Iglu never deletes them.
func orphans(ctx context.Context, getenv func(string) string, stdout, stderr io.Writer) int {
	pool, _, code := connect(ctx, getenv, stderr, false)
	if code != 0 {
		return code
	}
	defer pool.Close()
	found, err := store.New(pool).IglooOrphans(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	if len(found) == 0 {
		_, _ = fmt.Fprintln(stdout, "No orphans when Iglu last started.")
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "VMID\tNODE\tNAME\tTAGS\tFIRST SEEN\tLAST SEEN")
	for _, o := range found {
		_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\n", o.Vmid, o.Node, o.Name, o.Tags,
			o.FirstSeen.Time.UTC().Format("2006-01-02 15:04"), o.LastSeen.Time.UTC().Format("2006-01-02 15:04"))
	}
	_ = w.Flush()
	return 0
}
