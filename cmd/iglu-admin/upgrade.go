package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/upgrade"
)

const upgradeUsage = `Usage: iglu-admin upgrade <step>

Moves this Iglu server to the release that this iglu-admin came with, and back
(docs/admin/upgrading.md, spec §15.4). With several servers, run it on one after
the other.

  check                What the release changes: release notes, database migrations, agents,
                       templates, steps to take by hand, and what is in the way. It changes nothing.
  run [FLAGS]          Tell people, back up, install the release and start it. When it is not
                       ready within 5 minutes, the release from before runs again.
  rollback [FLAGS]     Start the release from before the last upgrade of this server

Flags of run and rollback:
  --compose FILE       Iglu runs in containers: the Compose file. Without it, systemd runs Iglu.
  --env-file FILE      the environment file of docker compose
  --yes                do not ask for confirmation
Flags of run:
  --image NAME         the image of the release, with --compose (iglu:<version> if left out)
  --notice DURATION    how long before people are told, when this is the only server (15m)
  --backup-dir DIR     where the database backup goes (/var/backups/iglu)
  --no-backup          take no backups; do so only with fresh ones at hand

Before the first server is upgraded, run has Iglu write a configuration bundle to
configio.backup_path and backs the database up: with the command in IGLU_BACKUP_COMMAND,
or with pg_basebackup and the address in PGBACKUP_URL.
All steps need IGLU_DATABASE_URL and IGLU_ENC_KEYS, and run and rollback need root.
`

// upgrader is what the steps of iglu-admin upgrade work with.
type upgrader struct {
	pool    *pgxpool.Pool
	keys    *keyring.Keyring
	getenv  func(string) string
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	version string
	host    upgrade.Host
}

func (u *upgrader) say(format string, a ...any) { _, _ = fmt.Fprintf(u.stdout, format+"\n", a...) }

func (u *upgrader) fail(err error) int {
	_, _ = fmt.Fprintf(u.stderr, "%v\n", err)
	return 1
}

// upgradeIglu is iglu-admin upgrade (spec §15.4).
func upgradeIglu(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	step := ""
	if len(args) > 0 {
		step, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { _, _ = fmt.Fprint(stderr, upgradeUsage) }
	var yes, noBackup bool
	var compose, envFile, image, backupDir string
	notice := 15 * time.Minute
	if step == "run" || step == "rollback" {
		flags.StringVar(&compose, "compose", "", "")
		flags.StringVar(&envFile, "env-file", "", "")
		flags.BoolVar(&yes, "yes", false, "")
	}
	if step == "run" {
		flags.StringVar(&image, "image", "", "")
		flags.DurationVar(&notice, "notice", notice, "")
		flags.StringVar(&backupDir, "backup-dir", "/var/backups/iglu", "")
		flags.BoolVar(&noBackup, "no-backup", false, "")
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if step != "check" && step != "run" && step != "rollback" || flags.NArg() > 0 || compose == "" && (envFile != "" || image != "") || notice < 0 {
		flags.Usage()
		return 2
	}
	keys, err := keyring.Parse(getenv("IGLU_ENC_KEYS"))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "IGLU_ENC_KEYS: %v\n", err)
		return 2
	}
	if getenv("IGLU_DATABASE_URL") == "" {
		_, _ = fmt.Fprintln(stderr, "IGLU_DATABASE_URL is not set (the Postgres connection URL)")
		return 2
	}
	pool, err := store.Open(ctx, getenv("IGLU_DATABASE_URL")) // without the check that connect does: the migrations are still to come
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	defer pool.Close()
	u := &upgrader{pool: pool, keys: keys, getenv: getenv, stdin: stdin, stdout: stdout, stderr: stderr, version: release.Version()}
	if step == "check" {
		_, code := u.check(ctx)
		return code
	}
	// Someone whose connection to the host breaks must not leave it half upgraded.
	signal.Ignore(syscall.SIGHUP, syscall.SIGPIPE)
	ready := upgrade.Readyz("http://127.0.0.1:8787")
	if compose != "" {
		if image == "" {
			image = "iglu:" + u.version
		}
		files := []string{"--file", compose}
		if envFile != "" {
			files = append(files, "--env-file", envFile)
		}
		u.host = upgrade.Compose(image, files, release.Exec, ready)
	} else {
		here, err := os.Executable()
		if err != nil {
			return u.fail(err)
		}
		if step == "run" && here == upgrade.Installed["iglu-admin"] {
			_, _ = fmt.Fprintln(stderr, "This iglu-admin is the installed one. Run the one of the new release, from the folder it was built in.")
			return 2
		}
		syscall.Umask(0o022) // the user iglu has to be able to read what root installs
		u.host = upgrade.Systemd(filepath.Dir(here), upgrade.Installed, release.Exec, ready)
	}
	if step == "rollback" {
		return u.rollback(ctx, yes)
	}
	var backup func(context.Context, string) error
	if !noBackup {
		if backup, err = u.backup(ctx, backupDir, release.Exec); err != nil {
			return u.fail(err)
		}
	}
	return u.run(ctx, yes, notice, backup)
}

