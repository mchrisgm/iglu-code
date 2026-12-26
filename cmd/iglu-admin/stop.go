package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/ops"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

const stopUsage = `Usage: iglu-admin emergency-stop --scope SCOPE [--target ID]... --mode MODE [--reason TEXT] [--yes]

Stops, or cuts off the network of, every igloo in the scope, using the database and
Proxmox directly, so it works while the web UI is down (spec §15.1). A freeze over the
scope stays on until it is lifted in Admin → Operations.

  --scope   all, groups, templates, users or tag
  --target  a group, template or user id, or the Proxmox tag; repeat for several
  --mode    save_and_stop, hard_stop or network_cut
  --reason  why, for the audit log; asked for on stdin when left out
  --yes     do not ask for the typed confirmation

With IGLU_HOSTD_NODES, IGLU_HOSTD_CA, IGLU_HOSTD_CERT and IGLU_HOSTD_KEY set, as
on the server, it also ends the cut igloos' open connections.

Without --yes it says what the stop reaches and asks for the same phrase as the web
UI (STOP ALL, the tag, the one target's name, or STOP <n> GROUPS) on stdin.
`

// openProxmox connects to Proxmox from the stored cluster.* settings and
// IGLU_PVE_TOKEN_SECRET, and trusts IGLU_PVE_CA; tests replace it.
var openProxmox = func(read func(key string, into any) error, getenv func(string) string) (proxmox.API, error) {
	cfg := proxmox.Config{CA: getenv("IGLU_PVE_CA")}
	for key, into := range map[string]any{
		"cluster.pve_url": &cfg.URL, "cluster.pve_token_id": &cfg.TokenID, "cluster.pve_verify_tls": &cfg.VerifyTLS, "cluster.pve_ca_file": &cfg.CAFile,
	} {
		if err := read(key, into); err != nil {
			return nil, err
		}
	}
	if cfg.URL == "" {
		return nil, fmt.Errorf("cluster.pve_url is empty, so there is no Proxmox to reach")
	}
	if cfg.Secret = getenv("IGLU_PVE_TOKEN_SECRET"); cfg.Secret == "" {
		return nil, fmt.Errorf("IGLU_PVE_TOKEN_SECRET is not set (the secret of the Proxmox API token)")
	}
	return proxmox.New(cfg)
}

type targetList []string

func (t *targetList) String() string     { return strings.Join(*t, ",") }
func (t *targetList) Set(v string) error { *t = append(*t, v); return nil }

