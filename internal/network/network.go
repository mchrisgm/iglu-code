// Package network gives igloos their static addresses and keeps their
// Proxmox firewall to the baseline every igloo needs (spec §7).
package network

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// CoolDown is how long a released address rests before it is given out
// again (spec §7.1).
const CoolDown = 10 * time.Minute

// ErrNoAddress is the readable error when the igloo subnet is full.
var ErrNoAddress = errors.New("no free addresses, contact IT")

// Config is the igloo network, from the network.* settings.
type Config struct {
	Subnet netip.Prefix
	Bridge string
	// Gateway is the igloo gateway; Internal is the address of Iglu's
	// igloo-facing listener and egress proxy; DNS is the igloo resolver.
	Gateway, Internal, DNS netip.Addr
	// Servers are the Iglu servers' own addresses on the subnet when several
	// share Internal (spec §15.3): each connects to igloos from its own.
	Servers []netip.Addr
}

// iglu is where Iglu's connections to an igloo come from, as a rule's source.
func (c Config) iglu() string {
	all := []string{c.Internal.String()}
	for _, a := range c.Servers {
		if a != c.Internal {
			all = append(all, a.String())
		}
	}
	return strings.Join(all, ",")
}

// Validate checks that the addresses fit together.
func (c Config) Validate() error {
	switch {
	case !c.Subnet.IsValid() || !c.Subnet.Addr().Is4() || c.Subnet.Bits() > 29:
		return fmt.Errorf("network.igloo_subnet %q must be an IPv4 network of at least 8 addresses, such as 10.77.0.0/22", c.Subnet)
	case c.Subnet.Masked() != c.Subnet:
		return fmt.Errorf("network.igloo_subnet %q has host bits set; did you mean %s?", c.Subnet, c.Subnet.Masked())
	case c.Bridge == "":
		return errors.New("network.igloo_bridge is empty")
	case !c.Subnet.Contains(c.Gateway):
		return fmt.Errorf("network.igloo_gateway %s is outside the igloo subnet %s", c.Gateway, c.Subnet)
	case !c.Subnet.Contains(c.Internal):
		return fmt.Errorf("network.iglu_internal_ip %s is outside the igloo subnet %s", c.Internal, c.Subnet)
	case !c.DNS.IsValid():
		return errors.New("network.igloo_dns is not an address")
	}
	for _, a := range c.Servers {
		if !c.Subnet.Contains(a) {
			return fmt.Errorf("network.iglu_server_ips: %s is outside the igloo subnet %s", a, c.Subnet)
		}
	}
	return nil
}

// reserved reports addresses never given to an igloo.
func (c Config) reserved(a netip.Addr) bool {
	return a == c.Subnet.Addr() || a == broadcast(c.Subnet) || a == c.Gateway || a == c.Internal || a == c.DNS || slices.Contains(c.Servers, a)
}

func broadcast(p netip.Prefix) netip.Addr {
	b := p.Addr().As4()
	v := binary.BigEndian.Uint32(b[:]) | (uint32(1)<<(32-p.Bits()) - 1)
	binary.BigEndian.PutUint32(b[:], v)
	return netip.AddrFrom4(b)
}

// MAC is an igloo's fixed, locally administered unicast MAC address, derived
// from its id so it is the same on every start.
func MAC(iglooID pgtype.UUID) net.HardwareAddr {
	sum := sha256.Sum256(iglooID.Bytes[:])
	return net.HardwareAddr{0x02, sum[0], sum[1], sum[2], sum[3], sum[4]}
}

// ipKey names the advisory lock that serialises address allocation:
// "iglip" in ASCII.
const ipKey int64 = 0x69676c6970

