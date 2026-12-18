package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/pki"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// connect opens the database the server uses, once its schema is current,
// and the encryption keys when needKeys is set. A non-zero code means stop.
func connect(ctx context.Context, getenv func(string) string, stderr io.Writer, needKeys bool) (*pgxpool.Pool, *keyring.Keyring, int) {
	say := func(format string, a ...any) { _, _ = fmt.Fprintf(stderr, format+"\n", a...) }
	databaseURL := getenv("IGLU_DATABASE_URL")
	if databaseURL == "" {
		say("IGLU_DATABASE_URL is not set (the Postgres connection URL)")
		return nil, nil, 2
	}
	var keys *keyring.Keyring
	if needKeys {
		parsed, err := keyring.Parse(getenv("IGLU_ENC_KEYS"))
		if err != nil {
			say("IGLU_ENC_KEYS: %v", err)
			return nil, nil, 2
		}
		keys = parsed
	}
	pool, err := store.Open(ctx, databaseURL)
	if err != nil {
		say("%v", err)
		return nil, nil, 1
	}
	if err := store.CheckMigrations(ctx, pool); err != nil {
		pool.Close()
		say("%v\nStart this version of iglu-server once, so it upgrades the database, then try again.", err)
		return nil, nil, 1
	}
	return pool, keys, 0
}

// registerTemplate records a built template version and the hash of its
// enrolment key, read from stdin so it stays out of shell history and the
// process list (spec §12.7).
func registerTemplate(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	var t igloos.Template
	flags := flag.NewFlagSet("template register", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&t.ID, "id", "", "template ID, such as base (required)")
	flags.StringVar(&t.Version, "version", "", "build version, such as 2026.12.1 (required)")
	flags.IntVar(&t.VMID, "vmid", 0, "the template container on Proxmox (required)")
	flags.StringVar(&t.BuildID, "build-id", "", "the build ID build-template.sh printed (required)")
	flags.StringVar(&t.Name, "name", "", "name shown to people (required)")
	flags.StringVar(&t.Flavour, "flavour", "", "flavour: base, python-data or data-plus (default: the ID)")
	flags.StringVar(&t.Description, "description", "", "one line shown in the setup dialog")
	flags.StringVar(&t.AgentVersion, "agent-version", "", "version of iglu-agent in the template")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if t.ID == "" || t.Version == "" || t.VMID == 0 || t.BuildID == "" || t.Name == "" || flags.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, "template register needs --id, --version, --vmid, --build-id and --name, and the enrolment key on stdin")
		return 2
	}
	if t.Flavour == "" {
		t.Flavour = t.ID
	}
	key, _ := bufio.NewReader(stdin).ReadString('\n')
	key = strings.TrimSpace(key)

	pool, _, code := connect(ctx, getenv, stderr, false)
	if code != 0 {
		return code
	}
	defer pool.Close()
	if err := igloos.RegisterTemplate(ctx, pool, t, key); err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "Registered template %s %s (container %d). Igloos made from it can enrol.\n", t.ID, t.Version, t.VMID)
	return 0
}

// internalCA prints the internal CA certificate, for template trust stores
// (spec §12.3). The CA is made the first time it is needed.
func internalCA(ctx context.Context, getenv func(string) string, stdout, stderr io.Writer) int {
	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	ca, err := pki.Load(ctx, pool, keys)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	_, _ = stdout.Write(ca.PEM())
	return 0
}
