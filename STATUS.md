# Status

The working log for the Iglu build. Read this first in every session. The specification
is `Iglu-build-prompt.md`; section numbers below refer to it.

**Current tier:** P0 (core)
**Next task:** row 4b below: client IP and rate limits (§31)

## Open pull requests

- [#7](https://github.com/mchrisgm/iglu-code/pull/7) `feat/p0-28-api-health`: `api/openapi.yaml`,
  generated strict server, error shape, route check, `/healthz` and `/readyz` (§3, §19.1, §28).
- [#8](https://github.com/mchrisgm/iglu-code/pull/8) `feat/p0-31-http-middleware`: request IDs,
  access log, panic recovery, security headers, body limit (§3, §31). Stacked on #7.
- `feat/p0-5.7-settings-registry`: the registry's definition type, categories, validation and
  generated `docs/settings-reference.md` (§5.7). Stacked on #8. Now
  [#9](https://github.com/mchrisgm/iglu-code/pull/9).
- `feat/p0-5.7-setting-values`: `internal/settings`, global values served from memory, validated
  writes, reload across instances (§5.7). Stacked on #9.

## Merged pull requests

- [#2](https://github.com/mchrisgm/iglu-code/pull/2) Go module, `iglu-server` skeleton,
  Makefile, CI, PR template, this file and `docs/DECISIONS.md` (§3).
- [#3](https://github.com/mchrisgm/iglu-code/pull/3) Licence (Apache-2.0), CONTRIBUTING,
  SECURITY, CODE_OF_CONDUCT, CHANGELOG.
- [#4](https://github.com/mchrisgm/iglu-code/pull/4) Licence decision (D-007) and README links.
- [#5](https://github.com/mchrisgm/iglu-code/pull/5) Removed a built binary committed by mistake.
- [#6](https://github.com/mchrisgm/iglu-code/pull/6) Postgres pool, embedded goose migrations run
  at startup, sqlc-generated `store` package (§3, §27).

## P0 order of work

One feature is one branch and one pull request. Dependencies first.

| # | Slice | Spec | State |
|---|---|---|---|
| 1 | Stack skeleton, Makefile, CI, PR template | §3 | merged (#2) |
| 2 | Postgres, migrations, `store` (sqlc, goose); job tables arrive per domain (D-008) | §3, §27 | merged (#6) |
| 3 | API foundations: OpenAPI, generated server, error shape, route check, health endpoints | §3, §19.1, §28 | in review |
| 4 | HTTP middleware: request ID, logging, recovery, security headers, size limits | §3, §31 | in review |
| 5 | Settings registry: definitions, validation, generated reference | §5.7, §3 | in review |
| 5b | Setting values: storage, validated writes, reload across instances | §5.7 | in review |
| 4b | Client IP behind trusted proxies, rate limits | §31 | next |
| 6 | Design system: tokens and core components (first UI PR) | §29 | |
| 7 | Admin Settings area | §5.7 | |
| 8 | Mock mode foundations and `make demo` | §30 | |
| 9 | Microsoft and GitHub login | §4 | |
| 10 | Admin accounts, roles, permissions, role inheritance | §4.1 | |
| 11 | Groups with nesting, policies, entitlements | §5 | |
| 12 | Audit log | §21 | |
| 13 | In-app notifications | §22 | |
| 14 | Proxmox client, provisioning, enrolment, agent, reconcile, actions | §12.1–12.6 | |
| 15 | Cloning existing repos | §10 | |
| 16 | New-igloo setup dialog with "Start from" | §6 | |
| 17 | Save state ("Finish work") | §12.8 | |
| 18 | Workspace proxy | §20 | |
| 19 | P0 close: `ponytail-audit`, ship checklist, fixes, tier summary | | |

Large rows (11, 14) will be split into several PRs when they are planned. Mock mode
for each feature lands in that feature's PR (§30).

## Tiers after P0

- **P1 (governed use)** and **P2 (scale and convenience)**: scope as listed in §0. Not
  started. Each gets its own table here when P0 closes.

## Known gaps

- Gates that have nothing to check yet (Vitest, `npm audit`, Playwright, `data-tour`
  check, `make demo`):
  [#1](https://github.com/mchrisgm/iglu-code/issues/1), decision D-004.

- Settings: environment seeds arrive with the roles settings; the settings API and the
  Admin Settings area need roles first (rows 7 and 10). See D-019.
- Pagination (`?cursor=&limit=`, §3) lands with the first list endpoint; CSRF and
  Origin checks land with sessions (§4). Both are noted in `api/openapi.yaml` or
  DECISIONS and need no issue until a route needs them.

## Blockers

- Private vulnerability reporting must be switched on in the repository settings by the
  owner; `SECURITY.md` depends on it.