// Allocate gives an igloo an address in the subnet, and its MAC, and records
// both on the igloo: again, the one it had before, when that is valid and still
// free, else the lowest free. One allocation runs at a time across every
// Iglu instance; the unique index on active addresses backs that up.
func Allocate(ctx context.Context, pool *pgxpool.Pool, cfg Config, iglooID pgtype.UUID, again netip.Addr) (netip.Addr, net.HardwareAddr, error) {
	return allocate(ctx, pool, cfg, iglooID, again, func(q *store.Queries, ip netip.Addr, mac net.HardwareAddr) error {
		if err := q.InsertIPAllocation(ctx, store.InsertIPAllocationParams{Ip: ip, IglooID: iglooID}); err != nil {
			return err
		}
		n, err := q.SetIglooAddress(ctx, store.SetIglooAddressParams{Ip: &ip, Mac: mac, ID: iglooID})
		if err == nil && n == 0 {
			err = fmt.Errorf("igloo %s already has an address, or does not exist", iglooID)
		}
		return err
	})
}

// AllocateApart gives the copy of an igloo that id stands for, such as one a
// restore drill restored, an address of its own that no igloo holds, so the
// egress proxy and Iglu's other services do not know it. hold keeps it with the
// copy, and returns how many it was kept with.
func AllocateApart(ctx context.Context, pool *pgxpool.Pool, cfg Config, id pgtype.UUID, hold func(*store.Queries, netip.Addr, net.HardwareAddr) (int64, error)) (netip.Addr, net.HardwareAddr, error) {
	return allocate(ctx, pool, cfg, id, netip.Addr{}, func(q *store.Queries, ip netip.Addr, mac net.HardwareAddr) error {
		if err := q.InsertIPAllocation(ctx, store.InsertIPAllocationParams{Ip: ip}); err != nil {
			return err
		}
		n, err := hold(q, ip, mac)
		if err == nil && n == 0 {
			err = fmt.Errorf("the copy %s already has an address, or does not exist", id)
		}
		return err
	})
}

func allocate(ctx context.Context, pool *pgxpool.Pool, cfg Config, id pgtype.UUID, again netip.Addr, record func(*store.Queries, netip.Addr, net.HardwareAddr) error) (netip.Addr, net.HardwareAddr, error) {
	mac := MAC(id)
	var ip netip.Addr
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", ipKey); err != nil {
			return err
		}
		q := store.New(tx)
		busy, err := q.BusyIPs(ctx, CoolDown.Seconds())
		if err != nil {
			return err
		}
		taken := make(map[netip.Addr]bool, len(busy))
		for _, a := range busy {
			taken[a] = true
		}
		free := func(a netip.Addr) bool { return cfg.Subnet.Contains(a) && !taken[a] && !cfg.reserved(a) }
		if free(again) {
			ip = again
		}
		for a := cfg.Subnet.Addr().Next(); !ip.IsValid() && cfg.Subnet.Contains(a); a = a.Next() {
			if free(a) {
				ip = a
			}
		}
		if !ip.IsValid() {
			return ErrNoAddress
		}
		return record(q, ip, mac)
	})
	if err != nil {
		return netip.Addr{}, nil, err
	}
	return ip, mac, nil
}

// Release starts the cool-down of an igloo's address (spec §7.1: on delete).
func Release(ctx context.Context, pool *pgxpool.Pool, iglooID pgtype.UUID) error {
	_, err := store.New(pool).ReleaseIglooIP(ctx, iglooID)
	return err
}

// Guest is the network part of a guest's configuration: one card on the igloo
// bridge with its fixed MAC and the Proxmox firewall on, its static address and
// gateway, and the igloo resolver. A VM gets the address through cloud-init
// (spec §12.18).
func Guest(cfg Config, ip netip.Addr, mac net.HardwareAddr, vm bool) url.Values {
	card, address := strings.ToUpper(mac.String()), fmt.Sprintf("ip=%s/%d,gw=%s", ip, cfg.Subnet.Bits(), cfg.Gateway)
	v := url.Values{}
	if vm {
		v.Set("net0", "virtio="+card+",bridge="+cfg.Bridge+",firewall=1")
		v.Set("ipconfig0", address)
	} else {
		v.Set("net0", "name=eth0,bridge="+cfg.Bridge+",hwaddr="+card+","+address+",firewall=1")
	}
	// §7.4: the firewall lets DNS out to the igloo resolver alone.
	if cfg.DNS.IsValid() {
		v.Set("nameserver", cfg.DNS.String())
	}
	return v
}

