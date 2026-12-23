package main

import (
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// §8.7: the printed gateway rules translate to the set address, or not at all.
func TestGatewayConfigFollowsTheSNATSettings(t *testing.T) {
	url := databaseWithToken(t)
	env := map[string]string{"IGLU_DATABASE_URL": url}
	if code, _, errs := admin(env, "gateway-config"); code != 2 || !strings.Contains(errs, "network.egress_snat_ip") {
		t.Errorf("without an address: exit %d %s", code, errs)
	}
	pool, err := store.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	set := func(key, value string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value_json = $2`, key, value); err != nil {
			t.Fatal(err)
		}
	}
	set("network.egress_snat_ip", `"10.9.8.7"`)
	code, out, errs := admin(env, "gateway-config")
	if code != 0 || !strings.Contains(out, "snat ip to 10.9.8.7\n") || !strings.Contains(out, "table inet iglu_gateway") {
		t.Fatalf("exit %d %s\n%s", code, errs, out)
	}
	// §7.2: an Iglu host behind the gateway opens connections to igloos too.
	infra := strings.Index(out, `oifname "vmbr1" ip saddr @iglu_infra ip daddr 10.77.0.0/22 meta l4proto tcp accept`)
	if infra < 0 || infra > strings.Index(out, `oifname "vmbr1" counter drop`) {
		t.Errorf("a routed Iglu host cannot reach its igloos:\n%s", out)
	}
	set("network.snat_per_igloo", `false`)
	if code, out, errs = admin(env, "gateway-config"); code != 0 || strings.Contains(out, "snat ip to") || !strings.Contains(out, "route 10.77.0.0/22") {
		t.Fatalf("routed: exit %d %s\n%s", code, errs, out)
	}
}
