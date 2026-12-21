package igloos

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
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
