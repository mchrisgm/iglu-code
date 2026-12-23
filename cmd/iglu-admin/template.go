package main

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/pki"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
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
	flags.IntVar(&t.VMID, "vmid", 0, "the template's number on Proxmox (required)")
	flags.StringVar(&t.BuildID, "build-id", "", "the build ID build-template.sh printed (required)")
	flags.StringVar(&t.Name, "name", "", "name shown to people (required)")
	flags.StringVar(&t.Flavour, "flavour", "", "flavour: base, python-data, data-plus or gpu (default: the ID)")
	flags.StringVar(&t.Description, "description", "", "one line shown in the setup dialog")
	flags.StringVar(&t.AgentVersion, "agent-version", "", "version of iglu-agent in the template (default: the manifest's)")
	flags.StringVar(&t.Kind, "kind", igloos.KindContainer, "what the template is: lxc (a container), vm_linux or vm_windows (a virtual machine with Linux or Windows)")
	labels := flags.String("node-labels", "", "labels a node needs to run its igloos, comma-separated, such as gpu,fast-disk")
	manifestFile := flags.String("manifest", "", "the package manifest build-template.sh wrote")
	sbomFile := flags.String("sbom", "", "the CycloneDX JSON SBOM of the build (default: derived from the manifest)")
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
	for _, l := range strings.Split(*labels, ",") {
		if l = strings.TrimSpace(l); l != "" {
			t.NodeLabels = append(t.NodeLabels, l)
		}
	}
	if *manifestFile != "" {
		raw, err := readCapped(*manifestFile, maxScanBytes)
		var m igloos.Manifest
		if err == nil {
			m, err = igloos.ParseManifest(bytes.NewReader(raw))
		}
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "%s: %v\n", *manifestFile, err)
			return 1
		}
		t.Manifest = &m
	}
	if *sbomFile != "" {
		raw, err := readCapped(*sbomFile, maxScanBytes)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "%v\n", err)
			return 1
		}
		t.SBOM = raw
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
	_, _ = fmt.Fprintf(stdout, "Registered template %s %s (number %d on Proxmox). Igloos made from it can enrol.\n", t.ID, t.Version, t.VMID)
	return 0
}

// readCapped reads a file the admin named, refusing one over limit bytes.
func readCapped(name string, limit int64) ([]byte, error) {
	f, err := os.Open(name) //nolint:gosec // G304: the admin running the command names the file
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(raw)) > limit {
		err = fmt.Errorf("%s is over %d MiB", name, limit>>20)
	}
	return raw, err
}

// maxScanBytes bounds the report read from stdin; a Trivy report of a full
// template is a few megabytes.
const maxScanBytes = 256 << 20

// importScan stores the summary of a template version's vulnerability scan
// (spec §12.7). The report is the JSON `scripts/scan-template.sh` prints.
func importScan(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	var id, version string
	flags := flag.NewFlagSet("template import-scan", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&id, "id", "", "template ID, such as base (required)")
	flags.StringVar(&version, "version", "", "the scanned version, such as 2026.12.1 (required)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if id == "" || version == "" || flags.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, "template import-scan needs --id and --version, and the Trivy or Grype JSON report on stdin")
		return 2
	}
	sum, err := igloos.SummariseScan(io.LimitReader(stdin, maxScanBytes))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}

	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	config := settings.New(pool)
	threshold := "critical"
	err = config.Load(ctx)
	if err == nil {
		err = config.Decode("templates.vuln_block_severity", &threshold)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	deprecated, err := igloos.ImportScan(ctx, pool, threshold, id, version, sum)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	if err := audit.New(pool, keys).Write(ctx, audit.Event{Action: "template.scan", TargetType: "template", TargetID: id + " " + version,
		Outcome: audit.Success, Details: map[string]any{"scanner": sum.Scanner, "counts": sum.Counts, "fixable": sum.Fixable,
			"threshold": threshold, "deprecated": deprecated}}); err != nil {
		_, _ = fmt.Fprintf(stderr, "the scan was stored but not audited: %v\n", err)
		return 1
	}
	counts := scanCounts(sum)
	_, _ = fmt.Fprintf(stdout, "Stored the scan of template %s %s: %s.\n", id, version, counts)
	if deprecated {
		_, _ = fmt.Fprintf(stdout, "It has a fixable finding at %s or worse, so the version is now deprecated and admins were told.\n", threshold)
		to, err := roles.New(pool).Holders(ctx, "catalog.templates.manage")
		if err == nil {
			_, err = notify.New(pool).Send(ctx, to, notify.Notice{
				Kind: notify.TemplateVulnerable, Severity: "warning", Link: "/admin/templates",
				Title: "Template " + id + " " + version + " was deprecated after a vulnerability scan",
				Body:  "The scan found " + counts + ", with a fix available at " + threshold + " or worse. New igloos are still allowed; build a new version, or block this one.",
			})
		}
		if err != nil {
			slog.Error("admins not alerted", "error", err.Error())
		}
	}
	return 0
}

// scanCounts says how many findings a scan has, worst first.
func scanCounts(sum igloos.ScanSummary) string {
	var parts []string
	for _, severity := range slices.Backward(igloos.Severities) {
		if n := sum.Counts[severity]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, severity))
		}
	}
	if parts == nil {
		return "no findings"
	}
	return strings.Join(parts, ", ")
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
