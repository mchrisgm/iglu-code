# Igloo network

Every igloo gets a fixed address on its own network and a Proxmox firewall that drops
everything it is not allowed (spec §7). This page covers the settings Iglu needs and
what the firewall allows.

## Settings

In **Admin → Settings → Network & egress → Igloo network**, or seeded from the
environment at the first start. Each needs a server restart and two-person approval,
because igloo isolation depends on them. Iglu refuses to start, once Proxmox is
connected, if they do not fit together.

| Setting | Environment seed | Default | What it is |
|---|---|---|---|
| `network.igloo_subnet` | `IGLU_SUBNET` | `10.77.0.0/22` | The IPv4 network igloo addresses come from. |
| `network.igloo_bridge` | `PVE_BRIDGE` | `vmbr1` | The bridge or SDN VNet igloos attach to. Grant the Proxmox token `SDN.Use` on it (see [Proxmox](proxmox.md)). |
| `network.igloo_gateway` | `IGLU_GATEWAY_IP` | `10.77.0.1` | The igloo gateway, inside the subnet. |
| `network.iglu_internal_ip` | `INTERNAL_LISTENER_IP` | `10.77.0.2` | Where Iglu's internal listener (`:8788`) and egress proxy (`:3128`) answer igloos, inside the subnet. |
| `network.iglu_server_ips` | | empty | With [two or more Iglu servers](high-availability.md#the-address-for-igloos), each server's own address in the subnet. |
| `network.igloo_dns` | `IGLU_DNS` | `10.77.0.1` | The resolver igloos use. |

## Addresses

- Each igloo gets the lowest free address in the subnet, never the network or broadcast
  address, the gateway, Iglu's address or the resolver.
- A released address rests for 10 minutes before another igloo can have it.
- When the subnet is full, creating an igloo fails with "No free addresses, contact IT",
  and people who hold `roles.manage` are told, at most once an hour.
- Each igloo also gets a fixed, locally administered MAC address made from its id, so
  the firewall's MAC filter always matches it.

## The resolver

Iglu sets `network.igloo_dns` as each container's name server, since the firewall lets
DNS out to that address alone. An igloo made before this gets it at the next reconcile
pass; Proxmox applies it when the igloo next restarts.

The resolver is yours to run: it should answer public names and only the internal
names in the data source catalogue. With unbound:

1. Install [`deploy/unbound-igloo.conf`](../../deploy/unbound-igloo.conf) on the host
   that holds `network.igloo_dns`, with your address and subnet. On a Proxmox VE 9 node unbound does not
   start at first ("Cannot create local socket"): Debian's AppArmor profile does not say for which AppArmor it
   was written, and Proxmox's kernel then lets unbound open no local socket. Say it, and start unbound:

   ```sh
   sed -i 's|^profile unbound |abi <abi/3.0>,\n&|' /etc/apparmor.d/usr.sbin.unbound
   apparmor_parser -r /etc/apparmor.d/usr.sbin.unbound
   systemctl reset-failed unbound && systemctl restart unbound
   ```
2. On the Iglu host (with `IGLU_DATABASE_URL` set), make the list of names, giving the
   internal DNS servers that answer them:

   ```sh
   iglu-admin resolver-config -forward 10.0.0.53 > iglu-names.conf
   ```

3. Copy it to `/etc/unbound/iglu-names.conf` on the resolver, then run
   `unbound-checkconf && systemctl reload unbound`.

Make it again when the catalogue changes (a cron job or timer can). The list holds the
host names of enabled sources that igloos reach directly, such as databases. HTTPS APIs
go through the egress proxy and drives are mounted by the node, so they need none.
A forwarded name also answers for names under it.

Iglu resolves the names of sources reached directly every five minutes. When one moves,
it replaces the igloo's firewall rules and writes an `igloo.reconcile` audit event
(`what: data_firewall`) with the source and the old and new addresses.

## The firewall every igloo has

Iglu turns on the Proxmox firewall of the container or virtual machine with the IP and MAC filters, drops
everything in and out by default, and allows only:

| Direction | What | Comment on the rule |
|---|---|---|
| In | From Iglu's address to TCP 8080–8089 (the agent and workspace apps) | `iglu:<igloo-id>:apps` |
| In | From Iglu's address to TCP 22, while the igloo allows a [local editor](local-editor.md) | `iglu:<igloo-id>:ssh` |
| In | From Iglu's address to TCP 3389, the remote desktop of a [Windows igloo](windows-igloos.md) | `iglu:<igloo-id>:desktop` |
| Out | To Iglu's address, TCP 3128 (egress proxy) | `iglu:<igloo-id>:proxy` |
| Out | To Iglu's address, TCP 8788 (internal listener) | `iglu:<igloo-id>:internal` |
| Out | To the resolver, UDP and TCP 53 | `iglu:<igloo-id>:dns-udp`, `iglu:<igloo-id>:dns-tcp` |
| Out | From a Windows igloo to `windows.activation_server`, TCP 1688, where that is set | `iglu:<igloo-id>:activation` |

Rules for attached data sources and hosted sites are added by those features. Any other rule on an igloo, including one added by hand on
Proxmox, is removed the next time Iglu applies the firewall.

### Turn on the cluster's firewall first

Proxmox enforces none of these rules until its firewall is on for the whole cluster, and a new
cluster has it off. **Turning it on also closes the nodes themselves**: only the nodes' own network
still reaches their web interface and SSH. So first open what is needed, in
`/etc/pve/firewall/cluster.fw`, and keep an SSH session to a node open meanwhile:

```
[OPTIONS]
enable: 1

[IPSET management] # who manages the nodes, by web interface and SSH
10.0.1.0/24

[RULES]
IN ACCEPT -source 10.0.5.20 -p tcp -dport 8006 # Iglu: the Proxmox API
IN ACCEPT -source 10.0.5.20 -p tcp -dport 8790 # Iglu: iglu-hostd
IN ACCEPT -source 10.77.0.0/22 -dest 10.77.0.1 -p udp -dport 53 # igloos: the resolver, if it is on a node
IN ACCEPT -source 10.77.0.0/22 -dest 10.77.0.1 -p tcp -dport 53
```

Put in your own addresses, and rules for whatever else reaches your nodes. If the file has parts of
its own already, add to them. `pve-firewall status` on a node then says `enabled/running`.

Iglu checks this each time an igloo starts: it tries a port of the igloo that the rules close. When
the igloo answers, the firewall is not working, and Iglu stops the igloo and puts it in error with
the reason. Windows hides its closed ports by itself, so a Windows igloo cannot tell Iglu.

## The igloo gateway

The bridge's gateway (`network.igloo_gateway`) is the Proxmox node or a small router
VM. Igloos reach the outside only through the egress proxy, so the gateway forwards
igloo traffic to two sets of addresses and drops the rest:

- `iglu_infra`: the Iglu host as igloos see it, which is `network.iglu_internal_ip` and, with several
  servers, `network.iglu_server_ips`; and the resolver, when it is neither the gateway nor behind it.
  They belong here on the bridge too, because a Proxmox node with its firewall on asks these rules
  about bridged traffic as well. The gateway also lets this host open TCP connections to igloos, for the agent,
  the workspace apps, SSH, desktops and hosted sites. Iglu's per-igloo firewall decides on which
  ports.
- `iglu_services`: internal services igloos may reach directly, which are the
  attached data sources (§8). Iglu's per-igloo firewall still decides which igloo may
  reach which of them.

By default it also rewrites the source of that traffic to one address (setting
`network.egress_snat_ip`, `IGLU_EGRESS_SNAT_IP`), so a service owner allowlists one
address rather than the whole igloo subnet. Turn `network.snat_per_igloo`
(`SNAT_PER_IGLOO`) off to route the igloo subnet in your network instead, so that
services see each igloo's address.

`iglu-admin gateway-config > iglu-gateway.nft` prints the file below as those two
settings have it. Iglu does not push it: copy it to the gateway and reload, and again
after you change either setting.

[`deploy/igloo-gateway.nft`](../../deploy/igloo-gateway.nft) is the nftables
configuration. Copy it to `/etc/nftables.d/iglu-gateway.nft` on the gateway, put in
your bridge, subnet, addresses and SNAT address, include it from
`/etc/nftables.conf` and run `nft -f /etc/nftables.conf`. Reloading it replaces only
its own table. Its forward chain drops everything from or to the igloo bridge that
the two sets do not allow, and leaves other traffic alone, so it is safe on a
Proxmox node that hosts other guests. On a router VM that does nothing else, make the
chain's policy `drop` as well.

The file also keeps three counted sets, `data_up`, `data_down` and `data_new`: bytes
each way and new connections between each igloo and each `iglu_services` address and
port. When the gateway is a Proxmox node with iglu-hostd, Iglu reads them every
minute (`flow_counts`) and records each igloo's traffic per data source and hour
(§8.7). A flow idle for three hours drops out of the sets and is counted again from
zero. What was last read is kept in the database (`data_flow_reads`), so several Iglu
servers count the same traffic once and a restart loses none. A router VM gateway is not read yet, so only proxied sources are counted there.

Iglu also keeps the two as Proxmox cluster IPSets
(`/etc/pve/firewall/cluster.fw`, or **Datacenter → Firewall → IPSet**), and makes them
when they are missing. Its token needs `Sys.Audit` and `Sys.Modify` on `/` for that
([`IGLU_DATA=1 scripts/create-proxmox-role.sh`](proxmox.md#create-the-api-token)):

```
[IPSET iglu_infra] # the Iglu host
10.77.0.2

[IPSET iglu_services] # internal services igloos may reach (data sources)
10.20.0.15
```

Each reconcile pass, Iglu puts the addresses of attached data sources in the
`iglu_services` IPSet (entries commented `iglu:data`), then, on every node with
iglu-hostd that has the `iglu_gateway` table, replaces the elements of the nft set
`iglu_services` with the IPSet's (`set_services`). The nft set follows the IPSet:
**an address you add by hand goes in the IPSet, not in the nft file**, or the next pass
removes it from the gateway. An entry that a `nomatch` entry overlaps, an alias and an
IPv6 address are left out. This needs the `iglu-hostd` of the same release on the nodes.

What stays by hand:

- A gateway that is a separate router VM: Iglu does not reach it. Add each data
  source's addresses to the `iglu_services` set in its nft file (and on both of a pair).
- `iglu_infra` in the nft file, on every gateway. Iglu only makes the IPSet of that
  name, with `network.iglu_internal_ip`.
- The IPSet's own entries you added.

## More than one node

**One subnet on every node.** Put the igloo network on a Proxmox SDN zone, so a bridge
of the same name exists on each node and igloos keep their addresses when they move:

1. Datacenter → SDN → Zones: add a **VLAN** zone (your switches carry the VLAN between
   nodes) or a **VXLAN** or **EVPN** zone (no switch changes; VXLAN lowers the usable
   MTU by 50 bytes).
2. Add a **VNet** in that zone, then **Apply** under SDN.
3. Set `network.igloo_bridge` to the VNet's name and grant the API token `SDN.Use` on
   `/sdn/zones/<zone>/<vnet>` ([Proxmox](proxmox.md)).

The per-container firewall and IPSets are cluster-wide, so they follow an igloo.

**Two gateways, one address.** A single gateway is lost with its node. Run two small
router VMs on different nodes, each on the VNet, and let keepalived (VRRP) move the
gateway address between them:

- Load [`deploy/igloo-gateway.nft`](../../deploy/igloo-gateway.nft) on both and turn on
  IP forwarding (`net.ipv4.ip_forward = 1`).
- Install [`deploy/keepalived-gateway.conf`](../../deploy/keepalived-gateway.conf) on
  both, with a lower `priority` on the second. It moves both `network.igloo_gateway` and
  the outgoing SNAT address, so service owners' allowlists keep working.
- Before draining the node that holds the active one, stop keepalived there so the
  other takes over first. Connections open through the gateway at that moment drop and
  are made again.

## Proxy settings inside igloos

When it applies an igloo's settings, the agent writes `/etc/iglu/proxy.env` with
`http_proxy`, `https_proxy`, `no_proxy` and their upper-case forms, pointing at
`http://<network.iglu_internal_ip>:3128`. `no_proxy` holds `localhost`, `127.0.0.1`,
`::1`, Iglu's address and the hosts of the igloo's attached data sources that are
reached directly (databases and S3), which follow attach and detach within a reconcile
pass. It also writes `/etc/apt/apt.conf.d/80iglu-proxy`, so `apt`
under `sudo` finds the proxy too. The agent's own `git clone` uses the same
variables. The template makes code-server and login shells read the file (see
[Proxmox](proxmox.md#the-agent)). The variables only point tools at the proxy: an
igloo that ignores them still cannot get past the firewall and the gateway.

## Checking the network

[`scripts/verify-network.sh`](../../scripts/verify-network.sh) proves that an igloo
cannot reach an internal address it was not granted. As root on the Proxmox node:

```sh
scripts/verify-network.sh <vmid> 10.77.0.2 10.20.0.40:445 10.30.0.9:1433
```

The first argument is a running igloo's container id (or `here`, to run inside an
igloo). The second is `network.iglu_internal_ip`, and the rest are internal addresses
the igloo has no grant for. Pick ones that answer from the node, such as a file
server, so a refusal shows the network stopped the igloo. For each address the
script checks that a direct connection fails and that the egress proxy refuses it.
It also checks that the proxy answers and that a public address cannot be reached
around the proxy. It prints `ok` or `FAIL` per check and exits non-zero on any
failure. Run it after setting up the gateway and after any firewall change.

## The egress proxy

Igloos reach the outside only through Iglu's egress proxy on Iglu's address, port
3128. It knows an igloo by its source address, which the firewall's IP filter pins,
and decides on the host and port of each request. It never reads TLS.

What an igloo may reach depends on its **Network access** setting:

| Mode | Allowed |
|---|---|
| `none` | Only the source control of the igloo's own repositories: `github.com` and `*.githubusercontent.com` for GitHub, `dev.azure.com` and `*.visualstudio.com` for Azure DevOps. An igloo with no repository gets neither. Cloning one into it later (**Clone**) opens its provider |
| `allowlist` | `github.com`, `*.githubusercontent.com`, the Microsoft hosts below, the Debian security mirror, the igloo's egress sets and its extra domains |
| `open` | Anything on ports 443 and 80 |

The Microsoft hosts are `dev.azure.com`, `*.visualstudio.com` and `login.microsoftonline.com`.
`allowlist` opens them only while [Microsoft sign-in](sign-in-microsoft.md) is set up, because
Azure DevOps needs it.

In every mode, the hosts of the registries in the igloo's registry profiles are
allowed (see [Package registries](packages.md#what-igloos-may-reach)).

In every mode:

- Domains in **Egress blocklist** (`network.egress_blocklist`) are refused first, on
  any port.
- Domains in **Public registry domains** (`network.public_registry_domains`: PyPI,
  npm, conda, Maven, NuGet, Go, crates.io, CRAN, Open VSX, the VS Code marketplace
  and more) are refused unless the owner's policies allow public registries. Both
  settings take effect at once.
- A domain means port 443. Another port must be listed with the host, such as
  `git.example.com:8443`. `*.example.com` covers every subdomain, but not
  `example.com` itself.
- A request for an IP address is refused unless that address and port are exactly an
  attached data source's or a profile registry's; the address is then checked like a
  resolved one. A name is refused when it resolves to an address that is
  not public (private, loopback, link-local, shared or reserved). The proxy connects
  to the address it checked, so a name cannot be pointed inside the firm. The
  exceptions are attached data sources (inside `data.allowed_cidrs`), the
  internal registries and AI gateways below, and the
  [collaboration server](collaboration.md#2-run-the-collaboration-server), which may be on Iglu's own host. An igloo
  reaches that one only while someone is invited into it, and never in the mode `none`.
- `https://` goes through `CONNECT`; plain `http://` is forwarded without the
  igloo's address.
- A stopped, quarantined or unknown igloo gets nothing.
- Each igloo may hold **Egress connections per igloo**
  (`network.egress_max_connections_per_igloo`, 200 by default) connections at once;
  more are refused as `too_many_connections`. Its connections share **Egress bandwidth
  per igloo** (`network.egress_mbps_per_igloo`) megabits per second (50 by default), both directions
  together.
- Open connections are checked again every 30 seconds (the `egress-recheck` worker).
  One the igloo may no longer make, because its settings or its owner's entitlements
  changed or it stopped, was quarantined or was deleted, is closed and audited as
  `egress.deny` with the reason.

A refusal is logged and written to the audit log as `egress.deny`, once a minute
for the same igloo, host, port and reason, and at most 20 different ones an igloo a
minute, so a program that keeps retrying cannot fill the log. The connection log
counts every one (the igloo's forensic bundle has it). The event names the
igloo, its owner, the host, the port and the reason (`blocklisted`,
`public_registry_blocked`, `not_allowed`, `ip_literal`, `internal_address`,
`unresolved`, `bad_host`, `unknown_igloo`, `too_many_connections`). `/readyz` fails while the proxy is not
listening (the `egress` worker).

Allowed traffic is counted, not logged one connection at a time: each minute the
`egress-usage` worker stores, per igloo and host, the connections opened and the bytes
sent and received (table `egress_usage`). The counts feed metering and anomaly
detection. After `privacy.retention_edge_logs_days` (90) they are summed per hour,
without host names except those of AI services, and kept for
`privacy.retention_usage_months` (25). The minute is the one the counts were
collected in, so a connection's bytes can land up to a minute late.

## Egress sets

An egress set is a named list of destinations, such as "Python docs", that policies
give through **Egress sets** (`network.egress_sets`). Igloos in allowlist mode may
reach every domain in the sets they were created with.

- Manage them on **Admin → Egress sets** (or `/api/admin/egress-sets`) with
  `catalog.egress.manage`; anyone with `policies.read` can read them. The list shows
  each set's owner and review date, and flags reviews due within 30 days or overdue. Each change needs a recent sign-in and is
  audited.
- Each set has an id that policies name it by (such as `python-docs`, fixed once
  made), a name, a description, an owner and a review date.
- Entries are `example.com`, `*.example.com` or `example.com:8443`. A domain without
  a port means 443.
- A change reaches igloos with their next connection. A set that a policy or an
  igloo names cannot be deleted.
