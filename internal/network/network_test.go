package network

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func config(subnet string) Config {
	return Config{
		Subnet: netip.MustParsePrefix(subnet), Bridge: "vmbr1",
		Gateway: netip.MustParseAddr("10.77.0.1"), Internal: netip.MustParseAddr("10.77.0.2"), DNS: netip.MustParseAddr("10.77.0.3"),
	}
}

func TestConfigMustFitTogether(t *testing.T) {
	if err := config("10.77.0.0/22").Validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Config){
		"host bits":        func(c *Config) { c.Subnet = netip.MustParsePrefix("10.77.0.5/22") },
		"too small":        func(c *Config) { c.Subnet = netip.MustParsePrefix("10.77.0.0/30") },
		"ipv6":             func(c *Config) { c.Subnet = netip.MustParsePrefix("fd00::/64") },
		"gateway outside":  func(c *Config) { c.Gateway = netip.MustParseAddr("10.1.0.1") },
		"internal outside": func(c *Config) { c.Internal = netip.MustParseAddr("10.1.0.2") },
		"server outside":   func(c *Config) { c.Servers = []netip.Addr{netip.MustParseAddr("10.1.0.2")} },
		"no bridge":        func(c *Config) { c.Bridge = "" },
		"no resolver":      func(c *Config) { c.DNS = netip.Addr{} },
	} {
		c := config("10.77.0.0/22")
		change(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Spec §15.3: several Iglu servers answer igloos on one shared address, and
// each connects to them from its own.
func TestEveryIgluServerMayReachAnIgloo(t *testing.T) {
	id := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	c := config("10.77.0.0/22")
	if got := SSH(c, id).Source; got != "10.77.0.2" {
		t.Errorf("one server: source = %q", got)
	}
	c.Servers = []netip.Addr{netip.MustParseAddr("10.77.0.4"), netip.MustParseAddr("10.77.0.5")}
	rules := append(Baseline(c, id), append(Cut(c, id), append(Sites(c, id, []int{8443}), SSH(c, id))...)...)
	in := 0
	for _, r := range rules {
		switch {
		case r.Type == "in":
			in++
			if r.Source != "10.77.0.2,10.77.0.4,10.77.0.5" {
				t.Errorf("%s: source = %q", r.Comment, r.Source)
			}
		case strings.Contains(r.Dest, ","):
			t.Errorf("%s: an igloo may reach a server's own address: %q", r.Comment, r.Dest)
		}
	}
	if in != 4 {
		t.Errorf("%d IN rules, want the apps, the agent, a site and SSH", in)
	}
	if !c.reserved(c.Servers[1]) {
		t.Error("a server's address could be given to an igloo")
	}
}

func TestMACIsFixedLocalAndUnicast(t *testing.T) {
	id := pgtype.UUID{Bytes: [16]byte{1, 2, 3}, Valid: true}
	a, b := MAC(id), MAC(id)
	if a.String() != b.String() || a[0] != 0x02 {
		t.Errorf("MAC = %s, %s", a, b)
	}
	if MAC(pgtype.UUID{Bytes: [16]byte{9}, Valid: true}).String() == a.String() {
		t.Error("two igloos share a MAC")
	}
}

func TestAGuestGetsItsCardAndAddress(t *testing.T) {
	mac := MAC(pgtype.UUID{Bytes: [16]byte{1}, Valid: true})
	card := strings.ToUpper(mac.String())
	cfg, ip := config("10.77.0.0/22"), netip.MustParseAddr("10.77.0.4")
	for vm, want := range map[bool]url.Values{
		false: {"net0": {"name=eth0,bridge=vmbr1,hwaddr=" + card + ",ip=10.77.0.4/22,gw=10.77.0.1,firewall=1"}, "nameserver": {cfg.DNS.String()}},
		true:  {"net0": {"virtio=" + card + ",bridge=vmbr1,firewall=1"}, "ipconfig0": {"ip=10.77.0.4/22,gw=10.77.0.1"}, "nameserver": {cfg.DNS.String()}},
	} {
		if got := Guest(cfg, ip, mac, vm); !reflect.DeepEqual(got, want) {
			t.Errorf("VM %v: %v, want %v", vm, got, want)
		}
	}
}

type fixture struct {
	pool  *pgxpool.Pool
	owner string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	f := &fixture{pool: pool}
	if err := pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text").Scan(&f.owner); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) igloo(t *testing.T, name string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := f.pool.QueryRow(context.Background(), "INSERT INTO igloos (owner_id, name) VALUES ($1, $2) RETURNING id", f.owner, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAddressesSkipReservedAndCoolingOnes(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	cfg := config("10.77.0.0/29") // .1 gateway, .2 internal, .3 dns, .7 broadcast: .4 .5 .6 free
	a, b, c, d := f.igloo(t, "aaa"), f.igloo(t, "bbb"), f.igloo(t, "ccc"), f.igloo(t, "ddd")

	ip, mac, err := Allocate(ctx, f.pool, cfg, a, netip.Addr{})
	if err != nil || ip.String() != "10.77.0.4" || mac.String() != MAC(a).String() {
		t.Fatalf("first = %s %s %v", ip, mac, err)
	}
	var stored string
	if err := f.pool.QueryRow(ctx, "SELECT host(ip) || ' ' || mac::text FROM igloos WHERE id = $1", a).Scan(&stored); err != nil || stored != "10.77.0.4 "+MAC(a).String() {
		t.Errorf("stored %q, %v", stored, err)
	}
	if ip, _, _ := Allocate(ctx, f.pool, cfg, b, netip.Addr{}); ip.String() != "10.77.0.5" {
		t.Errorf("second = %s", ip)
	}
	if err := Release(ctx, f.pool, a); err != nil {
		t.Fatal(err)
	}
	// .4 is cooling down, so the third igloo gets .6 and the fourth nothing.
	if ip, _, _ := Allocate(ctx, f.pool, cfg, c, netip.Addr{}); ip.String() != "10.77.0.6" {
		t.Errorf("third = %s", ip)
	}
	if _, _, err := Allocate(ctx, f.pool, cfg, d, netip.Addr{}); !errors.Is(err, ErrNoAddress) {
		t.Errorf("full subnet gave %v", err)
	}
	// After the cool-down .4 is free again.
	if _, err := f.pool.Exec(ctx, "UPDATE ip_allocations SET released_at = now() - interval '11 minutes' WHERE released_at IS NOT NULL"); err != nil {
		t.Fatal(err)
	}
	if ip, _, err := Allocate(ctx, f.pool, cfg, d, netip.Addr{}); err != nil || ip.String() != "10.77.0.4" {
		t.Errorf("after cool-down = %s %v", ip, err)
	}
}

func TestAnIglooGetsItsOldAddressBackWhileThatIsFree(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	cfg := config("10.77.0.0/28")
	back, late := f.igloo(t, "aaa"), f.igloo(t, "bbb")
	old := netip.MustParseAddr("10.77.0.9")

	if ip, _, err := Allocate(ctx, f.pool, cfg, back, old); err != nil || ip != old {
		t.Errorf("a free old address gave %s, %v", ip, err)
	}
	if ip, _, err := Allocate(ctx, f.pool, cfg, late, old); err != nil || ip.String() != "10.77.0.4" {
		t.Errorf("a taken old address gave %s, %v", ip, err)
	}
	// One the subnet no longer holds, and the gateway, are never handed out.
	for i, a := range []string{"10.99.0.9", "10.77.0.1"} {
		if ip, _, err := Allocate(ctx, f.pool, cfg, f.igloo(t, "old-"+string(rune('a'+i))), netip.MustParseAddr(a)); err != nil || ip.String() == a {
			t.Errorf("old address %s gave %s, %v", a, ip, err)
		}
	}
}

func TestConcurrentAllocationsGetDistinctAddresses(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	cfg := config("10.77.0.0/24")
	const n = 10
	ids := make([]pgtype.UUID, n)
	for i := range ids {
		ids[i] = f.igloo(t, "igloo-"+string(rune('a'+i)))
	}
	got := make([]netip.Addr, n)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			ip, _, err := Allocate(ctx, f.pool, cfg, ids[i], netip.Addr{})
			if err != nil {
				t.Error(err)
			}
			got[i] = ip
		})
	}
	wg.Wait()
	seen := map[netip.Addr]bool{}
	for _, ip := range got {
		if seen[ip] {
			t.Fatalf("%s given twice: %v", ip, got)
		}
		seen[ip] = true
	}
}

