// Command iglu-admin is the host-side tool for the jobs that must not be
// reachable from the web UI (spec §4, §33). It reads the same bootstrap
// environment as iglu-server.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

const usage = `Usage: iglu-admin <command>

Commands:
  rotate-keys                   Seal every stored secret again with the newest key in IGLU_ENC_KEYS
  verify-audit-archive FILE...  Check the hash chain inside audit archive files

rotate-keys reads IGLU_DATABASE_URL and IGLU_ENC_KEYS from the environment, as
iglu-server does. verify-audit-archive needs neither.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is the whole tool. Exit codes: 0 done, 1 the job failed, 2 it was
// called or configured wrongly.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("iglu-admin", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { _, _ = fmt.Fprint(stderr, usage) }
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() == 1 && flags.Arg(0) == "rotate-keys" {
		return rotateKeys(ctx, getenv, stdout, stderr)
	}
	if flags.NArg() > 1 && flags.Arg(0) == "verify-audit-archive" {
		return verifyArchives(flags.Args()[1:], stdout, stderr)
	}
	flags.Usage()
	return 2
}
