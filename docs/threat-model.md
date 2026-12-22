# Threat model

What Iglu protects, from whom, how, and what is left over. It covers what is built now (the
core and governed-use tiers); [the last section](#added-with-the-next-tier) lists what the
next tier will add. To report a weakness, see [SECURITY.md](../SECURITY.md).

## What Iglu protects

| Asset | Where it lives | Why it matters |
|---|---|---|
| Source code and work files | Igloo disks and backups; git hosts | The firm's intellectual property |
| Firm data reached from igloos | Databases, APIs and network drives; copies people make in igloos | Client, trading and personal data |
| Credentials | Key Vault, Iglu's memory, igloo tmpfs; sealed tokens in Postgres | Each opens another system |
| The policy itself: groups, policies, roles, grants | Postgres | Whoever changes it decides what everyone may reach |
| The audit log | Postgres, and archives on disk | It is the evidence when something went wrong |
| Personal data about users | Postgres | Privacy law, and people's trust |
| The Proxmox cluster | The nodes, reached with Iglu's API token and `iglu-hostd` | It runs everything |

## Trust boundaries

```mermaid
flowchart LR
    subgraph A["People's browsers: not trusted"]
        browser["Browser"]
    end
    subgraph B["Iglu host: trusted"]
        proxy["Reverse proxy"]
        iglu["iglu-server and Postgres"]
    end
    subgraph C["Igloos: not trusted"]
        igloo["Igloo"]
    end
    subgraph D["Cluster management: trusted"]
        pve["Proxmox API and iglu-hostd"]
    end
    subgraph E["Systems Iglu uses: trusted for their own data"]
        idp["Entra ID, GitHub, Azure DevOps, Key Vault, databases"]
    end
    internet["The internet: hostile"]
    browser -->|"1"| proxy --> iglu
    igloo -->|"2"| iglu
    iglu -->|"3"| pve
    iglu -->|"4"| idp
    igloo -.->|"5, only through Iglu's proxy or gateway"| internet
```

1. **Browser to Iglu.** Everything a browser sends is checked again on the server. Workspaces
   and hosted sites have hosts of their own, so nothing in them can act as Iglu's own page.
2. **Igloo to Iglu.** The person in an igloo may be root there, and may run any code, so
   everything from an igloo, its agent included, is treated as coming from that person. Igloos
   reach a separate listener that does very little.
3. **Iglu to the cluster.** Iglu holds a token limited to its own pool, and a client
   certificate for `iglu-hostd`, which does a fixed list of things.
4. **Iglu to the firm's systems.** Iglu trusts Entra and GitHub about who someone is and which
   groups they are in, and Key Vault for secrets.
5. **Igloo to everything else.** Closed, apart from what policy opens.

## Who might attack

| Attacker | What they have | What they want |
|---|---|---|
| **A curious or careless user** | A normal account and an igloo | More than their policy gives: other people's work, a data source, open internet |
| **A malicious insider** | The same, with root in their igloo and time | To take data out, or to hide what they did |
| **Code in an igloo** | Whatever a dependency, a notebook, an extension or an AI assistant can do as the user | Credentials, a way out, a way to the next igloo |
| **An outsider with a stolen session or laptop** | A user's or an admin's browser | Lasting access, before anyone notices |
| **A rogue or tricked admin** | Admin permissions | To give access to themselves or a friend |
| **Someone on the firm's network** | A route to Iglu, a node or a hosted site, and no account | A listener that answers without a sign-in |
| **A compromised upstream** | A package, a runtime, a template image, an extension | To run code in every igloo |

Out of scope: someone who already controls the Proxmox nodes, the Iglu host or the Entra
tenant. Each of those can do everything Iglu can.

## Threats and what stops them

### Getting in as someone else

- **Sign-in** is OpenID Connect with PKCE against one Entra tenant, or GitHub limited to one
  organisation. Accounts are never matched by e-mail or name: invitations are claimed by Entra
  object ID, by a strict tenant and verified-domain rule, or by a GitHub login an admin typed.
- **Sessions** are `HttpOnly`, `Secure` cookies for the main host only, and end after an idle
  time and a lifetime. Iglu keeps asking the provider whether the account still exists, and
  ends the sessions of people who were disabled.
- **Sensitive actions** need a sign-in from the last ten minutes, so a session left open on a
  desk cannot change policy or give out roles.
- **Guessing and flooding:** a limit per address on every request, and a tighter one on
  sign-in. `X-Forwarded-For` counts only when it comes from a proxy listed in
  `system.trusted_proxy_cidrs`.
- **The break-glass account** is off until someone with a shell on the host turns it on for a
  set time. Using it is loud: a red bar, a notice to every admin, and audit events.

### Getting more than policy allows

- Every request goes through one function, `authorize()`, which also checks information
  barriers. It refuses when it cannot work out the answer.
- **Admins cannot raise themselves.** Nobody can give a role with a permission they lack, give
  themselves a role, or approve a change they made or gain from. The last admins cannot be
  removed.
- **Two people** are needed for changes that open something ([change
  approval](admin/change-approval.md)), and an emergency change is reviewed afterwards.
- **Access wears off:** time-limited memberships, roles, grants and overrides end on their
  date, and [access reviews](admin/change-approval.md#access-reviews) ask whether the rest is
  still needed.
- **Information barriers** keep two sides apart in search, sharing, approvals, projects and
  hosted sites ([barriers](admin/barriers.md)).

### From one igloo to another, to Iglu or to the cluster

- Igloos are unprivileged containers in their own network. The Proxmox firewall drops traffic
  between them, and allows only Iglu's listener, the DNS resolver and the igloo gateway.
- The internal listener asks for the igloo's own token on a call from the igloo's own address,
  limits how often each igloo may call, and never returns anything about another igloo.
- The agent takes calls only from Iglu, with a token and a fresh timestamp, and never runs a
  command it is given. Iglu checks the certificate the agent named when it enrolled.
- `iglu-hostd` accepts only mutual TLS from Iglu's own certificate, only its fixed actions, and
  only paths under `/srv/iglu/drives/`.
- Iglu's Proxmox role holds the rights that one pool of igloos needs and no more
  ([Proxmox](admin/proxmox.md#create-the-api-token)).

### Taking data out

- **Network:** the egress proxy lets an igloo reach only the hosts its policy names, and refuses
  names that resolve to internal addresses. The gateway opens a path only to the databases an
  igloo has attached. Every decision is recorded.
- **Files:** downloads can be off, or need approval, with an automatic check for secrets and
  personal data before anyone is asked ([downloads](admin/downloads.md)).
- **Data sources:** access is per person, for a time, on conditions such as the hours or that
  the igloo has no open internet; people ask for it with a reason, and owners see who has it.
- **Hosted sites** answer only on the firm's network and only to their audience; everyone else
  gets the same "not found" as for a site that does not exist.
- **Git:** pushes go only where policy allows, and hooks look for secrets first.

### Stealing credentials

- Secret values stay in Key Vault. Iglu passes them on and never writes them to its database or
  its logs; live logs mask the values an igloo was given.
- Tokens from Microsoft and GitHub, and the keys Iglu made itself, are sealed with AES-256-GCM.
  The key is not in the database, so a copy of the database is not enough.
- In an igloo, credentials live in memory (`/run`), are short-lived where the system allows it,
  and go when access ends. Git gets a token for one repository at a time, through a helper.

### Code the firm did not write

- Runtimes are accepted only with the checksum, and the signature where upstream publishes one,
  that Iglu expects, are scanned, and then come only from Iglu's own store.
- Templates are versioned and scanned. A blocked version makes no new igloos, and an igloo
  still on it is saved and stopped after a time to move off it.
- Packages can come only from the firm's own mirrors: Iglu writes the package managers'
  settings, and refuses the public registries at the network unless a policy opens them.
- Everything Iglu unpacks is checked entry by entry: no absolute paths, no `..`, no links that
  leave the folder, and limits on the number of files, their size and how far they expand.
- Text people write (tutorials, site descriptions) is turned into HTML on the server through an
  allowlist, and pictures are encoded again.
- Iglu's own dependencies are pinned and checked by `make audit` on every pull request.

### Hiding what happened

- The audit log can only be added to: a trigger refuses changes, and each event carries the
  hash of the one before it. Iglu checks the chain every night, and `iglu-admin verify-audit`
  checks it from the host.
- Exporting the log, reading someone's workspace log and exporting an igloo for an
  investigation each need a reason and are recorded themselves.
- When someone is erased, the key to their name in the log is destroyed. The log still verifies.

### Stopping the service

- Limits per person, per team and for the cluster keep one user from taking everything, with a
  queue when it is full ([capacity](admin/capacity.md)).
- An igloo's connections and bandwidth through the proxy are capped.
- [Freeze and emergency stop](admin/operations.md) act in one step, and can be used from the
  host when the web app cannot.

## What is left over

These risks are known and accepted, or need the firm to do something:

| Risk | What helps |
|---|---|
| **An allowed host can carry data out.** The proxy sees host names, not contents | Keep egress sets short; use mirrors; watch the traffic counts |
| **DNS queries can carry data out** a little at a time | A resolver that answers only what igloos need |
| **What people can see, they can copy**, by clipboard, typing or a phone | Limit who can open the data at all |
| **Controls inside the igloo can be worked around** by the person in it: extensions, git hooks, the terminal switch | They are marked *advisory* in the [README](../README.md#hard-and-advisory-controls); use push protection at the git host as the hard control |
| **Containers share the node's kernel.** A kernel flaw could let an igloo reach its node | Patch nodes often ([README](../README.md#patching-proxmox-nodes)); do not allow Docker or administrator rights where they are not needed |
| **Admins of the systems around Iglu** (Proxmox, the host, Entra, Key Vault) can bypass it | Keep them few, separate and audited there |
| **The audit chain shows tampering but cannot undo it.** Someone who controls the database could cut off its end and rebuild | Archive it to storage that cannot be rewritten ([audit](admin/audit.md)) |
| **An event can be lost** if Iglu stops between a change and its record | [Issue 113](https://github.com/mchrisgm/iglu-code/issues/113) |
| **Backups hold everything.** Whoever has the database, `IGLU_ENC_KEYS` and the backup key has it all | Keep the three apart ([platform backups](admin/platform-backups.md)) |
| **Iglu is one server.** While it is down nobody can sign in, and igloos lose the proxy | Monitor it, and test restoring it |

## Added with the next tier

Each of these changes this model when it is built: virtual machine and Windows igloos
(another kernel boundary, desktop passwords, clipboard limits), GPU pass-through, live
collaboration (guests in an igloo), read-only sharing and support access, command auditing,
encryption-at-rest checks, anomaly alerts, repository-declared setup and pull request
environments (code from outside the firm), `iglu mcp` on laptops, local editor access and
tunnels, igloo export, running Iglu on more than one server, and signed updates for agents.