func (u *upgrader) run(ctx context.Context, yes bool, notice time.Duration, backup func(context.Context, string) error) int {
	r, code := u.check(ctx)
	if code != 0 {
		return code
	}
	for _, s := range r.Servers {
		if s.Host == u.host.Name && s.Version == u.version {
			u.say("\nThe server on %s runs %s already.", s.Host, s.Version)
			return 0
		}
	}
	question := fmt.Sprintf("Upgrade the server on %s to %s? The others serve people meanwhile.", u.host.Name, u.version)
	if r.Alone(u.host.Name) {
		question = fmt.Sprintf("Upgrade the server on %s to %s? It is the only one, so people cannot use Iglu for a few minutes, %s from now.", u.host.Name, u.version, notice)
	}
	if !yes && !u.agreed(question) {
		return 1
	}
	if err := u.upgrade(notice, backup).Run(ctx, r); err != nil {
		return u.fail(err)
	}
	u.say("The server on %s runs %s.", u.host.Name, u.version)
	for _, s := range r.Servers {
		if s.Host != u.host.Name && s.Version != u.version {
			u.say("Next: the same on %s, which still runs %s.", s.Host, s.Version)
		}
	}
	u.say("Once every server runs it, start the rollout of the new agent in Admin → Upgrades.")
	return 0
}

func (u *upgrader) rollback(ctx context.Context, yes bool) int {
	up := u.upgrade(0, nil)
	last, err := up.Last(ctx)
	if err != nil {
		return u.fail(err)
	}
	if !yes && !u.agreed(fmt.Sprintf("Take the server on %s from %s back to %s?", u.host.Name, last.Version, last.FromVersion)) {
		return 1
	}
	if err := up.Rollback(ctx); err != nil {
		return u.fail(err)
	}
	u.say("The server on %s runs %s again.", u.host.Name, last.FromVersion)
	return 0
}

func (u *upgrader) upgrade(notice time.Duration, backup func(context.Context, string) error) *upgrade.Upgrade {
	return &upgrade.Upgrade{Pool: u.pool, Host: u.host, Version: u.version, Notice: notice, Backup: backup, Audit: audit.New(u.pool, u.keys), Say: u.say}
}

func (u *upgrader) agreed(question string) bool {
	_, _ = fmt.Fprintf(u.stdout, "\n%s [y/N] ", question)
	line, _ := bufio.NewReader(u.stdin).ReadString('\n')
	if line = strings.ToLower(strings.TrimSpace(line)); line == "y" || line == "yes" {
		return true
	}
	u.say("Nothing was changed.")
	return false
}

// check prints what the release means and keeps it for Admin → Upgrades.
func (u *upgrader) check(ctx context.Context) (upgrade.Report, int) {
	r, err := upgrade.Check(ctx, u.pool, u.version)
	if err != nil {
		return r, u.fail(err)
	}
	if err := r.Save(ctx, u.pool); err != nil {
		return r, u.fail(err)
	}
	u.print(r)
	if len(r.Problems) > 0 {
		return r, 1
	}
	return r, 0
}

