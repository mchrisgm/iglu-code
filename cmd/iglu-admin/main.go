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

	"github.com/mchrisgm/iglu-code/internal/home"
)

const usage = `Usage: iglu-admin <command>

Commands:
  rotate-keys                   Seal every stored secret again with the newest key in IGLU_ENC_KEYS
  verify-audit                  Check the hash chain of the audit log in the database
  verify-audit-archive FILE...  Check the hash chain inside audit archive files
  orphans                       List containers tagged iglu that no igloo owns
  template register FLAGS       Register a built template; its enrolment key is read from stdin
  template import-scan FLAGS    Store a template version's vulnerability scan, read from stdin
  template build FLAGS          Build a virtual machine template with Packer, register it and store its scan
  storage import-check [FLAGS]  Store what scripts/check-storage-encryption.sh printed, read from stdin;
                                with --node NAME, only if it is about that host
  runtimes export [--windows] DIR
                                Write the default language versions' artifacts for a template build
  resolver-config -forward IP   Print unbound configuration for the data source catalogue's internal names
  gateway-config                Print the igloo gateway's nftables rules, with SNAT as the settings have it
  internal-ca                   Print the internal CA certificate that templates must trust
  breakglass setup              Make the break-glass account, or give it a new TOTP secret
  breakglass enable --minutes N Switch it on for N minutes (at most 240) and print a one-time password
  breakglass disable            Switch it off and end its sessions
  company-provider NAME         Make microsoft or oidc the company sign-in when nobody can do it in Settings, and end every admin session
  home passcode                 Set a new passcode for an Iglu at home; it is read from stdin
  backup FILE                   Put everything Iglu knows, secrets too, into a new encrypted file; its passphrase is read
                                from stdin (docs/admin/home.md)
  status post FLAGS             Post an incident or maintenance to the status page's static copy, even while Iglu is down
  emergency-stop FLAGS          Stop, or cut off, every igloo in a scope through the database and Proxmox, even while the web UI is down
  upgrade check|run|rollback    Move this server to the release this program came with, or back (docs/admin/upgrading.md)
  dr check|bundle|point|restore Bring Iglu and its igloos back at the recovery site (docs/dr-runbook.md)

rotate-keys, verify-audit, template import-scan, template build, storage
import-check, internal-ca, breakglass, company-provider, home and backup read
IGLU_DATABASE_URL and IGLU_ENC_KEYS from the environment, as iglu-server does;
template build also reads IGLU_PVE_BUILD_TOKEN_SECRET;
template register, orphans, runtimes export, resolver-config and gateway-config
need IGLU_DATABASE_URL; verify-audit-archive needs neither;
status post also stores the post when the database answers; upgrade needs both;
emergency-stop and dr need both, and IGLU_PVE_TOKEN_SECRET.
Run "iglu-admin template register -h", "iglu-admin template import-scan -h",
"iglu-admin template build -h",
"iglu-admin status post -h", "iglu-admin emergency-stop -h", "iglu-admin upgrade" or
"iglu-admin dr" for more.

Where the first start set Iglu up in the browser, only IGLU_DATABASE_URL has to
be set: the rest comes from the database and from enc-keys in IGLU_DATA_DIR.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is the whole tool. Exit codes: 0 done, 1 the job failed, 2 it was
// called or configured wrongly.
func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("iglu-admin", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { _, _ = fmt.Fprint(stderr, usage) }
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() == 2 && flags.Arg(0) == "backup" {
		return backUp(ctx, flags.Arg(1), getenv, stdin, stdout, stderr)
	}
	getenv = home.Environment(ctx, getenv)
	if flags.NArg() == 1 && flags.Arg(0) == "rotate-keys" {
		return rotateKeys(ctx, getenv, stdout, stderr)
	}
	if flags.NArg() >= 2 && flags.Arg(0) == "template" && flags.Arg(1) == "register" {
		return registerTemplate(ctx, flags.Args()[2:], getenv, stdin, stdout, stderr)
	}
	if flags.NArg() >= 2 && flags.Arg(0) == "template" && flags.Arg(1) == "import-scan" {
		return importScan(ctx, flags.Args()[2:], getenv, stdin, stdout, stderr)
	}
	if flags.NArg() >= 2 && flags.Arg(0) == "template" && flags.Arg(1) == "build" {
		return buildTemplate(ctx, flags.Args()[2:], getenv, stdout, stderr)
	}
	if flags.NArg() >= 2 && flags.Arg(0) == "storage" && flags.Arg(1) == "import-check" {
		return importStorageCheck(ctx, flags.Args()[2:], getenv, stdin, stdout, stderr)
	}
	if flags.NArg() >= 2 && flags.Arg(0) == "runtimes" && flags.Arg(1) == "export" {
		return exportRuntimes(ctx, flags.Args()[2:], getenv, stdout, stderr)
	}
	if flags.NArg() >= 1 && flags.Arg(0) == "resolver-config" {
		return resolverConfig(ctx, flags.Args()[1:], getenv, stdout, stderr)
	}
	if flags.NArg() >= 1 && flags.Arg(0) == "gateway-config" {
		return gatewayConfig(ctx, flags.Args()[1:], getenv, stdout, stderr)
	}
	if flags.NArg() == 1 && flags.Arg(0) == "internal-ca" {
		return internalCA(ctx, getenv, stdout, stderr)
	}
	if flags.NArg() >= 1 && flags.Arg(0) == "breakglass" {
		return breakGlass(ctx, flags.Args()[1:], getenv, stdout, stderr)
	}
	if flags.NArg() == 2 && flags.Arg(0) == "company-provider" {
		return companyProvider(ctx, flags.Arg(1), getenv, stdout, stderr)
	}
	if flags.NArg() == 2 && flags.Arg(0) == "home" && flags.Arg(1) == "passcode" {
		return homePasscode(ctx, getenv, stdin, stdout, stderr)
	}
	if flags.NArg() >= 2 && flags.Arg(0) == "status" && flags.Arg(1) == "post" {
		return statusPost(ctx, flags.Args()[2:], getenv, stdin, stdout, stderr)
	}
	if flags.NArg() >= 1 && flags.Arg(0) == "emergency-stop" {
		return emergencyStop(ctx, flags.Args()[1:], getenv, stdin, stdout, stderr)
	}
	if flags.NArg() >= 1 && flags.Arg(0) == "upgrade" {
		return upgradeIglu(ctx, flags.Args()[1:], getenv, stdin, stdout, stderr)
	}
	if flags.NArg() >= 1 && flags.Arg(0) == "dr" {
		return dr(ctx, flags.Args()[1:], getenv, stdin, stdout, stderr)
	}
	if flags.NArg() == 1 && flags.Arg(0) == "verify-audit" {
		return verifyAudit(ctx, getenv, stdout, stderr)
	}
	if flags.NArg() == 1 && flags.Arg(0) == "orphans" {
		return orphans(ctx, getenv, stdout, stderr)
	}
	if flags.NArg() > 1 && flags.Arg(0) == "verify-audit-archive" {
		return verifyArchives(flags.Args()[1:], stdout, stderr)
	}
	flags.Usage()
	return 2
}
