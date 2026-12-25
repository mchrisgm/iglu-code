package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// settingsOf reads settings from a map, as settings.Service.Decode would.
func settingsOf(over map[string]any) func(string, any) error {
	values := map[string]any{
		"cluster.pve_url": "", "cluster.pve_token_id": "", "cluster.pve_verify_tls": true,
		"cluster.pve_ca_file": "", "cluster.pve_storage": "", "cluster.pve_vmid_range": "20000-29999",
	}
	for k, v := range over {
		values[k] = v
	}
	return func(key string, into any) error {
		raw, _ := json.Marshal(values[key])
		return json.Unmarshal(raw, into)
	}
}

func TestProxmoxConnection(t *testing.T) {
	ctx := context.Background()
	pve := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"type":"storage","storage":"tank","plugintype":"zfspool"},{"type":"storage","storage":"local","plugintype":"dir"}]}`)
	}))
	defer pve.Close()
	connected := map[string]any{"cluster.pve_url": pve.URL, "cluster.pve_token_id": "iglu@pve!api", "cluster.pve_verify_tls": false, "cluster.pve_storage": "tank"} //nolint:gosec // a test token name
	with := func(k string, v any) map[string]any {
		out := map[string]any{k: v}
		for kk, vv := range connected {
			if kk != k {
				out[kk] = vv
			}
		}
		return out
	}

	if api, err := connectProxmox(ctx, true, "", "", settingsOf(nil)); err != nil {
		t.Errorf("mock mode: %v", err)
	} else if _, ok := api.(*proxmox.Fake); !ok {
		t.Errorf("mock mode gave %T", api)
	}
	if api, err := connectProxmox(ctx, false, "", "", settingsOf(nil)); api != nil || err != nil {
		t.Errorf("not connected yet gave %v, %v", api, err)
	}
	if api, err := connectProxmox(ctx, false, "secret", "", settingsOf(connected)); err != nil || api == nil {
		t.Errorf("connected gave %v, %v", api, err)
	}
	for name, tc := range map[string]struct {
		secret string
		set    map[string]any
		want   string
	}{
		"no secret":   {"", connected, "IGLU_PVE_TOKEN_SECRET"},
		"no storage":  {"secret", with("cluster.pve_storage", ""), "cluster.pve_storage"},
		"dir storage": {"secret", with("cluster.pve_storage", "local"), "cannot hold save points"},
		"bad ids":     {"secret", with("cluster.pve_vmid_range", "300-200"), "cluster.pve_vmid_range"},
	} {
		if _, err := connectProxmox(ctx, false, tc.secret, "", settingsOf(tc.set)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tc.want)
		}
	}

	// Proxmox down at startup: Iglu still starts, and /readyz says so.
	down := with("cluster.pve_url", "https://127.0.0.1:1")
	if api, err := connectProxmox(ctx, false, "secret", "", settingsOf(down)); err != nil || api == nil {
		t.Errorf("unreachable Proxmox gave %v, %v", api, err)
	}
}

func TestCachedRepeatsAnAnswerForItsLifetime(t *testing.T) {
	calls := 0
	check := cached(time.Hour, func(context.Context) error {
		calls++
		return errors.New("down")
	})
	for range 3 {
		if err := check(context.Background()); err == nil {
			t.Fatal("the failure was lost")
		}
	}
	if calls != 1 {
		t.Errorf("checked %d times", calls)
	}
}

func TestTheIglooNetworkMustFitTogether(t *testing.T) {
	good := map[string]any{"network.igloo_subnet": "10.77.0.0/22", "network.igloo_bridge": "vmbr1", "network.igloo_gateway": "10.77.0.1",
		"network.iglu_internal_ip": "10.77.0.2", "network.igloo_dns": "10.77.0.1"}
	read := func(over map[string]any) func(string, any) error {
		return func(key string, into any) error {
			v := good[key]
			if o, ok := over[key]; ok {
				v = o
			}
			raw, _ := json.Marshal(v)
			return json.Unmarshal(raw, into)
		}
	}
	cfg, err := loadNetwork(read(nil))
	if err != nil || cfg.Subnet.String() != "10.77.0.0/22" || cfg.Internal.String() != "10.77.0.2" {
		t.Fatalf("good network = %+v, %v", cfg, err)
	}
	for key, bad := range map[string]any{"network.igloo_subnet": "10.77.0.0", "network.igloo_gateway": "10.99.0.1", "network.igloo_dns": "resolver",
		"network.iglu_server_ips": []string{"10.99.0.4"}} {
		if _, err := loadNetwork(read(map[string]any{key: bad})); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s = %q gave %v", key, bad, err)
		}
	}
	pair := []string{"10.77.0.4", "10.77.0.5"}
	if cfg, err = loadNetwork(read(map[string]any{"network.iglu_server_ips": pair})); err != nil || len(cfg.Servers) != 2 {
		t.Fatalf("two servers = %+v, %v", cfg, err)
	}
}

// Spec §15.3: a second server whose address is missing from the list would
// run, and no igloo would answer it.
func TestAServerMustBeOneOfThoseIgloosAccept(t *testing.T) {
	if err := ownAddress([]netip.Addr{netip.MustParseAddr("192.0.2.4")}); err == nil {
		t.Error("a host none of whose addresses is listed may start")
	}
	if err := ownAddress([]netip.Addr{netip.MustParseAddr("192.0.2.4"), netip.MustParseAddr("127.0.0.1")}); err != nil {
		t.Error(err)
	}
}
