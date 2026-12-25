# AI assistants

Iglu decides which AI assistants each igloo may reach (spec §12.11). The control is
**hard**: it is enforced at the egress proxy, outside the igloo. For a person's own assistant that
works in Iglu from outside, see [Iglu for AI assistants](mcp.md).

## The provider catalogue

Admin → AI providers (`/api/admin/ai-providers`) lists the AI assistants the firm
allows, such as GitHub Copilot or the firm's own AI gateway. Changes need
`catalog.ai.manage` and go through change approval. Each provider has:

| Field | Meaning |
|---|---|
| id | What policies name it by, such as `firm-gateway`. |
| Domains | The hosts it is reached at (`api.example.com`, `*.example.com`, optionally `:port`; 443 otherwise). |
| Extensions | Editor extensions it needs (`publisher.name`, such as `github.copilot`). |
| Through the gateway | It goes through the firm's AI gateway. |
| Data terms | A link to its data terms, shown to people when they choose it. |
| Enabled | Off, no igloo reaches it and nobody can choose it. |

There is no delete: turn a provider off instead, so its history stays.

## Who gets which provider

A policy lists the providers its members may use (`ai.ai_providers`); policies merge as a
union. In an igloo's settings the owner picks any of those.

## Choosing providers for an igloo

The new-igloo dialog and the igloo's settings show an **AI providers** step with each
provider the owner's policies allow (in gateway-only mode, only gateway providers): what
it is, the domains it opens, whether it goes through the firm's gateway, and a link to its
data terms. An igloo starts with none; the owner ticks the ones they want.

Before a person first chooses a provider they tick the firm's AI usage policy
(`ai.usage_ack_text`) for it. The tick is kept per person and provider, with the wording
they ticked, and audited once as `ai_policy.acknowledge`. Iglu refuses to create or save an
igloo that chooses a provider its owner has not ticked the policy for.

## What the egress proxy does

An igloo reaches a provider only when its owner chose it, it is enabled, a policy still
allows it and, in gateway-only mode, it goes through the gateway. Its domains are then
open in every network mode. Every other catalogue provider's domains are refused in every
mode, even in open mode or when an egress set lists them; the denial is logged and audited
as `egress.deny` with reason `ai_provider_not_chosen`. A firm-wide blocklist entry still
wins. When a policy stops allowing a provider, or an admin turns it off, open connections
to it end within 30 seconds.

## Provider extensions

A chosen provider's extensions join the igloo's extension allowlist; those of every other
catalogue provider cannot be installed, even where a policy allows the whole marketplace.
This half is advisory, unlike the domains: see [Which extensions may be
installed](editor-integrations.md#which-extensions-may-be-installed).

## The firm's AI gateway

Admin → Settings → AI assistants:

- `ai.gateway_url`: the gateway's address. The first start can seed it from
  `AI_GATEWAY_URL`.
- `ai.gateway_only` (four-eyes): with the address set, every provider that does not go
  through the gateway is blocked, whatever policies allow, and only gateway providers can
  be chosen.
- `ai.usage_ack_text`: what people tick, once per provider, before they first choose it.

## Usage

Admin → AI providers → Usage (`GET /api/admin/ai-providers/usage?days=30`, needs
`igloos.read_all`) shows, per provider, igloo and UTC day, how many requests went to the
provider's domains and how many bytes each way, for the people your role reaches. Iglu
works this out from the egress proxy's per-minute counts, which are kept 395 days; it
never sees or stores prompts. "Requests" are the connections the proxy let through: the
traffic inside them is encrypted, so one connection can carry many prompts. The same
counts feed metering (§14) and anomaly detection (§17).