// emergencyStop is the host fallback of the emergency stop (spec §15.1).
func emergencyStop(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	say := func(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format+"\n", a...) }
	flags := flag.NewFlagSet("emergency-stop", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { _, _ = fmt.Fprint(stderr, stopUsage) }
	var d ops.StopDraft
	var targets targetList
	var yes bool
	flags.StringVar(&d.Scope, "scope", "", "")
	flags.Var(&targets, "target", "")
	flags.StringVar(&d.Mode, "mode", "", "")
	flags.StringVar(&d.Reason, "reason", "", "")
	flags.BoolVar(&yes, "yes", false, "")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		flags.Usage()
		return 2
	}
	d.Targets = targets
	// One reader for both questions, so a piped answer is not lost in a buffer.
	in := bufio.NewReader(stdin)
	if d.Reason == "" {
		_, _ = fmt.Fprint(stdout, "Reason, for the audit log: ")
		d.Reason, _ = in.ReadString('\n')
	}
	if field, problem := d.Check(); problem != "" {
		say(stderr, "--%s: %s", strings.TrimSuffix(field, "s"), problem)
		return 2
	}

	pool, keys, code := connect(ctx, getenv, stderr, true)
	if code != 0 {
		return code
	}
	defer pool.Close()
	config := settings.New(pool)
	if err := config.Load(ctx); err != nil {
		say(stderr, "%v", err)
		return 1
	}
	pve, err := openProxmox(config.Decode, getenv)
	if err != nil {
		say(stderr, "%v", err)
		return 1
	}
	var vmids, internal string
	if err := config.Decode("cluster.pve_vmid_range", &vmids); err != nil {
		say(stderr, "%v", err)
		return 1
	}
	if err := config.Decode("network.iglu_internal_ip", &internal); err != nil {
		say(stderr, "%v", err)
		return 1
	}
	first, last, err := proxmox.ParseVMIDRange(vmids)
	if err != nil {
		say(stderr, "cluster.pve_vmid_range: %v", err)
		return 1
	}
	log := audit.New(pool, keys)
	records := igloos.New(pool, pve, log, keys, first, last)
	if records.Internal, err = netip.ParseAddr(internal); err != nil {
		say(stderr, "network.iglu_internal_ip: %v", err)
		return 1
	}
	if err := config.Decode("network.iglu_server_ips", &records.Servers); err != nil {
		say(stderr, "network.iglu_server_ips: %v", err)
		return 1
	}
	// With the server's iglu-hostd settings, a stop also ends open connections
	// and unmounts drives, as it does from the web.
	if list := getenv("IGLU_HOSTD_NODES"); list != "" {
		nodes, err := hostapi.ParseNodes(list)
		if err != nil {
			say(stderr, "IGLU_HOSTD_NODES: %v", err)
			return 1
		}
		cas, pair, err := hostapi.LoadTLS(getenv("IGLU_HOSTD_CA"), getenv("IGLU_HOSTD_CERT"), getenv("IGLU_HOSTD_KEY"))
		if err != nil {
			say(stderr, "IGLU_HOSTD_CA, IGLU_HOSTD_CERT, IGLU_HOSTD_KEY: %v", err)
			return 1
		}
		records.Drives = &datasources.Drives{Hosts: hostapi.Dial(nodes, cas, pair, nil)}
	}
	controls := ops.New(pool)
	controls.Audit, controls.Halt, controls.Notices = log, records.Halt, notify.New(pool)
	controls.Settings, records.Settings = config, config
	controls.Tagged = func(ctx context.Context, tag string) ([]int32, error) { return proxmox.Tagged(ctx, pve, tag) }

	n, owners, phrase, ok, err := controls.Preview(ctx, d)
	if err != nil {
		say(stderr, "%v", err)
		return 1
	}
	if !ok {
		say(stderr, "--target: each target must be an existing group, template or person")
		return 2
	}
	say(stdout, "This %s %d igloo(s) of %d person(s).", map[string]string{igloos.SaveAndStop: "saves and stops", igloos.HardStop: "stops at once", igloos.NetworkCut: "cuts off the network of"}[d.Mode], n, owners)
	if !yes {
		_, _ = fmt.Fprintf(stdout, "Type %s to confirm: ", phrase)
		line, _ := in.ReadString('\n')
		if strings.TrimSpace(line) != phrase {
			say(stderr, "Not confirmed; nothing was stopped.")
			return 2
		}
	}
	host, _ := os.Hostname()
	by := audit.Event{Details: map[string]any{"host": host, "via": "iglu-admin"}}
	stop, err := controls.Begin(ctx, d, by)
	if err != nil {
		say(stderr, "%v", err)
		return 1
	}
	say(stdout, "Emergency stop %s started.", stop.ID)
	finished := make(chan error, 1)
	go func() { finished <- controls.Run(ctx, stop.ID, by) }()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case err := <-finished:
			if err != nil {
				say(stderr, "%v", err)
				return 1
			}
			got, err := controls.StopByID(ctx, stop.ID)
			if err != nil {
				say(stderr, "%v", err)
				return 1
			}
			say(stdout, "Finished: %d done, %d skipped, %d failed.", got.Done, got.Skipped, got.Failed)
			for _, it := range got.Items {
				if it.Status == "failed" {
					say(stderr, "  %s (%s): %s", it.Name, it.IglooID, it.Error)
				}
			}
			say(stdout, "The freeze stays on until it is lifted in Admin → Operations.")
			if got.Failed > 0 {
				return 1
			}
			return 0
		case <-tick.C:
			if got, err := controls.StopByID(ctx, stop.ID); err == nil {
				say(stdout, "%d done, %d skipped, %d failed, %d remaining", got.Done, got.Skipped, got.Failed, got.Remaining)
			}
		}
	}
}
