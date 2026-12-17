# Decisions

Choices made where the specification (`Iglu-build-prompt.md`) is silent or asks for a
rationale to be recorded. Newest last. Each entry names the spec section it serves.

## D-001: Go for every shipped component, React and TypeScript for the UI (§3)

The stack is fixed by the spec. The rationale it asks us to record:

- **Workload.** Iglu is mostly a network service: several reverse proxies (workspace,
  edge, tunnels), an egress CONNECT proxy, many long-lived WebSockets and steady
  background polling. Go's standard library (`net/http`, `httputil.ReverseProxy`,
  `crypto/tls`) and goroutines are built for this. For I/O-bound proxying, throughput
  is close to Rust and far above Python.
- **Security.** Go is memory-safe. The dependency tree stays small because the standard
  library covers most needs. `go test -race` catches data races, and `govulncheck`
  reports only vulnerabilities that are reachable.
- **Deployment.** Each component is one static binary with no runtime to install. The
  agent needs no Python inside templates, the user CLI runs on Windows, macOS and Linux
  without an installer, and the server ships as one binary with the UI embedded.
- **Maintainability.** A small language with fast builds, one formatting style
  (`gofmt`) and a large hiring pool, so a firm team can review and maintain it.

Alternatives considered:

- **Rust** has the strongest compile-time guarantees and the best raw speed. Async Rust
  is markedly slower to write and review, and the speed would not matter here because
  the bottlenecks are Proxmox, storage and the network.
- **Python with FastAPI** is the quickest to write, but the GIL and dynamic typing fit
  the proxies and long-running workers poorly, and the larger runtime is harder to
  harden.

## D-002: Decisions live in this file, not in the README (§0, §3)

The spec says to record decisions "in the README under Decisions". The project
instructions name `docs/DECISIONS.md`. We keep one list here and the README links to
it, so there is a single place to look and the README stays short.

## D-003: Tool versions are pinned in the Makefile and CI, outside `go.mod` (§3, §31)

- Go **1.27.5**, the latest stable on 2026-12-17 (checked at go.dev/dl). The spec asks
  for the latest stable, 1.24 or later. `go.mod` is the single source: local builds
  fetch that toolchain and CI reads it with `go-version-file`.
- `golangci-lint` **2.16.0** is installed as a release binary, which is what its
  maintainers recommend over `go install`. `make lint` refuses to run with any other
  version, so local and CI results match.
- `govulncheck` **v1.11.0** runs with `go run …@version`. That keeps a build-only tool
  and its dependencies out of `go.mod`, which the spec limits to its listed libraries.
  It is built with the module's own Go version, because a `govulncheck` built with an
  older Go cannot load packages that need a newer one (seen with 1.26 against 1.27).
- GitHub Actions are pinned by commit SHA with the release in a comment, so a moved tag
  cannot change what CI runs.

## D-004: Gates are added when there is something for them to check (§3, §33)

`make lint test audit` runs golangci-lint (with gosec), `go test -race` and
`govulncheck` today. Vitest, `npm audit`, Playwright, the OpenAPI route check, the
`data-tour` check, a Postgres service in CI and `make demo` each arrive in the PR that
adds the code they cover. A gate that passes on nothing would only look like coverage.
Tracked in [#1](https://github.com/mchrisgm/iglu-code/issues/1).

## D-005: The skeleton server binds `:8787` on all interfaces (§2)

The spec's listener table binds the main origin to the LAN, usually behind the firm's
TLS reverse proxy, and names no bind-address setting. Until the bootstrap configuration
lands, the port is a constant and the gosec G102 warning is suppressed at that one line
with the reason beside it.

## D-006: `main` was seeded with one empty commit

The repository was empty, and a pull request needs a base branch. `main` got a single
empty root commit, so every file still arrives through a reviewed PR.

## D-007: Apache-2.0 licence

The spec names no licence for Iglu itself. The owner chose Apache-2.0 on 2026-12-17. It
matches almost every Go dependency the spec lists, and its explicit patent grant suits
software that a regulated firm will run and modify.
