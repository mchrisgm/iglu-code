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
| `network.igloo_dns` | `IGLU_DNS` | `10.77.0.1` | The resolver igloos use. |

## Addresses

- Each igloo gets the lowest free address in the subnet, never the network or broadcast
  address, the gateway, Iglu's address or the resolver.
- A released address rests for 10 minutes before another igloo can have it.
- When the subnet is full, creating an igloo fails with "No free addresses, contact IT".
- Each igloo also gets a fixed, locally administered MAC address made from its id, so
  the firewall's MAC filter always matches it.

## The firewall every igloo has

Iglu turns on the container's Proxmox firewall with the IP and MAC filters, drops
everything in and out by default, and allows only:

| Direction | What | Comment on the rule |
|---|---|---|
| In | From Iglu's address to TCP 8080–8089 (the agent and workspace apps) | `iglu:<igloo-id>:apps` |
| Out | To Iglu's address, TCP 3128 (egress proxy) | `iglu:<igloo-id>:proxy` |
| Out | To Iglu's address, TCP 8788 (internal listener) | `iglu:<igloo-id>:internal` |
| Out | To the resolver, UDP and TCP 53 | `iglu:<igloo-id>:dns-udp`, `iglu:<igloo-id>:dns-tcp` |

Rules for attached data sources, hosted sites and local IDE access are added by those
features. Any other rule on an igloo's container, including one added by hand on
Proxmox, is removed the next time Iglu applies the firewall.