// Options are the firewall options of every igloo: on, with IP and MAC
// filters, and everything dropped unless a rule allows it (spec §7.3).
func Options() url.Values {
	return url.Values{"enable": {"1"}, "ipfilter": {"1"}, "macfilter": {"1"}, "policy_in": {"DROP"}, "policy_out": {"DROP"}}
}

// comment marks a rule as Iglu's, for one igloo and one purpose, so drift can
// be found (spec §7.3: iglu:<igloo-id>:<connection-id>).
func comment(iglooID pgtype.UUID, purpose string) string {
	return "iglu:" + iglooID.String() + ":" + purpose
}

// Baseline is the rules every igloo has (spec §7.3): Iglu may reach the agent
// and workspace apps; the igloo may reach Iglu's listener and egress proxy,
// and the resolver. Data sources and hosted sites add their own later.
func Baseline(cfg Config, iglooID pgtype.UUID) []proxmox.Rule {
	internal, dns := cfg.Internal.String(), cfg.DNS.String()
	return []proxmox.Rule{
		{Type: "in", Action: "ACCEPT", Proto: "tcp", Source: cfg.iglu(), Dport: "8080:8089", Comment: comment(iglooID, "apps"), Enable: 1},
		{Type: "out", Action: "ACCEPT", Proto: "tcp", Dest: internal, Dport: "3128", Comment: comment(iglooID, "proxy"), Enable: 1},
		{Type: "out", Action: "ACCEPT", Proto: "tcp", Dest: internal, Dport: "8788", Comment: comment(iglooID, "internal"), Enable: 1},
		{Type: "out", Action: "ACCEPT", Proto: "udp", Dest: dns, Dport: "53", Comment: comment(iglooID, "dns-udp"), Enable: 1},
		{Type: "out", Action: "ACCEPT", Proto: "tcp", Dest: dns, Dport: "53", Comment: comment(iglooID, "dns-tcp"), Enable: 1},
	}
}

// Data is the rules that let an igloo reach one attached source (spec §8.6):
// an OUT rule for each resolved address and port.
func Data(iglooID pgtype.UUID, slug string, to []netip.AddrPort) []proxmox.Rule {
	out := make([]proxmox.Rule, 0, len(to))
	for _, t := range to {
		out = append(out, proxmox.Rule{Type: "out", Action: "ACCEPT", Proto: "tcp", Dest: t.Addr().String(), Dport: strconv.Itoa(int(t.Port())),
			Comment: comment(iglooID, DataPurpose+slug), Enable: 1})
	}
	return out
}

// Cut is the firewall of an igloo whose network is cut (spec §15: a
// network_cut stop, quarantine): only Iglu may reach the agent, and the
// igloo may reach nothing, so it keeps running for investigation.
func Cut(cfg Config, iglooID pgtype.UUID) []proxmox.Rule {
	return []proxmox.Rule{
		{Type: "in", Action: "ACCEPT", Proto: "tcp", Source: cfg.iglu(), Dport: strconv.Itoa(agentapi.Port), Comment: comment(iglooID, "agent"), Enable: 1},
	}
}

// Apart is the firewall of a copy of an igloo that is shut in, by a restore
// drill (spec §15.3) or to make a team template (§12.16): Iglu may reach its
// agent, which may enrol with Iglu, and nothing else gets in or out, neither the
// proxy nor the resolver.
func Apart(cfg Config, id pgtype.UUID) []proxmox.Rule {
	return append(Cut(cfg, id), proxmox.Rule{Type: "out", Action: "ACCEPT", Proto: "tcp", Dest: cfg.Internal.String(), Dport: "8788", Comment: comment(id, "internal"), Enable: 1})
}

// Sites are the IN rules for hosted sites (spec §24.1): Iglu's host may
// reach each relay or static port of a site the igloo serves, and nothing else.
func Sites(cfg Config, iglooID pgtype.UUID, ports []int) []proxmox.Rule {
	out := make([]proxmox.Rule, 0, len(ports))
	for _, p := range ports {
		out = append(out, proxmox.Rule{Type: "in", Action: "ACCEPT", Proto: "tcp", Source: cfg.iglu(), Dport: strconv.Itoa(p),
			Comment: comment(iglooID, "site-"+strconv.Itoa(p)), Enable: 1})
	}
	return out
}

