package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/atrest"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/pki"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/servers"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const drUsage = `Usage: iglu-admin dr <step>

Helps to bring Iglu back at its recovery site (docs/dr-runbook.md, spec §15.3).

  check                What is ready and what is not: database, keys, Proxmox, storages,
                       templates and igloos. It changes nothing.
  bundle PATH          Find the newest sound configuration bundle in a folder, or check one file,
                       for when the database cannot be recovered
  point KEY=VALUE...   Point Iglu at this site's Proxmox cluster, such as
                       cluster.pve_url=https://pve-dr1.firm.example:8006 backup.storage=pbs-dr
  restore [--all] [--first N] [--yes]
                       Have the igloos come back from their newest backups, in priority order.
                       Those that ran start again; the others wait until their owners resume
                       them. --all starts every one, --first takes only the first N of the list,
                       and --yes does not ask for confirmation.

point and restore refuse to run while an Iglu server does. check, point and restore
need IGLU_DATABASE_URL, IGLU_ENC_KEYS and IGLU_PVE_TOKEN_SECRET.
`

// recovery is what the steps of iglu-admin dr work with.
type recovery struct {
	pool   *pgxpool.Pool
	keys   *keyring.Keyring
	config *settings.Service
	getenv func(string) string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
}

func (r *recovery) say(format string, a ...any) { _, _ = fmt.Fprintf(r.stdout, format+"\n", a...) }

func (r *recovery) fail(err error) int {
	_, _ = fmt.Fprintf(r.stderr, "%v\n", err)
	return 1
}

// dr is the disaster recovery helper (spec §15.3).
func dr(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("dr", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { _, _ = fmt.Fprint(stderr, drUsage) }
	step := ""
	if len(args) > 0 {
		step, args = args[0], args[1:]
	}
	var all, yes bool
	var first int
	if step == "restore" {
		flags.BoolVar(&all, "all", false, "")
		flags.BoolVar(&yes, "yes", false, "")
		flags.IntVar(&first, "first", 0, "")
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	n := flags.NArg()
	switch {
	case step == "check" && n == 0, step == "restore" && n == 0 && first >= 0, step == "point" && n > 0:
	case step == "bundle" && n == 1:
		return drBundle(flags.Arg(0), stdout, stderr)
	default:
		flags.Usage()
		return 2
	}
	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	r := &recovery{pool: pool, keys: keys, config: settings.New(pool), getenv: getenv, stdin: stdin, stdout: stdout, stderr: stderr}
	if err := r.config.Load(ctx); err != nil {
		return r.fail(err)
	}
	switch step {
	case "check":
		return r.check(ctx)
	case "point":
		return r.point(ctx, flags.Args())
	}
	return r.restore(ctx, all, first, yes)
}

// running names the Iglu servers that use the database now.
func (r *recovery) running(ctx context.Context) ([]string, error) {
	list, err := servers.New(r.pool, "").List(ctx)
	if err != nil {
		return nil, err
	}
	var hosts []string
	for _, s := range list {
		if !s.Lost {
			hosts = append(hosts, s.Host)
		}
	}
	return hosts, nil
}

// alone refuses to go on while an Iglu server uses the database: it would act
// on the igloos at the same time, with the settings it started with.
func (r *recovery) alone(ctx context.Context) error {
	hosts, err := r.running(ctx)
	if err == nil && len(hosts) > 0 {
		err = fmt.Errorf("iglu-server runs on %s; stop it first, and wait half a minute if it was killed", strings.Join(hosts, ", "))
	}
	return err
}

// igloos returns the igloos as they are on the cluster behind pve.
func (r *recovery) igloos(pve proxmox.API) (*igloos.Service, error) {
	var vmids string
	if err := r.config.Decode("cluster.pve_vmid_range", &vmids); err != nil {
		return nil, err
	}
	first, last, err := proxmox.ParseVMIDRange(vmids)
	if err != nil {
		return nil, fmt.Errorf("cluster.pve_vmid_range: %w", err)
	}
	svc := igloos.New(r.pool, pve, audit.New(r.pool, r.keys), r.keys, first, last)
	svc.Settings, svc.Notices = r.config, notify.New(r.pool)
	return svc, nil
}

// storages checks, through read, that the storages Iglu uses are on the
// cluster, and returns what is wrong by setting.
func storages(ctx context.Context, pve proxmox.API, read func(string, any) error) (map[string]string, error) {
	all, err := pve.Resources(ctx, "storage")
	if err != nil {
		return nil, err
	}
	wrong := map[string]string{}
	for key, needed := range map[string]bool{"cluster.pve_storage": true, "backup.storage": true, "saving.archive_storage": false} {
		var name string
		if err := read(key, &name); err != nil {
			return nil, err
		}
		switch {
		case name == "" && needed:
			wrong[key] = "it is empty"
		case name == "":
		case !slices.ContainsFunc(all, func(s proxmox.Resource) bool { return s.Storage == name }):
			wrong[key] = "this cluster has no storage " + name
		case key == "cluster.pve_storage":
			if err := proxmox.CheckStorage(ctx, pve, name); err != nil {
				wrong[key] = err.Error()
			}
		}
	}
	return wrong, nil
}

// check says what is ready and what is not, and changes nothing.
func (r *recovery) check(ctx context.Context) int {
	problems := 0
	line := func(err error, what, good string, a ...any) {
		if err != nil {
			problems++
			r.say("PROBLEM  %s: %v", what, err)
			return
		}
		r.say("ok       %s: %s", what, fmt.Sprintf(good, a...))
	}
	q := store.New(r.pool)

	last, err := q.LastAuditEvent(ctx)
	if err == nil {
		err = store.Primary(ctx, r.pool)
	}
	newest := "it holds no audit events yet"
	if last.Time.Unix() > 0 {
		newest = "its last audit event is from " + moment(last.Time)
	}
	line(err, "Database", "it takes writes, and %s", newest)
	hosts, err := r.running(ctx)
	if len(hosts) == 0 {
		hosts = []string{"none run"}
	}
	line(err, "Iglu servers", "%s", strings.Join(hosts, ", "))
	// pki.Load makes a CA where there is none, and this only looks.
	if _, err = q.InternalCA(ctx); errors.Is(err, pgx.ErrNoRows) {
		err = errors.New("the database holds no internal CA, so no Iglu server ever ran on it")
	} else if err == nil {
		_, err = pki.Load(ctx, r.pool, r.keys)
	}
	line(err, "IGLU_ENC_KEYS", "they open what the database holds")

	pve, err := openProxmox(r.config.Decode, r.getenv)
	var nodes []proxmox.Resource
	if err == nil {
		nodes, err = pve.Resources(ctx, "node")
	}
	online := 0
	for _, n := range nodes {
		if n.Status == "online" {
			online++
		}
	}
	var url string
	_ = r.config.Decode("cluster.pve_url", &url) // openProxmox has read it
	line(err, "Proxmox", "%s has %d of %d nodes online", url, online, len(nodes))
	if err != nil {
		r.say("The rest needs Proxmox. Point Iglu at this site's cluster with iglu-admin dr point.")
		return 1
	}

	wrong, err := storages(ctx, pve, r.config.Decode)
	if err != nil {
		return r.fail(err)
	}
	for _, key := range []string{"cluster.pve_storage", "backup.storage", "saving.archive_storage"} {
		var err error
		if w := wrong[key]; w != "" {
			err = errors.New(w)
		}
		var name string
		if e := r.config.Decode(key, &name); e != nil {
			return r.fail(e)
		}
		if name == "" {
			name = "empty, so nothing is archived"
		}
		line(err, key, "%s", name)
	}
	encryption, err := atrest.New(r.pool, r.config.Decode).Status(ctx)
	if err != nil {
		return r.fail(err)
	}
	if encryption.Required { // else Iglu starts without it
		if len(encryption.Problems) > 0 {
			err = errors.New(strings.Join(encryption.Problems, "; ") + ". Iglu does not start until then")
		}
		line(err, "Encrypted storage", "found on the storages above")
	}
	guests, err := pve.Resources(ctx, "vm")
	if err != nil {
		return r.fail(err)
	}
	templates, err := q.TemplateContainers(ctx)
	if err != nil {
		return r.fail(err)
	}
	for _, t := range templates {
		var err error
		if !slices.ContainsFunc(guests, func(g proxmox.Resource) bool { return g.VMID == int(t.Vmid) && bool(g.Template) }) {
			err = fmt.Errorf("this cluster has no template with container id %d; build it here and register the new version", t.Vmid)
		}
		line(err, "Template "+t.ID+" "+t.Version, "container id %d", t.Vmid)
	}

	svc, err := r.igloos(pve)
	if err != nil {
		return r.fail(err)
	}
	list, err := svc.SiteIgloos(ctx)
	if err != nil {
		line(err, "Igloos", "")
		return 1
	}
	back, stuck, oldest := sift(list)
	line(nil, "Igloos", "%d have their container or archive here", len(list)-len(back)-len(stuck))
	if len(back) > 0 {
		line(nil, "Igloos", "%d can come back from a backup, the oldest from %s", len(back), moment(oldest))
	}
	if len(stuck) > 0 {
		line(fmt.Errorf("%d cannot come back on this cluster", len(stuck)), "Igloos", "")
		r.table(stuck)
	}
	if problems > 0 {
		return 1
	}
	return 0
}

// sift takes the igloos that come back, and those that cannot, out of list.
func sift(list []igloos.SiteIgloo) (back, stuck []igloos.SiteIgloo, oldest time.Time) {
	for _, ig := range list {
		switch {
		case ig.Backup != nil:
			back = append(back, ig)
			if oldest.IsZero() || ig.Backup.Time.Before(oldest) {
				oldest = ig.Backup.Time
			}
		case ig.Why != "":
			stuck = append(stuck, ig)
		}
	}
	return back, stuck, oldest
}

// table lists igloos that cannot come back, with the reason.
func (r *recovery) table(list []igloos.SiteIgloo) {
	w := tabwriter.NewWriter(r.stdout, 0, 0, 2, ' ', 0)
	for _, ig := range list {
		_, _ = fmt.Fprintf(w, "  %s\t%s\t%s\n", ig.Name, ig.Owner, ig.Why)
	}
	_ = w.Flush()
}

// moment writes t with how long ago it was.
func moment(t time.Time) string {
	ago := time.Since(t).Round(time.Minute)
	return fmt.Sprintf("%s UTC, %dh%02dm ago", t.UTC().Format("2006-01-02 15:04"), int(ago.Hours()), int(ago.Minutes())%60)
}

// drBundle finds the newest bundle at path that is whole.
func drBundle(path string, stdout, stderr io.Writer) int {
	say := func(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }
	info, err := os.Stat(path)
	if err != nil {
		say(stderr, "%v", err)
		return 1
	}
	files := []string{path}
	if info.IsDir() {
		// Their names have the date, so the last by name is the newest.
		if files, err = filepath.Glob(filepath.Join(path, "iglu-config-*.zip")); err != nil {
			say(stderr, "%v", err)
			return 1
		}
		slices.Reverse(files)
	}
	for _, f := range files {
		body, err := os.ReadFile(f) //nolint:gosec // G304: the operator names the folder
		if err != nil {
			say(stderr, "%s cannot be used: %v", f, err)
			continue
		}
		m, _, signed, err := configio.Read(body)
		if err == nil && !signed {
			err = errors.New("its signature is not good")
		}
		if err != nil {
			say(stderr, "%s cannot be used: %v", f, err)
			continue
		}
		var kinds []string
		for kind, n := range m.Counts {
			kinds = append(kinds, fmt.Sprintf("%s %d", kind, n))
		}
		slices.Sort(kinds)
		say(stdout, "%s\n  exported %s by %s, Iglu %s\n  signed by key %s\n  %s\n", f, moment(m.ExportedAt), m.Exporter.Name, m.IgluVersion, m.Signature.KeyID, strings.Join(kinds, ", "))
		say(stdout, "Start iglu-server on an empty database, sign in, and import it in Admin → Settings →\nConfiguration export & import. A new Iglu does not know the key that signed it: compare the\nkey above with the one you wrote down before you accept it.")
		return 0
	}
	say(stderr, "There is no sound configuration bundle at %s.", path)
	return 1
}

// pointable says whether iglu-admin dr point may change a setting: those that
// name the cluster and what is on it. One that needs a second approver keeps
// needing one.
func pointable(def registry.Definition) error {
	switch {
	case def.Category != "cluster_backup_dr" && def.Key != "saving.archive_storage":
		return errors.New("it does not say where Proxmox or a storage is; change it in the web UI")
	case def.RequiresFourEyes():
		return errors.New("it needs a second approver; change it in the web UI once Iglu runs")
	}
	return nil
}

// point stores the settings that lead to the cluster of this site. It does so
// only once that cluster answers and has the storages they name.
func (r *recovery) point(ctx context.Context, args []string) int {
	next := map[string]json.RawMessage{}
	var changes []settings.Change
	wrong := false
	for _, arg := range args {
		key, text, ok := strings.Cut(arg, "=")
		def, known := registry.Lookup(key)
		var err error
		switch {
		case !ok:
			err = errors.New("write it as KEY=VALUE")
		case !known:
			err = errors.New("there is no such setting")
		case next[key] != nil:
			err = errors.New("it is named twice")
		default:
			if err = pointable(def); err == nil {
				next[key], err = def.ParseSeed(text)
				changes = append(changes, settings.Change{Key: key, Value: next[key]})
			}
		}
		if err != nil {
			wrong = true
			_, _ = fmt.Fprintf(r.stderr, "%s: %v\n", key, err)
		}
	}
	if wrong {
		return 2
	}
	refuse := func(err error) int { return r.fail(fmt.Errorf("%w\nNothing was changed", err)) }
	if err := r.alone(ctx); err != nil {
		return refuse(err)
	}
	read := func(key string, into any) error {
		if raw, ok := next[key]; ok {
			return json.Unmarshal(raw, into)
		}
		return r.config.Decode(key, into)
	}
	pve, err := openProxmox(read, r.getenv)
	if err != nil {
		return refuse(err)
	}
	missing, err := storages(ctx, pve, read)
	if err != nil {
		return refuse(err)
	}
	for key, w := range missing {
		err = errors.Join(err, fmt.Errorf("%s: %s", key, w))
	}
	if err != nil {
		return refuse(err)
	}
	old, err := proxmox.Tagged(ctx, pve, "iglu")
	if err != nil {
		return refuse(err)
	}

	was, err := r.config.Values(ctx, "")
	if err != nil {
		return refuse(err)
	}
	host, _ := os.Hostname()
	log := audit.New(r.pool, r.keys)
	var moved int64
	err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		ctx, q := store.WithTx(ctx, tx), store.New(tx)
		if err := r.config.Apply(ctx, "", changes); err != nil {
			return err
		}
		// What is known of the nodes is about the cluster Iglu leaves.
		if _, err := q.ForgetNodes(ctx); err != nil {
			return err
		}
		if err := q.ForgetStorageChecks(ctx); err != nil {
			return err
		}
		if raw := next["saving.archive_storage"]; raw != nil {
			var storage string
			if err := json.Unmarshal(raw, &storage); err != nil {
				return err
			}
			if storage != "" {
				n, err := q.MoveArchives(ctx, storage)
				if err != nil {
					return err
				}
				moved = n
			}
		}
		for _, c := range changes {
			before := was[slices.IndexFunc(was, func(v settings.Value) bool { return v.Key == c.Key })].Value
			if err := log.Record(ctx, tx, audit.Event{Action: "settings.change", TargetType: "setting", TargetID: c.Key, Outcome: audit.Success,
				Details: map[string]any{"before": before, "after": c.Value, "reset": false, "via": "iglu-admin", "host": host}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return refuse(err)
	}
	r.say("Iglu now uses this cluster: %d setting(s) stored.", len(changes))
	if moved > 0 {
		r.say("%d archived igloo(s) resume from the new archive storage.", moved)
	}
	if len(old) > 0 {
		r.say("CAREFUL  This cluster already has %d container(s) tagged iglu, and an igloo's container is taken as it is.\n         Delete those from before the igloos moved away, or their owners get old work (docs/dr-runbook.md, Going back).", len(old))
	}
	r.say("Next: iglu-admin dr check")
	return 0
}

// restore has the igloos without a container here come back from their backups,
// or the first so many of them.
func (r *recovery) restore(ctx context.Context, all bool, first int, yes bool) int {
	if err := r.alone(ctx); err != nil {
		return r.fail(err)
	}
	pve, err := openProxmox(r.config.Decode, r.getenv)
	if err != nil {
		return r.fail(err)
	}
	svc, err := r.igloos(pve)
	if err != nil {
		return r.fail(err)
	}
	list, err := svc.SiteIgloos(ctx)
	if err != nil {
		return r.fail(err)
	}
	back, stuck, _ := sift(list)
	if len(stuck) > 0 {
		r.say("%d igloo(s) cannot come back on this cluster and stay as they are:", len(stuck))
		r.table(stuck)
	}
	if len(back) == 0 {
		r.say("No igloo is waiting to come back from a backup.")
		return 0
	}
	if first > 0 && first < len(back) {
		r.say("%d more can come back later.", len(back)-first)
		back = back[:first]
	}
	r.say("%d igloo(s) come back from their newest backup, in this order:", len(back))
	w := tabwriter.NewWriter(r.stdout, 0, 0, 2, ' ', 0)
	for i, ig := range back {
		how := "stays in the archive until its owner resumes it"
		if ig.Ran || all {
			how = "starts"
		}
		_, _ = fmt.Fprintf(w, "  %d\t%s\t%s\tbackup from %s\t%s\n", i+1, ig.Name, ig.Owner, moment(ig.Backup.Time), how)
	}
	_ = w.Flush()
	if !yes {
		phrase := fmt.Sprintf("RESTORE %d", len(back))
		r.say("What they did after those backups is lost. The site they ran on must be shut off:\nan igloo that runs at both has one address and one owner's credentials twice.")
		_, _ = fmt.Fprintf(r.stdout, "Type %s to confirm: ", phrase)
		line, _ := bufio.NewReader(r.stdin).ReadString('\n')
		if strings.TrimSpace(line) != phrase {
			_, _ = fmt.Fprintln(r.stderr, "Not confirmed; nothing was restored.")
			return 2
		}
	}
	host, _ := os.Hostname()
	started, resting, err := svc.BringBack(ctx, back, all, audit.Event{Details: map[string]any{"via": "iglu-admin", "host": host}})
	r.say("%d start in this order once iglu-server runs, as capacity allows. %d wait in the archive.", started, resting)
	if err != nil {
		return r.fail(fmt.Errorf("%w\nThe rest were not touched; run the command again", err))
	}
	r.say("Next: start iglu-server and watch Admin → Igloos. Run this again for igloos whose backups arrive later.")
	return 0
}
