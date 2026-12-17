# Security policy

Iglu is a control plane for a regulated environment, so security reports get priority
over everything else.

## Reporting a vulnerability

Please report privately. Do not open a public issue or pull request for a suspected
vulnerability.

Use GitHub's private reporting: open the repository's **Security** tab and choose
**Report a vulnerability**
(<https://github.com/mchrisgm/iglu-code/security/advisories/new>).

Include what you can of:

- the affected component (server, agent, host helper, CLI, UI) and version or commit;
- what an attacker can do, and what access they need first;
- steps to reproduce, or a proof of concept.

## What to expect

- An acknowledgement within 3 working days.
- An assessment and a plan within 10 working days.
- Credit in the advisory and the changelog when the fix ships, unless you prefer to
  stay anonymous.

## Supported versions

Iglu has no release yet. Until the first one, only the `main` branch receives fixes.
After that, the latest release and the one before it are supported, which matches the
N and N-1 upgrade model in the specification.

## Scope

In scope: anything in this repository, including the example deployment files.
Out of scope: findings that need a compromised admin account or physical access to the
Proxmox host, and vulnerabilities in third-party systems Iglu connects to (report those
to their vendors).