// SSH is the IN rule of an igloo a local editor may connect to (spec §26.3):
// Iglu's gateway may reach its SSH server, and nobody else.
func SSH(cfg Config, iglooID pgtype.UUID) proxmox.Rule {
	return proxmox.Rule{Type: "in", Action: "ACCEPT", Proto: "tcp", Source: cfg.iglu(), Dport: strconv.Itoa(agentapi.SSHPort),
		Comment: comment(iglooID, "ssh"), Enable: 1}
}

// Desktop is the IN rule of a Windows igloo (spec §12.18): guacd, which runs
// next to Iglu, may reach its remote desktop, and nobody else.
func Desktop(cfg Config, iglooID pgtype.UUID) proxmox.Rule {
	return proxmox.Rule{Type: "in", Action: "ACCEPT", Proto: "tcp", Source: cfg.iglu(), Dport: strconv.Itoa(agentapi.DesktopPort),
		Comment: comment(iglooID, "desktop"), Enable: 1}
}

// Activation is the OUT rule that lets a Windows igloo activate Windows with
// the firm's Key Management Service at to, on the port it has unless told
// otherwise.
// Source: https://learn.microsoft.com/windows-server/get-started/kms-create-host
func Activation(iglooID pgtype.UUID, to netip.Addr) proxmox.Rule {
	return proxmox.Rule{Type: "out", Action: "ACCEPT", Proto: "tcp", Dest: to.String(), Dport: "1688", Comment: comment(iglooID, "activation"), Enable: 1}
}

// DataPurpose starts the purpose of every data source rule.
const DataPurpose = "data-"

// IsData reports whether r is one of Data's rules.
func IsData(r proxmox.Rule) bool {
	_, purpose, _ := strings.Cut(strings.TrimPrefix(r.Comment, "iglu:"), ":")
	return strings.HasPrefix(r.Comment, "iglu:") && strings.HasPrefix(purpose, DataPurpose)
}

// Applied is what Apply changed.
type Applied struct{ Added, Dropped []proxmox.Rule }

// Changed reports whether Apply changed anything.
func (a Applied) Changed() bool { return len(a.Added)+len(a.Dropped) > 0 }

// Apply makes a container's firewall exactly the options and rules wanted:
// it removes every rule that is not wanted, whoever added it, and adds what
// is missing. It reports what it added and removed, also when it fails part
// way.
func Apply(ctx context.Context, pve proxmox.API, node string, vmid int, want []proxmox.Rule) (Applied, error) {
	var done Applied
	if err := pve.FirewallOptions(ctx, node, vmid, Options()); err != nil {
		return done, err
	}
	have, err := pve.FirewallRules(ctx, node, vmid)
	if err != nil {
		return done, err
	}
	key := func(r proxmox.Rule) proxmox.Rule { r.Pos = 0; return r }
	wanted := map[proxmox.Rule]bool{}
	for _, r := range want {
		wanted[key(r)] = true
	}
	var drop []proxmox.Rule
	present := map[proxmox.Rule]bool{}
	for _, r := range have {
		k := key(r)
		if wanted[k] && !present[k] {
			present[k] = true
			continue
		}
		drop = append(drop, r)
	}
	// Highest position first, so the positions still to remove stay put.
	sort.Slice(drop, func(i, j int) bool { return drop[i].Pos > drop[j].Pos })
	for _, r := range drop {
		if err := pve.DeleteFirewallRule(ctx, node, vmid, r.Pos); err != nil {
			return done, err
		}
		done.Dropped = append(done.Dropped, r)
	}
	for _, r := range want {
		if present[key(r)] {
			continue
		}
		if err := pve.AddFirewallRule(ctx, node, vmid, r); err != nil {
			return done, err
		}
		present[key(r)] = true
		done.Added = append(done.Added, r)
	}
	return done, nil
}