func TestApplyMakesTheFirewallExactlyTheBaseline(t *testing.T) {
	ctx := context.Background()
	fake := proxmox.NewFake(9000)
	upid, _ := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-a"})
	_ = fake.Wait(ctx, upid)
	id := pgtype.UUID{Bytes: [16]byte{7}, Valid: true}
	want := Baseline(config("10.77.0.0/22"), id)

	// Someone added an open rule by hand, and one of ours is stale.
	_ = fake.AddFirewallRule(ctx, proxmox.FakeNode, 20001, proxmox.Rule{Type: "out", Action: "ACCEPT", Enable: 1, Comment: "temporary"})
	stale := want[1]
	stale.Dport = "9999"
	_ = fake.AddFirewallRule(ctx, proxmox.FakeNode, 20001, stale)

	done, err := Apply(ctx, fake, proxmox.FakeNode, 20001, want)
	if err != nil || len(done.Dropped) != 2 || len(done.Added) != len(want) {
		t.Fatalf("Apply = %+v, %v", done, err)
	}
	c, _ := fake.Container(20001)
	if len(c.Rules) != len(want) {
		t.Fatalf("rules = %+v", c.Rules)
	}
	for _, r := range c.Rules {
		found := false
		for _, w := range want {
			if r == w {
				found = true
			}
		}
		if !found {
			t.Errorf("unexpected rule %+v", r)
		}
	}
	wantOpts := url.Values{"enable": {"1"}, "ipfilter": {"1"}, "macfilter": {"1"}, "policy_in": {"DROP"}, "policy_out": {"DROP"}}
	for k := range wantOpts {
		if c.Firewall.Get(k) != wantOpts.Get(k) {
			t.Errorf("option %s = %q", k, c.Firewall.Get(k))
		}
	}
	if done, err := Apply(ctx, fake, proxmox.FakeNode, 20001, want); err != nil || len(done.Added)+len(done.Dropped) > 0 {
		t.Errorf("second Apply = %+v, %v", done, err)
	}
}

func TestDataRulesAreMarkedAsData(t *testing.T) {
	id := pgtype.UUID{Bytes: [16]byte{7}, Valid: true}
	rules := Data(id, "trades-uat", []netip.AddrPort{netip.MustParseAddrPort("10.20.1.5:1433"), netip.MustParseAddrPort("10.20.1.6:1433")})
	if len(rules) != 2 || rules[0].Dest != "10.20.1.5" || rules[0].Dport != "1433" || rules[0].Type != "out" || rules[0].Proto != "tcp" {
		t.Fatalf("rules = %+v", rules)
	}
	if !IsData(rules[0]) || rules[0].Comment != "iglu:"+id.String()+":data-trades-uat" {
		t.Errorf("comment = %q", rules[0].Comment)
	}
	for _, r := range Baseline(config("10.77.0.0/22"), id) {
		if IsData(r) {
			t.Errorf("%q is not a data rule", r.Comment)
		}
	}
	if IsData(proxmox.Rule{Comment: "data-by-hand"}) {
		t.Error("a hand-made rule is not Iglu's")
	}
}