func (u *upgrader) print(r upgrade.Report) {
	u.say("Iglu %s", r.Version)
	list := func(title, none string, n int, row func(i int) string) {
		if n == 0 {
			u.say("\n%s: %s", title, none)
			return
		}
		u.say("\n%s:", title)
		w := tabwriter.NewWriter(u.stdout, 0, 0, 2, ' ', 0)
		for i := range n {
			_, _ = fmt.Fprintln(w, "  "+row(i))
		}
		_ = w.Flush()
	}
	list("Servers", "none runs", len(r.Servers), func(i int) string { return r.Servers[i].Host + "\t" + r.Servers[i].Version })
	list("Release notes", "nothing new", len(r.Notes), func(i int) string { return r.Notes[i].Version + "\t" + r.Notes[i].Title })
	list("Database migrations to apply", "none", len(r.Migrations), func(i int) string {
		if m := r.Migrations[i]; m.Needs != "" {
			return m.Name + "\tthere is no way back to a release before " + m.Needs
		}
		return r.Migrations[i].Name
	})
	list("Agents in igloos", "none yet", len(r.Agents), func(i int) string {
		a := r.Agents[i]
		return fmt.Sprintf("%s\tprotocol %d\tigloos: %d\t%s", a.Version, a.Protocol, a.Igloos, word(&a.Supported, "works", "too old: update it first, or some features stop in those igloos"))
	})
	list("Templates", "none", len(r.Templates), func(i int) string {
		t := r.Templates[i]
		agent := t.Agent
		if agent == "" {
			agent = "unknown"
		}
		return fmt.Sprintf("%s %s\tagent %s\t%s", t.ID, t.Version, agent, word(t.Supported, "works", "its agent is too old: build the template again"))
	})
	list("iglu-hostd on nodes", "none", len(r.Nodes), func(i int) string { return r.Nodes[i].Node + "\t" + r.Nodes[i].Hostd })
	list("To do by hand", "nothing", len(r.Steps), func(i int) string { return r.Steps[i].Version + "\t" + r.Steps[i].Step })
	list("In the way", "nothing", len(r.Problems), func(i int) string { return r.Problems[i] })
}

func word(ok *bool, yes, no string) string {
	switch {
	case ok == nil:
		return "not known: no igloo runs its agent"
	case *ok:
		return yes
	}
	return no
}

// backup is how the database is backed up before an upgrade. It refuses at
// once what would only fail after people were told.
func (u *upgrader) backup(ctx context.Context, dir string, run upgrade.Exec) (func(context.Context, string) error, error) {
	config := settings.New(u.pool)
	if err := config.Load(ctx); err != nil {
		return nil, err
	}
	var bundles string
	if err := config.Decode("configio.backup_path", &bundles); err != nil {
		return nil, err
	}
	if bundles == "" {
		return nil, fmt.Errorf("the setting configio.backup_path is empty, so Iglu cannot write a configuration bundle. Set it, or use --no-backup with fresh backups at hand")
	}
	if command := u.getenv("IGLU_BACKUP_COMMAND"); command != "" {
		return func(ctx context.Context, name string) error {
			if err := os.Setenv("IGLU_BACKUP_NAME", name); err != nil {
				return err
			}
			if out, err := run(ctx, "sh", "-c", command); err != nil {
				return fmt.Errorf("IGLU_BACKUP_COMMAND: %w: %s", err, out)
			}
			return nil
		}, nil
	}
	address := u.getenv("PGBACKUP_URL")
	if address == "" {
		return nil, fmt.Errorf("neither IGLU_BACKUP_COMMAND nor PGBACKUP_URL is set, so the database cannot be backed up (docs/admin/upgrading.md). Set one, or use --no-backup with fresh backups at hand")
	}
	address, password, err := withoutPassword(address)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, name string) error {
		if password != "" {
			if err := os.Setenv("PGPASSWORD", password); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		into := filepath.Join(dir, name)
		if out, err := run(ctx, "pg_basebackup", "--dbname", address, "--pgdata", into, "--format", "tar", "--gzip", "--wal-method", "stream", "--checkpoint", "fast"); err != nil {
			return fmt.Errorf("pg_basebackup: %w: %s", err, out)
		}
		u.say("The database is in %s.", into)
		return nil
	}, nil
}

// withoutPassword takes the password out of a database address, because
// everybody on the host sees the arguments of a program.
func withoutPassword(address string) (without, password string, err error) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" { // and err has the password in it
		return "", "", fmt.Errorf("PGBACKUP_URL has to be an address such as postgres://role:password@host:5432/")
	}
	if parsed.User != nil {
		password, _ = parsed.User.Password()
		parsed.User = url.User(parsed.User.Username())
	}
	var options []string
	for option := range strings.SplitSeq(parsed.RawQuery, "&") { // libpq reads no + as a space, as Query would
		if secret, is := strings.CutPrefix(option, "password="); !is {
			options = append(options, option)
		} else if password, err = url.PathUnescape(secret); err != nil {
			return "", "", fmt.Errorf("PGBACKUP_URL has a password that is not percent-encoded")
		}
	}
	parsed.RawQuery = strings.Join(options, "&")
	return parsed.String(), password, nil
}
