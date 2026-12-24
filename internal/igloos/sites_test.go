package igloos

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// site adds a live port site to the igloo.
func (f *fixture) site(t *testing.T, id pgtype.UUID, name, state string, relay int, process string) string {
	t.Helper()
	var site string
	if err := f.pool.QueryRow(context.Background(), `INSERT INTO sites (igloo_id, owner_id, name, type, port, relay_port, process_json, exposure, state)
		VALUES ($1, $2, $3, 'live_port', 8501, $4, $5::jsonb, 'private', $6) RETURNING id::text`, id, f.owner, name, relay, process, state).Scan(&site); err != nil {
		t.Fatal(err)
	}
	return site
}

func TestReconcileServesSitesAndOpensTheirPortsToIgluOnly(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, d, r := f.running(t, generous)
	app := f.site(t, id, "myriskapp", "starting", 40000, `{"argv": ["streamlit", "run", "app.py"]}`)
	f.site(t, id, "fx-dash", "live", 40001, `null`)
	f.site(t, id, "paused-one", "paused", 40002, `null`)

	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	req := d.sites[len(d.sites)-1]
	if len(req.Sites) != 2 || req.Sites[1].ID != app || req.Sites[1].Process == nil || req.Sites[1].Process.Argv[0] != "streamlit" {
		t.Fatalf("the agent was asked for %+v", req.Sites)
	}
	rules, _ := f.fake.FirewallRules(ctx, "pve-mock", f.vmidOf(t, id))
	var ports []string
	for _, rule := range rules {
		if rule.Type == "in" && rule.Source == testNetwork.Internal.String() && (rule.Dport == "40000" || rule.Dport == "40001" || rule.Dport == "40002") {
			ports = append(ports, rule.Dport)
		}
	}
	if len(ports) != 2 {
		t.Errorf("site rules for %v, want 40000 and 40001 (not the paused site)", ports)
	}
}

func TestASiteListTheAgentRefusesKeepsNothingElseFromWorking(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, d, r := f.running(t, generous)
	f.site(t, id, "myriskapp", "starting", 40000, `{"argv": ["streamlit", "run", "app.py"]}`)
	d.sitesErr = errors.New("400 the request cannot be read")
	if err := r.Pass(ctx); err != nil {
		t.Errorf("the pass: %v", err)
	}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	_, err := f.Stop(ctx, id.String(), by)
	f.done(t, id, err, "stopped")
	_, err = f.Start(ctx, id.String(), by)
	f.done(t, id, err, "running")
}

// Only an igloo that takes connections from a local editor has a way in to its
// SSH server, and only from Iglu (spec §26.3).
func TestTheSSHPortOpensWithTheLocalEditor(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	policy := maps.Clone(generous)
	policy["sync.local_ide"], policy["features.file_download"], policy["features.file_upload"] = `"ssh_gateway"`, `"on"`, `"on"`
	id, d, r := f.running(t, policy)
	ssh := func() (from []string) {
		rules, err := f.fake.FirewallRules(ctx, proxmox.FakeNode, f.vmidOf(t, id))
		if err != nil {
			t.Fatal(err)
		}
		for _, rule := range rules {
			if rule.Type == "in" && rule.Dport == "22" {
				from = append(from, rule.Action+" "+rule.Source)
			}
		}
		return from
	}
	for _, c := range []struct {
		setting, policy string
		want            []string
	}{
		{"off", "ssh_gateway", nil},
		{"ssh_gateway", "ssh_gateway", []string{"ACCEPT " + testNetwork.Internal.String()}},
		{"ssh_gateway", "off", nil},
	} {
		policy["sync.local_ide"] = `"` + c.policy + `"`
		f.exec(t, `UPDATE igloos SET settings_json = settings_json || jsonb_build_object('sync.local_ide', $2::text, 'features.file_download', 'on', 'features.file_upload', 'on') WHERE id = $1`, id, c.setting)
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		if got := ssh(); !slices.Equal(got, c.want) {
			t.Errorf("%s, policy %s: %q, want %q", c.setting, c.policy, got, c.want)
		}
		if on := d.applied[len(d.applied)-1].SSH; on != (c.want != nil) {
			t.Errorf("%s, policy %s: the agent was told %v", c.setting, c.policy, on)
		}
	}
}
