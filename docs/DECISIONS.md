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

## D-008: Each domain owns its job table; there is no generic queue (§3, §27)

The spec asks for "DB-backed job tables claimed with `SELECT … FOR UPDATE SKIP LOCKED`"
and its data model names them per domain (`provision_queue`, `job_runs`, and so on).
It lists no shared queue table, and `jobs` already means users' scheduled jobs (§23).
So the store PR adds no queue. Each job table, and its claim query, arrives with the
feature that owns it, starting with `provision_queue` (§12.2).

## D-009: The initial migration creates only `settings` (§27)

The spec wants an initial migration from the start, not the whole data model at once.
Tables are created by the feature that first uses them, which keeps every migration
reviewable beside its code. `settings` comes first because startup itself reads
`system.auto_migrate` from it. Its `updated_by` and `change_request_id` columns become
foreign keys in the migrations that create `users` and `change_requests`.

## D-010: How `system.auto_migrate` behaves at startup (§3, §27)

The spec gives the setting and its default (on) and nothing more. Chosen behaviour:

- A database with no `settings` table is new, so migrations are applied.
- On: pending migrations are applied under a Postgres advisory lock (§15.4), so two
  instances starting together are safe.
- Off and up to date: start normally.
- Off and behind: refuse to start with a message naming the setting. Running new code
  on an old schema would fail in less obvious ways later.
- A value that is not a JSON boolean: refuse to start (fail closed).

## D-011: Postgres 18, sqlc 1.31.1, pgx 5.13.0, goose 3.30.2 (§3)

Versions checked on 2026-12-17 against the upstream release lists.

- **Postgres 18** for development, tests and the compose file. 19.0 was released a
  month ago; 18 is the newest major with a run of minor releases behind it, and it is
  supported until late 2030. Revisit when 19 has matured.
- **sqlc** is a build-time tool, pinned in the `go:generate` line and run with
  `go run …@version` like `govulncheck` (D-003). Generated code is committed, so
  building Iglu needs no generator, and `make lint` fails if it is out of date.
- goose's API was read from its package documentation: `NewProvider` with an
  `fs.FS`, and `lock.NewPostgresSessionLocker` for the advisory lock.

## D-012: Tests use real Postgres and fail without it (§3)

The spec wants one SQL dialect everywhere, tests included. `make test` starts the
compose Postgres and each test creates and drops its own database, so tests are
isolated and can run in parallel. A test that needs a database fails when none is
configured. Skipping would let a missing database pass as green. `testcontainers-go`
is not used: compose already covers local and CI, and it would add a large dependency
tree for the same result.

## D-013: Bootstrap configuration starts with `IGLU_DATABASE_URL` (§5.7)

Startup validates the bootstrap environment and reports every problem at once. Only
the database URL exists so far; each later bootstrap value (§5.7, "What stays outside
the dashboard") joins `loadConfig` with the feature that reads it. The listener
address is one of them, which will replace the constant from D-005.

## D-014: The API lives in `internal/api`, with oapi-codegen's runtime (§3, §28)

The spec's package list is per domain and has no home for the HTTP API itself: the
generated server interface, the error shape and (next) the middleware. They go in
`internal/api`, beside `api/openapi.yaml`. Domain packages stay free of HTTP.

- `oapi-codegen` **v2.9.0** is pinned in the `go:generate` line and run with `go run`,
  like sqlc (D-011). Its strict `net/http` server needs one runtime module,
  `github.com/oapi-codegen/runtime` v1.10.0. That is the only dependency this adds
  beyond the spec's list, and it follows from the spec naming the generator.
- The route check (§3) compares the patterns registered on the mux with the paths in
  `api/openapi.yaml`, read with `go.yaml.in/yaml/v3` (on the spec's list). Routes that
  are registered by hand later go through the same recorder, so they are checked too.
- `skip-prune` keeps the shared `Error` schema in the generated code although no
  route references it by name.

## D-015: Unmatched requests get the error shape, including 405 (§3)

The spec wants every API error in one JSON shape. A catch-all route answers unmatched
requests with `not_found`. A catch-all hides `ServeMux`'s own 405, so the fallback
probes the registered routes for the same path under other methods and answers
`method_not_allowed` with an `Allow` header when one matches.

## D-016: `/readyz` names failing checks but never their causes (§19.1)

`/healthz` and `/readyz` are unauthenticated, so `/readyz` returns only each check's
name and `ok` or `failing`. Causes, which can contain internal addresses, go to the
log. Checks run concurrently with a 5 second timeout each, and a check that panics
counts as failing. Today's checks are `database` and `migrations`. The others the
spec lists (Proxmox, Entra JWKS, egress proxy, worker heartbeats) register themselves
when their features land. `/healthz` never looks at dependencies, so a database outage
does not make an orchestrator restart a healthy process.

## D-017: Middleware choices (§3, §31, §33)

Every request passes, in order, through: request ID, access log, panic recovery,
security headers, body limit. The spec lists the middleware; these details are ours.

- **Request IDs are always generated** (16 random bytes, hex). An incoming
  `X-Request-ID` is ignored, because the ID is written to every log line and a client
  must not be able to choose that text. If the firm's proxy needs to correlate, it can
  read the ID from the response header.
- **The access log records the path, never the query string.** OAuth callbacks and
  workspace tickets carry secrets there (§31: secrets are never logged).
- **Headers.** The CSP is `default-src 'self'` with explicit same-origin `script-src`
  and `style-src`, no inline or eval, `frame-ancestors 'none'`, `object-src 'none'`.
  HSTS is sent on every response (browsers ignore it over plain HTTP, and production
  refuses to start without https). `X-Frame-Options: DENY` and `nosniff` are added to
  the spec's list for older browsers. If a later screen needs an exception, such as an
  inline style, the screen changes, not the policy.
- **Body limit.** 1 MB on every request by default; routes that stream more set their
  own limit when they land. The 413 response in the error shape arrives with the first
  route that reads a body, where it can be tested end to end.
- **Recovery** answers a generic `internal` error and logs the panic with its stack.

Still to come from the spec's middleware list: client IP behind trusted proxies and
rate limits (the next PR), and auth, CSRF and Origin checks (with sessions, §4).

## D-018: What the first registry PR holds (§5.7, §3)

`internal/registry` defines the shape of a setting and validates values. It is built
up in slices, so that each part lands beside the code that uses it:

- **Now:** the `Definition` type with every field §5.7 lists, the 27 categories in
  dashboard order, the four-eyes default by category, value validation, and the
  generated `docs/settings-reference.md`. One setting is registered,
  `system.auto_migrate`, because one setting is read so far.
- **Validators** exist for bool, int, number, duration, enum, string, regex, cidr,
  domain and list. Cron, naming-template, secret-reference and object values get
  theirs with the first setting of that type, where the rules are specified (cron
  with jobs, naming templates with projects). Until then `Validate` rejects those
  types, so a value can never be stored unchecked.
- **Durations** are JSON strings in Go's format (`"30m"`), with min and max in seconds.
- **Domains** are lower-case DNS names with at least two labels and an optional single
  leading `*.`. IP addresses are not domains.
- **Later, each with its consumer:** stored values, environment seeds and the settings
  API (`internal/settings`, next); merge rules and the resolution layers (policy
  engine, §5.3); TypeScript types for the admin forms (with `web/`); the hard-versus-
  soft table in the README (§5.6), once policy fields exist to fill it.
- Settings are added by the feature that reads them, never in bulk ahead of use. A
  definition nobody reads would show up in the dashboard and do nothing.

## D-019: Global setting values are served from memory and reloaded (§5.7, §2)

`internal/settings` reads every stored value at startup and answers reads from memory,
because settings such as the trusted proxy list are read on every request.

- **Several instances.** The architecture allows two or more Iglu servers. Each reloads
  the table on a short interval (5 seconds in the server), so a change made through
  one instance reaches the others within that time. The instance that writes sees its
  change at once. Postgres `LISTEN/NOTIFY` would be faster but adds a long-lived
  connection and reconnect handling for a table that changes a few times a day.
- **A stored value that is no longer valid** (for example after an upgrade tightened a
  rule), or whose key has left the registry, is logged and skipped. The built-in
  default applies. Defaults are the secure choice by design (§1), and a bad row must
  not stop the server.
- **`Set` is the write primitive.** It validates and stores. Authorisation, change
  requests and history wrap it when roles (§4.1) and governance (§13) land; nothing
  exposes it over HTTP yet, so `updated_by` and `change_request_id` stay empty.
- **Environment seeds** (§5.7: an upper-case name seeds a value on first start) are
  described in D-028.

## D-020: Client IP and the global rate limit (§31)

- **Client IP** follows §31 exactly: `X-Forwarded-For` counts only when the direct
  peer is in `system.trusted_proxy_cidrs`, and then the right-most address that is not
  itself trusted is the client. Where the spec is silent: an entry that is not a bare
  IP address (garbage, or `ip:port`) makes Iglu fall back to the peer instead of
  guessing; IPv4-mapped IPv6 addresses are unmapped before matching; several header
  lines are read as one list.
- **`system.trusted_proxy_cidrs`** keeps the key the spec gives it, so it sits in the
  System category. It is marked four-eyes explicitly, because a wrong value lets
  clients forge their address. If the setting cannot be read, no proxy is trusted.
- **The limiter is a token bucket per client**: a burst of up to 300, refilled at 5 per
  second, which is the spec's 300 per minute. A refused request gets 429 in the error
  shape with `Retry-After`. Idle clients are forgotten after a minute, so memory
  follows active clients.
- **IPv6 clients are counted per /64**, the block one customer normally holds.
  Otherwise one machine could rotate addresses past the limit.
- **The limiter is in memory, per server instance.** With N instances behind a load
  balancer a client can reach N times the limit. That is acceptable for this limit,
  whose job is to stop one client from flooding the service, and it avoids a database
  write per request. The login limit (20 per minute per IP, §31) protects accounts, so
  when it lands with sign-in it will be decided again with that in mind. *Amended by D-902:
  with several servers, each takes its share of the 300.*
- The limits are constants, as §31 states them, not settings. Health endpoints count
  like any other request. The login, internal-API and egress limits arrive with those
  features.

## D-021: The design system (§29)

- **Light theme only for now.** Iglu is used at a desk through the working day, so the
  page is snow white with navy text, and navy carries the top bar and the primary
  button. Components read semantic tokens (`--color-*`), which point at primitives, so
  a dark theme later is a second block of token values and no component change.
- **Colours are hex, generated as OKLCH ramps** with one hue each (slate 252, ice 228,
  ember 62, red 25) and only the steps a role uses. The spec's navy `#0b1e33` and ice
  blue `#9fd8f2` are kept exactly. Ember is the one warm colour and means "running";
  red is kept for danger, PROD and alerts. `web/src/styles/tokens.test.ts` measures
  every foreground on every background it is drawn on (4.5:1 for text, 3:1 for control
  borders, icons and the focus ring) and fails the build when a pair drops below.
- **Typeface: IBM Plex Sans (variable), self-hosted** through the
  `@fontsource-variable/ibm-plex-sans` package (OFL-1.1). Iglu runs on a LAN, so no
  font may load from the internet. Code and identifiers use the system monospace.
- **Motion has one personality, "settle"**: 120 ms and 200 ms with one ease-out curve
  and no bounce. The dialog entrance is the only authored movement.
  `prefers-reduced-motion` turns the durations off at the token.
- **Elevation**: surfaces have a border and no shadow; only overlays cast a shadow.
- **The dialog is the native `<dialog>`**, which gives the focus trap, Escape, the
  inert page behind and focus return without code of ours.
- **Frontend tooling beyond the spec's list**, all development-only: Playwright with
  `@axe-core/playwright` for browser and WCAG checks. `@playwright/test` is pinned to
  1.63.0 and `playwright-core` is overridden to match, so one browser build serves
  both. No ESLint: `tsc` in strict mode is the lint step until a rule is needed.
- **The reference page is the whole app for now.** It moves behind its own route when
  the first real screen lands. React Router, the generated API types
  (`openapi-typescript`) arrive with the first screen that needs them; the build is
  embedded in the server binary in D-022. The `data-tour` check arrives with the
  first tutorial, since it compares tutorial targets with the ids in the build;
  components already pass `data-tour` through.

## D-022: The web app is embedded in the server binary (§3)

- `web/` builds into `internal/webui/dist`, which `internal/webui` embeds. The build
  output is not committed, so anything that compiles Go needs `make web-build` first;
  `make build`, `lint` and `test` do that themselves. The Go package sits outside
  `web/` so the Go tools never walk `node_modules`.
- **Routing**: API routes win. `/api` and everything under it never falls through to
  the app, so API clients always get the JSON error shape. A path that names an
  embedded file gets the file. The root gets `index.html`. Any other read gets
  `index.html` only when the browser asks for `text/html` (a navigation), which makes
  deep links and reloads work, even for addresses with a dot in them such as a user's
  e-mail. A missing script or image gets a 404 instead of a page of HTML.
- **Caching**: files under `assets/` carry a content hash in their name and are served
  as immutable for a year; everything else, `index.html` included, is `no-cache`, so a
  new server version is picked up on the next load.
- The app runs under the existing Content-Security-Policy unchanged
  (`script-src 'self'; style-src 'self'`). This was checked in a browser against the
  built binary: no blocked resource, and the bundled font loads.

## D-023: Mock mode starts as a switch; each feature brings its own fakes (§30)

- `IGLU_MOCK=1` is bootstrap configuration. `0` or unset means off, and any other value
  refuses to start, so a typo can neither mock real systems nor reach real ones by
  accident. Mock mode logs a warning at startup.
- `make demo` starts the compose Postgres, builds, and runs the server in mock mode. It
  shares the development database, which the server migrates itself.
- There is no `internal/mock` package yet, because nothing external is called yet. Each
  feature adds its fake and its seed data in its own pull request (project rule), the
  first being the mock identity provider with sign-in. `make demo-fresh` arrives with
  the setup wizard it demonstrates.

## D-024: Users, identities and sessions (§4)

- **Sign-in is built in slices** (STATUS.md rows 9a to 9f). This first one is the
  storage and the rules with no HTTP: `internal/identity` starts from a profile a
  provider has already verified.
- **The session cookie value is 256 random bits; the database stores only its
  SHA-256.** A leaked backup or a SQL injection elsewhere then cannot be turned into
  live sessions. Plain SHA-256 is enough because the input is random, not a password.
- **Absolute lifetime is fixed at sign-in** (`expires_at`); the **idle timeout is
  read at each check**, so shortening it applies to existing sessions at once. If a
  session setting cannot be read, the built-in default applies, never a longer value.
- `last_seen_at` is written at most once a minute per session, so the idle timeout is
  accurate to a minute and an active page does not write on every request.
- A session ends when its user is suspended; `Session` checks the user's status on
  every request, so no separate "end their sessions" step can be forgotten.
- Ended sessions are deleted when next presented, and a sweep every 15 minutes removes
  the ones never presented again.
- First sign-in creates the user. Accounts are never matched by e-mail, name or login:
  a test signs in with the same e-mail from both providers and requires two users.
- The built-in group `Everyone`, pending groups and external-group mapping join
  first sign-in when groups exist (row 11).

## D-025: Sign-in routes, cookies and the Origin check (§4, §30, §31)

- **Two routes beyond the list in §28.** `GET /auth/providers` tells the sign-in page
  which buttons to show, and `GET /api/mock/people` feeds the mock picker and answers
  404 outside mock mode. Both are read-only and unauthenticated; neither reveals
  anything a visitor to the sign-in page could not already see.
- **Cookies are `__Host-iglu` (session) and `__Host-iglu-login` (state).** Both are
  HttpOnly, Secure, SameSite=Lax, Path=/ and have no Domain. The `__Host-` prefix
  makes browsers enforce the last three, so a sibling host cannot plant a session.
  The session cookie has no Max-Age: it goes when the browser closes, and the server
  ends the session at its lifetime or idle timeout regardless.
- **State is 256 random bits, single-use, compared in constant time**, and lives ten
  minutes. The callback clears it before doing anything else.
- **The callback always redirects**, to `/` or to `/sign-in?error=<code>` with one of
  two fixed codes (`sign_in_failed`, `access_denied`). The reason goes to the log, not
  the URL, so the page never displays text an attacker chose, and a visitor cannot
  tell a suspended account from a failed exchange beyond "access denied".
- **The Origin check is one strict middleware (`guard`) on every route in
  `api/openapi.yaml`**, so a new route cannot forget it. A request that is not GET or
  HEAD must carry an `Origin` whose host equals the `Host` it was sent to; a missing
  Origin is refused, because browsers always send one on such requests. A body must be
  `application/json`, which a cross-site HTML form cannot send. SameSite=Lax is the
  second layer, not the only one.
- **Every API answer carries `Cache-Control: no-store`.**
- **The login limit (20 a minute per client) is counted in memory**, like the global
  limit in D-020. `shortcut:` with several server instances each counts on its own;
  move both to Postgres or a shared store when Iglu first runs more than one.
  *Amended by D-902: all servers count it together.*
- **The mock identity provider implements the same `identity.Authenticator` interface
  the real ones will.** Its "authorisation code" is a person's short name, and its
  people are the cast of spec §30. Its sign-in page (`/mock/sign-in`) arrives with the
  web sign-in screen (row 9c); until then the flow is driven by tests and curl.
- An unknown provider in the path answers 404, the same as a provider that is not
  enabled.

## D-026: Sign-in page, shell and the web API types (§3, §4, §29, §30)

- **Web API types come from `openapi-typescript`, in its own small package
  (`web/apitypes`).** The generator needs TypeScript 5 and the app uses TypeScript 7,
  and npm cannot hold both in one tree. `make generate` writes
  `web/src/api/schema.d.ts`, which is committed and checked by `make lint` like the Go
  generated code; `make audit` covers the extra lockfile.
- **The server decides who is signed in.** The shell asks `GET /api/me` on load and
  sends the browser to `/sign-in` on a 401. Nothing about the session is kept in the
  page or in browser storage.
- **Sign-in errors are a fixed list.** The page maps the `error` code in its address to
  one of two sentences; an unknown code gets the generic one. Nothing from the address
  is rendered.
- **The provider buttons are links** to `/auth/login/{provider}`, so sign-in works
  with scripting failures after first paint and needs no request from the page.
- **The mock person picker is a page of the web app** at `/mock/sign-in`, where the
  mock provider redirects. Each person is a link to the callback with the state the
  server issued. Outside mock mode the people list answers 404 and the page shows
  "not found".
- **The design system reference moved to `/design-system`.** It needs no sign-in and
  shows nothing private.
- **Browser tests now run against the built server in mock mode** instead of a static
  preview, so they cover the embedded files, the CSP and the sign-in routes together.
  They use `localhost`, where browsers accept `Secure` cookies over plain HTTP.
  `shortcut:` the tests share the per-client login limit (20 a minute), so two full
  runs inside one minute can hit it; make the limit a setting when settings can be
  seeded for tests.
- The dashboard is an empty state until igloos exist (row 12).

## D-027: The encryption keyring (§3)

- **`IGLU_ENC_KEYS` is comma-separated `id:key` entries, newest first.** The spec
  gives the order but not the syntax. An ID is 1 to 32 letters, digits, `-` or `_`; a
  key is exactly 32 bytes in standard base64. Explicit IDs let an operator name keys
  by year or ticket and remove an old one without renumbering the rest.
- **A stored value is: 1 byte ID length, the key ID, a 12-byte random nonce, then the
  AES-256-GCM output.** The newest key seals; any configured key opens. `Stale` tells
  the future `iglu-admin rotate-keys` which rows to seal again.
- **Every value is bound to a context string** (for example
  `identities.refresh_token`) as GCM additional data, together with the key ID
  header. A ciphertext copied into another column, or relabelled with another key
  ID, does not open.
- **Random nonces** are safe for about 2^32 values per key, far beyond what Iglu
  stores between rotations.
- **The server refuses to start without valid keys**, and reports a bad entry by
  position and ID, never by its key. An all-zero key is refused as a likely
  placeholder.
- **Mock mode without `IGLU_ENC_KEYS` makes a random key that lasts until the process
  stops**, so `make demo` needs no setup. Mock mode holds no real secrets, and a
  value sealed before a restart is simply unreadable after it.
- `iglu-admin rotate-keys` lands with the first table that stores sealed values
  (Microsoft sign-in, next).

## D-028: First-start values from the environment (§5.7)

- **A setting's definition names its environment variable** (`EnvSeed`), using the
  upper-case name the spec gives it. At startup, before values are loaded, each such
  variable that is set is parsed, validated and stored **only if nothing is stored for
  that setting yet** (one `INSERT … ON CONFLICT DO NOTHING`, so two instances starting
  together cannot disagree). After that the database wins, as the spec says.
- **Text format.** Lists are comma-separated, `true`/`false` for switches, numbers as
  written, everything else as plain text with no JSON quoting.
- **A seed that does not validate stops startup** with the variable named. Skipping it
  would leave the operator believing a value is in force when the default is.
- The "Differs from environment seed" badge belongs to the Admin Settings area (row 7).
- **`identity.login_providers`** (seed `LOGIN_PROVIDERS`) is the first seeded setting.
  It lists the providers people may use; a provider is offered only if it is listed
  **and** configured, so the default of both is safe. The API reads it on each
  request: turning a provider off stops new sign-ins at once, including one already
  at the provider's page. Sessions that exist are not ended by this setting.
  If the setting cannot be read, no provider is offered.

## D-029: Microsoft sign-in (§4, §31)

Checked against Microsoft's documentation on 2026-12-17: the
[authorisation code flow](https://learn.microsoft.com/en-us/entra/identity-platform/v2-oauth2-auth-code-flow),
the [ID token claims](https://learn.microsoft.com/en-us/entra/identity-platform/id-token-claims-reference)
and the [error codes](https://learn.microsoft.com/en-us/entra/identity-platform/reference-error-codes).
**Not yet tried against a real tenant**: the tests use a stand-in that serves
discovery, keys and the token endpoint. A real sign-in needs an app registration.

- **Libraries:** `coreos/go-oidc` verifies ID tokens (signature, issuer, audience,
  expiry, cached keys refetched on an unknown key ID) and `golang.org/x/oauth2`
  redeems the code. Both are widely used; token verification is not hand-written.
- **One login secret per sign-in.** The login cookie holds 256 random bits that never
  appear in an address. The `state` is a hash of it, the PKCE verifier is the secret
  itself (only its SHA-256 challenge is sent), and the nonce is a second, differently
  labelled hash. One cookie covers CSRF, code injection and token replay, and
  `identity.Authenticator` passes the secret to the provider at both ends.
- **Endpoints** are the documented single-tenant ones
  (`/{tenant}/oauth2/v2.0/authorize` and `/token`). The signing keys come from the
  tenant's discovery document, read on the first sign-in rather than at startup, so
  Iglu starts while Microsoft is unreachable; a failed read is retried next time.
  The library refuses a discovery document whose issuer is not
  `https://login.microsoftonline.com/{tenant}/v2.0`.
- **Checks beyond the library's:** the nonce must match this browser's sign-in, `tid`
  must equal the configured tenant, and `oid` must be present. The subject is `oid`.
  `email`, `name` and `preferred_username` are kept for display only, as Microsoft's
  documentation requires.
- **Scopes are `openid profile email` for now.** `offline_access`, `User.Read` and the
  Azure DevOps scope are added when Iglu stores and uses tokens (row 9f and the
  repository work); asking for consent to tokens Iglu would throw away is worse than
  asking later, and the spec allows incremental consent.
- **Configuration.** Tenant and client ID are settings (`identity.entra_tenant_id`,
  `identity.entra_client_id`, seeded by `ENTRA_TENANT_ID` and `ENTRA_CLIENT_ID`); the
  client secret is `IGLU_ENTRA_CLIENT_SECRET`, a name the spec leaves open. The
  provider is built at startup, so both settings are marked "restart needed".
  `shortcut:` a certificate credential and a Key Vault reference for the secret
  (§5.7) are not supported yet; add them with the secrets work (§12.10).
- **`IGLU_BASE_URL`** is required outside mock mode and must be a bare HTTPS origin;
  `IGLU_ALLOW_INSECURE_DEV=1` allows HTTP, logs a warning at start and shows a red bar on every page (§31). The other
  two start-up refusals of §31 (workspace domain, encrypted storage) arrive with
  their features.
- **Conditional access.** Microsoft reports a policy refusal on the callback as an
  error whose description starts with an `AADSTS` code. Codes 50076, 50079, 50158 and
  530xx send the browser to `/sign-in?error=policy`, with Microsoft's correlation ID
  as `ref` when the description has one shaped like a UUID. The description itself is
  never shown or put in an address, and the check runs only after the state check, so
  a forged link cannot show the page. The page validates the reference's shape again.

## D-030: GitHub sign-in (§4)

Checked against GitHub's documentation on 2026-12-17:
[generating a user access token for a GitHub App](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app),
[organisation members](https://docs.github.com/en/rest/orgs/members#get-an-organization-membership-for-the-authenticated-user)
and
[permissions required for GitHub Apps](https://docs.github.com/en/rest/authentication/permissions-required-for-github-apps).
**Not yet tried against github.com**: the tests use a stand-in for the token endpoint
and the two REST calls. A real sign-in needs a GitHub App.

- **Flow.** The GitHub App's web application flow: `/login/oauth/authorize`, then
  `POST /login/oauth/access_token`, with PKCE (S256), which GitHub documents for
  GitHub Apps. The login secret is the PKCE verifier and the `state` is its hash, as
  for Microsoft (D-029). `allow_signup=false` keeps GitHub from offering to create an
  account. `golang.org/x/oauth2` redeems the code; it also treats GitHub's "200 with
  an `error` field" answer as a failure.
- **Who the person is.** `GET /user` with the user access token. The subject is the
  numeric `id`; the login is kept for display. The display name falls back to the
  login, because a GitHub profile name is optional.
- **Membership.** `GET /user/memberships/orgs/{org}` for each organisation in
  `identity.github_orgs`, in order, until one answers `state: active`. 404 (not a
  member), 403 (the organisation blocks the app) and `pending` mean "no" for that
  organisation. Any other answer fails the sign-in without calling it a refusal, so
  a GitHub outage never tells people they have no access. With no organisation
  listed the provider stays off. GitHub's permissions page lists this call under the
  organisation permission **Members: read** for user access tokens, so the admin
  guide asks for that permission and for the app to be installed on each
  organisation.
- **Refusals.** A provider can now refuse a person itself: `Exchange` returns an error
  wrapping `identity.ErrDenied`, and the callback sends the browser to
  `/sign-in?error=access_denied`, the same page a suspended person sees. The log
  line carries the GitHub login and ID. It becomes an audit event with the audit log
  (§21).
- **Configuration.** `identity.github_client_id` (seed `GITHUB_CLIENT_ID`) and
  `identity.github_orgs` (seed `GITHUB_ORGS`) are settings; the client secret is
  `IGLU_GITHUB_CLIENT_SECRET`, bootstrap like the Entra secret (§5.7 names the App's
  private key; the client secret is the same kind of master secret). The provider is
  built at startup, so both settings are marked "restart needed".
- **Not in this slice.** The token is used for the two calls and then dropped.
  Storing it, asking for an expiring token with a refresh token, the membership check
  on every refresh, teams (`GET /user/teams`) and repository access arrive with row
  9f and the repository work. `shortcut:` the addresses are github.com's; GitHub
  Enterprise Server needs two more settings when a firm asks for it.

## D-031: Sessions on the Profile page (§4)

- **Routes.** `GET /api/me/sessions` lists the person's live sessions and
  `DELETE /api/me/sessions` ends all but the one asking, as §27 names them. The
  DELETE answers `{ended: n}` so the page can say what happened.
- **No session IDs leave the server.** The table's key is the hash of the cookie
  value; publishing it, or adding a second ID, buys nothing while the only action is
  "sign out the others". The list marks the asking session with `current`. Ending one
  chosen session can add an ID when a screen needs it.
- **Whose sessions.** Both queries find the person through the asking session's own
  row, so there is no user ID parameter to get wrong.
- **Ended sessions are not listed.** The list applies the same lifetime and idle rules
  as the session check, so a session the sweeper has not deleted yet does not show.
- **`shortcut:` the newest 100 only, no paging.** A person cannot hold more than a
  few hundred live sessions (login rate limit, lifetime), and the sign-out ends all
  of them whatever is listed. Cursor paging (§3) still arrives with the first
  unbounded list.
- **Browser names.** The page names the browser and system from fixed word lists
  ("Firefox on Windows"); the raw User-Agent is never rendered. The API returns it
  as sent, documented as text only.
- **No confirmation step** before signing out other sessions: nothing is lost, the
  other browsers only have to sign in again, and the result is stated afterwards.
- **Shared page pieces.** The section rule moved from the design-system page to the
  shell stylesheet, with `facts` (label and value pairs) and `rows` (like things on
  one surface) beside it. The logo can now be decorative where the name is next to
  it, so the top-bar home link is not announced as "Iglu Iglu".

## D-032: Linking and unlinking accounts (§4, §31)

- **One account of each provider per user.** The spec says "one user can have both
  identities"; migration 00003 adds a unique index on `(user_id, provider)` so the
  database enforces it. That lets the provider name the account, so the spec's
  `DELETE /api/me/identities/{id}` takes the provider as `{id}` and no new ID column
  is needed.
- **Linking reuses the sign-in trip.** `POST /api/me/link/{provider}` needs a session
  and passes the Origin check, sets the same single-use login cookie, and answers
  with the provider's address for the page to open (a `fetch` cannot follow a
  redirect to another site). It shares the sign-in rate limit.
- **The state binds the link to the person.** For a link the state is
  `SHA-256("iglu link state:" + user ID + ":" + login secret)`. The callback links
  only when a live session's user and the login cookie reproduce the state, so a
  link cannot complete signed out, in another person's session, or in another
  browser, and it can never be confused with a sign-in state (different label). PKCE
  already stops an attacker's code being redeemed in the victim's browser.
- **Refusals.** An account that belongs to another user is never moved (`taken`); a
  second account of the same provider is refused (`already`); a provider's own
  refusal (GitHub membership) is `denied`; anything else is `failed`. The callback
  goes to `/profile?link_error=<code>` or `/profile?linked=<provider>`, and the page
  shows fixed words chosen by code, then drops the code from the address.
- **Unlinking** (*amended by D-948*: a Microsoft account is unlinked by an admin) is
  refused with 409 unless another *active* account remains; a disabled one does not count. It ends the sessions that signed in with the
  unlinked account. If that includes the asking session, the answer says
  `signed_out` and clears the cookie, and the confirmation dialog warns first.
- **Locking.** Link and unlink lock the user's row first, so two requests cannot
  both decide "another account remains" and leave the user with none.
- **`GET /api/me` lists `identities`** (provider, login, linked date, active). The
  subject stays on the server.
- **Not in this slice:** the admin "merge users" tool, which comes with the admin
  area. It is in STATUS.md.
- **Linking and unlinking need a recent company sign-in** (added for
  [#41](https://github.com/mchrisgm/iglu-code/issues/41)): the linked account opens
  Iglu for as long as it stays linked, so a session left open must not be enough
  to add one. They use the step-up window. A session that signed in with GitHub
  goes without, as for SSH keys: GitHub has no way to ask for a recent sign-in,
  and what such a session can link is a company account, which names its owner.

## D-033: First-start value for trusted proxies; browser tests get their own addresses (§2, §31)

- `system.trusted_proxy_cidrs` can take its first value from `TRUSTED_PROXY_CIDRS`.
  Iglu runs behind the firm's reverse proxy from its first start (§2), before anyone
  can open the Settings area, and until the proxy is trusted every person shares the
  proxy's address and its rate limits.
- The browser tests start the server with this machine trusted as a proxy and send
  each test's requests with its own `X-Forwarded-For` address. The suite had grown
  past the 300 requests a minute allowed per client; the limits stay as they are in
  mock mode, and no test can use up another's allowance.

## D-034: Stored provider tokens and key rotation (§3, §4)

- **What is stored.** `identities.refresh_token` holds the refresh token the provider
  issued at the last sign-in or link, sealed with the keyring. Access tokens are not
  stored (*amended by D-948*: GitHub's is): they are short-lived, and whatever needs one
  will get it with the refresh token. That is "refresh tokens and provider tokens are encrypted" with nothing kept
  that does not have to be.
- **Bound to its row.** The keyring's context is
  `identities.refresh_token:<provider>:<subject>`, so a sealed token copied into
  another account's row, or another column, does not open.
- **A sign-in without a refresh token keeps the stored one.** It is still the newest
  Iglu holds. Unlinking deletes the row and the token with it. Iglu does not revoke
  the token at the provider on unlink; that can follow with offboarding (row 9f5).
- **Scopes (verified against the providers' documentation).** Microsoft: `openid
  profile email offline_access User.Read`; a refresh token is issued only with
  `offline_access`. The Azure DevOps scope of §4 is added with repository access,
  where incremental consent covers it. GitHub: `scope=offline_access`, the one scope a
  GitHub App accepts, which makes user tokens expire (8 hours) and come with a
  refresh token (6 months) whatever the app's own setting. GitHub replaces the
  refresh token every time it is used, so the refresh task must store the new one in
  the same step.
- **`iglu-admin rotate-keys`** is a new host-side binary using the standard `flag`
  package (§33). It reads `IGLU_DATABASE_URL` and `IGLU_ENC_KEYS`, refuses a database
  with pending migrations (only the server migrates), locks the token rows, and seals
  each stale one with the newest key in one transaction. A token no configured key
  opens is left unchanged and makes the command exit 1: deleting it would turn a
  recoverable mistake (a key removed too early) into data loss. Exit codes: 0 done, 1
  failed, 2 misuse. More sealed columns join the same command as they arrive.
- **Mock mode** uses a key that dies with the process, so a token from an earlier
  demo run cannot be opened; the next sign-in replaces it. Nothing reads it yet.
- **Split.** Row 9f3 became 9f3a (this) and 9f3b: the 15-minute refresh task, with the
  GitHub membership check on every refresh.

## D-035: The token refresh task and what a refusal does (§4)

- **Shape.** Providers implement `identity.Refresher`: trade the stored refresh token
  for a new one and report `ErrRevoked` when the provider no longer vouches for the
  account. `Service.RefreshDue` takes one due account at a time
  (`FOR UPDATE OF u, i SKIP LOCKED`), asks its provider, stores the new token and
  the time. The server runs it every minute for accounts not asked for 15 minutes,
  so each account is asked once an interval, the work is spread out, and several
  servers never spend the same single-use GitHub token. A sign-in counts as a check.
- **What counts as a refusal.** Microsoft: `invalid_grant` only, as the spec says
  (verified in Microsoft's auth code flow reference). `invalid_client`,
  `interaction_required` and outages are failures, retried next interval. GitHub:
  the refresh succeeded but the person is not an active member of an allowed
  organisation; or the token endpoint refused the refresh token. GitHub documents
  no error code for a dead refresh token, so every refusal except the documented
  `incorrect_client_credentials` counts (marked `shortcut:` in the code, to narrow
  once seen against github.com). The other choice, matching one undocumented code,
  would fail open: a leaver would stay signed in.
- **What a refusal does.** The account is disabled, its token deleted and the
  sessions that signed in with it ended. The user is suspended, and every session
  ended, when Microsoft refused them (even with a valid GitHub account) or no valid
  account remains. Cancelling jobs, save points, stopping igloos and
  `SUSPENDED_DELETE_DAYS` arrive with those features.
- **Coming back (a choice the spec leaves open).** The provider is the authority on
  an account, so a sign-in the provider verifies makes a disabled account active
  again, and lifts a suspension the providers caused, unless the user's Microsoft
  account is still disabled. `users.suspended_reason` records `provider` or
  `manual`; a suspension made by a person is never lifted by a sign-in. Without this,
  everyone whose password was reset in Entra (which also yields `invalid_grant`)
  would stay locked out until helpdesk tools exist. Linking an account the user
  already holds re-enables it the same way.
- **Nothing is lost at shutdown.** GitHub retires a refresh token the moment it is
  used. An account being checked is finished and saved even if the server is told
  to stop (bounded by one minute), and the server waits for it. `Refresh` returns the
  new token even beside an error, so a failed membership call does not lose it.
- **Skipped, not disabled:** an account whose provider is not configured, or whose
  token no configured key opens. Users suspended by a person are not checked.
- **Mock mode:** nobody in the mock directory leaves, so the task runs and keeps
  everyone. The refusal paths are covered by tests with fake providers.

## D-036: External groups (§4)

- **Sources (verified against the providers' documentation).** Microsoft:
  `POST /v1.0/me/getMemberObjects` with `securityEnabledOnly: true`, which is
  transitive and needs only the delegated `User.Read` already asked for. It returns
  object ids alone, so no names are stored for Entra groups; the admin screen that
  links groups can look names up. GitHub: `GET /user/teams` (100 a page, at most 20
  pages, marked `shortcut:`), kept only for organisations in `identity.github_orgs`,
  stored by numeric team id with `organisation/slug` for display.
- **The list is the whole truth.** `external_groups(provider, subject, group_id,
  name)` is replaced whole for an account at every sign-in, link and successful
  refresh. Ids identify; names are display only (a team can be renamed).
- **Failing safely in both directions.** A sign-in whose groups cannot be read fails
  ("Sign-in didn't complete"): signing someone in with an empty list would strip
  access that group links grant, and with a stale list could keep access they lost.
  A refresh that fails keeps the stored list until the provider answers, because an
  outage must not look like leaving every group; the token it rotated is still kept.
  A disabled account's groups are deleted with its token.
- **`identity.Refresher` now returns `Refreshed{RefreshToken, Groups}`**, one trip
  to the provider for both.
- **Mock mode:** every mock Microsoft account holds one Entra group and every mock
  GitHub account one team; the seed groups of §30 attach when group links exist.
- **Not here:** the Graph profile attributes (`department`, `jobTitle`, cost centre,
  manager) are row 9f4b; the on-demand "I just activated a role" refresh (§4.1)
  arrives with roles (row 10).

## D-037: Directory attributes from Microsoft Graph (§4)

- **Sources (verified against Microsoft's Graph documentation).**
  `GET /v1.0/me?$select=department,jobTitle,employeeOrgData` needs only the delegated
  `User.Read` already asked for; Graph returns these three properties only when they
  are selected by name. The cost centre is `employeeOrgData.costCenter`.
  `GET /v1.0/me/manager?$select=id` answers 404 when nobody is assigned.
- **The manager and `User.Read`.** Graph documents `User.Read.All` as the least
  delegated permission for the manager call, while the spec lists `User.Read`. The
  spec's scopes are kept. A 403 on the manager call is not a failure: the person
  signs in and has no manager until an admin grants the app `User.Read.All`
  (documented in the admin guide), and the log says so once after each start. Iglu
  does not have to ask for the scope: "when you request an Access Token for a
  resource, all the scopes you have previously consented to for that resource will be
  returned" ([Microsoft, Resources and scopes](https://learn.microsoft.com/en-us/entra/msal/javascript/browser/resources-and-scopes)).
  Still to be tried against a real tenant ([#27](https://github.com/mchrisgm/iglu-code/issues/27)).
  Any other failure of either call fails the sign-in, like groups (D-036).
- **Storage.** `users.department`, `job_title`, `cost_centre` and `manager_user_id`
  (spec §27), NULL when the directory says nothing. Written at every Microsoft
  sign-in, link and successful refresh; a failed refresh keeps what is stored. A
  provider with no directory (GitHub) never touches them. Values are trimmed and cut
  to 256 characters.
- **The manager is an Iglu user or nothing.** The manager's Entra object id is
  resolved to the user who holds that Microsoft account at the moment of writing. A
  manager who has never signed in gives NULL, and the 15-minute refresh links them
  once they have. Nobody is their own manager (check constraint). Approval routing
  (§16) can only reach people with an Iglu user, so nothing is lost.
- **Mock mode:** every mock Microsoft person has a department and job title, most a
  cost centre and some a manager; Dave has no cost centre, to show the fallback of
  §14.
- **Not here:** nothing shows or uses the attributes yet; metering (§14) and download
  approval (§16) do.

## D-038: Permissions, built-in roles and inheritance (§4.1), and how roles are sliced

- **Slices.** §4.1 is too large for one pull request. Row 10 is built as: 10a the
  permission catalogue, built-in roles and inheritance rules (this entry); 10b stored
  roles and assignments, effective permissions per user, `authorize`, the bootstrap
  allowlist and `ROLE_MAP`; 10c admin sessions, step-up and the admin account rule;
  10d the roles and assignment screens and API with anti-escalation and `MIN_ADMINS`;
  10e just-in-time activation and the on-demand group refresh; 10f the admin
  directory and "Check access". Iglu-group principals and group scopes need groups
  (row 11). Four-eyes approval of role changes needs change approval (§13.1), which
  the spec places in P1.
- **The catalogue is the spec's list, exactly:** 68 permissions in
  `internal/roles/permissions.go`. A test compares the names and the global-only flags
  with the spec's text. Categories and descriptions are Iglu's own wording; the spec
  asks for them without giving them.
- **`admin` follows the spec's tree to the letter.** It inherits helpdesk, security,
  finance, policy_admin and approver, not auditor. So besides the permissions the
  spec says it never holds (`command_audit.read`, barriers, privacy) it also lacks
  `audit.read`, `audit.export` and `data.report.read`. An admin who should read the
  audit log is also given `auditor`. A test pins the exact list.
- **Depth is counted in roles:** a chain of 6 roles is the deepest allowed and a
  seventh is refused. `admin → security → helpdesk → viewer` is 4.
- **A role set is validated as a whole** (`roles.Set.Validate`): names, known
  permissions and parents, no cycle (the error names it, by role name), depth. The
  set is keyed by whatever the caller identifies roles by, so the same code serves
  the built-in roles (by name) and stored ones (by id).
- **`docs/roles-and-permissions.md` is generated** from the code, like the settings
  reference, and checked by a test.

## D-039: Stored roles (§4.1)

- **Tables as the spec names them:** `roles(id, name, description, permissions_json,
  is_builtin, version)` and `role_parents(role_id, parent_role_id)`.
- **Code is the truth for built-in roles.** `roles.Sync` runs at every server start,
  in one transaction under an advisory lock (several servers may start together). It
  writes each built-in role and its parents, so a built-in role edited in the
  database is put back, and its `version` goes up when its description or
  permissions changed. Custom roles are untouched.
- **A custom role with a built-in role's name stops the server** with a message that
  names it. Taking the role over would hand its holders the built-in role's
  permissions; ignoring it would leave the built-in role missing. The role editor
  will refuse such names, so this can only happen when a later release adds a
  built-in role with a name already in use.
- **Deleting a parent is refused by the database** (`ON DELETE RESTRICT`): removing
  it silently would take permissions away from every role that inherits from it.
- **`roles.Load` returns the stored set keyed by id**, for `Set.Validate` and
  `Set.Effective`.

## D-040: Assignments, effective permissions and `authorize` (§4.1)

- **Table as the spec names it,** `role_assignments`, plus `created_at`.
- **Every permission in the catalogue is admin-class.** The spec says admin-class
  permissions apply only to Microsoft sessions and does not single any out, and the
  whole catalogue is about administering Iglu. So no role counts in a session signed
  in with GitHub, custom roles included.
- **Which assignments count** is decided in one query: not expired (an assignment
  stops counting at the instant of `expires_at`), not eligible (activation is row
  10e, so eligible assignments give nothing until then), the user is active, and the
  principal is the user or an Entra group held by the user's active Microsoft
  account. A GitHub team never matches, even with the same id. Iglu-group principals
  reach nobody until groups exist (row 11).
- **Scope.** Each permission a person holds carries its assignment's scope.
  Permissions that cannot be scoped are dropped from scoped assignments. A resource
  is described by its cost centre and its groups; a resource with neither is covered
  only by a global assignment. A scope Iglu cannot read covers nothing. Group scopes
  compare ids; resolving descendants belongs to groups (row 11).
- **`Permissions.Authorize(permission, resource)`** is the one question routes ask.
  Every answer carries its reason in the spec's form, for example `Allowed:
  users.suspend via role "security" (inherits "helpdesk"), assigned to Entra group …,
  scope global.` Entitlement checks for user actions join it with policies (row 11).
- **No cache yet.** The spec asks for a per-session cache invalidated on every role,
  assignment, group or membership change. Reading on every call gives the same
  answers with nothing to invalidate; it costs up to three indexed queries per check.
  Marked `shortcut:` and listed in STATUS.md; the cache comes when a measurement
  shows the need.
- **Not here:** nothing creates assignments yet (bootstrap allowlist, `ROLE_MAP` and
  the mock cast are row 10b3; the API and screens row 10d), and no route asks
  `Authorize` yet.

## D-041: `ROLE_MAP`, the mock cast's roles and permissions on `/api/me` (§4.1, §30)

- **Format.** The spec names `ROLE_MAP` without giving its form. Iglu reads
  comma-separated `role=group` pairs, where the role is a built-in role and the group
  is an Entra group's object id (a UUID, compared in lower case). Names are refused:
  they can be changed, and Graph gives Iglu ids only (D-036). A value that cannot be
  read stops the start with the entry named. The variable keeps the spec's name,
  without the `IGLU_` prefix, like the other first-start values.
- **Imported once.** `first_start_imports` records that the import was done; the row
  is written in the same transaction as the assignments, so two servers starting
  together import once. "First start" means the first start that has a `ROLE_MAP`:
  a map added later, before anything was imported, is still imported.
- **Never overwritten.** On later starts Iglu compares the map with what it can
  express in the database (built-in roles held by Entra groups, global, always on,
  no end date) and logs a warning when they differ. Assignments the map cannot
  express are not differences, and with the variable removed nothing is compared.
  The dashboard banner the spec asks for arrives with the roles screens (row 10d).
- **Mock mode** starts with a `ROLE_MAP` of its own: one mock Entra group per
  built-in role, and each member of the cast of §30 with an admin job is in the
  matching group. So the cast gets its roles the way the spec recommends for real
  tenants, and the import runs in every demo. Maya's scoped custom role and eligible
  assignment wait for groups and activation.
- **`GET /api/me` lists `permissions`:** the names the session holds for any scope,
  sorted. It is for showing and hiding screens; every route asks `Authorize` again.

## D-042: The emergency admin list, `IGLU_BOOTSTRAP_ADMIN_UPNS` (§4)

- **What it does.** While the variable is set, a person whose active Microsoft
  account's sign-in name is on the list holds the built-in `admin` role, global, on
  top of whatever is stored. Nothing is written to the database: removing the
  variable and restarting ends it. Names are compared without regard to case.
- **Same gates as every role.** Microsoft session only, active user, active
  Microsoft account. A GitHub login that happens to be on the list gives nothing.
- **"Logs a warning on every use".** A warning naming the user is logged each time
  the list contributes to someone's effective permissions, which is each request
  that asks what they hold. A further warning is logged at start while the list is
  set. Both become audit events with the audit log (§21).
- **It matches the name in the ID token** (`preferred_username`, stored as the
  account's login at each sign-in), not the immutable object id, because the spec
  asks for UPNs and they are what an operator can type at first setup. A UPN can be
  reassigned by a tenant admin, who could equally add themselves to the admin group,
  so this trusts nobody new; the admin guide says to remove the list after setup.
- **Not validated as an address.** Entries are trimmed and empty ones dropped; a
  mistyped entry simply matches nobody.

## D-043: The admin account rule, `ADMIN_UPN_PATTERN` (§4.1)

- **Setting.** `admins.admin_upn_pattern` in "Admins & roles", a regular expression,
  empty by default, seeded once by `ADMIN_UPN_PATTERN`. It takes effect at once.
- **What it switches off.** With a rule set, the stored assignments of a person whose
  active Microsoft sign-in name does not match count for nothing, whether assigned to
  them or to an Entra group. Every catalogue permission is admin-class (D-040), so
  that is every role. The assignments stay stored; a check answers "inactive: account
  does not match the admin account rule". Refusing such an assignment at creation and
  showing "inactive" in the list arrive with the assignments API and screens (row 10d).
- **Letter case is ignored**, because UPNs are not case-sensitive and the stored login
  keeps whatever case the tenant sends.
- **A rule that cannot be read matches nobody** and logs an error: the strict side.
- **The emergency admin list is not subject to the rule.** A rule that matches nobody
  would otherwise lock every admin out with no way back but editing the database.
  The list is set by whoever controls the server's environment, is logged at every
  use, and gives only what it always gave, so the rule loses nothing to it.
- **Mock mode sets no rule.** The cast's admins other than Lucy use everyday accounts,
  so a default rule would take their roles away. Lucy's `adm-lucy` account is there
  to try the rule: set it to `^adm-` in a demo and only she keeps her roles.

## D-044: Admin sessions (§4.1)

- **What an admin session is.** A session that holds at least one permission right
  now. Every catalogue permission is admin-class (D-040) and roles count only in
  Microsoft sessions, so this is "Microsoft identity only" by construction. It is
  worked out at each request, not stored: a session becomes an admin session when its
  person is given a role and stops being one when the role goes.
- **Limits.** Absolute lifetime `admins.admin_session_hours` (default 4, 1 to 24,
  seeded by `ADMIN_SESSION_HOURS`), counted from sign-in; idle timeout 15 minutes,
  fixed as the spec gives it with no setting name. The general lifetime and idle
  timeout win where they are shorter.
- **Lifetimes are now checked against the sign-in time**, not only the end time
  stored at sign-in, so a lower lifetime (a role given, or the setting lowered)
  shortens sessions that already exist. The session list shows the same end time.
- **If roles cannot be read, the session check fails** and the request is refused
  with a server error; the session is neither accepted nor deleted.
- **Cost.** Each session check now reads the person's assignments (one query, and
  the roles for someone who holds any). This is the same uncached read as D-040's
  `shortcut:`; the per-session cache of §4.1 will cover both.
- **"Admin mode" bar.** Shown by the shell when `/api/me` lists any permission. Ice on
  navy text (10.9:1), under the top bar on every signed-in page. It says the session
  ends after at most 15 minutes without use.
- **Step-up** is its own slice (row 10c3).

## D-045: Step-up groundwork (§4)

- **Checked against the docs** (Microsoft identity platform, "OpenID Connect" and
  "Authorization code flow"): `prompt=login` "forces the user to enter their
  credentials on that request, negating single sign-on". `max_age` is not in
  Microsoft's parameter tables, so Iglu does not rely on it. `auth_time`, "time when
  the user last authenticated", is an optional ID token claim the app registration
  turns on ("Optional claims reference").
- **What proves a fresh sign-in is `auth_time`, not the request.** The browser builds
  nothing but could alter the authorize address and drop `prompt=login`; someone at an
  unlocked machine is the very case step-up is for. So each session stores
  `authenticated_at` from the verified ID token, and step-up will compare that with
  the clock. Without the claim it is null and the session is never fresh: admin
  changes are then refused until the claim is added. The setup guide says so, and
  a sign-in that was asked to be fresh and brings no recent `auth_time` ends on the
  sign-in page with that reason, as for OpenID Connect (D-952).
- **A time in the future is stored as the sign-in time**, never later.
- **`GET /auth/login/{provider}?fresh=true`** asks the provider for credentials again
  when it can (`identity.Reauthenticator`, Microsoft only). GitHub sessions hold no
  role, so GitHub has no step-up and signs in as usual.
- **Signing in again ends the session it replaces.** Before this the old session
  lived on unseen until it timed out.
- **Mock mode:** choosing someone in the picker counts as entering credentials now.
- **Not in this slice:** the 10-minute window setting, the refusal itself and the
  prompt in the web app. They land with the first admin route that changes something
  (row 10d), so that nothing ships unused. My reading of "every admin-class action
  needs a fresh login" is that an action is a request that changes something; reading
  a list will need the permission but not a sign-in from the last 10 minutes.
  Otherwise an admin would sign in again every 10 minutes just to look.
- **Not tried against a real tenant**, like the rest of Microsoft sign-in ([#38](https://github.com/mchrisgm/iglu-code/issues/38)).

## D-046: The admin gate and the first admin routes (§4.1)

- **One table, closed by default.** `adminOperations` in `internal/api` names the
  permission each `/api/admin` operation needs. The guard that runs before every
  handler checks it: no session is a 401; a session that does not hold the
  permission globally is a 403 whose message is `Authorize`'s explanation. An admin
  operation missing from the table is refused for everyone and logged as an error,
  and a test compares the table with `api/openapi.yaml` both ways. So routes never
  check roles by name, and a new admin route cannot ship open by oversight.
- **The gate is the coarse check.** It asks for the permission with no resource, which
  only a global assignment satisfies. That is exact for the global-only `roles.*`.
  Routes for scoped permissions will ask the gate whether the person holds it
  anywhere and check the resource in the handler; that arrives with the first one.
- **`GET /api/admin/permissions`** is not in the spec's route list. The role editor
  needs the catalogue with descriptions and the scopeable flag, and a small read
  route is simpler than building it into the web app twice.
- **Role order:** built-in roles in the order of the spec's tree, then custom roles by
  name. `effective` carries "inherited from" as the names of the roles that own each
  permission.
- **Cost:** an admin request now reads the person's permissions three times (session
  limits, the gate, and `/api/me` on page load). Still the uncached read of D-040;
  the per-session cache is due before the admin screens make it matter.
- **Slicing of row 10d:** 10d1 read routes and the gate; 10d2 custom role changes with
  step-up; 10d3 assignments; 10d4 screens.

## D-047: Step-up is enforced on admin changes; creating custom roles (§4, §4.1)

- **Where.** The admin gate (D-046) checks it for every `/api/admin` request that is
  not a GET or HEAD, after the permission check. So a new admin route that changes
  something has step-up without asking for it, and someone who may not make the
  change is told that, not sent to sign in again for nothing.
- **Reads are exempt.** This is the reading recorded in D-045: the spec says "every
  admin-class action", and looking at a list is not an action. The 15-minute idle
  limit of admin sessions (D-044) covers the unattended screen for reads.
- **The answer** is 403 `step_up_required` with `details.sign_in`, the path that
  starts a fresh Microsoft sign-in (`/auth/login/microsoft?fresh=true`; the company sign-in since D-952). The request
  is not replayed for the person: the screens (row 10d4) keep what was typed and
  offer the sign-in.
- **The window** is the setting `identity.step_up_window`, 10 minutes by default,
  1 minute to 1 hour. The spec names a "step-up window" setting (§5.7 category 2)
  and gives 10 minutes; the bounds are ours.
- **No sign-in time, no changes.** A session whose provider did not say when the
  person authenticated (Entra without the optional `auth_time` claim) counts as older
  than any window. Fail closed: such an installation can read but not change until
  the claim is enabled, and the guide says so.
- **Creating a role.** `POST /api/admin/roles` takes a name (lower-case letters,
  digits and underscores, 2 to 63 characters, a rule of ours so names are safe in
  logs, URLs and `ROLE_MAP`-style lists), a description of at most 500 characters,
  permissions from the catalogue and parent role ids. Refusals: 422 `invalid`, 409
  `conflict` for a taken name, 403 `forbidden` for anti-escalation.
- **Anti-escalation** counts everything the new role would give, inherited
  permissions included, against what the creator holds globally. A role has no scope
  of its own, so a permission held only for one group does not count.
- **One role change at a time.** Creation takes the same advisory lock as the
  built-in role sync, so the name, cycle and depth checks see the roles they will
  join.
- **Record.** The change is written to the server log with who made it. It becomes
  an audit event with the audit log (§21).
- **Slicing.** Row 10d2 became 10d2a (this) and 10d2b (change and delete).
- **Not in the spec, noted:** step-up before linking an identity, added later
  (D-032).

## D-048: Changing and deleting custom roles (§4.1)

- **One path for create and change.** A change is applied to the stored role and the
  result is checked exactly like a new role: name, permissions, parents, cycle,
  depth, and anti-escalation over everything the role would then give. So a person
  who lacks one of a role's permissions cannot change that role at all, not even its
  description. That is the spec's rule ("must already hold every permission the role
  would grant") read strictly; `admin` therefore cannot edit a role that carries
  `command_audit.read`.
- **`PATCH` replaces only the fields it names**, and must carry the `version` it
  read. A different stored version is 409 `stale`, so two admins editing the same
  role cannot silently undo each other. The spec's `version` column goes up by one
  with every change.
- **Built-in roles do not change at all** through the API: 409 `builtin_role` for
  `PATCH` and `DELETE`. The spec forbids deleting them and changing their own
  permissions; their names, descriptions and tree are rewritten from code at every
  start (D-039), so a change to those would not last either.
- **Renaming is allowed.** Assignments and parents point at the role's id.
- **Delete refuses a role in use**: 409 `in_use` while another role inherits from it
  or any assignment names it, also an expired or eligible one. Nobody loses a role
  by surprise, and descendants never change shape without their own edit. The
  database's foreign keys say the same.
- **Deleting needs `roles.manage` and step-up, not the role's permissions:** it
  takes access away and gives none.
- **Not yet:** four-eyes approval (STATUS, known gaps), the impact preview and
  `/graph` (row 10d4), audit events (§21).

## D-049: Listing and giving role assignments (§4.1)

- **Routes.** `GET /api/admin/role-assignments` (`roles.read`) and `POST` (`roles.assign`,
  step-up). Removing, and `MIN_ADMINS` with it, is row 10d3b.
- **Anti-escalation by scope.** The giver must hold every permission the role gives
  for the scope of the new assignment: globally for a global one, and for each named
  cost centre for a scoped one. A permission that cannot be scoped does not count in
  a scoped assignment (D-040), so it is not asked of the giver either.
- **A consequence of the spec's tree, not a choice:** `admin` does not hold
  `audit.read`, `data.report.read`, `command_audit.read`, the barrier permissions or
  `privacy.manage`, so an admin cannot give `auditor`, `command_auditor`,
  `compliance` or `privacy_officer`. Those roles start from `ROLE_MAP` (Entra groups)
  or from someone who holds them and `roles.assign`. The guide says so.
- **No self-benefit.** The giver cannot be the person, and cannot be a member of the
  Entra group, by the memberships stored at their last sign-in or refresh. This also
  holds for someone on the emergency admin list: they give `admin` to a colleague or
  use `ROLE_MAP`.
- **Principals and scopes for now:** a person or an Entra group (its object ID,
  as in `ROLE_MAP`); the whole organisation or cost centres. Iglu groups and group
  scopes are refused until groups exist (row 11). Eligible assignments are row 10e.
- **The admin account rule** is checked for a person when the assignment is made
  (closes #35): no match, no assignment. An Entra group is accepted, since the rule
  is applied to each member when their permissions are worked out. The list marks an
  existing assignment to a non-matching account `inactive`.
- **Status** in the list is `active`, `expired` or `inactive`. A suspended person's
  assignment still reads `active`: suspension is shown with the person, not here.
- **Duplicates are allowed.** Two identical assignments do no harm and each can be
  removed; a uniqueness rule over scopes is not worth its edge cases.
- **Reason** is optional, at most 500 characters. The spec lists the field without
  requiring it; four-eyes approval (§13.1) will ask for one.

## D-050: Removing role assignments and the minimum number of admins (§4.1)

- **`DELETE /api/admin/role-assignments/{id}`** needs `roles.assign` and step-up.
- **No check of what the remover holds.** Taking a role away gives nobody anything,
  and an admin has to be able to remove a role they could not have given (an
  `auditor` who left, say).
- **Not your own.** Nobody removes their own assignment or one of an Entra group
  they are in: the spec says nobody changes an assignment they benefit from, read
  literally. It also stops an admin locking themselves out by mistake.
- **`MIN_ADMINS`** is the setting `admins.min_admins` (default 2, 1 to 20, seeded
  from `MIN_ADMINS`). One is allowed for a single-person installation.
- **Who counts as an admin:** an active person with an active Microsoft account
  that matches the admin account rule, who holds the built-in `admin` role, or a
  role that inherits it, through an assignment that is global, not expired and not
  eligible, directly or through an Entra group they were in at their last sign-in or
  refresh. The emergency admin list does not count, since it is meant to be removed.
  Members of an Entra group who have never signed in are unknown to Iglu and do not
  count either, which errs on the side of refusing.
- **Only a removal that takes an admin away is refused.** With fewer admins than
  the minimum already, every other removal still works.
- **One at a time.** Removal takes the role lock, so two removals cannot each see
  enough admins left.
- **Not here:** the same guard on suspending a person (row 9f5) and on changing a
  custom role that carries `admin`, and the dashboard warnings for fewer than two
  admins and for expiries (row 10d4). An assignment's end date passing cannot be
  refused; the warnings are the spec's answer.

## D-051: The first Roles & admins screens (§4.1, §29)

- **The Admin link shows for a session that holds `roles.read`**, since roles are
  the only admin screen so far. It hides a link, nothing more: the API decides.
  Every built-in role inherits `viewer`, which holds `roles.read`.
- **A refusal shows the server's own explanation** ("Denied: no role assigned to
  this person gives roles.read."), because the spec wants every deny explained.
  The web client now keeps the `message` of an error answer for this.
- **A role's page lists what it gives by catalogue category**, each permission
  marked "Own" or "Inherited from …". A permission the role holds itself counts as
  its own even when a parent holds it too.
- **Screens come in three pull requests** (rows 10d4a to 10d4c), reading first,
  so each one stays reviewable.

## D-052: The impact preview of a role change (§4.1)

- **`GET /api/admin/roles/{id}/impact`** takes the role's own permissions and
  parents as they would be saved, as repeated `permissions` and `parents` query
  parameters, and needs `roles.manage`. It is a `GET` because it stores nothing, so
  the step-up rule for changes (D-047) does not apply and the editor can ask as the
  person ticks boxes.
- **The answer is one count and two lists:** how many people hold the role now, and
  which permissions the role would start and stop giving. The spec's sentence
  ("Saving gives 4 people 2 new permissions and removes 1") is built from these.
  The count is not worked out per person: someone may already hold a gained
  permission through another role. Doing it per person would cost a pass over every
  holder's assignments on each tick of a box; the sentence in the editor says "up to".
- **Who counts:** active people with an active Microsoft account who hold the role
  through an assignment that is in force (not eligible-only, not expired, account
  rule satisfied), directly, through an Entra group they were in at their last
  sign-in or refresh, or through a role that inherits from this one. Any scope
  counts, since a scoped holder is reached too.
- **It refuses what saving would refuse** (unknown permission or parent, a cycle,
  too deep, a built-in role), with the same messages, so the editor can show the
  problem before the person saves. The checks are one function shared with saving.
- **A new role has no impact to ask about:** nobody holds it yet.

## D-053: The role editor and the step-up prompt (§4.1, §29)

- **One page creates and changes a role**, at `/admin/roles/new` and
  `/admin/roles/{id}/edit`. It is offered only to a session that holds
  `roles.manage`; the API decides in any case.
- **Parents the server would refuse as a cycle are greyed out** (the role itself is
  left out; roles that inherit from it are disabled with the reason). Everything else
  is checked by the server on save, and its message is shown: a taken name on the
  name field, the rest above the Save button.
- **The inheritance graph is drawn in levels**, the role at the bottom and each
  ancestor above everything that inherits from it. A wide graph scrolls inside its
  own frame instead of shrinking, so names stay readable at 360 px. The same graph is
  given in words to screen readers.
- **The impact line asks the server 0.3 s after the last change** and says "up to N
  people" when it gives something to more than one person (D-052).
- **Step-up with a way back.** When the server answers `step_up_required`, a dialog
  offers "Sign in again". The page and the unsaved role are kept in the tab's
  `sessionStorage` for 10 minutes; after the sign-in lands on the dashboard, Iglu
  goes back to the page once and restores the work, and the person presses Save
  again. Nothing is saved without that press. The kept path is used only if it is a
  path inside Iglu. The role draft holds no secrets.
  This is done in the browser so the sign-in routes need no return address, which
  would be one more thing to validate there.
- **Deleting is confirmed in a dialog** that says what is lost and what blocks it;
  the list then says "{name} deleted."
- **Not here:** marking permissions the person does not hold before they save (the
  server names them on save; row 10d4c).

## D-054: Finding a person to give a role to (§4.1)

- **`GET /api/admin/role-assignments/people?q=`** needs `roles.assign` and returns
  up to 20 people, by name: id, name and Microsoft sign-in name. The "give a role"
  form needs to turn a name into the id that `POST /api/admin/role-assignments`
  takes, and there is no user directory yet (the Users screens come later in P0).
- **A narrow route, not an early user directory.** `users.read` can be scoped to
  part of the organisation, so a directory has to filter by the reader's scope;
  `roles.assign` is global only, so this route has no such question.
- **Who is found:** active people with an active Microsoft account, since roles
  count only in a Microsoft session. The name or the sign-in name must contain the
  query, in any case. Fewer than 2 characters, or more than 100, finds nobody.
- The query is matched with `position()`, not `LIKE`, so `%` and `_` are ordinary
  characters.


## D-055: The Assignments screen (§4.1, §29)

- **Two tabs under Roles & admins:** Roles and Assignments. The Admins directory
  (row 10f) becomes the third.
- **Giving a role is a page of its own** (`/admin/assignments/new`), so the step-up
  way back (D-053) can restore it. The kept draft holds the role, the chosen
  person's name and sign-in name, the scope, the end date and the reason.
- **A person is found by search (D-054); an Entra group is named by its object ID.**
  Looking groups up by name needs Microsoft Graph, which Iglu does not call yet.
- **Scope on this screen is the whole organisation or cost centres.** Group scope
  arrives with groups (§5). When cost centres are chosen, the form lists the role's
  permissions that count only for the whole organisation, which the server ignores
  in a scoped assignment (spec: "ignored, with a warning in the editor").
- **An end date means the end of that day in the admin's own time zone.** The API
  takes an instant; a date field is what a person thinks in.
- **"Ends in N days" is marked from 7 days before**, counted in calendar days in the
  browser's time zone, matching the spec's first warning. Sending the 7-day and
  1-day warnings to people belongs to notifications (STATUS row 13).
- **Permissions the admin does not hold are marked before saving**, in the role
  editor's checklist and under the role chosen in the give form. This reads the
  session's permission list from `/api/me`, which does not say for which scope, so
  it only ever says "you do not hold it"; the server still decides and names what
  is missing.
- **Removing is confirmed in a dialog.** The server's refusals (your own assignment,
  the minimum number of admins) are shown in the dialog as it words them.

## D-056: The `ROLE_MAP` banner (§4.1)

- **`GET /api/admin/role-map`** answers `{"differs": true|false}` for holders of
  `roles.read`, and Roles & admins shows a banner above its tabs when it is true.
  A route of its own, so both tabs can show the banner without loading every
  assignment.
- **Compared at each request, not only at start.** The start-up warning in the log
  stays. Comparing live means the banner appears as soon as an admin changes a
  group's role in the dashboard, and goes when the assignments match again; it
  costs one small query per visit to the screen.
- **The banner tells the operator what to do:** the assignments in Iglu count, and
  removing `ROLE_MAP` from the environment clears it. It does not list the
  differences; the Assignments tab shows what Iglu holds.
- **If the comparison cannot be read, the screen shows no banner** and works as
  before. It is a hint for the operator, not a control.
- Known limit, unchanged from the start-up check: giving the same role to the same
  group twice counts as a difference.

## D-057: "I just activated a role" (§4.1, Entra PIM)

- **`POST /api/me/groups/refresh`** asks the provider now about the account the
  session signed in with, and stores its groups, directory attributes and new
  refresh token exactly as the 15-minute round does (`identity.RefreshNow` shares
  the round's code). Only that account: it is the one whose groups count in this
  session. It counts as the account's check, so the next round leaves it alone
  until an interval has passed.
- **A refusal is handled as in the round.** If the provider no longer vouches for
  the account, it is disabled and its sessions end; the caller gets 401.
- **Limits.** The route shares the sign-in limit (20 a minute per client), because
  like a sign-in it makes Iglu call the provider. No step-up: it only reads what
  the provider already says about the caller.
- **Answers:** 204; 409 `no_refresh` when there is no refresh token to ask with
  (sign in again instead); 502 `provider_unavailable` when the provider gave no
  answer, and nothing is changed.
- **Where the button is.** The spec says "the profile menu". There is no menu yet,
  only the Profile page, so the button is in its Account section, for sessions
  signed in with Microsoft (roles never count in a GitHub session). After a
  successful check the page loads again, as after linking, so the top bar and the
  admin screens follow the new permissions.
- **Split.** Row 10e became 10e1 (this), 10e2 (eligible assignments in the API)
  and 10e3 (in the dashboard).

## D-058: Eligible assignments and their activation (§4.1)

- **Stored as the spec names it:** `role_activations(id, assignment_id, user_id,
  reason, activated_at, expires_at)`. An eligible assignment counts for a person
  only while they have a row whose time window holds now, so an activation ends
  with no job to end it. Rows are kept as history and go with their assignment.
- **Routes.** `POST /api/me/role-activations` is the spec's. `GET` on the same
  path is added so the profile can list what there is to activate; `GET
  /api/me/permissions` (row 10f) is about what is held, not what could be.
- **Each person activates for themselves,** also for an assignment to an Entra
  group. One member's activation gives nothing to the others.
- **A reason is required** (the spec: "with a reason"), at most 500 characters.
- **How long.** `hours` from 1 to the assignment's `max_activation_hours`; left
  out, the longest allowed. The spec's "eligible activation limits" setting is
  `admins.activation_max_hours` (default 4, 1 to 24): the ceiling for
  `max_activation_hours` when an eligible role is given, and its value when left
  out. The lower of the two counts at activation, so lowering the setting takes
  effect for existing assignments. A running activation keeps its end. An
  activation never outlives its assignment's `expires_at`.
- **Step-up.** Activating needs a sign-in inside `identity.step_up_window`, like
  every admin change (D-047): it turns admin powers on, and a stolen session
  should not be able to. The spec does not say; this is the stricter reading.
- **Who is offered a role.** Only a Microsoft session, and only an account
  inside the admin account rule: anyone else could not use the role. A GitHub
  session that tries is told why (403); an assignment that is not the caller's,
  not eligible or ended is 404, so ids of other people's assignments say nothing.
- **No extending and no early end.** A role that is active answers 409 `active`
  to another activation; the spec names neither extending nor switching off.
  Removing the assignment ends it at once.
- **Not counted as standing access.** Eligible assignments stay out of the
  `MIN_ADMINS` count and the impact preview even while active: an admin who is
  there for four hours is not one of the admins Iglu must always have.
- **Audit and notice.** The spec has an activation audited and all admins told.
  Neither exists yet (rows 12 and 13), so the API writes a log line for each
  activation, marked `shortcut:` in the code and listed in STATUS.
- `deref` in `internal/api` became generic, and the step-up refusal is one value
  shared by the admin gate and this route.

## D-059: Eligible roles in the dashboard and the mock cast (§4.1, §30)

- **Wording.** The spec's "eligible" is shown as **Only when activated** on the
  give form and in the assignments list, and as **Roles you can activate** on
  Profile: words that say what happens, for people who do not know the PIM term.
- **Where it shows.** The Profile section appears only for someone who has at
  least one eligible role, in a session signed in with Microsoft; most people
  have none and see nothing new. A list that fails to load shows an error with a
  retry. The spec's permission tree on Profile is row 10f.
- **Activating** opens a dialog for the reason (required) and the time (1 hour
  to the role's limit, the limit chosen first). After it the page loads again in
  full, as after the groups check (D-057), so the top bar and admin screens
  follow the new permissions.
- **Step-up** uses the way back of D-053: the dialog's contents are kept in the
  tab for 10 minutes and the dialog opens again after the sign-in; the person
  presses Activate again.
- **The longest activation on the give form** is a free field from 1 to 24,
  empty for the setting's value. The form cannot read settings yet (row 7), so
  it does not show the current limit; the server refuses a number above it in
  words.
- **The give form's "you do not hold" hint** now leaves out permissions a
  scoped assignment would not give, as the server does.
- **Mock cast.** The spec gives `maya` "an eligible `security` assignment".
  People exist in Iglu only once they have signed in, so the demo gives the role
  to a mock Entra group for the on-call rota (`mock.OnCallGroup`) that only
  Maya's account holds. It is given once per database
  (`roles.GiveEligibleOnce`, marked in `first_start_imports`), so an admin who
  removes it in the demo does not get it back at the next start. Her custom
  `team_lead` role needs Iglu groups (row 11).
- The browser tests' clean-up helper waited for a removal by its notice, which
  an earlier removal was still showing; with several leftovers it raced. It now
  waits for the row to go.

## D-060: Your own permissions on Profile (§4.1)

- **Row 10f is three slices**: your own permissions (10f1), the admin directory
  with session revocation (10f2) and Check access (10f3). They share nothing but
  the explanation wording, and each is a screen of its own.
- **One wording.** `roles.Grant.How` writes "via role `admin` (inherits
  `helpdesk`), assigned to Entra group …, scope global", the spec's example.
  `Authorize` uses it for "Allowed: …", and `GET /api/me/permissions` returns it
  as `how` beside the same facts as fields, so screens do not parse a sentence.
- **Who can ask.** Anyone signed in. A GitHub session gets an empty answer,
  because roles count only with Microsoft (D-040); so does someone with no role.
- **The admin account rule.** Someone whose roles the rule switched off gets an
  empty list and a `note` that says why and what to do. Without it the person
  would see a role on the assignments list and nothing on Profile.
- **The emergency admin list** is its own `principal_type`, `emergency_list`, so
  the page can say where the role came from. It is never a stored assignment.
- **The tree** on Profile is category, then permission, then each way it is
  held: the role, the role it is inherited from, who it was given to and its
  scope. Categories are closed at first; an admin holds about 60 permissions and
  Profile has other sections. The section is headed **What you can do** and
  appears only for someone who holds something or has the note.
- **A group is named by its Entra Object ID**, as on the assignments list
  (D-054), until Iglu can look names up.
- **An eligible role that is not active** gives nothing, so it is not in the
  tree; it is under **Roles you can activate** on the same page.

## D-061: The admin directory (§4.1)

- **Who is in it.** Everyone who has signed in with Microsoft and holds a role
  that gives something: given to them, through an Entra group their account is
  in, or from the emergency admin list. Iglu learns a group's members only when
  they sign in, so a member who never has is not listed; the page says so.
  Suspended people and people whose Microsoft account is disabled cannot use a
  role and are left out. Ended assignments are left out.
- **Roles that are not on right now are listed, and marked.** A just-in-time
  role shows **Only when activated** or **Active until**; a role the admin
  account rule switches off shows **Not in effect**. The spec says "every
  account with any admin-class permission"; someone reviewing who can
  administer Iglu needs these people too.
- **How each role is held**: given directly, through an Entra group (by Object
  ID, D-054) or from the emergency list, with the roles it inherits, its scope
  and its end date. Iglu groups arrive with row 11.
- **Identity provider** is the list of providers the person can sign in with.
- **Active admin sessions** are the person's live sessions signed in with
  Microsoft, since roles count only there (D-040, D-044), judged by the same
  limits as the Profile session list.
- **Last admin action** comes from the audit log, which does not exist yet.
  The directory shows when an admin session was last used instead (issue #59).
- **Revoke sessions** ends every session of the person, whatever they signed
  in with: someone who signs an admin out because the account may be in the
  wrong hands does not want a GitHub session left open. It takes no role away,
  and the dialog says so. It needs `users.suspend`, whose description already
  covers "sign them out everywhere", and a recent sign-in like every admin
  change (D-047). It works for any person, not only one in the directory. A log
  line stands in for the audit event (issue #59).
- **Your own row has no button.** Profile already has sign-out for your own
  sessions; the API does not refuse it, since it harms nobody else.
- **Scope.** The admin gate asks for the permission for the whole organisation
  (as for every `/api/admin` route so far), so a helpdesk role limited to some
  cost centres cannot sign people out yet. Scoped user actions come with the
  Users admin area.

## D-062: Check access (§4.1)

- **The question** is a person, a permission and, optionally, the person the
  action would be done to. That last one stands for the spec's "resource Z":
  today a resource sits in the organisation by its owner's cost centre, so a
  person is the only kind there is. Igloos and groups join when they exist.
  With nobody named, the question is about the whole organisation, which a
  role limited to some cost centres does not cover; the form says so.
- **The answer** is what `Authorize` would say in a session of that person
  signed in with Microsoft right now, in the same words (D-060). Someone with
  no Microsoft account is told roles count only in such a session; someone
  suspended is told they cannot sign in. A just-in-time role counts only if it
  is active now.
- **Who may ask.** `roles.read`. It is a question asked with `POST`, and it
  changes nothing, so it is the one `/api/admin` request that is not `GET` and
  does not ask for a recent sign-in (D-047). The gate names it; any other new
  route still asks.
- **Finding the person** uses the search made for giving a role (D-054). It
  needed `roles.assign`; it now needs `roles.read`, or Check access would work
  only for people who can give roles. This loosens an earlier choice of mine:
  someone who can read roles can now search active people with a Microsoft
  account by name and sign-in name. They already see the names and sign-in
  names of everyone who holds a role, and every built-in role that reads roles
  also holds `users.read`.
- **Every query is to be audited** (spec). A log line stands in until the audit
  log exists (issue #59).

## D-063: Suspending by hand (§4)

- **Three routes**, as spec §28 names them: `POST /api/admin/users/{id}/suspend`,
  `/reinstate` and `/signout`, each needing `users.suspend` and a recent sign-in.
  `/signout` does what `POST /api/admin/admins/{user}/revoke-sessions` does; the
  spec lists both, so both exist.
- **Scope, at last.** The admin gate asked for every permission for the whole
  organisation (D-061). For a route with a person in its path it now asks for
  the permission in that person's cost centre, so a `helpdesk` role limited to
  some cost centres reaches its own people and nobody else. An id that names
  nobody belongs to no cost centre: a limited role is refused (403) without
  learning whether the person exists, and a role for the whole organisation
  gets 404. This covers `revoke-sessions` too.
- **Not yourself.** The spec is silent; an admin who locks themselves out by
  mistake needs someone else to undo it, so it is refused (409).
- **`MIN_ADMINS`.** Suspending someone who can use the admin role is refused
  when it would leave fewer than `admins.min_admins` (spec §4.1), counted as
  for removing an assignment (D-050), under the same lock.
- **No check of what the person holds.** A helpdesk person can suspend an admin
  or a security officer, as the spec's permission says; `MIN_ADMINS` and the
  emergency list are the safety net. The emergency list is not protected from
  suspension: a suspended person on it cannot sign in. Reinstating needs any
  other holder of `users.suspend`.
- **By hand outranks the provider.** Suspending someone a provider already
  suspended marks them as suspended by a person, so the provider vouching
  again does not readmit them (D-035). The reverse is refused: someone only a
  provider suspended is not reinstated by hand (409), because their next
  verified sign-in does that and nothing else would be true.
- **No reason field** yet. It belongs on the audit event (issue #59); a log
  line stands in.
- Suspension still only ends sessions and refuses sign-ins (D-035).

## D-064: The list of people for the admin area (§28)

- **`GET /api/admin/users`** needs `users.read` and answers with up to 50
  people by name, plus `more` when there are others. No paging: the screen
  asks the admin to narrow the search, which is what they would do anyway.
  `q` matches part of a name or of the sign-in name of any account, `status`
  is `active` or `suspended`.
- **Scope.** Someone who holds `users.read` only for some cost centres gets
  the people in those cost centres and nobody else. The admin gate lets a
  list like this through when the permission is held for any part of the
  organisation (`reachLists`), and the query does the narrowing. A person with
  no cost centre is seen only by roles for the whole organisation.
- **What a row says:** name, status, who suspended them (`person` or
  `provider`), department, job title, cost centre, last sign-in and their
  accounts. Sessions are not listed here; counting them per row costs a
  permission check each (D-061), and the person's own page can show them.
- **`can_suspend`** is worked out per row from the caller's `users.suspend`
  and its scope, false for the caller's own row, so the screen shows buttons
  only where they would work. The routes check again.

## D-065: The Users screen and the admin area's navigation (§4, §29)

- **Navigation.** The admin area now has more than one part, so a row of
  links sits under the Admin mode bar on every `/admin` page: **Roles &
  admins** (for `roles.read`) and **Users** (for `users.read`). The **Admin**
  link in the top bar shows for either permission and opens the first part the
  person can read. Settings joins this row with row 7; if the row outgrows a
  phone's width it becomes a menu then.
- **One list, searched as you type** (300 ms after the last key), with a status
  filter. The list on screen stays while the next one loads, so it does not
  flicker. 50 people at most, with a line saying so (D-064).
- **Buttons in a row are plain**, with the red only on the confirming button
  in the dialog: twenty red buttons down a page say nothing.
- **Suspend asks first; Reinstate does not.** Suspending interrupts a person's
  work. Reinstating is undone by suspending again, and the notice says what
  happened.
- **Someone a provider suspended has no Reinstate button**, and a line says
  how they come back (D-063).
- **Your own row has no buttons** (D-061, D-063).
- A person's sessions are still not shown to an admin; noted in STATUS.

## D-066: Reading settings over the API (§5.7, §28)

- **Two routes, as the spec lists them.** `GET /api/admin/settings/registry`
  serves the definitions from `internal/registry` and the 27 categories in
  dashboard order; `GET /api/admin/settings?category=` serves the global values.
  An unknown category is a 422, not an empty list, so a typo is noticed.
- **Who may read.** Both need `system.read` ("see the platform's state"), the
  permission every admin-class role inherits from `viewer`. The definitions are
  fixed in code and hold no values, so holding `system.read` for any cost
  centre opens them. The values describe the whole platform (tenant, proxy
  ranges, admin rules), so they need it for the whole organisation.
- **A sensitive setting's value is never served**; who changed it and when
  still are. No setting is sensitive yet, so the rule is tested on the function
  that builds the response.
- **`changed`** means the value in force is not the built-in default, compared
  as JSON values. A stored value equal to the default is not "changed".
- **`differs_from_seed`** is true when the environment still names a
  first-start value for the setting and the value in force is no longer it. The
  server remembers the seeds it read at start; with no variable set there is
  nothing to differ from.
- **A stored value that no longer passes validation is not shown as in
  force**: the default is, as `settings.Load` already applies it.
- **`updated_by` is the person's name**, absent for a first-start value.
- **`four_eyes` is reported per definition now**; nothing enforces it until
  change approval (§13.1, P1). Until then a change applies at once, as role
  changes do (D-038), and row 7b records how.
- **Not yet:** per-group values and `/settings/{key}/usage` (row 11), history
  (§13.2), and System's bootstrap values, which come with the screens (7c).

## D-067: Changing settings over the API (§5.7, §28)

- **`PATCH /api/admin/settings`** takes `{"changes":[{"key","value"}|{"key","reset":true}]}`,
  1 to 100 of them, and needs `settings.manage` (held by `admin`, for the whole
  organisation only) and a recent sign-in (D-047).
- **All or none.** Every change is checked against its definition first. If any
  is refused nothing is stored, and the 422 lists the reason for each refused
  key in `details`. The changes are stored in one transaction, so a reviewed
  set is never half in force.
- **In force at once.** The spec routes four-eyes settings through a change
  request (§13.1), which is P1. Until then every change applies immediately, as
  role changes do (D-038); the definitions already say which settings will need
  a second person. The answer has `applied`; `change_request` joins it then.
- **Reset** deletes the stored value, so the built-in default applies and later
  changes to that default reach the deployment.
- **Who and when** are stored with each value. The audit log entry comes with
  the audit log (issue #59).
- **Two changes are refused because they would lock admins out**, with 409:
  an admin account rule (`admins.admin_upn_pattern`) that the person's own
  Microsoft account does not match, and a list of sign-in providers without
  Microsoft, where roles count (D-040). Undoing either would need the emergency
  list and a restart. Someone who wants a rule for separate admin accounts
  signs in with such an account and sets it from there.
- **No version check between two admins editing at once:** the last change
  wins, and each value shows who made it. Change requests will order them.
- **Other server instances** pick a change up at their next reload (seconds),
  as before.

## D-068: The Settings screen, browsing (§5.7, §29)

- **Third part of the admin area**, after Roles & admins and Users, shown to
  anyone with `system.read`. `/admin/settings/<category>` is the address, so a
  category can be linked to.
- **All 27 categories are listed from the start**, as the spec orders them,
  with the number of settings beside those that have any. Most are empty until
  their features are built and say so. Settings opens on the first category
  that has something in it.
- **On a phone the categories are one choice above the list**, not 27 links to
  scroll past.
- **A search looks in every category** (name, key, description, category name)
  and each result says where it lives. The two filters from the spec, "Only
  changed" and "Only two-person approval", narrow a category or a search.
- **Values are shown in words**: On and Off, "None" for an empty list, "Not
  set" for an empty text, the unit after a number, "Hidden" for a sensitive
  value. The default is shown only when the value differs from it.
- **"Four-eyes" is worded "Two-person approval"** on screen.
- **Badges:** Changed, Differs from environment seed, Two-person approval, when
  a restart is needed, and where else the setting can be set (per group, per
  person, per igloo) once such settings exist.
- **Read-only in this slice**; editing is row 7c2. "Overridden in N policies"
  and history wait for policies and §13.2; catalogue links and "Export this
  category" for the catalogues and §13.4.

## D-069: Changing settings on the Settings screen (§5.7, §29)

- **Changes are collected, reviewed, then saved in one request.** Someone with
  `settings.manage` gets a Change button on each setting. It opens that
  setting's control in a dialog; "Add to changes" puts the change in a list
  that stays in the browser. A bar at the bottom counts the unsaved changes and
  offers Discard and Review changes. The review lists each change as From and
  To, and Save sends them all in one `PATCH`, so they apply together or not at
  all (D-067).
- **The control follows the type:** a checkbox for on and off, a choice for one
  of several, checkboxes for a list of allowed values, a text box for the rest.
- **Numbers are judged in the browser** (whole, within the limits) as they are
  added. Every other rule is the server's: what it refuses is shown in the
  review beside the change it refused, and nothing is saved.
- **Entering the value in force is not a change**, and entering the default for
  a changed setting becomes a reset. "Reset to default" is offered only for a
  setting that has been changed.
- **A change that is not saved yet** shows on its row as "New value … Not
  saved", with Undo, and can be changed again.
- **When the server asks for a fresh sign-in**, the unsaved changes are kept
  the same way as a role draft (D-053) and come back once, for the person to
  review and save.
- **A sensitive setting is typed blind**: its value in force is never sent to
  the browser, so the box starts empty and says so. None exists yet.
- **Leaving with unsaved changes** asks first (D-621, #68).


## D-070: Settings → System, the values from the environment (§5.7)

- **`GET /api/admin/settings/system`** lists what Iglu takes from its
  environment: a name, a label, a line of help and whether it is set. It needs
  `system.read` for the whole organisation, like the setting values.
- **"Masked" means never served.** The server keeps only whether each value was
  set when it started; the values do not reach the API package, so no reader,
  log or bug there can show one. The screen says "Hidden" with a "Set in
  environment" badge, or "Not set". This holds for the plain ones too (the
  address, mock mode): one rule, nothing to get wrong.
- **The list is the values the server reads today:** the address, the
  database, the encryption keys, the two sign-in secrets, the emergency admin
  list, `ROLE_MAP`, mock mode and plain HTTP. Listener addresses, TLS
  certificate paths and break-glass join in the change that makes the server
  read them; until then the listener is fixed in code.
- **Shown under the System category**, below its registry settings, and left
  out while a search or a filter is on, since those are about settings that
  can be changed.

## D-071: Stored groups and how they nest (§5.1)

- **Row 11 is built in slices**, listed in STATUS: stored groups, members and
  external links, the Groups API, role assignments through groups, the Groups
  screens, policy fields in the registry, stored policies, the entitlements
  merge with its explanation map, `validate_settings`, the policy editor, user
  overrides, and access requests with temporary grants.
- **`internal/groups`** owns groups. This first slice stores a group's name,
  description, cost centre, owners and parents. Budget, alert thresholds and
  priority (§14, §12.9) get their columns with those features.
- **Names are 1 to 80 characters and unique whatever the case.**
- **At least one owner** for every group that is not built in; owners must be
  people Iglu knows. A person who owns a group cannot be deleted from the
  database until the group has another owner.
- **"Maximum depth of 5" is counted in groups**: All Staff → Technology →
  Quant Developers → Rates → Swaps is the deepest chain. A change is judged
  by the longest chain that passes through the changed group, above and below.
- **A loop is refused with the loop spelled out** by group name.
- **`Everyone` is written from code at every start** and cannot be changed,
  deleted or nested: it already holds every person, so a parent or a child
  would mean nothing. What it grants is changed through its policies.
- **A group with groups nested under it cannot be deleted**; move or delete
  those first.
- **A change carries the version the caller read** and replaces the whole
  group, like a role (D-048).
- **One lock for all group changes** (a Postgres advisory lock), so the name,
  loop and depth checks see the groups they will join. Groups number in the
  hundreds at most, so every check loads them all.

## D-072: Group members and links to external groups (§5.1, §5.3)

- **Only members added by hand are stored.** Members through a linked Entra
  group or GitHub team are read from `external_groups` each time, which
  sign-in and the 15-minute token refresh already keep current. So there is
  no copy to fall out of step, and the spec's `source` column is not needed:
  a row in `group_members` is always a direct member. `review_status` comes
  with access reviews (§13.3, P1).
- **A link counts only through an account that is switched on.** When a
  provider refuses an account's refresh, the account is disabled and the
  groups it carried stop counting at once.
- **A link names the provider's permanent id**: the Entra object ID (stored in
  one spelling) or the GitHub team's numeric ID, never a name or a slug, which
  can be renamed or reused. This is what `external_groups` stores. A lookup by
  name can come with the screens.
- **A membership past its end is ignored, not deleted**, until the person is
  added again, which replaces the end.
- **Adding people is all or none**, at most 1,000 at a time.
- **Removing takes away only a membership added by hand.** Someone who is a
  member through a link stays until the link is removed, as the spec says.
- **`Everyone` holds every person** and takes no members or links.
- **A group's members are listed with every way they belong**: direct, via
  which link, and inherited from which groups below.
- **`groups.Of(person)`** is step 1 of the entitlements merge: the built-in
  groups, the groups the person belongs to themselves, and every group above.
  Access reviews (P1) will add "removed by a review" to what is ignored.

## D-073: Reading groups through the API (§5.1, §28)

- **Three read routes first**: `GET /api/admin/groups`, `/groups/{group}` and
  `/groups/{group}/members`. Changing groups comes in the next slice.
- **`groups.read` is checked against the group itself**: its cost centre and
  its own id. A role for one cost centre reads that cost centre's groups; a
  group with no cost centre, and `Everyone`, need a role for the whole
  organisation.
- **The list shows only the groups the caller's role reaches**, like the
  people list, and opens for anyone who holds `groups.read` somewhere.
- **A group that does not exist answers 404 only to a role for the whole
  organisation.** Anyone else gets the same 403 as for a group outside their
  part, so the answer does not tell them which ids exist.
- **One group comes with its links; members are a separate list**, each with
  every way they belong (direct, via which link, inherited from which groups).
  Members are not paged yet (a `shortcut:` in the code).
- **A role scoped to named groups** already opens those groups one by one, but
  not the list, and cannot be given yet. Both arrive with role assignments
  through groups (STATUS row 11c).

## D-074: Creating, changing and deleting groups through the API (§5.1, §28)

- **`POST /api/admin/groups`, `PATCH` and `DELETE /api/admin/groups/{group}`**
  need `groups.manage` and a recent sign-in, like every admin change. `PATCH`
  names the version it read and leaves alone what its body leaves out.
- **A new group is checked against the cost centre in its body.** A role for
  one cost centre creates groups in that cost centre only; a group with no
  cost centre needs a role for the whole organisation.
- **Moving a group to another cost centre needs `groups.manage` for both**,
  so nobody moves a group into or out of the part they manage.
- **Putting a group under another, or taking it out, needs `groups.manage`
  for that other group too.** Nesting gives the members what the parent
  grants, and leaving lifts what the parent restricts (§5.1: a child cannot
  remove an inherited restriction), so both are the parent's manager's call.
  A parent that does not exist is refused the same way for a partly scoped
  role, so ids cannot be probed.
- **Refusals**: 409 `name_taken`, `stale`, `builtin_group`, `has_children`;
  422 `invalid`, `no_owner`, `unknown_owner`, `unknown_parent`,
  `builtin_parent`, `cycle`, `too_deep`.
- **Group changes are written to the server log** until the audit log exists
  (§21), as role changes are.
- **Owners are replaced through `PATCH`** for now; the `/owners`, `/members`
  and `/external-links` routes, and what a group's owners may do without an
  admin role, are the next slices (STATUS rows 11b3 to 11b5).

## D-075: Adding, importing and removing group members through the API (§5.1, §28)

- **Three routes, all needing `groups.members.manage` for the group** and a
  recent sign-in: `POST /groups/{group}/members` (people by id, all or none),
  `POST /groups/{group}/members/import` and
  `DELETE /groups/{group}/members/{user}`.
- **One import route serves the pasted list and the CSV file.** `list` splits
  at line ends, commas, semicolons and spaces. `csv` reads the first column
  and skips a first row whose first cell is a heading such as `upn` or
  `email`; other columns are ignored.
- **An entry is a UPN, an email address or a GitHub login**, matched whatever
  the case against people's email and their logins at every provider,
  including an account that is switched off (it still names the person).
- **The validation preview is the same call without `apply`.** Each entry
  comes back as `ok`, `already_member`, `duplicate`, `not_found` or
  `ambiguous`. With `apply`, the people that matched are added and the rest
  are skipped, so three unknown names do not block a file of five hundred.
  The preview needs the recent sign-in too, as every admin `POST` does.
- **Someone who has not signed in yet is `not_found`.** Pending members
  (§4.2) are a later tier; the status is where they will show.
- **One end date for the whole import**, as for adding by hand. A date per
  row can come with a second CSV column if it is asked for.
- **A name that matches two people is `ambiguous` and skipped**, never
  guessed.

## D-076: Group owners and external links through the API (§5.1, §28)

- **`PUT /groups/{group}/owners`** replaces the owners as a whole and names
  the version it read, like `PATCH`. It exists because the spec lists
  `/owners`; `PATCH` can still replace them along with other fields.
- **`POST /groups/{group}/external-links`** and
  **`DELETE /groups/{group}/external-links/{provider}/{ref}`** add and
  remove a link. A link is named by its provider and the provider's
  permanent id, so it needs no id of its own.
- **All three need `groups.manage`, not `groups.members.manage`.** A link
  admits everyone who holds an outside group, now and later, which is a
  change to what the group is, not to who was added to it.
- **An Entra object ID is taken in any case** when a link is removed, as when
  it is added.

## D-077: What a group's owners may do without an admin role (§5.1)

The spec says owners of a parent group "can view child groups, but can edit
them only if they also own them", and does not say what editing covers.

- **An owner sees** the groups they own and every group below those: the
  group, its links and its members. The groups list shows them just these.
- **An owner manages the members** of a group they own themselves: adding by
  hand, importing a list or a CSV file, removing. A group below that they do
  not own is seen, not edited.
- **What the group is stays with `groups.manage`**: its name, cost centre,
  parents, owners, links to external groups, and deleting it. Nesting and
  links decide what many people get at once, and an owner replacing the
  owners could lock IT's choice of owners out. This is the simplest reading
  that keeps owners useful; widening it later is one line per operation.
- **Owning counts only in a session signed in with Microsoft**, like an admin
  role, and adding or removing members needs a recent sign-in. The admin
  account rule (`ADMIN_UPN_PATTERN`) does not apply: owners are ordinary
  staff accounts.
- **Every other admin route stays closed** to someone who only owns groups.

## D-078: Roles given to Iglu groups (§4.1, §5.1)

The spec lets a role be given to a user, an Iglu group or an Entra group, and
says a group's members include those of its children. It does not say which
kinds of membership count for a role.

- **Who the role reaches**: people added to the group by hand whose membership
  has not ended, people who hold an Entra group the group is linked to (by a
  Microsoft account that is switched on), and the same for every group nested
  under it. A role given to a child does not reach the parent's members.
- **Membership through a GitHub team never gives a role.** Admin permissions
  count only in a Microsoft session (D-044), and a GitHub team is managed
  outside the organisation's directory, so it is left out even where the person
  also has a Microsoft account.
- **One place decides**: the SQL function `role_groups_of(person)`, used by
  the four queries that ask who holds a role. A change to group membership
  counts at the next request; nothing is cached.
- **Refused**: a group that does not exist (422 `invalid`); a built-in group,
  since `Everyone` would make the role everyone's (422 `invalid`); a group the
  giver counts in, including a group above their own, as with Entra groups
  (403 `forbidden`).
- **Putting people into a group that holds a role is giving the role.** So
  adding members (by hand or by an applied import), linking an Entra group, and
  nesting a group under one that holds a role, or under a group below it, need
  `roles.assign` and everything those roles give, as giving them directly would
  (403 `forbidden`). Nobody puts themselves in that way: not by adding
  themselves, linking an Entra group they hold or nesting a group they are in.
  Without this, `groups.members.manage` or a group's owner could hand out any
  role an admin had given the group. Groups no role reaches are unaffected, so
  owners keep staffing ordinary groups. Taking people out, previews and GitHub
  links give nothing and stay as they were. The check runs just before the
  change rather than in its transaction (a `shortcut:` in `roles.MayJoin`).
- **A group that holds a role cannot be deleted** (409 `has_roles`). An
  assignment names its principal by id in a text column, without a foreign
  key, so a deleted group would leave an assignment that points at nothing.
  Taking the roles away first is one more step and leaves a record of it.
- **The fewest-admins guard** (`admins.min_admins`) runs when a group is changed or
  deleted, a member or link is taken out, and an access review removes a membership
  (#78). It counts the admins before and after inside the change's transaction. A
  sign-in is never refused for it: what Entra says about someone's groups holds.

## D-079: Roles scoped to Iglu groups (§4.1)

The spec gives the scope `{"type":"groups","group_ids":[…],"include_descendants":true}`
and says it covers the users who are members of those groups and the groups
themselves, "including nested groups". It does not say what
`include_descendants: false` leaves out.

- **Without descendants** a scope covers the named groups and the people in
  them directly. **With descendants** it also covers every group below and
  their people. This is the plain reading of the flag; the spec's "including
  nested groups" is the case with the flag on.
- **Who is in a group, for a scope**: people added by hand whose membership
  has not ended, and people who hold a linked Entra group or GitHub team by an
  account that is switched on (SQL `member_groups_of`). GitHub counts here,
  unlike for holding a role (D-078): a scope only says whom a role acts on.
- **Giving a group-scoped role**: the groups must exist and not be
  `Everyone` (use the whole organisation; 422 `invalid`). The giver must hold
  each permission for each group, and, with descendants, for whatever lies
  below: a giver scoped to a group alone cannot give it with descendants, nor
  a group below it. A giver scoped to cost centres cannot give group scopes.
- **Lists**: a group-scoped `users.read` or `groups.read` opens the Users and
  Groups lists, showing only what the scope covers.
- **Changing a group** is checked against the groups it is under now; being
  put under another needs `groups.manage` there as before (D-074).
- `shortcut:` the Users list works out who may be suspended with one query per
  person listed (at most 50).

## D-080: The Give-role screen for Iglu groups (§4.1, §29)

- **Holder**: "An Iglu group" sits between "A person" and "An Entra group" and
  is picked from the groups the admin can read. `Everyone` is not offered: the
  server refuses it as a holder and as a scope (D-078, D-079).
- **Scope**: one "Where it counts" choice (whole organisation, some groups,
  some cost centres) replaces the cost-centre checkbox, since there are now
  three kinds. Groups are ticked in a checklist, with "Include the groups
  below" as a separate box.
- **Names**: the Assignments list, the admin directory and the form name
  groups from `GET /api/admin/groups`. Without `groups.read`, or while it
  loads, they say "2 groups" or "Through a group" rather than show ids. The
  API keeps sending ids only, so nothing new is exposed to someone who
  cannot read groups.

## D-081: Admin → Groups screens, read-only first (§5.1, §29)

- **Split**: row 11d is two PRs. 11d1 is the list and a group's page; 11d2
  adds members (by hand, pasted list or CSV with the preview from D-075) and
  removes them. Each is a coherent screen on its own.
- **Members**: one row per person, with every way they are in the group as
  plain sentences ("Added by Carol Clark, ends …", "Through Entra group X",
  "In Lab, below this group"), since §5.1 asks for direct, external and
  inherited membership to be told apart and one person can be in several ways.
- **Everyone**: its page says that every person is a member and lists nobody,
  rather than paging through the whole directory.
- **Search** is in the browser, by name or cost centre, like Users: the list is
  already limited to the groups the reader can see.
- **Navigation**: "Groups" sits in the admin sections for `groups.read`.
  Owners without a role can open `/admin/groups` (the API lets them, D-077),
  but nothing links there for them yet; that entry point is row 11d3.

## D-082: Managing a group's members from its page (§5.1, §29)

- **Whether to offer it**: `GET /api/admin/groups/{group}` carries
  `can_manage_members`, decided as the member routes decide
  (`groups.members.manage` for the group, or owning it) and always false for a
  built-in group. The browser cannot tell owning from the permissions list, and
  the server stays the only judge: the routes still check every change.
- **One form for a list and a CSV file**: both go to the import route (D-075).
  Picking a file puts its text in the box and reads it as CSV, so the person
  sees exactly what is sent. Adding one person is a list of one; there is no
  separate people picker.
- **Preview first, always**: the only way to add is from a preview, and editing
  the list, the file or the end date drops the preview. The button says how
  many people it adds.
- **Removing** is offered only for memberships added by hand, and confirmed. The
  dialog says when the person stays a member through a link or a group below.
- **Step-up**: a stale sign-in opens the sign-in-again dialog; the typed list is
  not kept (a `shortcut:` comment in `GroupMembers.tsx`).
- **Dialogs** space their fields with the body's grid gap (one change in the
  design system's dialog), as forms with several fields now appear in them.

## D-083: Owners without a role find Groups from the Admin link (§5.1)

- `GET /api/me` carries `owns_groups`, from the same check that opens the
  Groups routes to owners (D-077): a Microsoft session whose person owns a
  group. Like `permissions`, it only decides what the screens show.
- Such a person gets the **Admin** link and, in the admin area, only the Groups
  section. The admin-mode bar stays for sessions that hold admin permissions:
  owning a group is not admin mode.
- The link keeps the name "Admin" rather than "Groups", so the top bar reads the
  same for everyone who reaches the admin area.

## D-084: Policy fields in the registry (§5.2, §5.6, §5.7)

- **Keys** are the §5.2 block and field names joined by a dot, such as
  `igloos.max_running_igloos` and `features.file_download`, so the policy editor
  and the spec read the same. (§5.7's example `igloos.max_running` is only an
  example.)
- **Scopes**: every policy field also has global scope (the firm-wide value
  before any policy, step 2 of §5.7) and user-override scope; the fields chosen
  in the new-igloo dialog also have igloo scope. So they appear in Admin →
  Settings under their category.
- **Defaults grant nothing**: zero, off, `none`, empty. A person with no policy
  has no access (§5.1). Lifetime and idle stop default to 30 days and 60 minutes,
  because for them 0 means no limit.
- **Zero means no limit** is a flag on the definition (`ZeroIsUnlimited`), only
  with merge max, so the merge in 11g treats 0 as the largest value.
- **Enum order**: `Allowed` lists values from least to most permissive, or for a
  requirement (merge `strictest`) from least to most strict. Merges compare
  positions in that list.
- **Requirements**: `audit.command_audit`, `audit.session_recording` and
  `hygiene.secret_scanning` merge to the strictest value. `budget.hard_budget_stop`
  merges with OR, as §5.3 says for booleans.
- **Control** follows §5.6: terminal, extensions, command audit and secret
  scanning are advisory; the rest here are hard. The README table is generated
  between markers by `make generate`, and a test fails when it is stale.
- **Ceilings** (§5.3 step 5) are declared with the merge in 11g, where they are
  read.
- **Split**: plain fields in two PRs (11e1, 11e2); fields with object values
  (data access rules, download approval and the like) in 11e3 with the object
  validators they need.

## D-085: The other plain policy fields (§5.2)

- **Collaboration keys** follow the block name: `collab.collaboration`,
  `collab.audience`, `collab.pair_terminal`, `collab.max_minutes` (§12.19 writes
  them as `collaboration.*`; §5.2's block is `collab`). `collab.max_minutes`
  keeps the spec's default of 240.
- **GPU order** is `none < shared < mig < dedicated`: a MIG slice is a reserved
  share of one GPU, so it sits between sharing a GPU and owning a whole one.
  (§5.2 lists the values in another order without ranking them.)
- **Repo patterns**: empty means every repository the person can see (§5.2), so
  the field carries `EmptyMeansAll` and an empty list wins a union. It opens
  nothing alone: `source.providers` defaults to none.
- **Saving**: `archive_after_days` keeps the spec's 14 and 0 means never;
  `archive_retention_days` defaults to 90 and 0 means for ever.
  `autosave_interval_hours` merges with max like every number (§5.3), 0 being off.
- **`ai.mcp_logs`** is a requirement (logging is imposed), so it merges to the
  strictest value.
- **Booleans that lock** (`packages.package_config_locked`) merge with OR as §5.3
  says for booleans: any policy that locks, locks.
- **Left for 11e3**, because their values are objects, ranges or preferences
  rather than permissions: `workspace.default_app` and the VM size ranges,
  `hosting.ports` and `hosting.max_days`, and the whole `learning` block.

## D-086: Policy fields with object values, and preferences (§5.2, §5.3)

- **Objects in the registry**: an object declares its parts. `Fields` are fixed
  keys (backup retention, VM sizes, `hosting.max_days`), each declared like a
  setting with its own type, unit and merge rule; unknown keys are refused.
  `Values` with `KeyPattern` is an object with free keys of one value type
  (`runtimes.allowed`: language name → versions). `Item` declares the objects of
  a list (`learning.required_tutorials`). The object merges part by part
  (`fieldwise`), as §5.3 says for nested objects.
- **Preferences** (`workspace.default_app`, `runtimes.defaults`,
  `code_quality.profile`) suggest rather than grant, so a new merge rule,
  `preference`: the person's override wins, and among policies the one attached
  to the group nearest the person. The spec names no rule for them; this is the
  simplest that lets a team choose its own default without anyone gaining access.
  A preference can never open anything: the allowed list (`workspace.apps`,
  `runtimes.allowed`) still decides.
- **VM size ranges** are one object `workspace.vm_sizes` with ceilings for cores,
  memory and disk, each merging with max, apart from the container ceilings.
- **`hosting.ports`** is a list of ports or ranges (`1024-65535`, `8888`), each
  1 to 65535, merging with union; §24.5 writes one range as a string, and a list
  lets two policies add up. Iglu's own ports stay excluded whatever is listed.
- **Backups**: `backup.schedule` orders `off < weekly < daily` (more backups, more
  storage) and merges to the most permissive; retention counts merge with max.
  They sit in Cluster, backup & DR, where the spec puts backup schedules.
- **Requirements and minimums**: `code_quality.mode` (`off < warn < enforce`) is a
  requirement, merging to the strictest, and advisory, like the secret-scanning
  hooks (§5.6). `learning.recert_days` merges with min (the shortest period
  applies) and 0 means never, so the merge in 11g must skip zeros.
  `required_tutorials` items union by `id`; for a tutorial named twice the
  earliest due date applies.
- **Learning** sits in General, where §5.7's table puts onboarding and learning;
  so Settings now opens on General.
- **Editing in Settings**: objects are shown in words and edited as JSON text for
  now, with the server checking every part; part-by-part forms come with the
  policy editor (#88).
- **Left for 11e3b and 11e3c**: `data_access` and `data_access_restrict` (§8.3),
  `download_approval` (§16), and the `defaults` block.

## D-087: Data access rules and download approval as policy fields (§8.3, §16.1)

- **Keys**: `data.data_access`, `data.data_access_restrict`,
  `data.download_from_drives` (the `data` block of §5.2) and
  `features.download_approval` (it sits beside `file_download` in §5.2).
- **Rules are kept apart**: a new merge rule, `rules`, for `data_access` and
  `data_access_restrict`. §8.3 says grant rules stay separate per source (any
  rule whose conditions are met may be used) and restrict entries cap every
  matching rule, so a rule's parts have no merge of their own. 11g applies it.
- **Restrict entries have no global value and no override**: the field's only
  scope is `policy`. Admin → Settings now lists and writes only settings with a
  value for everyone (`Definition.Global`); the registry endpoint still serves
  every definition for the policy editor.
- **Selectors** are checked for shape: one or more `slug:`, `tag:`, `env:`,
  `class:` or `type:` terms joined by `&`, each value lower case. Whether a
  source exists, and the rule that a restricted source matches only by slug, are
  checked when entitlements are worked out (11g), since sources change.
- **Hours** take the form `Mon-Fri 07:00-20:00` (one day or a range, then a
  24-hour window), read in the display time zone.
- **Approvers** are `group_owners`, `line_manager`, `role:<name>`,
  `group:<id>` or `user:<id>`, one per entry, so §16.1's `users:[...]` becomes
  one `user:` entry each and the list unions.
- **Download approval merges** as §16.1 says: approvers and blocked types union,
  `min_approvals` max (1 or 2), `self_approve_below_kb` min (0 = never, which
  is also the strictest), `dlp_scan` strictest (`off < secrets <
  secrets_and_patterns`); sizes, link life and uses max; booleans OR. Its
  default is the spec's example with `dlp_scan: secrets`; it opens nothing,
  since `file_download` defaults to off.

## D-088: The defaults block (§5.2)

- **One field, `defaults.dialog`**: an object with one part for each policy
  field the new-igloo dialog picks (those with igloo scope), keyed by the
  field's own key (`igloos.cores`, `workspace.apps`) and checked like that
  field. The parts are built from the fields in code, so a new dialog field
  gets its default part without another declaration. Data access rules are
  left out: the dialog picks data sources, not rules.
- **Merge**: part by part, each a preference (D-086): the person's override,
  then the policy of the nearest group. A default grants nothing.
- **Within the entitlement** (§5.2: "must lie within the entitlement") is
  checked where the dialog's values are, by `validate_settings` (row 11h): a
  default beyond what the person may have is not offered, rather than refused
  when a policy is saved, since the same policy applies to people with
  different entitlements.

## D-089: Stored policies (§5.1)

- **Package and tables**: `internal/policies`; `policies(id, name, description,
  kind, fields, is_builtin, version, …)` and `group_policies(group_id,
  policy_id)` as §27 names them. The values column is `fields`: registry key →
  value, holding only the fields the policy sets, each checked against the
  registry on save. A field without policy scope is refused.
- **Kind rules**: a restrict policy caps, so it cannot hold suggestions
  (preference fields, the defaults block) or grant rules (`data.data_access`);
  `data.data_access_restrict` exists only in restrict policies (§8.3).
  Everything else may be in either.
- **Names** follow groups: 1 to 80 characters, unique whatever the case;
  descriptions at most 500 characters. Changes carry the version the caller
  read, and a stale one is refused.
- **`no-access`** is written the first time the server starts, grants nothing,
  and is attached to `Everyone` then. It cannot be changed or deleted, but it
  can be taken off `Everyone` and stays off across restarts ("admins can change
  what Everyone grants": by attaching other policies, or detaching this one).
- **Delete** refuses a policy still attached to a group; deleting a group takes
  its attachments with it.
- **Applied straight away in P0**: four-eyes change requests (§13.1) and the
  version history table (§13.2) are P1. Until then a change applies at once and
  the version number counts changes, which the explanation map can already name.
- **Split**: 11f1 the store and service (this), 11f2 attaching policies to
  groups, 11f3 the policies API.

## D-090: Attaching policies to groups (§5.1)

- `Attach(group, policy)` puts a policy on a group; attaching it again changes
  nothing. `Detach` takes it off, and says so when it was not attached.
  `OfGroup` lists the policies on the group itself; those reaching it from
  groups above are worked out with entitlements (11g).
- Any group may carry any policy, `Everyone` included: §5.1 lets admins change
  what Everyone grants, and a restrict policy on Everyone is a firm-wide ceiling.
- A missing group is `group_not_found` and a missing policy `not_found`, so the
  API can say which one was wrong.
- Who may attach is the API's call (11f3): attaching is a policy change, so it
  will need `policies.propose` (§4.1) and, from P1, a change request (§13.1).


## D-091: The policies API (§5.1, §28)

- **Routes**: `GET/POST /api/admin/policies`, `GET/PUT/DELETE
  /api/admin/policies/{policy}`, `GET/POST /api/admin/groups/{group}/policies`
  and `DELETE /api/admin/groups/{group}/policies/{policy}`. `PUT` replaces the
  whole policy (a policy is one bundle of values, so a partial change would
  leave the reader guessing what else is set) and names the version it read.
- **Who may**: both permissions are scopeable (§4.1), but a policy has no place
  in the organisation of its own: it holds the same values wherever it is
  attached. So reading policies needs `policies.read` anywhere (like the
  settings registry), and writing one needs `policies.propose` for the whole
  organisation, since a change reaches every group that carries it, now or
  later. Attaching and detaching are checked against the group, so a role for
  one cost centre puts existing policies on that cost centre's groups. A
  group's list of policies needs `policies.read` for the group.
- **Errors** follow the groups and roles API: `stale`, `builtin_policy`,
  `name_taken`, `attached` (409); `invalid`, `invalid_field`, `wrong_kind`
  (422, the last two with `details.field`); `not_found` for a missing policy or
  group and `not_attached` (404).
- **Applied at once in P0**, as D-089 says; from P1 these calls return a change
  request (§13.1, §28).

## D-092: The entitlements merge (§5.3, §5.7)

- **Package**: `internal/entitlements`. `Compute(definitions, input)` is pure:
  it takes the global values, the person's grant and restrict policies (each
  with the group it came through and how far above the person's own group
  that is) and the ceilings, and returns every policy field's value with the
  steps behind it. Reading these from the database, caching and the API are
  11g4.
- **Grants replace the global value.** The global value is what a person gets
  when no grant sets the field; grants then merge among themselves by the
  field's rule. Merging grants with the global value instead would make an
  empty repository list (every repository) win every union, and would stop a
  group's policy from setting a smaller default than the firm's. For an object
  with fixed parts, a part no grant sets keeps the global or default part.
- **Caps** (restrict policies, then ceilings) use the opposite rule: OR and
  AND become AND, max and min become min, union and intersect become
  intersect, enums take the less permissive value, and requirements (merge
  `strictest`) stay the strictest, so a restriction can raise them. A cap never
  adds an object part the grants left out. Ceilings cap numbers and enums only
  (and those parts of objects), as §5.1 says.
- **Zero means no limit** counts 0 as the largest number in every comparison,
  so `learning.recert_days` (merge min, 0 = never) skips zeros. **Empty means
  all** makes an empty list win a union and lose nothing in an intersection.
- **Preferences** come from the nearest group's policy (smallest depth, then
  group and policy name); caps leave them alone. User overrides (11j) will
  come first.
- **Explanation**: each field keeps its steps (default, global, each grant,
  each restriction, the ceiling) with the value each offered and whether it
  moved the result; the deciding step is the last that moved it. Objects are
  explained as a whole.
- **Data access rules** are collected from every grant and restrict policy;
  applying restrict entries to matching rules (§8.3) is 11g2, marked with a
  `shortcut:` comment.

## D-093: Cross-field rules (§5.3 step 6)

- After restrictions and ceilings, three rules keep a feature from opening a way
  round file transfer: `sync.local_ide = ssh_gateway` needs `features.file_upload`
  and `features.file_download` both `on`; `features.export` and
  `hosting.local_forward` need `features.file_download = on` (§5.3 names them
  "the same", and `approval` is not `on`, since both bypass the approval step).
  Otherwise the field is set to off with the reason "would bypass file transfer
  controls", which the explanation map shows as a `rule` step.
- **Data access restrict entries** (§8.3) apply to the grant rules whose sources
  match. A selector such as `class:restricted` can only be compared with a rule
  such as `tag:market-data` through the sources both cover, and data sources are
  P1 (§8). So entitlements collect restrict entries next to the rules, and
  applying them lands with data sources; STATUS.md lists the gap.

## D-094: Stored global ceilings (§5.3 step 5, §5.7)

- **Apart from the global value**: §5.7's example ("global 2 → policy 4 →
  ceiling 6") and D-092 make the global value and the ceiling two different
  things, so ceilings get their own table, `setting_ceilings`, shaped like
  `settings`. A setting without a row has no ceiling.
- **Which settings**: global settings that policies also set and that are a
  number or an enum, or an object with number or enum parts (the ceiling then
  caps those parts). Not switches, lists or suggestions: §5.1 says ceilings
  cap "every numeric or enum value".
- **One API**: a change in `PATCH /api/admin/settings` with `"ceiling": true`
  sets or (with `reset`) removes the ceiling, in the same all-or-nothing batch
  as value changes, under `settings.manage` and step-up. Values carry
  `ceiling`, definitions `has_ceiling`. Four-eyes approval for ceilings
  (§13.1) comes with change requests in P1.
- **Read fresh**: `settings.Ceilings` reads the database, like `Values`, and
  leaves out a stored ceiling that is no longer valid; 11g4 caches it with the
  rest of a person's entitlements.
- **Split**: 11g3a store and API (this), 11g3b showing and editing ceilings in
  Admin → Settings.

## D-095: Ceilings in Admin → Settings (§5.7)

- **Beside the value**: a setting that can have a ceiling shows a "Ceiling" line
  next to its value ("No ceiling" when there is none) and a "Set ceiling" or
  "Change ceiling" button for people with `settings.manage`. Readers without it
  see the line only when a ceiling is set.
- **The same dialog and draft**: the ceiling is edited in the setting's own
  control, titled "<label>: ceiling", starting from the ceiling in force or, if
  none, the value. "Remove ceiling" takes it away. The change waits in the
  same draft as value changes, under `<key>#ceiling`, so a value change and a
  ceiling change to one setting are reviewed, undone and saved apart, and both
  survive a step-up sign-in. A ceiling equal to the one in force, or removing
  none, leaves nothing to save.
- **Refusals**: the server names refused changes by key, so a refusal shows on
  every change to that setting in the review.

## D-096: Entitlements from the database and `GET /api/entitlements` (§5.3)

- **Which groups**: the groups a person is in (`member_groups_of`: hand-added
  memberships that have not ended, and Entra or GitHub links; GitHub counts
  here, as it does for scopes, because §5.3 step 1 names external links), every
  group above them, and `Everyone`. Memberships removed by an access review
  come with access reviews (§13).
- **Depth**: a group a person is in is 0, each level up adds 1, and `Everyone`
  counts as 6, farther than any nesting (five deep at most, D-071). Depth only
  decides suggestions (preferences), where the nearest group wins, so a
  group's suggestion beats the organisation-wide one.
- **Once per policy**: a policy on several of a person's groups counts once,
  through the nearest (then the group name), so lists of rules are not
  doubled and the explanation names one group.
- **Stale fields**: a stored policy field that has left the registry or no
  longer passes its check is skipped, like a stale stored setting, rather
  than failing everyone's entitlements.
- **API**: `GET /api/entitlements` serves the signed-in person only, needs no
  permission, and lists every policy field by key with its steps (the
  explanation map); the last step that changed the value decided it. User
  overrides (11j) and temporary grants (11k) join the steps when they land.
- **Split**: computed on every request here; the per-person cache with
  `LISTEN/NOTIFY` invalidation is 11g5.

## D-097: Entitlements cached per person, dropped on every change (§5.3, §26)

- **Notices from triggers**: statement-level triggers on every table that
  entitlements read send `pg_notify('iglu_entitlements', table)`. A trigger
  cannot be forgotten by a new code path the way an explicit notify call can,
  and Postgres sends notices only on commit.
- **Drop everything**: any notice drops every cached entry on every instance.
  Changes to groups, policies and settings are rare next to reads, so working
  out which people a change touches is not worth its risk. Sign-ins touch
  `identities` and `external_groups` too; a flush is cheap.
- **Never staler than the database**: entries are kept only while the
  listener is connected; while it is down or reconnecting (waits from 1 s to
  1 min) every call reads fresh. A result worked out across a flush is not
  kept. An entry also ends when the first of the person's memberships ends
  (an end date fires no trigger), and after 5 minutes at most.
- **Shared result**: callers get the cached map itself and must not change it.

## D-098: `validate_settings` (§5.4)

- **One rule for "within"**: a chosen value is within the entitlement when
  capping it by the entitlement, as a restrict policy would (D-092), leaves it
  unchanged. That gives §5.4's rules from each field's merge: a switch on only
  if entitled, numbers up to the entitled maximum (0 meaning no limit only
  when the entitlement is), lists a subset, enums at or below the entitled
  level, and a requirement never below it. An object keyed by name (VM sizes,
  runtimes) keeps only names the entitlement has. A value beyond is a
  `not_entitled` violation and is clamped to that cap.
- **Data access rules**: a rule is kept only when the entitlement holds the
  same rule; matching narrower rules needs data sources (§8.3, P1).
- **Left out**: a setting not chosen starts from the policy's dialog default
  (`defaults.dialog`, D-088) held within the entitlement, without a
  violation, or else from the entitlement itself.
- **Other refusals**: a key that is not an igloo setting is `unknown`; a value
  the field does not take is `invalid` and replaced by the entitlement.
- **Cross-field rules** are not applied to igloo settings: of the fields they
  involve only file upload and download are igloo settings. The gateway,
  export and local forwarding must check the igloo's own file transfer
  settings when they are built (#101).
- **Dry run**: `POST /api/igloos/validate-settings` answers for the signed-in
  person with every igloo setting normalised and the violations, and changes
  nothing. Capacity, cost and budget estimates join it with those features
  (§6). At most 200 settings per call.

## D-099: The policy editor (§5.2)

- **Fields from the registry**: `GET /api/admin/policies/fields` serves the
  definitions with policy scope under `policies.read` (for any part of the
  organisation), since the whole registry needs `system.read` for the whole
  organisation. Both answer with the same `SettingsRegistry` shape.
- **One field at a time**: the editor lists only the fields a policy sets, and
  "Add a field" offers the rest by category. Each value is edited in the same
  control as Admin → Settings, objects still as JSON (#88). Advisory fields
  carry an "Advisory" badge (§5.6).
- **Saved whole**: create sends the draft; save sends it with the version read
  (a stale version is refused); the editor shows the server's reason beside
  the name, the description or the field it names. Name and description
  refusals now name their field.
- **Delete** is offered only for a policy on no group, since the server
  refuses the rest. Built-in policies are read-only.
- **Sign-in again**: the draft is kept across a step-up sign-in and checked
  again on return, like role and settings drafts.
- **Split**: 11i1 the list and editor, 11i2 attaching on a group's page with
  its effective settings, 11i3 per-group values in Admin → Settings.

## D-100: Policies and Effective settings on a group's page (§5.1, §5.7)

- **What "effective" means for a group**: what a member gets through that
  group alone: its own policies, those of every group above it and
  Everyone's, merged as for a person (D-092, D-096), with global values and
  ceilings. A person in other groups too may get more; the page says so.
  Served by `GET /api/admin/groups/{group}/effective-settings` under
  `policies.read` for the group, in the same shape as `/api/entitlements`.
- **Listed**: only the fields a policy, ceiling or rule decides, each with
  where its value came from ("Granted by Quant v4, through Technology"); the
  defaults and global values are in Admin → Settings.
- **Attach and take off** on the group page for holders of
  `policies.propose`; the server checks it against the group. People
  without `policies.read` for the group (an owner without a role) do not see
  the section.
- **Users affected** per value (§5.7's table) comes with 11i3, where the
  table lists groups for one setting.

## D-101: Per-group values on a setting (§5.7)

- **Where**: a folded **Per-group values** list under each policy-scoped
  setting in Admin → Settings, opened on demand, since Settings is one list
  and has no page per setting. Shown to holders of `policies.read`.
- **Rows**: one per policy attached to a group itself that sets the field,
  by group name. "Users affected" counts active people the policy reaches
  through that group: members (hand-added or linked) of the group and of
  every group below it, by the same `member_groups_of` rule entitlements
  use; every active person for Everyone. It does not subtract people for
  whom a nearer policy decides the value: that is what Effective settings
  and the explanation map are for.
- **Add a value for a group**: `POST /api/admin/settings/{key}/group-values`.
  If a policy on the group sets the field already, the dialog offers it and
  the value goes there (versioned, so a change made in between is refused).
  Otherwise Iglu creates `<group> · <setting label>` (cut to 80 characters)
  holding only the value, as a grant policy unless the field belongs only in
  restrict policies, and attaches it in one transaction. Putting the value in
  another attached policy that does not set the field yet is done in the
  policy editor. Needs `policies.propose` for the whole organisation, like
  creating a policy. "One change request" in the spec becomes one
  transaction until change requests arrive in P1 (D-089).
- **Count cost**: `UsersReachedBy` calls `member_groups_of` once per person
  (`shortcut:` comment in the query); fine to a few thousand people.

## D-102: User overrides (§5.1, §5.3)

- **Where an override sits in the merge.** §5.3 lists it after grants and
  before restrictions, but §5.1 says only an override or a temporary grant
  can loosen an inherited restriction for one person, and §5.7's resolution
  order puts it after "policies" and before the ceiling clamp. Two of three
  agree, so an override comes after every policy, restrictions included, and
  only the global ceilings and cross-field rules come after it. An override
  that could not loosen a restriction would be of little use.
- **It sets, not merges.** Each field it names takes the override's value,
  even a lower one; an object keeps the parts it leaves out. Lists replace
  the person's list rather than adding to it, so an admin can also narrow one
  person's access.
- **One per person**, replaced as a whole with a version check, like
  policies. Fields must be registry fields with `user_override` scope and
  pass their check; a reason (1 to 500 characters) is required; an end date,
  if given, must be in the future. Fields that later leave the registry or
  fail a tightened check are skipped in the merge, as for policies.
- **Ending**: an override past its end stops counting at once; the cache
  entry ends with it (no trigger fires on time passing). It stays listed,
  marked not active, until someone removes it, so the record is kept.
- **Permissions**: `policies.read` to read and `policies.propose` to change,
  checked against the person's part of the organisation (`{user}` in the
  path); there is no separate override permission in §4.1. Four-eyes
  approval waits for change requests in P1 (D-089).
- **Explanation**: a step with layer `override` carrying the reason.
- **Split**: 11j1 is storage, merge and API; 11j2 is the screen (D-103).

## D-103: The overrides screen (§5.1)

- **Admin → Overrides**, beside Policies, rather than a section on a
  person's page: Admin → Users is one list with no page per person yet,
  and an override is edited like a policy. The nav entry needs
  `policies.read`.
- **The editor** reuses the policy editor's field list (now `FieldList`),
  offering only fields with `user_override` scope. The person is found
  among active people who have signed in (`users.read`), as in Admin →
  Users.
- **End date** is a calendar day: the override counts until the last
  second of that day in the admin's time zone. An empty date means no end.
- **Removing** asks first, since the person loses what it gave at once.
- **Kept across a sign-in**: like the policy editor, the unsaved override
  comes back after a step-up sign-in, checked again before use.

## D-104: Access requests and temporary grants (§5.5)

- **What can be requested**: one policy field per request, among those an
  override can set (`user_override` scope), except preferences, requirements
  (`strictest`) and data source rules, which have their own requests (§8).
  The value is checked against the registry. One open request per person and
  field (409 `duplicate`); the requester can withdraw it.
- **Duration**: whole days, 1 to the global setting `access_requests.max_days`
  (default 30, at most 365), in Admins & roles → Access requests.
- **Routing**: "owners of the user's groups" are the owners of the groups the
  person is in directly or through a linked Entra group or GitHub team, not of
  groups above them. They may decide at once. Holders of
  `access_requests.decide` for the requester's part of the organisation may
  decide once two business days have passed since the request, or at once
  when no active person other than the requester owns any of their groups.
  Before that helpdesk is refused with 403 `not_routed`, so the owners really
  are first. Business days skip Saturdays and Sundays in the server's time
  zone; a request made at a weekend counts from Monday 00:00. Public holidays
  count as business days: the spec names no calendar, and one can be a setting
  if a firm asks for it.
- **Who counts**: like admin roles and group ownership elsewhere, both count
  only in a Microsoft session. A decision needs a recent sign-in (step-up).
  Requesters never decide their own requests (§33, separation of duties),
  checked in the service whatever the role.
- **The grant** is written in the same transaction as the approval, ending at
  approval time plus the days. In the merge it comes after the override and
  before the global ceilings (§5.7 order; like D-102 it can loosen a
  restriction for one person), and merges with the current value by the
  field's grant rule, so it never takes anything away. The explanation step
  is `temporary_grant`, with the justification as its reason. A notify
  trigger on `grants` flushes the cache, and a cached entry ends at the first
  grant's end.
- **Later**: the 24 h warning, notices, audit events and igloo reconcile
  wait for notifications, the audit log and igloos (#108); a log line stands
  in for the audit event meanwhile.

## D-105: Where people request access (§5.5)

- **Profile → What you can use** until the new-igloo dialog exists (§6):
  the spec puts the effective-policy table, lock icons and access requests
  on the profile too (§29), so they start there. The dialog will reuse the
  same lock rule and Request access form.
- **What is listed**: only fields a person can request
  (`GET /api/me/access-requests/fields`, the D-104 rule), grouped by
  category and collapsed, each with its value and, from the explanation
  map, where it came from. The full table of every entitlement waits for
  the igloo dialog.
- **Locked** means the value opens nothing: off, the first choice, an empty
  list or a number of 0, except where the registry says 0 is no limit or an
  empty list allows everything (now sent as `zero_is_unlimited` and
  `empty_means_all` on setting definitions). Request access is offered on
  every row, since a person may need more of something they have.
- **The form** uses the settings control for the value (starting from the
  current value), a justification and a number of days, which defaults to 7
  or the setting's maximum if lower.
- **Withdraw** acts at once without asking: nothing is lost, and the person
  can ask again.

## D-106: Where deciders find access requests (§5.5)

- **A Requests page** (`/requests`) with a **Requests** link in the top bar,
  shown to people who own a group or hold `access_requests.decide` anywhere.
  It is not under Admin: group owners decide without any admin role, and
  admin mode (§2.5) is for acting on the system, not answering colleagues.
- **The list** is exactly what `GET /api/access-requests` returns: the
  requests the caller may decide now. A request waiting for a group owner
  does not show to helpdesk until it escalates, so nobody sees a button the
  server would refuse. Escalated requests carry a "With helpdesk" badge.
- **Approve and Deny** both open a short dialog with an optional note, so
  the requester hears why; deny uses the danger button. A Microsoft session
  that needs step-up is sent through it and the decision resumes afterwards,
  as for role activation.
- shortcut: the link is decided from the flags `/api/me` already has; a
  holder of `access_requests.decide` with nothing to decide still sees the
  link and an empty "Nothing to decide" page. Count badges wait for
  notifications (#108).

## D-107: The audit store and its chain (§21, §21.1)

- **Row 12 in five PRs:** 12a the store, chain, data keys and verification; 12b
  recording what identity, roles, groups, policies, overrides, access requests and
  settings already do; 12c the API (filters, CSV and JSON export, verify); 12d
  Admin → Audit; 12e retention with checkpoints and archive, the nightly verify and
  the JSONL file sink. Erasure, export and the purge job are §21.1 screens that
  come with privacy (P1); 12a lays the data keys they need.
- **The hash covers the stored row**, ciphertexts included, as canonical JSON:
  fixed field order, UTC time to the microsecond, `details_json` re-encoded with
  sorted keys and numbers as written (jsonb reorders keys). So shredding a key
  never changes a hash, and the same bytes verify after a round trip. `id`,
  `prev_hash` and `hash` are outside the body; order is `id`, and the first row
  links to 32 zero bytes.
- **One chain:** `Record` takes `pg_advisory_xact_lock` on a fixed key, reads the
  last hash and inserts, inside the caller's transaction, so an event is written
  with the change it records or not at all. A batch with one malformed event
  writes nothing.
- **Append-only twice over:** a trigger refuses `UPDATE` and `TRUNCATE` for
  everyone, and `docs/ops/audit-grants.sql` leaves the app's login role only
  `SELECT` and `INSERT` (checked by hand against Postgres: insert works through
  the identity column, update and delete are refused). Retention (12e) will delete
  as the owner.
- **Data keys:** 32 random bytes per person in `user_data_keys`, sealed by the
  keyring and bound to the user ID, made on first use; personal fields are sealed
  with that key through the same AES-256-GCM format, bound to the column name.
  The row cascades with the user, so deleting a person shreds their audit fields.
- **UPN lookups:** HMAC-SHA-256 of the lower-case UPN under a server key stored
  sealed in `server_keys` (made on first use), so the index survives keyring
  rotation and the UPN is never stored.
- **No foreign keys** from `audit_events` to `users`: an audit row must outlive
  the person it names, and `ON DELETE SET NULL` would be an update.

## D-108: Recording identity and role events (§21)

- **12b split:** 12b1 identity, users and roles (this); 12b2 groups, policies,
  overrides, access requests and settings.
- **Written after the change**, in a transaction of its own, by one helper
  (`Server.record`), not yet inside each service's transaction as §21 asks.
  A failed write is logged with the event's action, target and actor, so it is
  never silent; a crash between the change and the event loses the event.
  shortcut, issue #113: move each event into its change's transaction (done in D-971).
- **The actor** is the session's person: name, UPN (the Microsoft e-mail; D-187 is
  what keeps a GitHub sign-in from replacing it),
  provider, the roles they hold at that moment, IP and user agent. The session
  is named by `SessionRef`: the first 8 bytes in hex of the stored token hash,
  which tells sessions apart but cannot be turned back into the cookie or the
  stored hash.
- **Failed sign-ins** carry only the provider and a fixed reason code, never the
  provider's own error text, and no IP: personal fields are sealed with the
  actor's data key, and a failed sign-in has no known actor.
- **Refusals** (403, 404, 409) record nothing yet; blocked attempts that the
  spec names (barriers) are recorded with their own features.
- **Not yet recorded:** sessions that end by timeout (they end lazily on the next
  check) and break-glass use, which has no feature yet; both come with the
  session reaper and break-glass work.

## D-109: Recording control-plane events (§21)

- One event per change, written as in D-108: groups, members, owners, links,
  policies, attachments, per-group values, overrides, access requests and
  settings.
- **Before and after:** a setting event carries both values (or ceilings), read
  just before and after the change; a sensitive setting's values are written as
  `masked`. A policy or override event carries the whole of it as it now stands,
  so the one before it in the log is the "before". Members are named by user ID.
- **An approval is the grant:** `access_request.decide` with `status: approved`
  and `grant_expires_at` records the temporary grant; there is no separate grant
  event.
- **Free text the person wrote** (override reason, justification, decision note)
  is kept as written: it is the record of why. Names stay out of details.

## D-110: The audit API (§21)

- **Routes** as §26 names them: `GET /api/admin/audit`, `/export`, `/verify`.
  Reading and verifying need `audit.read`, exporting `audit.export`; both are
  global-only (§4.1).
- **Paging is keyset**, newest first by `id` with `before`, so a page is cheap
  however long the log. The newest-first and oldest-first searches are two
  queries, not one with a computed `ORDER BY`, so each walks the primary key.
- **Filters:** `actor` (user ID) and `actor_upn` (through the HMAC index, since
  names are sealed and cannot be searched); `action` is a prefix with LIKE
  wildcards escaped; `q` searches `details_json` as text, any case. Free text
  cannot reach names, IPs or browsers, which are sealed.
- **Exports stream** page by page, oldest first, never whole in memory. CSV
  cells that would start a formula (`= + - @`, tab, CR) are prefixed with `'`.
  Each export is recorded as `audit.export` with its filters; a UPN filter is
  recorded only as `given`.
- **Shredded actors** read `Former user #<first 8 of the ID>`; Iglu's own events
  read `Iglu`, failed sign-ins `Unknown`.
- shortcut: no size cap on an export and no rate limit beyond the global one;
  revisit with retention (12e) when the log can be years long.

## D-111: The Audit log screen, and a fixed key for mock mode (§21)

- **Admin → Audit log** at `/admin/audit`, shown in the admin nav with `audit.read`.
  The filters are a form whose values live in the address, so a search survives a
  reload and can be shared. Local dates are turned into `from` (start of day) and
  `to` (start of the day after, exclusive). The less-used fields (sign-in name,
  target, details text) sit in the same grid. They wrap into one column on a phone.
- **Export links** carry the same filters and show only with `audit.export`. They
  are plain links, so the browser downloads the file with the session cookie.
- **Unreadable keys don't break the log.** If the keyring can't open a person's data
  key, their events list as `Unreadable #<id>`. If one field can't be opened with
  the current data key (the person was shredded and came back, so they have a new
  key), the event shows them as `Former user #<id>`. Before this, either case failed
  the whole page with a 500. Events are still written in that case, with the person's
  id but without their name, address and browser, and the server logs
  `audit.key_unreadable` (#117).
- **Mock mode uses a fixed, published key** (SHA-256 of a constant) in place of
  a random one per start. The database outlives the process, and audit data keys
  sealed in one demo run must open in the next. Mock mode holds no real secrets, so
  this replaces the "key that dies with the process" choices in D-027 and D-034
  for mock mode only. Real deployments still refuse to start without
  `IGLU_ENC_KEYS`.

## D-112: The audit file sink and the nightly chain check (§21)

- **Split.** Row 12e became 12e1 (this: file sink and nightly check) and 12e2
  (retention, with checkpoints and an archive).
- **What a line holds.** A line is the stored row with the sealed fields (name,
  address, browser) and the UPN index left out, and the hashes in hex. A plain copy of
  personal fields outside the database would survive crypto-shredding (§21.1), so it
  is never written. A SIEM correlates by user ID. The hashes let anyone check the
  copy against the chain.
- **Tailing, not hooking.** The sink reads committed rows after the last ID it wrote,
  every five seconds. It never writes from inside `Record`, where a rolled-back
  transaction would leave a line for an event that never happened. On start it reads
  the last line of today's file, or else of the newest dated file. With neither, it
  copies the whole log. Each page is written and synced in one go, and a line cut
  short by a crash is skipped, so a crash can repeat lines but never lose one.
- **Rotation** happens at the first write of a new UTC day:
  `audit.jsonl` → `audit-YYYY-MM-DD.jsonl`. Iglu deletes no files: retention is
  the SIEM's.
- **One instance per path.** Instances don't coordinate over a file. The README says
  to give each its own path.
- **The nightly check** runs at about 03:00 UTC. It skips the check when an
  `audit.verify` event already exists for that UTC day, so several instances check
  once between them. A very rare race may check twice, which is harmless. The result
  is recorded as `audit.verify`: `success` with `checked`, or `failure` with
  `broken_at`. The alert is an error log line until notifications land (#119).
- **`AUDIT_LOG_FILE`** keeps the spec's name, without the `IGLU_` prefix. It must be
  an absolute path in a folder that exists, and Iglu refuses to start otherwise.

## D-113: Audit retention, checkpoints and archives (§21)

- **Settings.** `AUDIT_RETENTION_DAYS` is the spec's name, default 2555, at least
  30. The spec names no setting for the archive's location, so
  `AUDIT_ARCHIVE_DIR` is added. Without it nothing is purged, and Iglu warns at
  startup. Purging with no archive would lose events, so it is never done.
- **No DELETE for the app.** The app's database user still has no `DELETE` on
  `audit_events`. It purges through `audit_purge(upto)`, a `SECURITY DEFINER`
  function owned by the table owner. The function deletes only up to an
  `audit.checkpoint` that names `upto`, and refuses rows newer than 30 days. A
  compromised app can still forge a checkpoint (it holds the key), but it cannot
  quietly remove recent events.
- **Order.** The purge runs nightly, after the chain check, on the instance that ran
  the check, and only when the chain was whole. Its steps:
  1. Take a transaction-level try-lock, so only one instance purges.
  2. Read the expired prefix of the chain, at most 100,000 rows: every row before
     the first one that is not expired, so clock skew can't leave a gap.
  3. Write and sync the archive file.
  4. Record the checkpoint (under the chain lock) and call `audit_purge`.
  5. Commit.

  If the commit fails, the rows stay and the file is written again under the same
  name next time.
- **The checkpoint** records `last_id`, `last_hash`, `count`, `archive`,
  `archive_sha256`, and an HMAC-SHA256 `signature` over them. The HMAC uses a new
  server key, `audit.checkpoint`, sealed by the keyring like the UPN index key. HMAC
  rather than a public-key signature: only Iglu checks it, and it needs no new key
  management. `Verify` starts at the newest checkpoint before the first remaining
  row. It breaks at that row if the checkpoint is missing, its signature fails or its
  hash differs.
- **Archives** hold every stored field (ciphertexts in base64), so each line's hash
  can be recomputed. `iglu-admin verify-audit-archive` checks a file's own chain
  and prints both end links for comparing by hand. Iglu never deletes archive files.
- **Settings screen.** §21.1's Privacy & records screen, which sets retention per
  data type, comes with the privacy work (P1). Until then the environment value
  governs the audit log.

## D-114: In-app notifications (§22)

- **Store.** `notifications` holds one row per person per notice, with the columns
  §22 names; `notification_mutes` holds muted kinds. Kinds are dotted strings listed
  in `internal/notify`, each with a label and whether it is critical. A critical kind
  cannot be muted and its notices arrive whatever a person muted. Suspended and
  offboarded people are skipped when a notice is sent.
- **Links stay inside Iglu.** A link is empty or a path that starts with exactly one
  `/`, checked in code and by a `CHECK`, so a notice can never send someone off-site.
- **Sent after the change.** A notice is written after the change that caused it, in
  its own statement. If it fails, the error is logged and the change stands: a lost
  notice is better than refusing a decision because the bell could not be updated.
- **Who hears what in this slice.**
  - A new access request goes to the owners of the requester's groups (as §5.5
    routes it); with no such owner, to everyone holding `access_requests.decide`
    for the whole organisation, since those are the people it goes to at once.
  - A decision goes to the requester; a denial is a warning.
  - An eligible-role activation goes to holders of `roles.manage`, which only the
    `admin` role gives: §4.1 says it "notifies all admins", and "admin" there is the
    role, not every role holder (an auditor activating would otherwise page every
    helpdesk member). The activator is left out.
  - A broken audit chain goes, as critical, to holders of `audit.read` and
    `alerts.read` (auditors and security, whom §22 names for alerts; admins hold
    `alerts.read` through `security`). The audit package does not know roles, so
    `audit.Log` takes a `Broken` callback that `main` fills in. The alert is raised
    even if recording the failed check fails.
  - "Holds for the whole organisation" means a global grant in effect now
    (`roles.Holders`): an eligible role counts only while activated, and a scoped
    role does not make its holder a recipient of organisation-wide notices.
- **Names in notices.** A notice names a person only where every recipient may see
  that name anyway: deciders see the requester in their queue, admins see who holds
  roles.
- **API.** Every route acts for the signed-in person only: list (newest first,
  cursor `before`, at most 100), mark read (listed ids, or all), list kinds with mute
  state, set a mute. No admin can read another person's notices.
- **Later slices.** 13b adds the bell, the list page and mute settings. 13c adds the
  timed notices: role assignment expiry (7 days and 1 day), the 24 h warning before a
  temporary grant ends and the reminder when an access request escalates after two
  business days ([#108](https://github.com/mchrisgm/iglu-code/issues/108)). Other
  kinds in §22 arrive with the features that cause them.

## D-115: The bell and the Notifications page (§22)

- **One place.** The bell links to a page, `/notifications`, rather than opening a
  dropdown: the list, paging and the mute settings fit one page, work the same at
  360 px, and need no popover focus handling.
- **Count.** The bell asks for the unread count on every page change and every
  minute (`GET /api/notifications?limit=1`). There is no push channel yet; a minute
  is fresh enough for approvals and alerts that have no deadline under an hour. The
  page tells the bell at once when it marks notices read (a window event), so the
  two never disagree on screen. The badge shows at most "9+"; the full count is in
  the bell's accessible name.
- **Reading.** Opening a notice does not mark the page read. Following a notice's
  link marks that notice read; **Mark read** and **Mark all read** do so in place.
- **Muting** sits on the same page as on/off checkboxes worded for the on state; a
  critical kind shows checked and disabled with the reason.
- **Severity** is shown with the existing badge: Warning uses the info tone and
  Critical the danger tone. The warm accent stays reserved for "running".
- **Notice text.** Access request notices say the value in words ("Docker: On, for
  1 day."), as the screens do, instead of raw JSON.

## D-116: Timed notices (§22, §4.1, §5.5)

- **One pass every 15 minutes** (`internal/reminders`) on every instance. Each
  notice is claimed under a key such as `role_assignment:<id>/7d` in
  `notification_reminders`, in the same transaction as the notices, so it goes out
  once however many instances run. A notice that fails to send leaves no claim and
  is tried again on the next pass.
- **Role assignments** (§4.1 "Iglu warns 7 days and 1 day before expiry"): one
  notice when 7 days or fewer remain and one when a day or less remains. They go to
  the person holding a user assignment and to whoever gave the assignment. For an
  assignment to an Iglu or Entra group they go to the giver only: telling every
  member of a large group that a role ends would be noise, and the giver is who can
  renew it. A role given with less than a week left gets the first notice at once.
- **Temporary grants** (§5.5 "an in-app warning 24 h before"): one notice to the
  person once a day or less remains.
- **Escalated requests:** when group owners leave a request for two business days
  (the same `EscalatesAt` the routing uses), everyone holding
  `access_requests.decide` for the whole organisation is told, as a second
  `access_request.pending` notice. A request with no owner to decide went to them
  when it was made, so it is not repeated.
- **Nobody to tell** claims nothing, so a person who gets the role later still
  hears.
- New kinds `role.expiring` and `grant.expiring` can be muted.

## D-117: Proxmox client (§12.1)

- **Checked sources.** The Proxmox VE API wiki page (token header
  `PVEAPIToken=USER@REALM!TOKENID=SECRET`, no CSRF token with API tokens, answers wrapped
  in `data`) and the API schema behind the API viewer (`pve-docs/api-viewer/apidoc.js`,
  Proxmox VE 9) for every call used: clone, config, resize, start, shutdown, snapshot,
  rollback, delete, task status (`status` `running|stopped`, `exitstatus` `OK` on
  success) and `/cluster/resources` (with `plugintype` for storage). The container
  chapter (`chapter-pct`) for bind mounts, and `chapter-pveum` for privileges.
- **One interface, two implementations.** `proxmox.API` with the HTTP `Client` and the
  in-memory `Fake` for mock mode and tests. Calls that start a task return its UPID, and
  `Wait` polls `/nodes/{node}/tasks/{upid}/status` every second for up to 10 minutes; the
  node is read from the UPID. `Configure` takes form values, because each later feature
  sets different container options and a struct per option would only mirror the API.
- **Retries without doing anything twice.** Spec: retry 5xx and connection errors, 3
  tries. Proxmox answers many refusals with 500 (an id already taken, a lock), and a
  repeated POST could clone or start twice. So GET, PUT and DELETE are tried three times
  (backoff 0.5 s, then 1 s) on a 5xx answer or a lost connection; a POST is repeated only
  when the connection was refused, so it cannot have reached Proxmox.
- **Typed errors.** `*proxmox.Error` with `Kind`: Unavailable, Denied (401/403),
  NotFound (404), Invalid (400, with Proxmox's per-field `errors`), Failed (any other
  refusal, with Proxmox's message from the body or status line) and TaskFailed (a task
  whose exit status is not `OK`).
- **Settings.** `cluster.pve_url`, `pve_token_id`, `pve_verify_tls` (default on; turning
  it off needs two-person approval because it exposes the token), `pve_ca_file` (a PEM
  path on the server), `pve_storage`, `pve_pool` (default `iglu`), `pve_vmid_range`
  (default `20000-29999`), all seeded from the spec's `PVE_*` names and applied at
  restart. The token secret stays in the environment as `IGLU_PVE_TOKEN_SECRET`, like the
  other master secrets.
- **Startup.** No `cluster.pve_url`: Iglu runs, logs that no igloo can be created, and
  has no `proxmox` readiness check (a fresh install would otherwise never be ready). Set
  but missing the secret or storage, or a bad id range: Iglu refuses to start. A storage
  that is not `zfspool`, `lvmthin` or `rbd`, or does not exist: refuses to start, naming
  the type. Proxmox unreachable: starts, logs, and `/readyz` reports `proxmox` failing
  (checked at most every 30 s, as §19.1 asks). The Cluster page check comes with that
  page (§15.3).
- **Token privileges** (`scripts/create-proxmox-role.sh`, from each endpoint's permission
  check in the schema): VM.Allocate, VM.Clone, VM.Audit, VM.Config.CPU/Memory/Disk/
  Network/Options, VM.PowerMgmt, VM.Snapshot, VM.Snapshot.Rollback, VM.Backup (D-185),
  Datastore.AllocateSpace, Datastore.Audit, SDN.Use; granted on the pool, the storage and
  the bridge (`/sdn/zones/localnetwork/<bridge>`, the local-bridge path added with
  bridge permission checks in Proxmox VE 8) only, with `privsep 0`.
- **Bind mounts need root.** The schema says non-volume mount points (`mpN` bind
  mounts) can be set by `root@pam` only, which an API token is not. Drive mounts (§8.5)
  will therefore be written by `iglu-hostd` on the node (`pct set`), which already runs as
  root for the host mounts, not through the token.
- **Bind mounts and snapshots, backups, migration** (§12.1 asks to record this):
  `vzdump` never backs up bind mount contents; bind mounts are not managed by the
  storage layer, so save points never include drive contents, and drive mounts carry
  `backup=0`, which keeps them out of the snapshot feature check; a bind mount moves with
  a migration only when marked `shared=1`, which asserts the path exists on every node.
  shortcut: the snapshot-with-bind-mount behaviour is read from the docs and Proxmox's
  container config code paths, not run on a cluster; the admin guide asks operators to
  confirm it, and the first real-cluster test should.
- **Fake.** One node `pve-mock`, storages `local-zfs` (zfspool) and `local` (dir),
  template `9000`, tasks that end after `Delay` (0.3 s in mock mode). It refuses what
  Proxmox refuses: a taken id, starting a template, deleting a running container, an
  unknown snapshot. Firewall rules, rrddata and capacity arrive with their features.

## D-118: Igloo records, container ids and startup recovery (§12.1, §27)

- **The whole `igloos` row now.** Migration `00026` has every column of §27's list,
  with empty defaults for features not built yet, so later slices add behaviour, not
  migrations. Two additions: `status_at` (when the status last changed, which "stuck
  for over 15 minutes" needs) and the `igloo_orphans` table (what the admin page lists).
  `short_id` is generated from `id`, so the container tag `iglu-<short_id>` can never
  drift from the record. Status values are the states of §12.2 and §12.8 plus
  `stopping`, `stopped`, `restoring` and `deleting`, the transitional and resting
  states the actions of §12.6 need.
- **Container ids.** The lowest free id in `cluster.pve_vmid_range`, chosen inside a
  transaction holding a Postgres advisory lock, after asking `/cluster/resources` for
  every guest's id, then written with `vmid IS NULL` as a guard. The unique constraint
  backs it up. Asking Proxmox inside the lock keeps a guest created on the side from
  being reused.
- **Recovery at startup** runs in the background once Proxmox answers, retrying every
  minute, so a Proxmox outage never stops Iglu from starting. Orphans: guests tagged
  `iglu` (tags split on `;`, `,` or space, as Proxmox accepts) whose id no igloo holds.
  They are stored and logged, never deleted. Missing: an igloo with a container id, not
  `queued`, `archived` or already `error`, whose id is not on the cluster. Stuck: in a
  transitional state with `status_at` older than 15 minutes. Both go to `error` with a
  readable reason, an `igloo_events` row and an `igloo.recover` audit event in one
  transaction, and only if the status has not moved on meanwhile. "Reconciled or marked
  error": until the reconcile loop exists (14f) recovery marks them error, and the
  owner's Retry (14g) is the way back.
- **Orphans on the admin page** are served by `GET /api/admin/igloos/orphans`, needing
  `cluster.manage`: they are the cluster's business. The Cluster page (§15.3) will show
  them.
- **Moved to 14g:** the per-igloo lock and `Idempotency-Key`, which only matter once
  there are actions to run.

## D-119: Igloo addresses and the baseline firewall (§7.1, §7.3)

- **Why now.** Provisioning (§12.2 steps 2 and 4) sets a static `net0` and applies the
  firewall. An igloo must never run before it is isolated, so the network comes first,
  as row 14c1, ahead of the provisioning steps (14c2).
- **Settings, not bootstrap.** §5.7 says every upper-case name other than its bootstrap
  list is a setting, so `IGLU_SUBNET`, `PVE_BRIDGE`, `IGLU_GATEWAY_IP` and `IGLU_DNS`
  seed `network.igloo_subnet`, `igloo_bridge`, `igloo_gateway` and `igloo_dns`. The
  registry test that refused any `IGLU_` seed now refuses §5.7's bootstrap names and
  `*_SECRET` instead. The spec names no setting for the address igloos reach Iglu on (the
  internal listener and egress proxy VIP of §15.4); it is `network.iglu_internal_ip`,
  seeded from `INTERNAL_LISTENER_IP`. All five are four-eyes and need a restart; Iglu
  refuses to start with Proxmox connected if they do not fit (IPv4 subnet of at least 8
  addresses without host bits, gateway and Iglu's address inside it).
- **Addresses.** The lowest free address, skipping network, broadcast, gateway, Iglu's
  address and the resolver, under an advisory lock, with the spec's partial unique
  index (`ip_allocations_active`) as the backstop. A first version relied on the index
  and retried; under ten concurrent creates it ran out of retries, so allocation is now
  serialised like container ids. Released addresses cool down for 10 minutes.
- **MAC.** `02:` followed by 5 bytes of SHA-256 of the igloo id: locally administered,
  unicast, stable across restarts, unique in `igloos`.
- **Baseline firewall.** Options `enable=1, ipfilter=1, macfilter=1, policy_in=DROP,
  policy_out=DROP`. Rules: in from Iglu's address to TCP 8080–8089 (§7.3 names the agent
  and workspace-app ports; the agent's `:8081` is in that range); out to Iglu's address
  on TCP 3128 and 8788, and to the resolver on UDP and TCP 53. Comments follow
  `iglu:<igloo-id>:<connection-id>`. Endpoints and fields checked in the Proxmox API
  schema (`/nodes/{node}/lxc/{vmid}/firewall/options`, `/rules`, `/rules/{pos}`; all
  need `VM.Config.Network`, already in the token's role).
- **Applying.** `network.Apply` sets the options, then removes every rule that is not
  wanted, including hand-made ones (§7.3: everything else is dropped), highest position
  first so positions stay valid, and adds what is missing. It reports whether anything
  changed, which the reconcile loop (14f) will audit.
- **Not yet:** the cluster IPSets `iglu_infra` and `iglu_services`, the gateway's
  nftables config and `scripts/verify-network.sh` (§7.2) need the deploy docs; data
  source rules come with §8; hosted-site and SSH rules with §24 and local IDE.

## D-120: The provision queue and its steps (§12.2)

- **Queue.** The queue is the `igloos` table itself: igloos in `queued`, oldest first.
  A worker takes one with `UPDATE … WHERE id = (SELECT … FOR UPDATE SKIP LOCKED)` and
  moves it to `creating` in the same statement, so any number of Iglu instances share
  the queue and never build the same igloo twice. Each instance runs four workers; an
  idle worker looks again every five seconds. Capacity admission (§12.9) and the
  placement scheduler (§15.3) are P1, so for now every queued igloo is built as soon as
  a worker is free, on the node its template container is on (a full clone of a
  local-storage template has to start on that node anyway). Marked `shortcut:` in
  `Provisioner.Run`.
- **Templates.** Provisioning needs to know which container to clone, so the
  `templates` table of §12.7 arrives now, with all its columns. Its key is
  `(id, version)`: `id` names the template, as `igloos.template_id` and the
  `igloos.allowed_templates` policy already do, and several versions of one template
  can exist. Registration (`iglu-admin template register`, with the enrolment key) comes
  with enrolment (14d). Mock mode registers the mock template container 9000 as
  `base 2026.12.1`. A template that is not registered or is `blocked` puts the igloo in
  error before anything is made.
- **Steps.** `address` (container id, then address and MAC), `clone`, `configure`,
  `resize`, `firewall`, then the igloo moves to `starting` and `start`. Afterwards the
  igloo waits in `starting` ("Waiting for the igloo to check in") for enrolment (§12.3,
  14d). `status_detail` names the current step; it does not restart the 15-minute stuck
  timer, which only a status change does.
- **Configure.** Cores, memory, swap (memory / 2, at most 4 GB), `net0`, `onboot=0` and
  the tags `iglu;iglu-<short id>;owner-<first 8 hex of the owner id>`. Hostname
  `iglu-<name>` and the description `Iglu igloo <id> owner <UPN>` are set by the clone.
  The UPN is the Microsoft sign-in name, else the GitHub login.
- **Unprivileged.** Proxmox documents `unprivileged` as "should not be modified
  manually" after creation, and clones inherit it from the template. So instead of
  setting it, provisioning reads the clone's config and refuses a privileged template
  with a readable error. `GET /nodes/{node}/lxc/{vmid}/config` (needs `VM.Audit`, in
  the token's role) is added to the Proxmox client and mock as `Config`.
- **Docker.** Proxmox lets an API token change only the `nesting` feature flag; `keyctl`
  and every other flag are `root@pam`'s alone (checked in pve-container's
  `check_ct_modify_config_perm`). Iglu never runs as `root@pam`, so docker igloos get
  `nesting=1` from Iglu and `keyctl=1` from `iglu-hostd`, which runs as root on the node
  (D-619, [#128](https://github.com/mchrisgm/iglu-code/issues/128)).
  The mock Proxmox refuses those flags the same way. A template that carries feature
  flags has them removed when docker is off; Proxmox allows that for `nesting` only.
- **Failures.** A failed step puts the igloo in `error` with the reason as `error`, an
  `igloo_events` row `provision.failed` with the step, and a log line. Provisioning is
  a system action with no actor, so it writes no audit event; creating, retrying and
  deleting an igloo are audited by their API calls (14g). If the igloo's status moved on
  during the build (for example recovery gave up on it), the build stops quietly.
- **Step durations.** Each step writes `provision.step` with its duration in
  milliseconds. Iglu has no metrics endpoint until §19 (P1); the provision-time
  histogram is built from these events then.
- **`base` snapshot.** §12.2 takes it "after the first successful configure, before
  repo setup". That configure is the agent's (step 7, status `configuring`), so the
  snapshot moves to the agent slice (14e) instead of being taken on a container that
  has not yet enrolled.
- **Recovery.** An igloo still in `creating` is no longer judged "container missing" at
  startup, because its container may not exist yet; if it never gets one, the stuck
  check catches it. The provision queue starts only after this instance's recovery pass.
- **Drive mounts.** Step 2's bind mounts and step 4's host mounts need iglu-hostd and
  drives (§8.5, P1); marked `shortcut:` in the firewall step.

## D-121: The internal CA, the internal listener and enrolment (§12.3)

- **Internal CA.** One ECDSA P-256 CA, valid 10 years, made by the first instance that
  needs it and stored in `internal_ca` (one row) with its private key sealed by
  `IGLU_ENC_KEYS` (context `internal_ca.key_sealed`). Every instance reads the same CA;
  `iglu-admin rotate-keys` reseals its key with the others. The CA can sign leaves only
  (path length 0). Losing the encryption keys means a new CA and rebuilt templates, which
  the encryption-keys guide now says.
- **Listener certificate.** Issued in memory from the CA for Iglu's address on the igloo
  subnet (`network.iglu_internal_ip`, as an IP SAN), valid a year and replaced 30 days
  before it ends, so no certificate file needs handling. TLS 1.3 only: the agent and
  helpers are ours.
- **Listener.** `:8788` bound to `network.iglu_internal_ip` alone, as §2 and §31 ask
  (in mock mode, to `127.0.0.1`). Iglu refuses to start if it cannot bind there, with a
  message saying the address must be one of the host's. It runs the main API's chain
  (request ID, access log, recovery, headers, body limit) through `api.Internal`, with
  no trusted proxies and 60 requests per minute per igloo address (§31: rate-limited
  per igloo).
- **Spec-first, one file.** §28 lists `/internal/*` with the other routes and §3 wants
  every route in `api/openapi.yaml`, but these must never be served on the main origin.
  So they live in `api/openapi.yaml` with the tag `internal`: the main server's
  generator excludes that tag, `internal/internalapi`'s includes only it, and each
  package's route check covers its own half.
- **Enrolment checks.** As §12.3: the key's hash matches the igloo's template version
  and its build ID matches; the calling address (the TCP peer, never a header) and the
  MAC match an igloo in `starting` that has no token yet (the row is locked, so two
  calls cannot both enrol); the call is under 10 minutes after the igloo entered
  `starting`. §12.3 says "of creation"; an igloo can wait in the queue longer than
  that, so the clock starts when its container starts.
- **The agent's certificate pin.** §12.4 pins the agent's self-signed certificate "at
  enrolment" but §12.3's body has only `{mac, enrol_key, template_build_id}`. The agent
  therefore also sends `cert_sha256`, the SHA-256 of its certificate, stored as
  `igloos.agent_cert_fingerprint`. Iglu checks it on every call to the agent (14e).
- **Answer and record.** Success returns a token of 32 random bytes (base64url); only
  its SHA-256 is stored, as with the enrolment key, since both are long random values.
  The igloo moves to `configuring` ("Waiting for the agent") with an `agent.enrolled`
  event and an `igloo.enrol` audit success. Every refusal is a bare 403 "Enrolment
  refused." to the caller, and an `igloo.enrol` audit `denied` with the reason and the
  source address, plus a warning log line. Comparisons of key hash and build ID are
  constant-time.
- **Template registration.** `iglu-admin template register --id --version --vmid
  --build-id --name [--flavour --description --agent-version]` reads the enrolment key
  from stdin (kept out of shell history and the process list), refuses keys under 32
  characters, and stores only its hash. §12.7 puts template changes under change
  approval (§13, P1); until then registration is a host-side command, like key
  rotation. `iglu-admin internal-ca` prints the CA certificate for `build-template.sh`
  to put in the template's trust store.
- **Not yet.** Token rotation on resume and revocation on quarantine come with resume
  (§12.8) and quarantine (§15, P1). Mock mode gets a mock agent that enrols with the
  agent slice (14e).

## D-122: The agent, how Iglu reaches it, and the first configure (§12.4, §12.2)

- **Two tokens, each side keeping only a hash of the one it checks.** §12.3 has Iglu
  keep only the hash of the agent's token, and §12.4 has the agent demand a bearer token
  from Iglu. One token cannot do both: Iglu could not present a token it only has the
  hash of. Enrolment therefore returns two, each 32 random bytes: `token` (the agent
  sends it to Iglu; Iglu keeps its SHA-256) and `control_token` (Iglu sends it to the
  agent; the agent keeps its SHA-256 in `/var/lib/iglu/control.sha256`). Iglu must be
  able to present the control token, so it keeps it sealed with `IGLU_ENC_KEYS` in
  `igloos.agent_control_sealed`, bound to the igloo's id (context
  `igloos.agent_control_sealed:<id>`) so one igloo's cannot be copied to another.
  `iglu-admin rotate-keys` reseals them. A leaked database without the keys gives no
  way into any agent.
- **The agent's checks.** Every call must come from Iglu's address (the TCP peer, the
  host named in `-iglu`, which is `network.iglu_internal_ip`), carry `Authorization:
  Bearer <control token>` (constant-time hash compare) and `X-Iglu-Time` in Unix
  seconds within 60 s either way. TLS 1.3 only. A refusal is a bare 401 and a journal
  line with the reason, never the token.
- **Iglu's check of the agent.** The agent makes a self-signed ECDSA P-256 certificate
  on first boot (kept in `/var/lib/iglu`, root-only, so the pin survives restarts) and
  sends its SHA-256 at enrolment (D-121). Iglu's client accepts exactly that
  certificate (`VerifyConnection`, constant-time compare) and no CA.
- **One contract package.** `internal/agentapi` holds the request and answer types,
  the auth check and Iglu's client, and is imported by both `iglu-agent` and Iglu. The
  agent's API is not in `api/openapi.yaml`, which describes Iglu's own routes; sharing
  one Go package keeps the two ends from drifting, and the internal listener's test
  sends the agent's own `EnrolRequest`.
- **The first configure.** The provision workers, once the queue is empty, take an
  enrolled igloo (`configuring`, "Waiting for the agent"; SKIP LOCKED, claimed by
  setting the detail to "Checking the agent"). Steps, each timed like the build steps:
  `agent` (ask `/status` through the pin until it answers, up to a minute, every 2 s;
  record `agent_version`), `snapshot` (`base`, which Reset restores, §12.6) and then
  `running`. An enrolment wakes the workers. Settings, registries, secrets, data,
  sites, settings sync and repos are pushed in this same pass, before the snapshot, as
  their features land (apply-config in 14e2, repos in row 15 with the `cloning`
  status).
- **Fixed actions so far.** `GET /status` (version, uptime, root file system size and
  use), `POST /heartbeat` and `POST /sync` (`sync(2)`). Every other §12.4 action comes
  with the feature that uses it.
- **Agent flags.** `-iglu` (must be an `https` URL naming Iglu by IP, since that IP is
  the only caller allowed), `-build-id`, `-enrol-key-file` (default
  `/etc/iglu/enrol.key`), `-iface` (default `eth0`, whose MAC identifies the igloo),
  `-state` (default `/var/lib/iglu`). It retries enrolment every 10 s for 11 minutes,
  past the 10-minute window, then exits so systemd shows the failure.
- **Mock mode.** The mock template is registered with a fixed build id and enrolment
  key; a loop enrols every started mock igloo each second through the real `Enrol`
  checks, and Iglu dials a fake agent that answers `/status`.
- **Not yet.** Token rotation on resume and revocation on quarantine (row 17 and P1).

## D-123: What apply-config does in P0 (§12.4)

- **Iglu sends values, the agent picks the files.** `POST /apply-config` takes
  `{file_downloads, file_uploads, sudo}` (unknown fields refused, 64 KB cap). Iglu
  derives them from the igloo's settings: downloads only when `features.file_download`
  is `on` (with `approval` the only way out is the Downloads panel, §16), uploads only
  when `features.file_upload` is `on`, sudo from `features.sudo`.
- **code-server through its config file.** Checked against code-server's
  `src/node/cli.ts`: the YAML config file's `key: true` becomes `--key`, and the flags
  `disable-file-downloads`, `disable-file-uploads`, `disable-telemetry` and
  `disable-update-check` exist. The agent writes `/etc/iglu/code-server.yaml` (0644,
  `bind-addr: 0.0.0.0:8080`, `auth: none`), which the template's `code-server.service`
  names in `CODE_SERVER_CONFIG`. A control that is off is left out rather than written
  as `false`, because code-server would pass `--key=false`.
- **Restart only what changed.** The file is compared byte for byte; code-server is
  restarted (`systemctl restart code-server.service`, a fixed command) only when it
  changes.
- **sudo.** `/etc/sudoers.d/iglu-dev` holds `dev ALL=(ALL:ALL) NOPASSWD: ALL` (0440)
  when on, and is removed when off. Its content is fixed, so it cannot break sudoers.
- **Extensions are left for P1.** VS Code's `extensions.allowed` is an application
  setting the `dev` user can edit in code-server, and the gallery is set through the
  openvsx registry (§9, P1). Without the egress proxy (§7, P1) neither is a control, so
  both come with registries.
- **Settings hash.** After a successful apply, `igloos.settings_hash` is the SHA-256 of
  the JSON sent, for the reconcile loop (14f) to spot drift.
- **Step order.** `agent`, `settings`, `snapshot`, so the `base` snapshot holds the
  applied configuration.

## D-124: The reconcile loop, first slice (§12.5, §5.4)

- **When.** Every 60 s, and at once after any change the entitlements listener hears
  (groups, memberships, policies, overrides, grants, settings: the `iglu_entitlements`
  channel). `entitlements.Service.Changed` wakes the loop; `ents.Run` now starts after
  the hook is set. Templates, catalogues, registries and budgets join the wake list
  with their features.
- **One instance at a time.** A pass holds `pg_try_advisory_xact_lock` on a fixed key;
  another instance skips its pass rather than doing the same work twice. Inside, a
  pool of 8 workers (spec default) takes running igloos; one igloo's failure is logged
  and the rest go on.
- **Settings.** The stored settings go through `entitlements.ValidateSettings`, the
  same pure function as the dry run (§5.4). Only when it reports violations are the
  clamped settings stored (compare-and-set on the old value, so an edit in between
  wins), with an `igloo.reconcile` audit entry and a `reconcile.fixed` event holding
  each field's before and after, and an `igloo.settings_tightened` notice (warning,
  mutable) to the owner. Grown entitlements never change stored settings.
- **Agent configuration.** The configuration the settings call for is hashed and
  compared with `igloos.settings_hash`; on a difference it is pushed and the hash
  stored, audited with both hashes. A shrink that leaves the agent's configuration
  unchanged sends nothing.
- **Firewall.** `network.Apply` with the baseline; any rule added or removed outside
  Iglu is reverted and audited. The firewall options are re-sent each pass
  (idempotent on Proxmox).
- **Not yet (14f2, after actions in 14g).** Resources, docker and drive mounts on the
  next safe restart with a "Restart now" notice, idle stop, max lifetime, suspended
  users and blocked templates all need start and stop. Network, data, hosting, secrets
  and AI lowering comes with those features (P1).

## D-125: Starting and stopping igloos, the per-igloo lock and `Idempotency-Key` (§12.6, §12.1)

- **The lock is the status.** An action moves the igloo from the status it starts from
  to a transitional one in one `UPDATE … WHERE status = expected` (start: `stopped` →
  `starting`; stop: `running` → `stopping`). That is the per-igloo lock across every
  instance, with no lock table and nothing to release; the move, an igloo event and the
  audit entry share a transaction. The spec's "async lock" is this plus the background
  work.
- **Asynchronous.** The request answers 202 with the igloo in its transitional status;
  the work runs in a goroutine with a context detached from the request and bounded by
  15 minutes, then moves the igloo on or into `error` (event `action.failed`). A crash
  part way is caught by the existing recovery rule for stuck statuses. No queue table:
  actions are short and the transitional status already records that one is running.
- **Already there.** Starting a starting or running igloo, or stopping a stopping or
  stopped one, answers 202 with the igloo as it is, records nothing and does nothing.
  Any other status is 409 `busy` naming the status.
- **Stop.** The agent's `POST /sync` first (best effort: a failure is logged and the
  stop goes on, as the shutdown syncs too), then Proxmox `shutdown` with `timeout=30`
  and `forceStop=1`. **Start.** Proxmox `start`, then the agent's `/status` for up to a
  minute, recording its version. A restarted igloo keeps its agent token: enrolment
  still requires `agent_token_hash IS NULL`, so `starting` after a restart opens no
  enrolment.
- **Who.** The owner; otherwise `igloos.control` (Microsoft sessions only) for the
  owner's part of the organisation, which is an admin action and so needs a sign-in in
  the step-up window (§4). `igloos.read_all` or `igloos.control` lets an admin see the
  igloo; anyone else gets 404 so an igloo's existence does not leak. Refusals record
  nothing, as for every other route.
- **`Idempotency-Key`.** Optional header, 1–255 printable ASCII. Table
  `idempotency_keys` keyed by (person, key) holds the operation, the target, the HTTP
  status and the body. The first request claims the key with `INSERT … ON CONFLICT DO
  NOTHING`; a repeat gets the stored bytes back (refusals included, so the answer
  never changes), a repeat while the first runs gets 409 `in_progress`, and the key on
  another operation or igloo gets 422 `idempotency_key_reused`. Answers of 500 and over
  and errors release the key so a retry runs. Keys live 24 hours; a person's expired
  rows are deleted when they next send a key. A key whose request died with the process
  stays "in progress" until it expires; the client sends a new key.
- **Listing.** `GET /api/igloos` is the caller's own igloos, newest first. Seeing other
  people's igloos is the admin "All igloos" page, later.
- Also documented `igloo.enrol` and `igloo.reconcile` in `docs/audit-events.md`, which
  earlier slices left out.

## D-126: Save points, restore and reset (§12.6, §12.8)

- **Names.** Proxmox snapshot names are `pve-configid` (`[a-z][a-z0-9_-]+`, case-blind,
  at most 40; checked in pve-common's `$CONFIGID_RE` and the API schema), so the spec's
  `save-<timestamp>` works as written: `save-20261218-093000`, UTC to the second. The
  note goes in the snapshot's description. Kinds by prefix: `base`, `save-`, `auto-`,
  `forensic-`, anything else is "other" (taken outside Iglu).
- **No table.** Proxmox's snapshot list is the record; `GET …/save-points` reads it,
  oldest first, following the parent chain from `current`. Snapshot sizes for metering
  come with Finish (row 17).
- **Cap.** A snapshot is refused (409 `save_points_full`) when the igloo already keeps
  the owner's `saving.save_points_max` named saves. The registry default is 0, so no
  named saves until a policy or the global value allows them (deny by default, as for
  every entitlement). Finish's "which to replace" choice is row 17.
- **Restore and ZFS.** ZFS (the recommended storage) rolls back only to the most recent
  snapshot (`volume_rollback_is_possible` in pve-storage's ZFSPoolPlugin dies with "is
  not most recent snapshot"). Iglu therefore deletes the save points taken after the
  target, newest first, before the rollback, on every storage, so behaviour does not
  depend on the storage. The fake now refuses a rollback past a later snapshot, as ZFS
  does. Restore and reset need `confirm: true`; without it the 400 lists what would be
  discarded, and the audit entry records `discarded`. A restore that would delete a
  kept snapshot (forensic, other, or any on legal hold) is refused with 409 `kept`.
- **Running igloos.** Proxmox's LXC rollback hard-stops a running container, so Iglu
  shuts it down gracefully first (as for stop), then starts it again and pushes the
  agent configuration from the current settings, because the disk now holds the
  configuration of that time (and the settings hash would otherwise hide the drift).
- **Statuses.** Snapshot and delete hold `saving`, restore and reset `restoring`, and
  the igloo goes back to where it was (`running` or `stopped`). Actions may start from
  several statuses now; `done` empty means "back to where it was".
- **Change to D-125.** `Idempotency-Key` now keeps only 2xx answers. A refusal changed
  nothing, so a retry runs again; otherwise an unconfirmed reset would make the
  confirmed retry with the same key replay the 400.
- **Not yet.** The dirty-work warning on restore and reset needs the agent's git status
  (row 15) and comes with Finish (row 17). Autosaves, forensic snapshots and pruning
  come with their features.

## D-127: Deleting an igloo (§12.6)

- **Confirmation.** `DELETE /api/igloos/{id}?confirm=<name>`: the typed name travels as
  a query parameter, since DELETE bodies are dropped by some clients and proxies.
  Missing or wrong is 400 `confirmation_required`, checked after authorisation so the
  name is never confirmed to someone who may not delete.
- **Who.** The owner, or `igloos.delete_any` (not `igloos.control`) for the owner's part
  of the organisation, with step-up. `iglooFor` now takes the permission an action
  needs; seeing still follows `igloos.read_all` or `igloos.control`.
- **Order.** From `queued`, `running`, `stopped`, `saved` or `error` to `deleting`
  (the same status lock as every action). Then: if the container is on the cluster,
  rename it (`hostname=iglu-deleting-<short id>`), shut it down if it runs, delete it
  with `purge=1`; release the address (10-minute cool-down); delete the row, whose
  events cascade. The audit entry is written when the delete begins and stays.
- **A crash part way** leaves `deleting` (recovery puts it in `error` after 15 minutes)
  or `error` with the reason; deleting again from `error` finishes, skipping a container
  that is already gone. The renamed container marks a leftover on the cluster. No
  tombstone row: the audit log is the record of what existed.
- **Legal hold** refuses with 409 `kept`. The dirty-work warning comes with row 17.

## D-128: Resources that wait for a restart (§12.5)

- **When.** Every start (a plain start, a restart, a restore or reset of a running
  igloo) first sets the container's `cores`, `memory`, `swap` and docker (`features`) to
  what the igloo's settings say, while it is stopped. That is the "next safe restart"
  of §12.5. A running container is never resized in place, even where Proxmox could.
- **Telling the owner.** Each reconcile pass compares the running container with the
  settings. If they differ, the owner gets one `igloo.restart_needed` notice (warning,
  mutable) for that exact change, claimed through `notify.SendOnce` with the key
  `igloo:<id>/restart:<the change>`, and the loop records a `restart_needed` reconcile
  fix with before and after. A later, different change gets its own notice.
- **"Restart now".** `POST /api/igloos/{id}/restart` (who may, step-up and
  `Idempotency-Key` as for start): `running` → `stopping` "Restarting" → stop as for stop
  → start → `running`; audited as `igloo.restart`. The spec names the button, not an
  action, so the action is added for it. The notice links to the dashboard
  (`/?igloo=<id>`) until the igloo page exists (row 17 UI).
- **Disk.** Not compared: Proxmox grows a rootfs but cannot shrink one, so a lower disk
  limit holds for new igloos only. Drive mounts join this with §8.5 (P1).
- **Raising.** Settings are never raised by the loop (§5.4); a larger setting the owner
  chose applies at the next start the same way.

## D-129: Saving and stopping igloos by rule: lifetime and suspension (§12.5, §12.8, §4)

- **Park.** One internal action for every stop a rule makes (lifetime and suspension
  now; idle, budget and blocked template later): `running` → `saving` "Saving and
  stopping" → stop as for stop → autosave `auto-<UTC time>` of the **stopped** disk →
  `saved`. §12.8 says the snapshot is taken "before" the stop; taking it of the stopped
  disk makes it consistent instead of crash-consistent, and nothing runs in between.
  Audited as `igloo.park` with `reason`, no actor.
- **Autosave retention.** After each autosave, autosaves beyond the newest three are
  deleted oldest first, each audited as `igloo.save_point.prune`. Legal hold keeps all.
- **Lifetime.** `igloos.max_lifetime_days` from the igloo's settings (already held to
  the entitlement), counted from `created_at`. One `igloo.expiring` warning (mutable)
  in the last 24 hours, through `notify.SendOnce` (key `igloo:<id>/lifetime-24h`). At
  the end the igloo is parked and may not start again (409 `expired`); its files stay
  in its save points until it is deleted or archived. The setting's help said "removed";
  §12.8 says a lifetime-expiry *stop*, so the help now says so.
- **Suspension.** A running igloo whose owner is suspended is parked within a reconcile
  pass (60 s); starting it is refused (409 `owner_suspended`) until the owner is active
  again. Deleting the igloos after `SUSPENDED_DELETE_DAYS` comes next (row 14f2c), with
  the timestamp of the suspension it needs.
- **Resume.** Start now begins from `saved` as well as `stopped` (resume from the
  current disk). Resume from a chosen save point is restore plus start, as today.
- **Idle stop** moves to row 18: `last_active_at` is written only by the workspace
  proxy (§20), and stopping on a value nobody updates would stop every igloo an hour
  after it was made.

## D-130: Deleting suspended people's igloos, and blocked templates' grace (§4, §12.7)

- **When suspended.** `users.suspended_at`, set by the suspend queries (a hand
  suspension of someone a provider already suspended keeps the first time) and cleared
  on reinstatement. Existing suspensions get the migration's time. No check constraint
  ties it to `status`: many tests and any hand-written fix set the status alone, and an
  empty value only means nothing is deleted.
- **Deleting.** `identity.suspended_delete_days` (global, default 14, 1 to 3650, seeded
  from `SUSPENDED_DELETE_DAYS`). Each reconcile pass deletes, through the normal delete
  action (rename first, address released), the igloos of people suspended before that
  many days ago that are `queued`, `running`, `stopped`, `saved` or `error` and not on
  legal hold. Audited as `igloo.delete` with no actor and a `reason`. A transfer before
  then (§25) will take an igloo out of this by changing its owner.
- **Blocked templates.** `templates.blocked_at`, set by whatever blocks a version (no
  Iglu feature does yet: blocking comes with change approval) and backfilled for
  blocked rows. `igloos.blocked_template_grace_days` (global, default 14, 0 to 365): a
  running igloo on a blocked version gets one `igloo.template_blocked` notice (key per
  igloo and block time) and keeps running; at the end it is parked, and starting it is
  refused (409 `template_blocked`) until it moves to a newer version (§12.7 "Move to new
  template", later). The banner is UI work with the igloo page.
- **Audit details.** An action's audit record now merges details the caller gives
  (here the `reason`) under the owner and previous status.

## D-131: Listing the repositories a person may clone (§10)

- **Whose token.** P0 clones existing repos; the credential broker is P1. Iglu lists
  repositories with the person's own provider token, so it never shows what they could
  not open themselves. GitHub: `GET /user/installations`, then each installation's
  repositories (user-to-server tokens see the intersection of the person's access and
  the app's installations; verified in GitHub's REST docs). Azure DevOps comes in 15b.
- **Access tokens in memory only.** The refresh pass already gets a fresh access token
  with each refresh; it is now kept in memory per person and provider until 5 minutes
  before it expires, and a miss refreshes once. Only the refresh token is stored
  (sealed). After a restart the first listing refreshes.
- **Filtering.** `source.providers` decides which providers a person sees;
  `source.repo_allow_patterns` (lower-case `path.Match` over `owner/repo`, or the full
  ADO path) narrows them, empty meaning all; GitHub results also stay inside
  `identity.github_orgs`. A provider that fails or needs sign-in is listed under
  `problems` with a plain message instead of failing the whole list.
- **Cache.** Each person's list is cached for 5 minutes (`?refresh=true` skips it);
  `shortcut:` at most 50 pages of 100 repositories per installation.
- **Mock.** A mock provider per source returns fixed repositories and branches
  (`develop`, `main`) and checks the mock access token, so mock mode exercises the same
  path.

## D-132: Azure DevOps repositories (§10)

- **Scope.** Microsoft Entra apps use the Azure DevOps OAuth scope names on the Azure
  DevOps resource (`499b84ac-1321-427f-aa17-267ca6975798`), checked in Microsoft's
  "Authorize access to REST APIs with OAuth 2.0" and "Build Azure DevOps integrations
  with Microsoft Entra OAuth apps". Listing repositories and refs needs `vso.code`, as
  their API pages say. P0 only reads, so Iglu asks for `vso.code`; `vso.code_write`
  comes with pushing (`source.git_push`, credential broker, P1). The spec's §4 mention
  of `user_impersonation` is the old catch-all; the narrower scope is the safer choice.
- **Consent and tokens.** When `source.ado_orgs` lists organisations, sign-in asks for
  consent to Graph and Azure DevOps together (the `/authorize` scope may span resources;
  Graph stays first, so the code is redeemed for Graph). Each refresh then redeems the
  refresh token a second time with the Azure DevOps scope (one refresh token serves
  every consented resource) and keeps that access token in memory (D-131); a newer
  refresh token from it is the one stored. A refusal, such as no consent yet, is only
  logged and never counts against the account; the repository list then asks the
  person to sign in again.
- **Listing.** `source.ado_orgs` (global, seeded from `ADO_ORGS`, server restart). One
  call per organisation to the organisation-wide `_apis/git/repositories?api-version=7.1`,
  which carries each repository's project, in place of a projects call per
  organisation. Disabled repositories are left out. An organisation that refuses the
  person (not a member) is skipped; if all refuse, the token is the problem. The clone
  address is built as `https://dev.azure.com/{org}/{project}/_git/{repo}` (spec), not
  taken from `remoteUrl`, which carries a user name. Azure DevOps does not say per
  repository whether the person may push, so `can_push` is false for it.
- **Branches.** `refs?filter=heads/&$top=1000`, following the `X-MS-ContinuationToken`
  response header (as Microsoft's Go client reads it), at most five pages.

## D-133: Cloning into an igloo (§10, §12.2, §12.4)

- **Whose access.** P0 clones with the owner's own provider token (D-131, D-132);
  the credential broker with short-lived, repository-scoped tokens is P1 (§0, §10).
  So only the owner may clone into an igloo: an admin's `igloos.control` does not
  extend to the owner's access at GitHub or Azure DevOps (403 `owner_only`).
- **How the token travels.** Iglu sends the agent an `Authorization` header value
  over the pinned, token-authenticated channel. The agent passes it to git as
  `http.<scheme>://<host>/.extraHeader` through `GIT_CONFIG_COUNT`/`KEY`/`VALUE`
  environment variables, so it reaches only the repository's host and is in no
  command line, file or remote URL. Azure DevOps takes `bearer <token>` (Microsoft's
  "git -c http.extraheader=AUTHORIZATION: bearer" for Entra tokens). GitHub takes the
  token as the HTTP password; Iglu sends Basic `x-access-token:<token>`, the form GitHub
  documents for app installation tokens. Not yet tried against real GitHub with a
  user-to-server token; the mock covers the path.
- **The agent's checks.** `POST /clone` takes a request, never a command: an https
  URL without credentials, query or fragment; one folder name (`DirFor` of the
  repository name) under `/home/dev/work`; an optional branch that cannot read as an
  option or break git's ref rules; a one-line header. It refuses an existing folder
  (409), runs `git clone [--depth 1] [--branch B] -- URL DEST` as `dev` with a fixed
  environment, and answers git's last line (token masked) on failure (422).
- **Status and failures.** `running → cloning → running` through the action
  framework; the first configure clones `repo_refs_json` after the base snapshot, so
  Reset returns to the igloo as configured, before repositories (`configuring →
  cloning → running`, §12.2). A failed clone does not put the igloo in error: it
  records `clone.failed` and sends the owner an `igloo.clone_failed` notice.
  shortcut: no progress streaming and a 10-minute cap per clone; the progress bar
  comes with the setup dialog (row 16).

## D-134: Git status of an igloo's repositories (§12.4)

- `GET /status` now lists each git repository directly under `/home/dev/work` (at
  most 50, within 10 seconds) with its branch, the number of changed, staged or
  untracked files, whether the branch tracks a remote branch, and its unpushed
  commits: ahead of the upstream, or with none, the commits on no remote at all
  (`rev-list HEAD --not --remotes`). A repository with either count above zero holds
  work that is on no remote, which the dirty-work warning (row 17) reads.
- git runs as `dev` with `GIT_OPTIONAL_LOCKS=0`, so asking never writes the index.
  A repository git cannot read is left out and logged.

## D-135: Making an igloo (§6, §12.2)

- **`POST /api/igloos`** takes the dialog's answer: name, description, template,
  up to 10 repositories (as for clone) and the settings. It judges the settings
  with the same pure `entitlements.ValidateSettings` as the dry run and the
  reconcile loop, and the template against `igloos.allowed_templates`. Anything
  beyond the entitlement answers 422 with every violation and records
  `settings.tamper` (the only refusal the audit log keeps, since the spec asks for
  it). The normalised settings are stored, so the igloo starts from exactly what the
  dry run showed.
- **The template version** is the newest built one of the template (`built_at`);
  a blocked newest version refuses (409 `template_blocked`). Choosing an older
  version is P1, with template versioning (§12.7).
- **Counts.** `igloos.max_igloos` counts the owner's igloos other than pull request
  ones; `igloos.max_running_igloos` counts igloos running or on their way (every
  status but stopped, saved, archived, error, deleting and quarantined). A new igloo
  starts, so both are checked, under an advisory lock per owner so two requests
  cannot both take the last place. Starting a stopped or saved igloo now checks the
  running limit too (409 `running_limit`). shortcut: start checks without the lock.
- **Names** are unique per owner (unique index, migration `00033`; 409
  `name_taken`). Naming rules are P1 (§10.1), so P0 keeps the igloo name check
  from migration `00026`; the dialog suggests a free name from the repository or
  "workspace".
- **Repositories** are checked as for clone (the owner must be able to clone each)
  and cloned at the first configure (D-133).
- **Idempotency.** The key's target is the SHA-256 of the request body, so the same
  key with another body is refused (422) rather than answered with the first igloo.
- **`GET /api/igloos/choices`** gives the dialog the igloo settings' definitions,
  the newest version of every template with whether the person may use it, and
  their counts against their limits. Values and explanations stay in
  `GET /api/entitlements`, defaults in `validate-settings`, so nothing is computed
  twice.
- **Not here:** capacity, cost and budget estimates (P1, P2), presets and the
  dialog itself (row 16 slices).

## D-136: The mock organisation (§30)

- **Seeded once**, at the first mock start on a database (skipped when a group
  named All Staff exists), through the groups and policies services, so every value
  passes the same validation as an admin's edit.
- **Groups and nesting** as §30: All Staff → Technology → Developers, All Staff →
  Research → Analysts, All Staff → Trading, and Contractors. Members come through
  links, as in a real tenant: each mock Microsoft account holds the Entra group of
  its team (Developers: alice, kim; Analysts: bob, kim, maya, sam; Trading: pete),
  and hugo's GitHub account the Contractors team.
- **Owners.** A group needs one, and owners are users, so the seed makes the owner's
  user and Microsoft identity ahead of their first sign-in (the subject the mock IdP
  gives them): Carol owns the groups, Fiona Research and Jane Analysts (§30).
- **Policies** carry the fields whose features exist so far: Firm-Ceilings
  (restrict), Dev-Standard, AI-Pilot, Jobs-Scheduled, Hosting-Firm, Analyst-Notebook,
  Contractor-Basic and the restrict policy No-Download-No-AI. Each grows as its
  features land (data sources, registries, templates such as python-data).
- **Not here:** the information barrier between Research and Trading, pooled quotas
  (§5.8, §5.9: P1), budgets, and Sam as a pending user (§4.2: P1).

## D-137: Igloo cards on the Dashboard (§29)

- **What a P0 card shows:** name, status badge (icon and word), description,
  template and version, repositories (or "Blank workspace"), size from the stored
  settings, and the time left of its lifetime, with the step in progress or the error
  underneath. `GET /api/igloos` now returns each igloo's `repos` and `settings` for
  this. The rest of the spec's card (kind badge, Update badge and vulnerability dot,
  queue position, jobs, hosted sites, data icons, cost) arrives with those features.
- **Buttons:** Start, Stop and Delete (typing the name, as the API asks). Open waits
  for the workspace proxy (row 18), Finish and Save points for save state (row 17),
  Share, Duplicate and the "More" menu with their features (P1, P2).
- **Live status:** while any igloo is in an in-between status, the page asks
  `GET /api/igloos` every 3 seconds and stops when all have settled; each change is
  read out once through a polite live region. shortcut: polling, not a push channel;
  move to server-sent events with the live operations console (§19.5, P1). Now every 2
  seconds, and every 30 when nothing is in between (D-617).


## D-138: The new-igloo dialog (§6)

- **Controls come from the entitlement, never beyond it.** Each igloo setting is drawn
  by its type and merge rule: numbers from the setting's minimum to the entitled
  maximum (no upper bound where 0 means no limit, and then 0 is not offered below a
  set limit), switches that only an entitled person can turn on, enum choices up to
  the entitled one (from it upwards for requirements such as command audit, which show
  "required by policy"), and lists as ticks of the entitled items. Something the person
  has none of shows locked, with Request access when the field can be asked for
  (§5.5), opening the same request dialog as the Access page.
- **Sections follow the registry's categories** of the igloo settings, in its order,
  then its subcategories, instead of a hand-written list per §6 heading: a new igloo
  setting appears without UI work. Objects (VM sizes, runtimes) and data access rules
  are not drawn yet and take their defaults. shortcut: their controls come with VMs,
  runtimes and data sources (P1).
- **Live check:** 300 ms after the last change the dialog posts the drawn settings to
  `validate-settings`; each violation shows on its field and Create waits until none
  are left. Create sends an `Idempotency-Key` that stays the same for the same body, so
  a retry after a lost answer cannot make two igloos.
- **Summary:** "will" and "will not be able to" lines for each drawn setting, with a
  "From: group, policy vN" chip wherever the choice sits at the entitlement and a
  policy decided it. Requirements are left out of the summary: the form says them.
  Create, Cancel and "Reset to my defaults" sit at the end of the summary, which is
  sticky on wide screens and follows the form on narrow ones.
- **Name:** made from the first repository's name (or `workspace`) to fit the naming
  rule, with `-2`, `-3` against the person's igloo names, until they type their own.
- **Layout:** a large dialog variant, wide on a desk and a full-screen sheet below
  40rem; Escape or Cancel with changes asks "Discard this igloo?" first.
- **After Create** the dialog follows the igloo every 2 seconds through Queued,
  Creating, Starting, Configuring, Cloning (only with repositories) and Ready, or
  shows where it failed; it can be closed while the card carries on.
- **Presets** ("Save as my preset", up to 5) need a table and an API, so they are their
  own slice (row 16e).

## D-139: Personal presets in the new-igloo dialog (§6)

- **Stored per person** in `igloo_presets` (name, template, settings), at most five,
  with the name unique per person; saving under a name already used replaces that
  preset, which is how a person at five updates one. The limit holds under concurrent
  saves through a per-person advisory lock.
- **Checked twice**, as §6 asks: on save against the person's entitlements now (422
  `settings_not_allowed` with each violation), and on use, when the dialog puts the
  preset over the policy defaults and the live check flags anything the person may
  no longer choose. A preset's template is chosen only if it is still usable.
- **Endpoints** sit under `/api/me/igloo-presets` (list, save, delete). They are not
  audited: a preset is a personal convenience that grants nothing, like a muted
  notice kind.

## D-140: Finish work, Resume and the autosave interval (§12.8)

- **Finish is one action on the igloo** (`POST /api/igloos/{id}/finish`, 202, then
  `saving` and `saved`), like the other lifecycle actions: CAS on the status, audited
  as `igloo.finish`, the work in the background. It flushes the disks, stops the
  container as Stop does, and takes `save-<UTC time>` with the note. With
  `saving.save_points_max` 0 the save is an autosave (`auto-…`, pruned to three), so
  a person without named save points can still finish.
- **Unsaved work is checked on the server too.** Before anything changes, Iglu asks the
  agent's `/status` and refuses with 409 `unsaved_work` (the repositories in
  `details.repos`) unless `save_anyway`. The dialog asks first through
  `GET /api/igloos/{id}/unsaved-work`, so the person sees the list before choosing;
  the server check catches a change made in between. An agent that does not answer
  is not a reason to refuse: nothing is known, and Finish goes ahead.
- **Changed files are named.** §12.8 asks for the repositories and files. The agent's
  git status now names the first 20 changed paths per repository from porcelain v2
  (ordinary, renamed, unmerged and untracked entries) and still counts them all, so a
  repository with thousands of changes does not make a huge answer.
- **Full save points:** 409 `save_points_full`; the dialog then lists the named save
  points and sends `replace`. The old one is deleted after the stop and before the new
  snapshot, so a failure in between leaves one fewer save point, never one too many.
  A replacement on an igloo on legal hold is refused (`kept`).
- **Resume is Start on a saved igloo**, labelled Resume on the card. Every start now
  re-applies the igloo's current settings through the agent after it answers (§12.8:
  entitlements may have changed while saved); the baseline firewall is put back by
  the reconcile loop. Secrets, registries, data, drive mounts and hosted sites join
  when they exist (P1). Resuming from a chosen save point is row 17b.
- **Autosave interval:** the reconcile loop takes a live autosave (`igloo.autosave`,
  flush first, back to `running`, then prune to three) when the igloo has been in its
  current status for `saving.autosave_interval_hours`. Every start, save or stop moves
  `status_at`, so the interval counts from the last of them with no extra column or
  snapshot listing on each pass. The other reconcile fixes wait for the next pass.
- **The warning on Delete** uses the same list; reset and restore get it with their UI
  (row 17b), transfer with transfer.
- **Not yet:** running-jobs warning (§23), settings sync export (§26), recording the
  snapshot size for metering (§14) and rotating the agent's tokens on resume (D-122:
  the agent has no endpoint to take a new control token; it comes with agent updates
  and quarantine, §15). Mock mode: the mock agent reports one repository, `notes`, with
  two changed files, so the warning can be seen in `make demo`.

## D-141: Resume from a save point and the save-point list (§12.8)

- **Restore on a saved igloo is Resume from that save point.** §12.8 has Resume "restore
  a chosen save point first". Rather than a new endpoint, `restore` and `reset` on a
  `saved` igloo roll back, then start it with its current settings and end `running`.
  The start rules apply as for Start: the owner's running limit (checked in the API)
  and suspension, lifetime and blocked templates (checked in the action). The action is
  built for the status read first; the status CAS refuses it if the igloo moved
  meanwhile, so a stopped igloo is never started by a restore. Audited as
  `igloo.restore` or `igloo.reset`, as before.
- **The list lives in a dialog on the card** ("Save points"), not a new page: igloo
  detail pages come later. Newest first; each row shows the note (or the time), the
  kind and the snapshot name. Restore and Delete are offered for saves and autosaves,
  Reset (Resume, when saved) for `base`; forensic snapshots and ones taken outside Iglu
  only show.
- **Confirmation names what is lost.** The dialog asks the server first (restore without
  `confirm`), shows the later save points that `details.discards` lists and the
  unsaved-work warning of a running igloo, then confirms with an Idempotency-Key.
- **Crash consistency is said once** at the top of the list ("like after a power cut")
  rather than per row: Proxmox does not record whether a snapshot was live, and the
  names do not either.

## D-142: Workspace origin, ticket handshake and proxy (§20)

- **Short id.** §20 asks for a 12-character lowercase base32 short id. Migration
  `00035` replaces the 8-hex generated column with `iglu_short_id(id)`: the first 60
  bits of the UUID in the RFC 4648 alphabet. The UUID's version nibble falls inside,
  so 56 bits are random; the column stays unique, so a collision fails the insert
  rather than sharing a host. Containers made before keep their old `iglu-<short>`
  tag: no release exists yet.
- **Ticket.** `GET /api/igloos/{id}/open` (owner only, running only, else 404; audited
  `igloo.open`) stores the SHA-256 of a 32-byte random ticket with the person, the main
  session's key, the igloo and the SHA-256 of the User-Agent, for 30 seconds. The
  workspace host deletes it in the same statement that reads it, so a ticket works once.
- **Workspace cookie.** `__Host-iglu-ws` (HttpOnly, Secure, SameSite=Lax, Path=/, 8 h)
  holds a new random token; `workspace_sessions` keeps its hash with the main session's
  key, and is deleted with that session. Each cookie is checked against the session
  store at most every 5 minutes (sign-out, expiry, idle end and suspension all end the
  main session), and the igloo is read on every request so a stopped or reassigned
  igloo answers at once. In path mode the cookie is `__Host-iglu-ws-<short>`, because
  igloos share the origin.
- **404 everywhere.** No cookie, a wrong one, someone else's igloo and an unknown host
  all get the same "Nothing to open here" page. A stopped or saved igloo of the
  owner's shows "is stopped" with "Start it?" (to the dashboard); a busy one refreshes
  every 5 seconds; code-server not answering shows "Can't reach" (502).
- **Proxy.** `httputil.ReverseProxy` with `Rewrite`: strips `Cookie` and
  `Authorization`, sets `X-Forwarded-*`, and proxies WebSocket upgrades (the standard
  library copies both ways with its own buffers). Upgrades need `Origin` equal to the
  workspace origin. code-server checks a WebSocket's `Origin` against `Forwarded`, then
  `X-Forwarded-Host`, then `Host` (`authenticateOrigin` and `getHost` in
  `src/node/http.ts`, checked 2026-12-18); `SetXForwarded` sets `X-Forwarded-Host` to
  the workspace host, so its check passes without `--trusted-origins`. Every response gets `X-Frame-Options: DENY`, a second
  `Content-Security-Policy` header holding only `frame-ancestors 'none'` (code-server's
  own CSP is left as is; browsers enforce both; one page is an exception, D-942), `nosniff`, `no-referrer` and, on the
  workspace domain, HSTS.
- **Routing.** The server sends a request to the workspace host before the API's
  middleware when its host is `<short>.<IGLU_WORKSPACE_DOMAIN>` (or, in path mode, its
  path is `/w/<short>/…`), so the API's CSP, rate limit and routes never apply there.
- **Configuration.** Outside mock mode and `IGLU_ALLOW_INSECURE_DEV`, Iglu refuses to
  start without `IGLU_WORKSPACE_DOMAIN` (§31). `IGLU_ALLOW_PATH_WORKSPACES=1` is accepted
  only with one of those two; a domain wins over it. `make demo` and the Playwright
  server set it. In mock mode the upstream is a page naming the igloo.
- **Open in a new tab**, as the primary action of a running card (Finish work becomes
  secondary), with `noopener noreferrer`.
- **Split.** Row 18a is the above. Row 18b: user-activity `last_active_at` (§20's rules,
  once a minute), idle stop through Park with its warning, and blocking code-server's
  upload and download endpoints and `/proxy/`, `/absproxy/` by setting. Support access
  grants the read-only viewer first, which comes with read-only sharing (§12.14, P2);
  port preview needs hosting (§24, P1). Each moves to the tier of what it needs.

## D-143: Workspace activity, idle stop and proxy refusals (§20, §12.5)

- **Activity.** The workspace host marks an igloo active on every request it passes on
  except health polls (`/healthz`, `…/api/status`) and WebSocket upgrades, and on every
  client-to-server WebSocket data frame larger than 24 bytes. Pings, pongs and closes
  never count. `shortcut:` the heartbeat rule is by size: VS Code's keep-alive and
  acknowledgement messages are 13-byte headers with no body, a keystroke or command is
  larger; decode each app's protocol if one sends bigger heartbeats. Frames are read
  from the browser's side of the hijacked connection, without buffering or changing
  them. `last_active_at` is written at most once a minute per igloo per instance and
  never moves back.
- **Idle stop** runs in the reconcile pass with the other rules: past
  `igloos.idle_stop_minutes` after the later of `last_active_at` and `status_at`, the
  igloo is parked (`the igloo was idle for N minutes`) and the owner gets
  `igloo.idle_stopped`. Counting from `status_at` too means a resumed igloo gets the
  full time. Idle is not a rule against starting again. Ten minutes before, one
  `igloo.idle_soon` notice per idle stretch; §12.20's status-bar warning with Keep
  working comes with the extension (P1). Jobs, SSH, tunnels, collaboration and sites
  counting as activity come with those features.
- **Port preview** paths (`/proxy/`, `/absproxy/`, compared after cleaning and
  lower-casing, as Express matches routes without case) are refused with a 403 page
  unless the owner's `hosting.enabled` entitlement is on.
- **Downloads.** code-server has no download route of its own (checked in
  `src/node/routes/index.ts` and VS Code's `remoteExtensionHostAgentServer.ts`,
  2026-12-18), but VS Code's `/vscode-remote-resource?path=` serves any file. With
  `features.file_download` other than `on`, it may serve only paths under
  `/usr/lib/code-server/` (one `path`, cleaned), and responses with
  `Content-Disposition: attachment` become a 403 page. Workspace images in Markdown
  previews and user-installed extensions' icons do not show then. Uploads go over the
  WebSocket, so code-server's `disable-file-uploads` (already set, D-123) is the
  control; there is nothing to block over HTTP.

## D-144: P0 audit fixes for the workspace host (§20, §31)

The P0 `ponytail-audit` (report in the project files, `audits/p0-audit.md`) found three
things in the workspace host, fixed together:

- **Open WebSockets outlived sign-out.** A WebSocket was only checked when it opened,
  so an editor left open kept working after its owner signed out or was suspended.
  Each proxied WebSocket now rechecks its cookie on the same 5-minute schedule as
  plain requests and closes the connection once the cookie no longer lets it in.
- **The cookie cache only grew.** Checked cookies were kept forever. Entries older
  than the recheck interval are swept, at most once a minute, when a new cookie is
  stored; a swept cookie is just checked against the database again.
- **No edge middleware.** Workspace requests are dispatched before the API's chain,
  so they had no request ID, access log, panic recovery or rate limit.
  `api.Edge` gives them that outer part of the chain (and the trusted-proxy client
  address), at 3,000 requests a minute per address because opening code-server loads
  a few hundred files. The API's security headers and 1 MB body limit stay off:
  code-server sends its own headers, and its CSP would conflict with ours.


## D-145: The break-glass account (§4, §31)

The spec asks for one local account, off by default, switched on only from the host CLI
(`iglu-admin breakglass enable --minutes 60`), with a printed one-time password plus
TOTP, a red banner, an alert to all admins and an audit record for every use. It is
silent on how the TOTP key is shared, how long a window can be and what the session
may do. Choices:

- **Setup is its own command.** `iglu-admin breakglass setup` creates the "Break-glass
  admin" user and prints the TOTP key once (as an `otpauth://` address and the key, with
  the current code to check). Running it again makes a new key, switches the account off
  and ends its sessions. The key is sealed with `IGLU_ENC_KEYS`, and `rotate-keys`
  reseals it.
- **TOTP is RFC 6238**: HMAC-SHA1, 30-second steps, 6 digits, which every authenticator
  app accepts. One step of drift either way is allowed, and a step works only once
  (`last_step`), so a code seen over a shoulder cannot be replayed.
- **The password works once.** `enable` prints a fresh 24-character base32 password;
  only its SHA-256 is stored, and it is cleared on use. Signing in again needs another
  `enable`. The password and code are checked under a row lock, in constant time.
- **The window is 1 to 240 minutes** (default 60). 240 matches the longest admin
  session (§4.1). The session ends at the window's end even if the usual lifetime is
  longer; `disable` ends it at once.
- **It holds the admin role without a stored assignment.** Effective permissions give
  the break-glass user the built-in `admin` role with the reason "as the break-glass
  account", so it cannot be removed by mistake and never counts in role lists or the
  minimum-admins rule. Admin-only routes accept it like a Microsoft admin session
  (`Session.Admin()`).
- **It is always fresh for step-up.** There is no provider to send it back to, and the
  password plus code was just checked, so step-up never asks.
- **It cannot link accounts.** Linking a Microsoft or GitHub account to it would turn
  an emergency account into a lasting one.
- **"All admins" means everyone who can manage roles** (`roles.manage`), notified with
  the critical kind `alert.break_glass` on `enable` and on each sign-in. Critical kinds
  cannot be muted (D-114).
- **The red bar replaces the Admin mode bar** while signed in this way, and uses the
  danger colour from the design system.
- Sign-in lives at `/break-glass` and `POST /auth/break-glass`, under the login rate
  limit. A wrong password, a wrong or reused code and a closed window all get the same
  401 and an `auth.break_glass` `denied` record, so the response does not say which part
  was wrong.

## D-146: Merging users (§4)

The spec says only that an admin "merge users" tool exists and is audited, with the
`users.merge` permission in the admin role. Choices:

- **The person in the path is merged into `into`, who keeps their id.** Their
  sign-in accounts move, and with them the provider groups and any Entra-group roles.
  So do igloos, presets, role assignments and activations, group memberships and
  ownerships, the user override, access requests and grants, notifications and
  mutes, and the "manager" links that point at them. Their sessions and idempotency
  keys are deleted.
- **The merged record is kept, suspended with the reason `merged`** and `merged_into`
  set. Deleting it would also delete its data key, which would shred its name in the
  audit log (§21.1), and `updated_by`-style columns keep pointing at who actually did
  things. It cannot be reinstated, suspended again or merged again; its row shows
  "Merged into …" and no actions.
- **Nothing is dropped silently.** Two accounts of the same provider are refused (a
  person has one of each, D-032), and so are two user overrides. A group both are in
  keeps the later end; a preset name both use keeps the kept person's; a pending
  request for the same field is withdrawn. An igloo whose name is taken gets the first
  free `-2`, `-3`, … ending, reported in the answer, the notice and the audit record.
- **A test lists every foreign key to `users`** and fails when Merge does not say what
  happens to one, so a new table cannot be forgotten.
- **Both people need `users.merge` in their part of the organisation.** The guard
  checks the person in the path; the handler checks `into`.
- **No admin-minimum check.** Admin roles count only through a Microsoft account, and
  two people who both have one cannot be merged, so a merge never lowers the count.
- The break-glass account cannot be merged either way, and you cannot merge yourself
  away. The merge is one transaction with both rows locked.
- The confirmation dialog names the consequence and needs the person kept chosen
  from a search; it does not ask for a typed name, since only admins see it and the
  button names the person kept.

## D-147: The too-few-admins warning (§4.1)

The spec: "The admin dashboard warns when fewer than 2 active admins exist, or when
four-eyes approval (§13.1) is impossible because only one person holds
`changes.approve`." Iglu has no single admin dashboard yet, so:

- **The warning is a red bar under the admin sections, on every admin page,** for
  anyone with `roles.read` (every built-in admin-area role has it). It is asked for
  again on each page change, so giving the role clears it at once. Those with
  `roles.assign` get a "Give the admin role" link.
- **"Active admins" counts as the minimum-admins refusals do** (D-036): active people
  with an active Microsoft account who can use the full `admin` role now, inside the
  admin account rule; not eligible, scoped or expired assignments, and not the
  emergency list.
- **The threshold is the larger of two and `admins.min_admins`.** The spec says
  "fewer than 2", and a higher minimum makes the refusals bite sooner, so the warning
  should come first.
- **`GET /api/admin/warnings`** returns a list of `{code, message}`, so later warnings
  (the four-eyes one with change approval, §13.1, P1; the System status page, row 19f)
  can join without a new route.
- **The four-eyes warning waits for change approval** (§13.1), which is not built:
  warning that nobody can approve changes that need no approval would only confuse.
- A failed check shows nothing rather than an error: the page itself says when Iglu
  cannot be reached.

## D-148: Editing an igloo's settings (§5.4, §12.6)

The spec: "The owner can open **Edit settings** on a saved or running igloo, which
reopens the dialog with current values. Some changes, such as size and docker, need a
restart, and the dialog says which."

- **`PATCH /api/igloos/{id}` with `{settings}`, owner only.** An admin who may see the
  igloo is answered 403 `owner_only`, anyone else 404. Admins already shape other
  people's igloos through policies and overrides, which the reconciler applies; a
  second way in would need its own approval rules.
- **Running, stopped and saved igloos.** The spec names saved and running; a stopped
  igloo is the same case as a saved one (its changes wait for the next start), so it
  is offered too. Other statuses answer 409 `busy`.
- **Checked as at create.** The settings asked for are laid over the stored ones (so
  settings the dialog does not draw keep their values rather than falling back to
  defaults), then checked against the owner's entitlements with the create path's
  code: a violation answers 422 and records `settings.tamper`. Entitlements that grew
  since the igloo was made apply only through an edit, as §5.4 says.
- **"Needs a restart" is the registry's `restart: igloo`.** The dialog lists the
  changed settings that carry it while the igloo runs; a stopped or saved igloo takes
  every change at its next start. The answer's `restart` lists the same keys, and the
  card then offers Restart now. Changes without the flag reach a running igloo on the
  reconciler's next pass, which compares the agent configuration's hash.
- **The disk grows at the next start and never shrinks.** Proxmox cannot shrink a
  container disk, so an edit below the stored size answers 409 `disk_shrink`. Every
  start reads the size from the container's `rootfs` entry (`…,size=20G`, pct.conf)
  and grows it when the settings ask for more.
- **One audit record per edit,** `igloo.settings`, with each changed key before and
  after, in the same transaction as the update; an edit that changes nothing writes
  nothing. The update only applies while the settings are still those the edit
  started from and the igloo is in an editable status, so two edits cannot silently
  overwrite each other.
- **The dialog is the new-igloo dialog in an edit mode**: no Start from, name,
  template or repositories (fixed once made), no presets or counts, "Undo my changes"
  instead of "Reset to my defaults", and Save settings stays off until something
  changed.

## D-149: Readiness of Entra and the workers, and System status (§19.1)

The spec: `/readyz` checks "Entra JWKS cached, egress proxy listening, workers alive
(heartbeat within 2 min)", and an admin System status page "shows the same, plus
versions (Iglu, agents per igloo, code-server per template) and the last successful
run of each background worker".

- **Heartbeats live in memory, per instance** (`internal/workers`; *amended by D-901: the
  servers show each other theirs*). Readiness is a
  question about the instance being asked, and the load balancer asks each one; a
  table shared by instances would let a healthy one hide a stuck one. System status
  shows the instance that answered, and says so.
- **Every worker runs through `Monitor.Every`,** which runs a pass, then waits for
  its interval or a wake, beating every minute while it waits. That is what lets a
  15-minute or daily worker meet "a heartbeat within 2 min" honestly. The old
  per-package `Run` loops are gone; their single passes (`Once`, `Sweep`, `Load`,
  `Flush`, `Pass`, `RefreshDue`) stay where they were. The daily audit check became
  `Daily`, called every 10 minutes, which works from 03:00 UTC once a day as before
  (it was already once per day through its `audit.verify` record).
- **Two workers are not clock loops.** The provisioner's builders beat on every turn
  (at most 5 s apart when idle); four builds each longer than 2 minutes at once would
  read as silent, which is rare and clears itself. The entitlements change listener
  waits on a Postgres connection for hours, so it is alive while connected and
  silent while it reconnects.
- **The provisioner and reconciler are named at startup**, so `/readyz` says they
  have not started while startup recovery waits for Proxmox.
- **"Entra JWKS cached" is checked by fetching the keys,** at most every 5 minutes,
  after discovery: go-oidc keeps the key set private, and a fetch proves sign-in can
  verify tokens now. Only when Microsoft sign-in is on (not in mock mode).
- **No egress-proxy check yet:** the proxy is §7 (P1) and adds its check with it.
- **Causes are for admins only.** `/readyz` is unauthenticated and still names
  failing checks only; System status (`system.read`) shows each check's error.
- **Versions:** Iglu's from the Go build information (module version, or the commit);
  agents as each reported version with how many igloos run it, which reads better
  than a row per igloo and shows a straggler at once; code-server from each template's
  package manifest (`code-server` key), "not recorded" until template builds record
  it (§12.7, P1).
- The admin section links gained a 24 px minimum height, as the new link made them
  wrap at 360 px where axe found the targets too close (WCAG 2.5.8).

## D-150: Igloo "ready" and "error" notices (§22)

- **Ready is sent once, when a new igloo finishes its first build** (configure reaches
  running). Starts and restarts answer on the card within seconds while the owner is
  watching, so a notice each time would only be noise. A build takes minutes and the
  owner often leaves; that is the case the notice is for.
- **Error is sent whenever an igloo moves into error:** a failed build step, a failed
  action (start, stop, finish and the rest), and recovery marking it broken (container
  missing, stuck). The body gives the same reason the card shows, which the owner may
  already see; it holds nothing the owner cannot.
- Both are non-critical kinds (`igloo.ready` info, `igloo.error` warning), so owners can
  mute them in notification settings.
- A notice that cannot be sent is logged and never fails or rolls back the igloo's
  own work; the status change is what matters, the notice tells about it.

## D-151: P1 order of work (§0)

§0 lists P1's features but not their order, so STATUS orders them by dependency:
`iglu-hostd` first, because network drives (§8.5), per-igloo conntrack for the network
rules (§7) and Docker's `keyctl` (#128) all need a privileged helper on each node; then
the egress proxy, which registries (§9), AI control (§12.11) and the readiness check
sit on; then secrets and the credential broker, which data access (§8) uses; then
governance (change approval, export, barriers, quotas), on which several P0 gaps wait;
then capacity, templates and quarantine; then the user-facing features, with the
tutorials last because they walk through everything else. Rows are split into slices
when they start, as in P0.

## D-152: iglu-hostd, slice 1a: daemon, mutual TLS and credentials (§8.5)

P1 row 1 is split: 1a the daemon with mutual TLS, `list_mounts` and the credential
actions, and the install script; 1b `mount_source`, `unmount_source`,
`suspend_mount` and `resume_mount`; 1c `conntrack_flush`; 1d Iglu's side (node
addresses and the client certificate in settings, mount state every 60 seconds,
`/readyz` and System status, a fake for mock mode). `storage_encryption_check` comes
with §18 (P2), which is what it serves.

- **Its own CA.** `scripts/install-hostd.sh` makes a P-256 CA, a client certificate
  for Iglu (`extendedKeyUsage=clientAuth`) and one per node (`serverAuth`, the
  management IP as its SAN). The server requires a client certificate from that CA;
  Go's verification also requires the client-auth usage, so a node's certificate,
  though signed by the same CA, is refused. The CA key is meant to stay offline.
- **A named address only.** `-listen` must be an IP and port; a wildcard is refused,
  since it would also listen on the igloo bridge (spec §2: management network only).
- **No mount namespacing in the unit** (`ProtectSystem`, `PrivateTmp`): the host must
  see the mounts the service makes.
- **Actions are `POST /<action>`** with strict JSON (unknown fields refused, bodies
  capped at 8 KiB). Credential ids are `^[a-z0-9][a-z0-9-]{0,63}$`, so no id can leave
  the credentials folder; files are written whole (temp file and rename) with mode
  0600 in a 0700 folder on tmpfs. Content is never logged; every action and refusal
  is, with the caller's address.
- **`list_mounts` reads `/proc/self/mountinfo`**, keeping only mount points under
  `/srv/iglu/drives/` (the prefix with its slash, so `/srv/iglu/drivesextra` is not
  matched) and undoing its octal escapes.
- `keyctl=1` for Docker igloos ([#128](https://github.com/mchrisgm/iglu-code/issues/128))
  is not one of the actions §8.5 lists; D-619 adds one for it.

## D-153: iglu-hostd mount actions (§8.5)

- **Iglu names the drive, hostd the path.** `mount_source` and `unmount_source` take
  the source slug, the mode and, for user-password auth, the igloo id; hostd builds
  `shared/<source>/<mode>` or `igloo-<igloo>/<source>` under `/srv/iglu/drives/`
  itself, so no request can name a path. Slugs and credential ids are lower-case
  letters, digits and hyphens; the igloo is a UUID; the mode is `ro` or `rw`.
- **Remotes are checked before they reach `mount`:** `//host/share[/sub]` for SMB and
  `host:/export[/sub]` for NFS, with no commas (which would add mount options),
  spaces, control characters or `..` segments. `mount` runs with argv, never a shell.
- **SMB 3 only:** `vers=` must be `3`, `3.0`, `3.02` or `3.1.1`; the source's setting picks one,
  3.1.1 unless it allows older. The options are §8.5's, word for word.
- **The credentials file is dropped once the mount has been tried,** whatever the
  result. The kernel keeps what it needs for reconnects, and §8.5 asks for the file
  to go straight after mounting; doing it in hostd means a failed or interrupted call
  from Iglu cannot leave one behind.
- **Mounts and unmounts run one at a time on a node,** so two calls for the same
  drive cannot both see it unmounted and mount it twice. Mounting what is already
  mounted, or unmounting what is not, succeeds without running anything.
- **A failed mount answers 502 with `mount`'s own message** (for example
  `Permission denied`), so Iglu can show why on the igloo; its empty mount point is
  removed.
- **`suspend_mount` and `resume_mount` move to P1 row 6,** with the data hours
  windows (§8.4) they serve. How to block access through a live bind mount (a
  remount, or permissions on the mount root) needs checking against real CIFS and
  NFS behaviour before it is built.

## D-154: iglu-hostd `conntrack_flush` (§8.6)

- **One igloo address, one target address,** both IPv4 or both IPv6, and optionally
  `tcp` or `udp` with one port. No networks, names or other filters: the reconcile
  loop removes rules per target, so it ends flows per target.
- **It runs `conntrack -D -f <family> -s <igloo> -d <target> [-p <proto> --dport
  <port>]`** with argv. The man page (conntrack 1.4.8) gives these options and says
  only that exit 0 is success, 2 a bad command line and 1 any other error. Run here,
  a delete that matches nothing exits 1 and prints `0 flow entries have been
  deleted.`, so hostd treats exactly that as success; any other failure answers 502
  with conntrack's message. `--dport` without `-p` is refused by conntrack (exit 2),
  so hostd requires the protocol with a port.
- **Iglu's side of hostd waits for its first caller.** Row 1d (node addresses, the
  client certificate, a fake for mock mode) would add settings and a worker that
  nothing uses yet. It lands with row 2, whose firewall rule removal is the first
  call (`conntrack_flush`); mount health, the 60-second report and "Drive
  unavailable" land with drives in row 6. `/readyz` gets no hostd check: §19.1 does
  not list one, and one node's helper being down should not take Iglu out of a load
  balancer. `keyctl=1` (#128) came later, with D-619.

## D-155: the egress proxy core (§7.5)

- **Row 2 slices:** 2a the proxy and its decisions (this entry); 2b egress sets
  (§7.6); 2c allow aggregation with byte counts, the per-igloo connection limit and
  the bandwidth limit; 2d the agent's `http_proxy`, `https_proxy` and `no_proxy`,
  the README limits (§7.7), the host nftables and gateway configuration and
  `scripts/verify-network.sh`. Iglu's `iglu-hostd` client moves on to row 6: the
  first `conntrack_flush` is when a data source is detached (§8.6), and row 2 removes
  no firewall rule.
- **The igloo is the one holding the source address** in `ip_allocations` (not
  released) whose status is `configuring`, `cloning` or `running`. A quarantined,
  stopped or unknown source gets nothing, and the refusal says `unknown_igloo`.
- **The decision order** is: an IP literal is refused (no allowed set exists until
  data sources, §8); the global blocklist (`network.egress_blocklist`, any port);
  the public registries (`network.public_registry_domains`, admin-editable, any
  port) unless the owner's `packages.allow_public_registries` is on; then the mode.
  `none` allows the source-control hosts (`github.com`, `*.githubusercontent.com`,
  `dev.azure.com`, `*.visualstudio.com`); `allowlist` adds the mandatory defaults
  and the igloo's `network.extra_domains`; `open` allows the rest. An unknown mode
  allows nothing. Registry profiles, AI providers and data sources join the
  allowed hosts with their rows.
- **Ports:** an entry without a port means 443, and `host:port` allows that port
  (§7.5: "other ports must be listed explicitly"). `security.debian.org` is allowed
  on 443 and on 80, because apt reaches it over plain HTTP. `open` allows 443 and 80.
- **`*.example.com` covers subdomains at any depth but not `example.com` itself,**
  so an apex must be listed on its own.
- **The proxy resolves the name itself and refuses it when any answer is not a
  public address** (private, loopback, link-local, shared address space,
  documentation, benchmarking, reserved, and the IPv6 prefixes that can carry an
  IPv4 address). It dials only the checked addresses, never the name, so a second
  DNS answer cannot lead elsewhere. Without this, `open` mode, or a domain whose
  DNS points inside the firm, would reach the internal networks §7 forbids; the
  gateway's forwarding rules are the second layer.
- **Plain HTTP is forwarded** (absolute `http://` URLs, for apt); `https://` must use
  CONNECT and anything else answers 400. The request goes out without
  `X-Forwarded-For`, so the igloo's address stays inside, and never through the
  server's own outbound proxy.
- **Every refusal is logged and audited** as `egress.deny` with the igloo, the
  owner's user id, host, port and reason. One row per refusal is written before the
  answer; aggregation in 2c bounds a client that retries in a loop. *Amended by
  D-948: one row a minute for the same destination and reason.*
- **A decision is taken when a connection opens.** A tunnel that is already open
  keeps running after the igloo's settings change; 2c tracks connections per igloo
  and can end them then.
- **The listener** is plain HTTP on Iglu's igloo-subnet address, port 3128
  (127.0.0.1 in mock mode), opened only when Proxmox is connected, like the internal
  listener. `/readyz` shows it through the `workers` check as `egress`, up while it
  serves.

## D-156: egress sets (§7.6)

- **Row 2b is split:** 2b1 the catalogue, its API and the proxy reading it (this
  entry); 2b2 the admin page and the set names in the new-igloo dialog.
- **A set's id is its slug** (`python-docs`, 2 to 64 lower-case letters, digits and
  dashes), because policies and igloo settings name sets by id
  (`network.egress_sets: [python-docs]`, §7.5 example). The id never changes; the
  name can, and is unique whatever the case.
- **Entries are `host` or `host:port`,** checked like other domain settings
  (lower-cased, duplicates dropped, IP addresses refused). This is where a port other
  than 443 is "listed explicitly" (§7.5).
- **Every set has an owner and a review date,** both required. Deleting the owner's
  user leaves the set without one rather than deleting it. Review reminders arrive
  with access reviews (§13.3, row 7).
- **Reading sets needs `policies.read` anywhere,** like reading policies, so policy
  editors can choose them; a set holds only domain names. Creating, changing and
  deleting need `catalog.egress.manage` and a recent sign-in, and are audited with
  the whole set. Change approval (§13.1) wraps these writes in row 7, like every
  other catalogue.
- **A set that a policy or an igloo names cannot be deleted** (409 `in_use`). An id
  that names no set adds no domain, so a set is never silently widened.
- **The proxy adds an allowlist igloo's sets to its extra domains** at every new
  connection, so a change reaches igloos at once.

## D-157: the egress sets admin page (§7.6)

- **Row 2b2 is split again:** 2b2 the admin page (this entry), 2b3 the set names in
  the new-igloo dialog, which needs the names readable by people without
  `policies.read` and so touches the igloo choices API.
- **Admin → Egress sets sits beside Policies** and opens with `policies.read`, like
  the API. New, Edit and Delete show only with `catalog.egress.manage`.
- **The id follows the name** (lower-case, dashes) until it is typed, and is shown
  only when creating, since policies name the set by it.
- **A new set is owned by whoever makes it and due for review in a year**; the owner
  is changed through the same people search as role assignments. The list flags a
  review due within 30 days and an overdue one, with a word and an icon, not colour
  alone.
- **Domains are typed one per line or separated by commas**; the server's message
  for a bad entry shows under the field.

## D-158: egress set names in the new-igloo dialog (§7.6, §6)

- **The igloo choices carry `egress_sets`**: id, name and description of each set
  the person's entitlement names, so people without `policies.read` see names, not
  ids. Only sets they may pick are sent; the catalogue stays an admin read.
- **An id that names no set is still offered as its id**, as before. Picking it adds
  no domain (D-156), and hiding it would make the entitlement look smaller than it is.

## D-159: allow aggregation (§7.5)

- **Row 2c is split:** 2c1 counts allowed traffic (this entry); 2c2 adds the
  connection and bandwidth limits and ends open tunnels whose settings no longer
  allow them.
- **Counting is on the data path, storing is not.** Each upstream connection is
  wrapped and adds its bytes to atomic counters; a worker takes and resets them
  every minute and adds them, per igloo and host, to `egress_usage`. Up is what the
  igloo sent, down what it received.
- **The minute is the one the counts were collected in**, so bytes can land up to a
  minute late. That is close enough for metering; anomaly detection can ask for
  finer slices if it needs them.
- **`egress_usage` has no foreign keys** and keeps the owner's id beside the igloo's,
  so the history outlives a deleted igloo or account. It is kept 395 days (a year of
  metering and a month to compare it with) and purged on each flush.
- **A flush that fails loses that minute** rather than risking double counting.

## D-160: egress connection and bandwidth limits (§7.5)

- **Row 2c gains 2c3:** ending open tunnels when the igloo's settings, entitlements or
  state stop allowing them is its own slice; 2c2 is the two limits.
- **Both limits are per igloo and per Iglu instance**, held in memory: the proxy runs
  on the igloo-facing address of one instance, so there is nothing to share.
- **`EGRESS_MAX_CONNECTIONS_PER_IGLOO` (default 200)** names the spec's unnamed
  connection limit. A request past it is refused like any other, as
  `too_many_connections`, and audited.
- **`EGRESS_MBPS_PER_IGLOO` (default 50) is shared by the igloo's connections, both
  directions together**, with a token bucket (`golang.org/x/time/rate`, the Go
  team's) of one second's worth, at least 64 KiB so a copy buffer always fits.
  Both values must be whole numbers of at least 1; there is no "unlimited".

## D-161: ending connections that are no longer allowed (§7.5)

- **A recheck every 30 seconds**, not a push from every place that changes settings,
  entitlements or an igloo's state: one loop covers them all, including a quarantine
  or a policy change, and new connections are already checked at once.
- **It asks the same questions as a new request**: the igloo behind the source
  address, then its rules for the host and port. An address that now belongs to no
  running igloo, or to another one, ends the connection as `unknown_igloo`.
- **An ended connection is a refusal**: logged and audited as `egress.deny` with the
  reason, like a new one.
- **A lookup that fails leaves the connection to the next pass** rather than cutting
  every tunnel when the database blinks; new requests still fail closed.

## D-162: proxy variables in igloos, the gateway config and the network check (§7.2, §7.5, §7.7)

- **One file, many readers.** The agent writes the proxy variables to
  `/etc/iglu/proxy.env`, and the template points code-server's unit, login shells and
  Docker's unit at it. apt gets its own file because `sudo` cleans the environment.
  The agent's own `git clone` passes the same lines, since it runs outside all of
  those. The proxy address is Iglu's internal address, port 3128; `no_proxy` is
  loopback plus that address until data sources (§8) add the hosts igloos reach
  directly.
- **The values are checked before they are written** (an `http://` address of host
  characters, and a list of host characters) so a bad configuration cannot end a line
  in the env or apt file.
- **The gateway config is a file in the repo**, `deploy/igloo-gateway.nft`, checked
  with `nft -c`. The README links it rather than copying it, so the two cannot drift.
  It drops all forwarding from or to the igloo bridge except to `iglu_infra` and
  `iglu_services`, rather than setting the whole FORWARD policy to drop, because on a
  Proxmox node the firewall's bridge netfilter would otherwise drop other guests'
  traffic. A dedicated router VM can add `policy drop`.
- **The cluster IPSets are kept by hand for now**; Iglu fills `iglu_services` from
  the data source catalogue with §8.
- **`scripts/verify-network.sh` runs inside the igloo** (through `pct exec`, or
  `here`) with bash's `/dev/tcp`, so it needs no tools the template may lack. It first
  checks that the proxy answers, since otherwise every refusal proves nothing, and
  warns when a target does not answer from the node either.

## D-163: package registries, slices and the catalogue (§9)

- **Slices.** 3a the registry catalogue and admin API; 3b registry profiles, the
  policy and dialog choice and profile hosts in the egress allowlist (§9.4); 3c the
  agent's generated files; 3d the admin pages with the file preview; 3e CA bundles,
  test connection and locked settings. Credentials are fetched from Key Vault, which
  is row 4, so until then the agent writes only the parts that need no secret.
- **Ids are slugs** (`nexus-pypi`), like egress sets, so profiles name registries
  readably and an id never changes.
- **The address is checked**: `https://`, or `http://` only for a host marked
  trusted; no user name or password (credentials live in Key Vault, §9.1), no query
  or fragment. The host is derived from it for the egress allowlist.
- **The secret is a name**, checked against Key Vault's rule for secret names
  (letters, digits and dashes, up to 127), required exactly when `auth` is not
  `none`; the database checks the same pairing.
- **Reading needs `policies.read`**, as for egress sets: a registry holds an address
  and a secret's name, and policy editors see what profiles use. Changes need
  `catalog.registries.manage` and step-up.
- **`ca_bundle_name` arrives with 3e**, together with the CA bundle upload it points
  at, as an added column.

## D-164: registry profiles (§9.2)

- **3b splits in two**: 3b1 the profile catalogue and admin API; 3b2 the dialog
  choice and the profile hosts in the egress allowlist (§9.4).
- **Entries** are registry ids per package manager, primary first, each checked to
  exist and to serve that package manager. A registry a profile uses, as an entry or
  an npm scope, cannot be deleted; a profile a policy or an igloo names cannot either.
- **Options are an allowlist per package manager**, typed (yes or no, whole number,
  one line of text, list, npm scopes naming npm registries, conda channels with https
  addresses). The spec's address-shaped options (`index-url`, `extra-index-url`,
  `registry`, `channels`, mirror URLs, `GOPROXY`, cargo's source, CRAN `repos`, the
  extension gallery) come from the entries rather than free text, so every address
  igloos are pointed at is a checked registry. `trusted-host` comes from the
  registry's own flag.
- **apt's signing key** comes with CA bundles in 3e, as an uploaded file, rather
  than as a free-text option.
- **Text is one line** (no control characters, up to 500), because it is written
  into configuration files.
- **3b2: profile hosts are allowed in every mode**, as §7.5 lists them for `none`
  too, and after the blocklist and the public registry block, so `is_public_upstream`
  registries stay behind `allow_public_registries`. Only enabled registries count.
  The entry keeps the address's port (http without one means 80). The dialog shows
  profiles by name, like egress sets.

## D-165: the files profiles write (§9.3)

- **3c splits in two**: 3c1 renders the files on the server, with the admin preview
  (`GET /api/admin/package-profiles/{id}/files`); 3c2 sends them to the agent, which
  writes them, removes the ones no longer sent and keeps them current at reconcile.
- **Iglu renders, the agent writes.** One pure function (`packages.Generate`) makes
  both the preview and what igloos get, so the preview is exactly what is written
  (§9.2). The agent stays a writer of a fixed set of paths.
- **Several profiles merge**: registries per package manager in profile order,
  duplicates dropped; an option comes from the first profile that sets it. The header
  names every profile with its version. Disabled registries are left out.
- **Formats** (checked against each tool's docs): pip reads `/etc/pip.conf` itself;
  uv reads `/etc/uv/uv.toml` with `[[index]]` tables, the primary as `default = true`
  (uv consults it last, like pip's `index-url` against `extra-index-url`) and
  `allow-insecure-host` for trusted hosts; npm reads `/etc/npmrc` through
  `NPM_CONFIG_GLOBALCONFIG`; apt gets a deb822 stanza per registry, suite `bookworm`
  and component `main` by default (the base template is Debian 12); Go gets
  `GOPROXY` as the registries comma-separated, never `direct`; cargo replaces
  crates.io with the primary as a sparse index; CRAN sets `repos` in
  `/usr/lib/R/etc/Rprofile.site` (Debian's `R_HOME`); the extension gallery is
  `EXTENSIONS_GALLERY` with Open VSX's `/vscode/gallery`, `/vscode/item` and
  `latestUrlTemplate`, as VSCodium sets them.
- **Variables** (`NPM_CONFIG_GLOBALCONFIG`, Go's, `EXTENSIONS_GALLERY`) go into
  `/etc/iglu/packages.env`, read by code-server's unit and login shells as
  `proxy.env` is; Go's are also in `/etc/profile.d/iglu-go.sh` as §9.3 names it.
- **Go options are restricted** to letters, digits and `._,/*=@:+~-` and space,
  because they are single-quoted into shell and EnvironmentFile syntax, where a
  quote cannot be escaped.
- **Maven, Gradle and cargo use the primary registry only** (one mirror, one source
  replacement), marked as a shortcut in the code.
- **Credential files wait for Key Vault** (row 4); the preview never holds one.
- **3c2: the agent writes only the fixed paths** in `agentapi.PackagePaths`, refuses a
  configuration naming any other before writing anything, and removes the listed
  paths not sent, so a profile taken away leaves nothing behind. A test keeps the
  generator's paths inside that list.
- **The files travel in apply-config** with the rest of the agent's configuration, so
  the reconcile loop's hash comparison pushes a changed profile or registry to running
  igloos without a restart (§9.3). Every igloo's hash changes once with this field;
  the agent rewrites nothing and restarts nothing for that.
- **Debian's own apt sources are moved aside** to `/etc/iglu/apt-defaults-off/` (out of
  apt's directories, so apt gives no notice about them) only when public registries
  are blocked and a profile gives apt a registry, and moved back otherwise.

## D-166: admin pages for registries and profiles (§9.1, §9.2)

- **3d splits in two**: 3d1 the registries pages; 3d2 the profiles pages with the
  file preview.
- **The registries pages follow the egress set pages**: a list, then one registry
  read-only until Edit, the same save bar, step-up and delete dialog. The Key Vault
  secret field shows only when credentials are used, and its value is cleared when
  they are not, as the API requires.
- **Badges** say what changes an igloo's reach: Disabled, Public upstream and Trusted
  host (the last with the alert icon, because it turns off certificate checks).
- **3d2, the profile editor**: one region per package manager, with its registries in
  order (Move up, Remove, and a list to add from) and its options shown only once it has
  a registry, as the API requires. Only enabled registries of that package manager are
  offered.
- **Options are edited as text** and converted by type on save: yes/no options are a
  three-way list (Tool default, Yes, No), lists are one value per line, maps are
  `name=value` lines. A value the page cannot read is sent as typed, so the server's
  refusal names it; the page keeps no second copy of the rules.
- **The file preview shows the saved profile**, not the draft, because it is the
  server's rendering (D-165). It reloads after each save.

## D-167: CA bundles (§9.1)

- **3e splits in six**: 3e1 the bundle catalogue and a registry's bundle; 3e2 the
  agent installs bundles and points tools at them; 3e3 the pages; 3e4 test connection;
  3e5 the apt signing key; 3e6 locked settings and their drift check.
- **A bundle is a catalogue row of its own** (`ca_bundles`, as §27 lists it), with a
  slug id like registries, so data sources (§8) can point at the same bundles later.
  `package_registries.ca_bundle_name` is a nullable foreign key to it, so a bundle a
  registry points at cannot be deleted and a registry cannot name a missing one.
- **The spec names no permission for bundles.** Settings group 10 puts them with
  registries and profiles, so they take `catalog.registries.manage` to change and
  `policies.read` to read.
- **Only certificates go in.** Every PEM block must be a `CERTIFICATE` that parses;
  a key or any other block is refused, as is text that is not PEM. Iglu keeps the
  certificates re-encoded, without comments, so what igloos install is exactly what
  was checked. The 64 KB limit is on what is uploaded.
- **Not refused**: a certificate that is expired or does not say it is a CA. Firms
  pin self-signed server certificates, and an expired one is the admin's to replace;
  the API returns each certificate's subject, issuer, dates, fingerprint and CA flag
  so the page can show both.
- **The audit record holds fingerprints**, not the PEM.
- **3e2, installing bundles**: the bundles of the enabled registries a profile uses
  (entries and npm scopes) become package files at
  `/usr/local/share/ca-certificates/iglu/<bundle>-<n>.crt`, one certificate per file,
  because `openssl rehash` reads only a file's first certificate (checked in Ubuntu
  24.04's `update-ca-certificates`, which finds `.crt` files in subdirectories and
  appends whole files to the bundle). They show in the profile preview like any file.
- **The agent runs `update-ca-certificates --fresh`** when that directory changed, so a
  removed certificate leaves no link behind, and restarts code-server so Node reads the
  store again. It owns the directory and removes what it was not sent. It checks each
  file is only parseable certificates before writing anything.
- **Tools are pointed at the system store**, not at the bundle alone, so public
  registries keep working where allowed: `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE`,
  `PIP_CERT`, `CURL_CA_BUNDLE`, `NODE_EXTRA_CA_CERTS`, `CARGO_HTTP_CAINFO` in
  `packages.env`, only when a bundle is written. apt, Go, .NET and R read the store
  already; Java needs `ca-certificates-java` in the template.
- **apply-config takes up to 4 MB** (was 64 KB), since one bundle may be 64 KB.
- **3e3, the pages** follow the registries pages: a list, one bundle read-only until
  Edit, the same save bar, step-up and delete dialog. The PEM is a monospace text area;
  the server's refusal shows beside it. Each certificate shows its subject, issuer
  ("itself" when self-signed), end date and fingerprint, with **Expired**, **Expires
  soon** (30 days, a choice of ours) and **Not a CA** badges, because the server
  accepts those (above). The registry form offers the bundles in a list with "None".
- **The browser test's certificate is a committed `.crt` fixture**, self-signed with a
  key that was thrown away; `.pem` stays ignored so no key is committed by mistake.
- **3e4, test connection**: Iglu is the igloos' gateway (their traffic leaves through
  its egress proxy), so "from the gateway path" means the server asks. One GET of a
  known index address per package manager (table in `docs/admin/packages.md`); the
  spec names pip's and npm's, the others are the cheapest address each protocol
  defines, and the URL itself where none is cheap and standard.
- **Guards**: `catalog.registries.manage` only (it makes Iglu send a request), no
  credentials, no redirects followed (the status is reported), 10 s, the body never
  read or returned, audited with the address and status. Registry addresses are
  internal by design, so private addresses are not refused; the admin who may set the
  address is the only one who may test it.
- **TLS is checked by hand** after the handshake, so an untrusted certificate is
  still described; the request then goes ahead only for a trusted host, as its tools
  would. No step-up, like Check access: nothing changes.
- **3e5, the apt signing key** is the apt option `signing_key`: one ASCII-armored
  OpenPGP public key, at most 64 KB. The server and the agent both check it (armor,
  CRC-24 checksum when present, a public-key packet first; a private key is refused).
- **It is written as `/etc/apt/keyrings/iglu-<profile>.asc`, not `.gpg`** as the spec
  shows: apt reads armored keys from `.asc` files, and the agent's JSON carries text,
  not the binary `.gpg` form. The `iglu-*` name is kept.
- **One key per profile, and each stanza trusts all of them** (`Signed-By` takes several
  keyrings). Every key came from an admin, and this needs no mapping of keys to
  registries when profiles merge. The agent removes an `iglu-*.asc` that was not sent
  and leaves other packages' keys alone; nothing restarts, apt reads keys when it runs.
- **3e6, locked settings**: the agent writes the user-level files (list in
  `docs/admin/packages.md`) root-owned with a one-line comment, or a bare root element
  where the format is XML, and Go's env file empty since it has no comments. It sets
  `FS_IMMUTABLE_FL` by ioctl on the open file where the container allows it, and
  carries on without it where not.
- **Through `os.Root` on the home folder**, so a link the person plants (`~/.pip` to
  `/etc`) never leads the root-run agent out of their home. A folder it makes is owned
  like the home folder, so `~/.config` stays theirs.
- **The person's own file is set aside**, not deleted, on the first lock, and put back
  on unlock; files changed later are drift and are replaced without being kept.
- **Drift reaches Iglu through `GET /status`**: the agent rechecks every five minutes
  and keeps the paths it fixed; the reconcile pass of a locked igloo asks for them and
  audits them as `igloo.reconcile` (`what: package_config`). Taking them clears them,
  so drift found as an audit write fails is lost until it recurs (a `shortcut:` note).
- **The lock and `packages.allow_public_registries` are read from the owner's
  entitlements**, not the igloo's settings: neither has the igloo scope, so the
  settings never held them. This also fixes 3c2, where Debian's apt sources were never
  turned off for that reason.

## D-168: Key Vault secrets and personal secrets (§12.10)

- **Row 4 splits in six**: 4a the secrets catalogue and its admin API; 4b the Key Vault
  client, a fake vault for mock mode, and delivery at first configure and every start
  (`POST /apply-secrets`, the tmpfs file, the fetch audit); 4c the dialog's choice,
  Refresh secrets and the reconcile loop removing what is no longer allowed; 4d
  personal secrets; 4e registry credentials on tmpfs; 4f the catalogue pages.
- **The catalogue keeps names, never values.** `secrets_catalog` has the columns §12.10
  lists plus `version` and timestamps. The API has no field for a value and the audit
  record holds the name, vault name and variable only.
- **The spec gives no classification scale for secrets.** They take the data sources'
  scale (public, internal, confidential, restricted), default confidential, so one
  word means the same everywhere.
- **The variable must be safe to export.** `[A-Z][A-Z0-9_]{1,63}` as for personal
  secrets, unique across the catalogue (two secrets under one variable would hide one
  of them), and never a variable the igloo sets itself: the shell's own (`HOME`,
  `PATH`...), the proxy and CA variables, the Go package variables, or anything under
  `LD_`, `IGLU_`, `BASH_` or `XDG_`. A secret under one of those would break the igloo
  or let a secret steer the loader.
- **The vault name** follows Key Vault's rule for secret names: 1 to 127 letters,
  digits and dashes.
- **Permissions**: `catalog.secrets.manage` changes the catalogue, with the usual
  step-up; `policies.read` reads it, as for the other catalogues. Deleting an entry is
  not refused while a policy names it, because `secrets.secret_names` holds names and
  globs: a name left behind matches nothing.
- **Change approval**: §12.10 puts the catalogue under change approval. That is row 7's
  work (D-201 on); these operations join its list of governed operations when both are
  on main.
- **A merged user's ownership moves** to the user kept, like egress sets.
- **Patterns match the catalogue id**, with Go's `path.Match` globs (`market-*`). The
  id is a fixed slug; names have spaces and case and can be renamed, which would
  silently change what a policy grants.
- **4b, the vault**: Azure's own Go SDK (`azsecrets` 1.5.1, `azidentity` 1.15.0, read
  from their docs and source). `GetSecret` with an empty version reads the current
  one; a 404 means the vault has no such secret. The identity is the standard Azure
  variables: a client secret or certificate through `EnvironmentCredential`, otherwise
  `ManagedIdentityCredential` (user-assigned when `AZURE_CLIENT_ID` is set). Not
  `DefaultAzureCredential`, which would also try developer sign-ins such as the Azure
  CLI and could borrow a person's access on a misconfigured server. Without
  `AZURE_KEYVAULT_URL` Iglu starts, and any secret an igloo asks for fails its fetch.
- **4b, which secrets go**: catalogue entries matched both by the igloo's
  `secrets.secret_names` and by the owner's entitlement, read at delivery, so a choice
  left after the entitlement went gets nothing.
- **4b, a missing secret does not stop the igloo**: it is audited as a failed
  `secret.fetch` and left out, and the others are delivered.
- **4b, the file is shell, and nothing restarts**: `/run/iglu/secrets.env` holds
  `export NAME='value'` lines (single quotes, `'` written as `'\''`), sourced by
  `/etc/profile.d/iglu-secrets.sh` and `/etc/bash.bashrc` in the template. It is not
  an `EnvironmentFile=` of code-server, because restarting code-server for a rotated
  secret would end open terminals; new terminals read the file instead. The agent
  refuses to write the file unless its folder is tmpfs (`statfs`), and writes it
  `O_EXCL` as `dev`'s, mode 600, then renames it into place.
- **4b, "wiped from memory"**: Go strings cannot be overwritten. Values live only in
  the delivery call and nothing keeps a reference after it; marked as a `shortcut:`.
- **4c, the choice**: `secrets.secret_names` in an igloo's settings lists catalogue
  ids, each matching one of the policy's patterns (a new registry flag,
  `PickFromGlobs`). Unlike other policy fields, an unchosen value defaults to none,
  not the whole entitlement: §12.10 says the dialog lets the user choose which of
  their entitled secrets to inject, so nothing is injected unasked. Shrinking the
  entitlement clamps the choice to what still matches.
- **4c, reconcile**: `igloos.delivered_secrets` (migration 00044) keeps the ids last
  handed over. Each pass compares it with what the settings and entitlement allow
  now and, when they differ, delivers the new set, which removes what is no longer
  allowed. Values are not compared: that would mean a vault read for every igloo on
  every pass, so a rotation waits for the next start or Refresh secrets.
- **4c, Refresh secrets** is synchronous (`POST /api/igloos/{id}/refresh-secrets`,
  202 with the igloo, 409 unless running), with the same permission and
  `Idempotency-Key` handling as the other igloo actions; it does not move the igloo
  through a transitional status because nothing in it stops.
- **4c2, the picker**: `GET /api/igloos/choices` adds `secrets`, the catalogue entries
  the person's patterns match (id, name, description; never the vault name or the
  variable). The dialog offers those in place of the raw patterns. Mock mode's
  Analyst-Notebook policy grants `market-*`, so analysts see two of the three seed
  entries. The card shows Refresh secrets only on a running igloo whose settings
  choose at least one secret.
- **4d, personal secrets**: `personal_secrets` (migration 00045) with the columns
  §12.10 lists. The value is sealed with the keyring, bound to the row's id, and
  capped at 32 KB of text. `igloo_ids` NULL means all the person's igloos; a chosen
  igloo must be one of theirs. `secrets.max_personal` keeps 0 as its
  registry default (a field's default grants nothing, D-088), and 0 with
  `secrets.personal` on means §12.10's default of 10. The delivered-set id of a personal secret carries its delivery and
  rotation time, so the reconcile loop delivers a rotation, a rescope or an expiry on
  its own. A file-delivered secret is `/run/iglu/personal/<name>` (folder 0700,
  file 0600, `dev`'s); a name clashing with a catalogue variable is left out, since
  the agent refuses a name sent twice. Merging accounts moves them (the same person),
  which is not the sharing or transfer §12.10 forbids. Deletion follows the igloos
  after a long suspension and, like them, waits while an igloo is on legal hold.
  The secret-scanning rule (§12.12) is its own row.
- **4d2, the My secrets page**: a section of Profile, as §12.10 places it, not a page
  of its own. One dialog adds and changes: the value field is a password field, empty
  when changing (empty keeps the value, anything typed rotates it), and the name is
  fixed once made. A lower-case name is sent in capitals. Expiry is picked as a day and
  sent as the end of that day in the person's time zone, so a secret lasts through
  the day it says. Without `secrets.personal` the section says so with a lock, and
  secrets kept from before stay listed so the person can still delete them. Mock mode
  grants `secrets.personal` in Dev-Standard and seeds alice's `OPENAI_API_KEY`.
- **4e, registry credentials** splits in three: 4e1 netrc and npmrc on tmpfs with the
  entitlement check; 4e2 a profile shown unavailable in the dialog, with the reason,
  and secrets masked in the admin preview; 4e3 Maven, Gradle, NuGet, cargo and apt.
- **4e1**: a registry's `auth_secret_name` stays a Key Vault name (D-163). §12.10 lets
  a profile add secrets only if the user is also entitled to them, and entitlements
  are globs on catalogue ids, so the secret counts as entitled when a catalogue entry
  holding that Key Vault name matches the owner's `secrets.secret_names`. With none,
  nobody is entitled, which is the safe default. pip, uv, conda and go read one
  netrc, located by `NETRC` (checked: uv's docs, and the go command's own
  `goauth_netrc` test); npm reads a user config, located by `NPM_CONFIG_USERCONFIG`
  (npm reads any `npm_config_*` variable, as `NPM_CONFIG_GLOBALCONFIG` already
  relies on), with per-registry `_authToken` or `_auth` lines (checked: npm's npmrc
  docs). A file goes, header only, whenever `packages.env` names it, so a tool finds
  an empty file rather than a missing one (the go command fails on a missing
  `NETRC`). Basic secrets are `user:password` and may hold no spaces, which would end
  a netrc token. The credentials ride `/apply-secrets` with the other secrets, so
  rotation follows the same start, resume and Refresh secrets rules; the
  delivered-set id names each registry and secret, so a profile or entitlement change
  re-delivers.
- **4d3, expiry reminders**: the reminders pass (the same one as role and grant
  reminders) sends the owner a mutable `secret.expiring` notice once within 7 days
  and once within 1 day of the expiry. The once-only key holds the expiry time, so
  moving the date starts a fresh countdown instead of staying silent. Only the owner
  is told: a personal secret is nobody else's business.
- **4e2, locked profiles**: a profile the owner is entitled to stays in the dialog's
  list, greyed out with the reason naming the registry, rather than hidden, so the
  person knows what to ask for; one already on an igloo can still be cleared. The
  same check (the 4e1 catalogue match) runs in the settings check shared by create
  and edit, so a request that skips the dialog gets a 422 `not_entitled` violation on
  `packages.package_profiles`. The reason names the registry, never the Key Vault
  secret. The admin preview renders the credential files through the same code with
  `********` for every secret (basic `npm` lines show `_auth=********`, not the
  base64 of the mask) and adds a comment for a registry that would get nothing.
- **4e3 splits in two**: 4e3a Gradle and cargo, whose tools can read a credential
  file named in their system config, so the secret stays on tmpfs with no new
  variable; 4e3b Maven, NuGet and apt, which each need a way to point at a file
  outside their usual places (Maven's `MAVEN_ARGS` exists only from 3.9).
- **4e3a**: the Gradle init script reads `/run/iglu/creds/gradle`, a properties file,
  at each build and sets `credentials { username; password }` on the mirror
  (checked: Gradle's declaring-repositories guide); only `basic` works, since a Maven
  repository takes no bearer token there. Properties are ISO-8859-1, so the values
  escape backslashes and anything past ASCII. cargo: a registry with credentials is
  written as `[registries.iglu]` (only named registries take
  `credential-provider`, and `replace-with` may name one; checked: cargo's config
  and source-replacement pages) with `cargo:token-from-stdout cat
  /run/iglu/creds/cargo`; the file is the bare Authorization value with no header,
  since cargo would send a header line as the token. The registry must declare
  `auth-required: true` for cargo to send it on downloads (checked: cargo's registry
  index page).
- **Fix to 3c1's paths** (found while checking 4e3): three files were written where
  their tools never look. Gradle reads init scripts only from `$GRADLE_USER_HOME`
  and an installed distribution's `init.d`, and only `*.init.gradle` there (checked:
  Gradle's init-scripts page), so the script is now
  `/home/dev/.gradle/init.d/iglu.init.gradle`, its folders made as `dev`'s because
  Gradle keeps caches there. cargo reads no `/etc` file but walks up from the
  project to `/.cargo/config.toml` (checked: cargo's config page), so that is the
  file; `~/.cargo/config.toml` is nearer and still wins, as user overrides should.
  NuGet's computer-level file on Linux is in `/etc/opt/NuGet/Config` (checked:
  NuGet's configuring-behaviour page). The old paths stay on the agent's list, never
  sent, so the agent removes what earlier versions left.
- **4e3b, Maven and NuGet**: both keep credentials inside their settings, and
  neither reads a separate credential file. Maven's `MAVEN_ARGS` (to point `-gs` at
  tmpfs) exists only from 3.9 and Debian 12 ships 3.8.7; environment interpolation
  would put the secret in every process's environment. So when the registry has
  `auth`, the system settings path becomes a symbolic link to the whole settings on
  tmpfs (0600, `dev`'s), sent through apply-secrets; the agent accepts a link only
  at the two paths in `agentapi.PackageLinks`, each to its one target. Debian's
  `maven` package makes `/usr/share/maven/conf` a link to `/etc/maven` (checked: the
  package's file list), so Maven reads it as its global settings. NuGet's source
  keys become element names under `packageSourceCredentials` (checked: NuGet's
  config reference); a leading digit is encoded `_x0031_` as XmlConvert does. Both
  take `basic` only. apt splits off as 4e3c, because apt reads its auth files as
  root and `_apt`, which needs checking.
- **4e3c, apt**: checked on apt 2.8 with strace: the download method opens
  `/etc/apt/auth.conf.d/*.conf` as root, then drops to `_apt`, and follows a symbolic
  link. So `/etc/apt/auth.conf.d/iglu.conf` links to `/run/iglu/creds/apt` like
  Maven's settings (the agent's third `PackageLinks` entry). Each entry names the
  machine as `scheme://host[:port]/path`: without the scheme apt matches https only
  (it warns and skips an http match), and the path keeps the login to that
  repository. Checked end to end against a local server: apt sent the Basic header.
  The same run showed apt has no comment syntax (it read the words of a `#` line as
  tokens and matched a `machine` in it), so the file has no header line. `basic`
  becomes `machine … login … password …`; `netrc` is written as it is; apt takes no
  bearer token.
- **4f, the catalogue pages**: Admin → Secrets follows the CA bundles page (list,
  one entry, edit in place, step-up kept across a fresh sign-in). The form suggests
  the variable from the name, as it suggests the id, until the person types one.
  The owner reuses the overrides page's person search, moved to `PersonPicker`,
  which now also shows the current owner when the search does not find them. A
  new entry starts `confidential`, as the API defaults. Textareas now inherit the
  app font like inputs; the host, member and profile option boxes keep the
  monospaced style on purpose.

## D-169: The git credential broker (§10)

Slices: 5a the broker on the server (`POST /internal/git-credential`, its checks, the
hourly limit, audit); 5b GitHub tokens for it; 5c the Azure DevOps write scope for
pushing; 5d the igloo side (`git-credential-iglu`, git's configuration, the template).

- **5a, who is asking**: the igloo's agent token (from enrolment, D-121) as a bearer
  token, and the calling address (the TCP peer, never a header) must both match one
  igloo. A token copied out of an igloo is useless from anywhere else. No match is a
  bare 401.
- **5a, the checks**, in §10's order: the igloo is `running` (a quarantined, stopped
  or still configuring igloo gets nothing); its owner is active; git's protocol is
  https and its host and path name a repository at github.com
  (`<org>/<repo>[.git]`) or dev.azure.com (`<org>/<project>/_git/<repo>`), the clone
  URLs Iglu hands out; and the repository is one the owner may clone, through the
  same `source.Service.Repo` the clone dialog uses (entitled provider, org allowlist,
  `repo_allow_patterns`, visible to the person at the provider). Write access needs
  both `source.git_push` and the provider's own push permission.
- **5a, read or write**: git's credential protocol does not say whether git will push.
  So the token's own reach decides: without push, the token must be one that cannot
  push. An Azure DevOps token with `vso.code` reads only. A GitHub user token can push
  wherever the person can (see 5b). Until 5c, Azure DevOps pushes fail at Azure DevOps, which is the safe way
  round.
- **5a, 60 minutes**: providers' tokens last longer (GitHub user tokens 8 hours, Entra
  tokens 60 to 90 minutes). Iglu cannot shorten them, so git is told the credential
  expires at the provider's expiry or 60 minutes on, whichever is sooner
  (`expires_at`, which the helper passes on as `password_expiry_utc`). git then asks
  again rather than reusing it.
- **5b, GitHub: the person's own token (Chris chose, 2026-12-20)**: offered against a
  GitHub App installation token scoped to the one repository (1 hour, `contents:
  read` unless push is allowed), Chris chose the person's own user-to-server token,
  which Iglu already holds and refreshes. Consequence, recorded on purpose: spec §10's
  "when `git_push=false`, request tokens with `contents: read` only" is not met for
  GitHub. The token reaches every repository the person can reach and can push
  wherever GitHub lets them, whatever `source.git_push` says; only the broker's
  repository checks and GitHub's own permissions apply. The token lives up to 8 hours
  at GitHub, though git is told it ends within 60 minutes. The `read_only` refusal
  is gone. Azure DevOps still enforces read-only (5c).
- **5a, Azure DevOps as basic authentication**: Microsoft's own Git Credential Manager
  hands git the person's Entra access token as the password of basic authentication
  (checked in its source, `AzureReposHostProvider.cs`: `new GitCredential(userName,
  accessToken)`), and git 2.39 on the template's Debian 12 can only send basic
  credentials through a helper (bearer needs git 2.46; bookworm-backports has no newer
  git, checked in the archive's package list). So the answer is a user name (`iglu`,
  which Azure DevOps ignores) and the token as password, for both providers.
- **5c, a second app registration for pushing (Chris chose, 2026-12-20)**: Microsoft
  puts every scope a person has consented to on a resource into each token for it
  ("Resources and scopes", Microsoft Learn: "all the scopes you have previously
  consented to for that resource will be returned, regardless of what scope was
  requested"). Asking the sign-in app for `vso.code_write` would make every reader's
  Azure DevOps token writable, and tenant-wide admin consent would do it for everyone.
  So pushing uses a second app, the push app (`identity.entra_push_client_id`,
  `IGLU_ENTRA_PUSH_CLIENT_SECRET`, redirect `/auth/ado-push/callback`), asking only
  `openid offline_access vso.code_write`. Only people whose policies give them Azure
  DevOps and `source.git_push` can start linking it, and it is checked again when
  Microsoft sends them back.
- **5c, whose account**: the push app's id token is verified like sign-in's (signature,
  audience = the push app, nonce, tenant), and its `oid` must be the person's own
  active Microsoft account in Iglu, so nobody can link a colleague's consent.
- **5c, the link**: `ado_push_links` (migration 00047) keeps the push app's refresh
  token sealed with the keyring (context `ado_push_links.refresh_token:<Microsoft oid>`,
  resealed by `rotate-keys`). The context names the account, not the user, so merging
  two people moves the link with the Microsoft account; the kept user's own link wins. Its access token is cached like sign-in's. Microsoft refusing the
  refresh token (`invalid_grant`, consent withdrawn) deletes the link, so the person
  links again. Unlinking is the person's own, on the Profile page.
- **5c, which token the broker gives**: a write request for Azure DevOps (the owner may
  push, per `source.git_push` and the repository) uses the push token when linked and
  otherwise the read token, so fetching keeps working and a push fails at Azure DevOps.
  No new refusal code.
- **5c, mock**: the mock push app sends the browser to the Microsoft picker, which comes
  back to the push app's callback; the person picked is the consenting account.
- **5d, the helper asks the agent**: the agent token is root's (0600), and the
  helper runs as `dev`, so the helper never sees it. `git-credential-iglu` (a two-line
  script calling `iglu-agent git-credential`, so the template ships one binary) asks
  the agent on the unix socket `/run/iglu/git.sock` (root:dev 0660); the agent reads
  its token afresh each time (Iglu rotates it on resume) and asks the broker. Only
  `get` does anything: git never stores or erases Iglu's credentials. A refusal is
  printed and answered with `quit=1`, so git does not prompt for a password. Checked
  end to end with git 2.43 `git credential fill` against the helper; git 2.39
  ignores `password_expiry_utc`, so it simply asks again on the next operation.
- **5d, scoped to the providers**: `credential.<url>.helper` and `useHttpPath` are set
  for `https://github.com` and `https://dev.azure.com` only, so other hosts' prompts
  are untouched.
- **5a, 60 an hour**: counted in `git_credential_issues` (migration 00046), so every
  instance sees the same count. The igloo's row is locked in its own statement first,
  so the count that follows sees other instances' inserts. Rows older than an hour go
  as the igloo asks again, and with the igloo.
- **5a, audit**: `igloo.git_credential` for every issuance (provider, repository,
  write) and every refusal (with its reason), by the owner and the igloo's address.
  The token is never logged or stored.

## D-200: Migrations may land out of number order (§15.4, §27)

P1 rows are now built side by side in separate threads. Each takes its migration
numbers from its own range so two slices never pick the same number: the main order
below 00100, rows 7 and 8 from 00100, rows 25 to 27 from 00200, rows 13, 20 and 21
from 00300. Decision ids follow the same split (D-200 to D-299 here).

- **goose refuses this by default.** It allows gaps, but a database that has applied
  00100 stops with "missing (out-of-order) migration" when 00042 arrives later
  (checked in goose v3.30.2, `provider.go` and `WithAllowOutofOrder`).
- **Iglu now builds its provider with `goose.WithAllowOutofOrder(true)`.** A missing
  earlier migration is applied first, then the later ones; the "migrations current"
  check still reports a schema that lacks one.
- **What this costs:** two databases can apply the same set in a different order. So
  a migration must not depend on one from another range that merged after it was
  written; within a range the numbers still give the order. Expand/contract (§15.4)
  already keeps migrations additive, which is what makes any order safe.

## D-227: barrier definitions (§5.9)

Slice 9a of row 9.

- **Sides are rows, not arrays.** The spec writes `side_a_group_ids[]`; a
  `barrier_sides` table holds the same thing with a restricting foreign key, so a
  group a barrier names cannot be deleted from under it (409 `in_barrier`). The API
  still shows and takes `side_a` and `side_b`.
- **Routes as §28 names them:** `GET/POST /api/admin/barriers`, `GET/PATCH
  /api/admin/barriers/{id}`. There is no delete; a barrier is switched off with
  `enabled: false`, so its history and events keep their barrier. PATCH carries the
  whole barrier with the version read, like the other catalogue changes.
- **`barriers.manage` reads them too.** Who is on which side of a barrier is itself
  sensitive, so neither admins nor auditors see barriers without the permission;
  the built-in `compliance` role holds it.
- **Governed like the other catalogues.** Barriers are in §13.1's scope, so creating
  and changing one is a change request under the usual mode, kept in history with
  roll back.
- All three tables arrive in one migration: crossings and stopped attempts are used
  by slices 9b to 9e.

## D-228: barrier_check and where it applies (§5.9)

Slice 9b.

- **One check, two forms.** `barriers.Check(actor, other)` returns the barrier that
  keeps them apart: always in block mode, and in crossing-required mode unless an
  approved, unexpired crossing between the two is in force, whoever asked for it.
  Sides come from `groups.Of`, so nested and linked membership count, and someone on
  both sides is across from everyone on either. The API's `barrierStop` records the
  attempt (a `barrier_events` row and a `barrier.blocked` audit event);
  `barrierBetween` only answers, for hiding people from lists, since not finding
  someone is no attempt and would set off the anomaly rule.
- **`barriers.exempt` covers every check.** The spec names it for support and admin
  inspection; its description is "work across information barriers without a
  crossing", and compliance needs to see everyone to run barriers, so it applies to
  lists and routing too.
- **Where it applies today:**
  - admin inspection of someone's igloo: every route that goes through `iglooFor`
    (view, graphs, timeline, disk use, logs, messages, actions); the igloo answers
    404, as hosted sites do across a barrier;
  - the admin people list and the role-assignment person search hide people across
    a barrier;
  - access requests are never routed to an owner or helpdesk member across a barrier,
    and deciding one is refused with the barrier named.
- **Added with their features:** read-only shares and live collaboration (§12.14,
  §12.19), hosted-site audiences (§24), project collaborators and transfers (§10.1,
  §25.2), team templates (§12.16), data sources with `barrier_side` (§8.1) and
  global search (§29.2) call the same check when those rows land. *Amended by D-193:
  what the hosted-site check covers, and where it stops.* Group membership
  conflicts are slice 9c.
- **Not cached yet.** Sides are read on each check; the LISTEN/NOTIFY cache of §18
  comes when profiles ask for it (`shortcut:` in `check.go`).

## D-229: group conflicts and the compliance override (§5.9)

Slice 9c.

- **Checked where people are added by hand:** adding members and applying a member
  import. A person counts as joining the group and every group above it; it is a
  conflict when that gives them a side of a barrier they did not have and so puts
  them on both. Refused with 409 `barrier_conflict`, naming the barrier and listing
  each person in `details.conflicts`; each refusal is a stopped attempt.
- **The override is a field, not a route:** `barrier_override_reason` (10 to 500
  characters) on the same request, honoured only for `barriers.manage` holders, who
  still need the right to manage the group's members. It is audited as
  `barrier.override` with the conflicts and reason. The person is then on both sides
  and, by D-228, across from everyone on either.
- **Not checked here:** putting a group under another, linking it to an Entra group or
  GitHub team, and memberships that arrive from those providers can also put people
  on both sides. Those are changes to groups, not to one person, and they are found
  by the barrier reconcile of slice 9e, which reports them to compliance.

## D-230: wall crossings (§5.9)

Slice 9d.

- **Between two people, for now.** A crossing names the person asking and the person
  on the other side (`counterpart_json` `{"type":"user"}`); the barrier is the one
  that stands between them, found when it is asked for. Crossings to a resource
  (`{"type":"resource"}`) arrive with the shared resources of §8, §12.14 and §24,
  whose checks map to a person today (an igloo to its owner).
- **Routes.** §28's `GET/POST /api/admin/barrier-crossings` and
  `POST .../{id}/approve|reject|revoke` (one route with the decision as a path
  segment), plus `GET .../export` for the register as CSV, `GET /api/me/barrier-crossings`
  and `POST /api/me/barrier-crossings` for people asking themselves. The admin POST
  asks on someone's behalf and needs `barriers.manage`; the register and decisions
  need `barriers.cross_approve`.
- **The other person is named by email, UPN or sign-in name,** since people across a
  barrier are hidden from pickers (D-228). Asking says whether a barrier stands
  between them, which the person asking already believes.
- **Separation of duties.** Neither person in a crossing may decide it. A
  crossing waiting does not open the barrier; an approved one runs for its 1 to 30
  days from the approval and then ends by itself (`expired` is worked out, not
  stored). `block` barriers cannot be crossed. One crossing between two people may
  be waiting or in force at a time.
- **Its own approval, not a change request.** A crossing is decided by a
  `barriers.cross_approve` holder, which is the approval the spec gives it, so the
  routes are named in `ungoverned`.
- **Left for later slices:** the badge on objects a crossing touches (the page,
  9f) and active crossings as access review items reviewed by compliance (§13.3,
  slice 9g).

## D-300: metrics endpoint and how row 25 is sliced (§19.2–19.4)

- **Row 25 in five slices**: 25a `/metrics`, its protection and the gauges read from
  what Iglu already stores; 25b the counters and histograms of features that exist
  (provisioning, egress, reconcile, sign-ins, external systems); 25c the per-igloo
  graph data (Proxmox `rrddata`, disk usage, events); 25d the igloo page's charts;
  25e the Grafana dashboard, the alert rules and the log fields.
- **A metric arrives with its feature.** §19.2 lists metrics for features later in
  the P1 order (credentials, jobs, downloads, sites, backups, GPUs, search). Each of
  those rows adds its own; `docs/admin/metrics.md` lists only what is published.
- **`METRICS_TOKEN` or `METRICS_ALLOW_CIDRS`: either admits.** The spec says "or". A
  caller in an allowed range needs no token; a caller with the token may come from
  anywhere. With neither set the route answers 404, so a fresh install publishes
  nothing. A refused caller gets 401 with a `Bearer` challenge.
- **The token is at least 32 characters**, checked at startup, and compared in
  constant time over SHA-256 digests. The spec gives no minimum.
- **The caller's address is the one the rest of Iglu uses** (`system.trusted_proxy_cidrs`
  decides whether `X-Forwarded-For` counts), so a forged header opens nothing.
- **Mock mode allows loopback** when neither variable is set, so `make demo` shows the
  metrics with no setup (§30).
- **Gauges are read from the database at each scrape** (three grouped counts), not kept
  in memory, so they are right after a restart and with a second instance. A failed
  read fails the scrape: zeros would read as "no igloos".
- **`iglu_igloos` always carries every status**, at 0 when empty, so graphs have no gaps.
  `iglu_queue_length` is the count of `queued` igloos.
- **`iglu_worker_last_run_timestamp` is the last pass without error** (§19.1's "last
  successful run"), 0 if never.
- **The Go runtime and process collectors are included.** They cost nothing and are what
  an operator looks at first when the server misbehaves.
- **`/metrics` is in `api/openapi.yaml`** as `text/plain`, like `/healthz`, so the route
  check covers it. The handler writes through `promhttp`, which sets the exact
  Prometheus content type and compresses.

## D-201: Change approval runs a change inside one transaction (§13.1)

Row 7 is built in the slices 7a to 7g that STATUS.md lists. This is the choice under
all of them.

The spec wants saving to create a change request "instead of applying", with a diff
and an impact analysis, and approval to "apply the change atomically". Iglu already
has some forty admin operations in scope, each with its own validation and refusals.

- **A change request keeps the request itself and runs it twice through the same
  code.** When it is proposed, the operation runs inside a database transaction that
  is rolled back: the author gets every refusal they would have got before, and the
  state before and after gives the diff. When it is approved, the operation runs
  again inside a transaction that also marks the request applied, so both happen or
  neither does. No operation needs a second "validate only" or "apply" path that
  could drift from the first.
- **The transaction travels in the context** (`store.WithTx`). Services keep a
  `store.DB` in place of the pool: outside such a context it is the pool, inside it
  every query goes to that transaction and a service's own `Begin` becomes a
  savepoint. Constructors still take the pool, so nothing else changes. Converted
  here: settings, roles, policies, groups, overrides, egress sets, package registries
  and profiles, notifications and the audit log.
- **State outside the database waits for the commit.** `settings.Apply` leaves the
  values in memory alone under a caller's transaction; the caller runs `Load` after
  committing. Postgres holds `NOTIFY` until commit by itself, so listeners (the
  entitlements cache, reconcile) hear nothing of a rolled-back trial.
- **The audit log uses the same handle**, so an approved change and its audit events
  commit together (the gap issue #113 describes stayed for changes made directly, until D-971).
- **Rejected: a `Propose` and an `Apply` function per kind of object.** About twenty
  kinds today and as many again by the end of P1, each needing both kept in step with
  the direct path. **Rejected: validating only at approval.** The author would learn
  of a mistake from the approver, days later.

## D-202: Change requests (§13.1)

Slice 7b, on top of D-201.

- **Saving answers 202 with the change request** (`components/responses/ChangeProposed`)
  on every governed operation, while four-eyes approval is on and bootstrap mode is
  over. Clients that already handle 2xx keep working; the screens learn to show it
  in 7e. The request is tried first in a transaction that is rolled back, so a change
  Iglu would refuse gets the operation's usual refusal and stores nothing.
- **The reason travels in a header, `Iglu-Change-Reason`** (percent-encoded), so no
  request body changes shape. It is needed when the change will wait; a change that
  applies at once keeps it if given.
- **The governed list is a table in `internal/api/changes.go`**, with every other admin
  operation that changes something named, with its reason, in a second table. A test
  fails when an operation is in neither. Settings changes wait only when one of their
  settings is four-eyes or they change a ceiling, and then wait whole (D-067).
  Creating a group waits only when it names parents; changing one only when its
  parents change. Members wait only with `admins.membership_changes_need_approval`.
- **Approval runs the stored request in its author's name**, not the approver's:
  the author's permissions decided what they could propose, and the change records
  them as its maker (`created_by`, audit actor). Their eligible roles count as
  activated for it (`roles.AsActivated`), because approval may take longer than an
  activation lasts. The approver's own check is `changes.approve` for the whole
  organisation.
- **Stale requests.** Applying a change marks the other open requests with the same
  kind and target stale. At approval Iglu also compares the object now with the
  request's "before": if a part the request changes no longer has its before value,
  the request is stale. So is one Iglu now refuses (the refusal is in
  `details.refusal`) and one whose author is no longer active. A stale request can be
  rejected or withdrawn, not approved.
- **Never the author, never the beneficiary.** The author cannot approve or reject;
  nobody approves a role assignment naming themselves (§4.1).
- **Bootstrap mode** counts the people who can approve now (`roles.Holders`, so an
  eligible approver counts while activated). It ends for good, recorded in
  `change_approval_state`, the first time two can. Changes in bootstrap mode, or with
  `admins.require_four_eyes` off, apply at once and are stored as applied requests
  with that mode, which 7c's retrospective review reads.
- **New settings** in Admins & roles (so four-eyes themselves): `admins.require_four_eyes`
  (seed `REQUIRE_FOUR_EYES`, default true; read failing closed),
  `admins.change_request_expiry_days` (7) and
  `admins.membership_changes_need_approval` (false).
- **Expiry** is a 15-minute worker that marks pending requests past their time expired
  and tells their authors. Deciding one also checks the time.
- **Who sees requests:** `policies.read` everywhere shows every request; anyone else
  with an admin screen sees their own. Withdrawing is the author's.
- **Account merge** moves a merged person's requests to the account kept.
- **Browser tests start the server with `REQUIRE_FOUR_EYES=false`** until the screens
  arrive (7e), since they exercise direct editing.

## D-203: Emergency changes, reviews and warnings (§13.1)

Slice 7c, on top of D-202.

- **"Emergency, apply now" is a header, `Iglu-Change-Emergency: true`,** beside the
  reason header, on every governed operation. It needs the built-in `admin` role for
  the whole organisation (the spec says "an `admin`"; no permission marks it, so the
  role is checked by name) and a reason. With approval off or in bootstrap mode it
  changes nothing: those apply at once already.
- **Retrospective approval is a review, not a second apply.** An emergency or
  bootstrap change has already applied, so a second person records that they looked
  (`POST …/review`, `changes.approve`, never the author). Disagreeing means rolling it
  back (7f), which is itself a change request. Bootstrap changes join the review
  queue only once bootstrap mode is over, as the spec orders.
- **Alerts** use one critical kind, `alert.change_approval`, sent at most once a day
  per emergency (to approvers) and once a day while fewer than two can approve after
  bootstrap (to `roles.assign` holders, who can fix it). A 15-minute worker
  (`change-requests`) does this and the expiry.
- **"Only emergency changes are possible"** with fewer than two approvers after
  bootstrap: Iglu still accepts proposals, because a change by someone else can still
  be approved by the one approver; the one approver's own changes can apply only as
  emergencies. The warning `few_approvers` says so. This is the D-147 four-eyes
  warning; `GET /api/admin/warnings` also gains `four_eyes_off`, `bootstrap` and
  `unreviewed_changes`.
- **`change_request_id`** on settings, ceilings and role assignments (D-009) becomes a
  foreign key and is filled when a change request applies, in the same transaction; a
  direct change clears it.

## D-204: Impact analysis of a change (§13.1)

Slice 7d, on top of D-203.

- **The analysis is a comparison, not a model.** Iglu already tries every change in
  a rolled-back transaction (D-202), so it reads everything a change could move
  inside that transaction just before and just after the trial, and compares. Any
  governed change is covered the same way, with no per-kind rules to drift.
- **What is read:** each active person's entitlements and permissions, each group's
  effective settings, and every igloo that still holds settings. Entitlements
  inside a transaction bypass the cache, which would otherwise hide the trial or
  keep it. Permissions are worked out as in a Microsoft session, since roles count
  in no other.
- **Gained or lost follows the field's ceiling rule** (§5.3 step 4): the less
  permissive of two values is "lost", the more permissive "gained"; preferences,
  rules and values that cap each other are "changed".
- **Tightened igloos** are running igloos whose settings the new entitlements refuse
  and the old ones allowed, as the reconcile loop would clamp them. If any such
  setting needs a restart (`Restart: igloo`), the igloo counts as tightened on
  restart; otherwise at once.
- **Stored with the request** (`impact_json`) as it was when proposed; it is not
  worked out again at approval. Lists show twenty names, counts are whole.
- shortcut: people are worked out one at a time, fine for hundreds; past a few
  thousand, read the shared inputs once and compute in memory.

## D-205: The change requests page (§13.1, §28)

Slice 7e1, on top of D-204.

- **7e splits in two.** 7e1 is the page (`/admin/changes`, the link change
  notifications already carry); 7e2 is the reason prompt on every save and the
  browser tests with approval on, which touch every editor.
- **Queues are tabs on one page**, chosen by `?queue=`. The spec names "Awaiting my
  approval", "My requests" and "All"; "Needs review" is added for the retrospective
  reviews of D-203. People without `changes.approve` see only theirs and All, and
  start at theirs.
- **The diff is generic:** the before and after objects the API stored are compared
  field by field by dotted path, lists as a whole. Keys every save changes
  (`version`, timestamps) and an `id` beside a `name` are left out, and an empty
  string counts as nothing, so a new object lists only what it holds.
- **Applied requests are not shown in the warm accent**, which means "running"
  (§29); pending is informational, rejected red, emergency and bootstrap flagged red.

## D-206: The reason prompt on every save (§13.1)

Slice 7e2, on top of D-205.

- **The API client asks, not each editor.** A governed save is sent as it always
  was. When the server answers 422 `reason_required`, the client opens one dialog
  (mounted in the page shell), then sends the same request again with
  `Iglu-Change-Reason` and, if ticked, `Iglu-Change-Emergency`. A 202 that carries
  a `change_request` opens that request with a "Sent for approval" notice and
  rejects the editor's promise with `change_proposed`, so no editor ever takes a
  proposal for the saved object. Other 202 answers (igloo actions) pass through.
  Every editor, present and future, gets the flow with no code of its own.
- **`GET /api/me` says `emergency_changes`** (the global `admin` role, the same check
  the server makes), so only those who may tick "Emergency, apply now" see it.
- **The browser suite keeps approval off** (a small deployment, spec §13.1), so
  each flow still saves directly. `four-eyes.spec.ts` runs as its own project after
  the others: it turns approval on, proposes, approves, makes and reviews an
  emergency change, then turns approval off through a second approver. This
  replaces the "until 7e" note of D-202.

## D-207: Versions, history and roll back (§13.2)

Slice 7f1. 7f is split: 7f1 the versions and their API, 7f2 the History tab, 7f3
the policy versions igloos record, 7f4 a setting's history.

- **What is versioned.** Policies, egress sets, package registries, CA bundles,
  package profiles, roles, groups, user overrides and secrets catalogue entries: the governed kinds that are one
  object with its own view. Settings get their history per key in 7f4. A group's
  attached policies, group values, role assignments and members are versioned
  through the policy, group or role they change, or not at all (a member list is
  covered by access reviews, §13.3).
- **Every applied change, not only approved ones.** A version is kept in the
  transaction that applies the change: at approval, at once (approval off,
  bootstrap, emergency), and for a change that needs no request at all (a group
  renamed without touching its parents), which now runs through the same path
  without a change request. A delete keeps a version with no content.
- **The number is the object's own version** where its view carries one, else the
  next: igloos and the explanation map can then say "policy Dev-Standard v7" and
  mean the row the history shows. History kept from this release starts at the
  version the object has reached.
- **Immutable in the database.** A trigger refuses updates and deletes, apart from
  `ON DELETE SET NULL` of the user. A version references its change request with
  `ON DELETE RESTRICT`.
- **Roll back is the same edit made again.** It takes the version's view, keeps only
  the fields the change route accepts (references cut to ids), sets the version the
  caller read, and sends it to that route as the caller, with their headers. The
  route checks their permission and approval applies as for any edit; a change Iglu
  now refuses is refused. A deleted object is not rolled back (409): recreating it
  under its old id would need a route of its own, and creating it again is clear.
- **Who sees history.** `policies.read` (the same as change requests), and the right
  to see the object now, checked by reading its view as the caller. A deleted
  object's versions stay visible to `policies.read`.

## D-208: The History tab (§13.2)

Slice 7f2, on top of D-207.

- **A tab under the object's own page.** Each versioned object's page gets a
  Details | History tab bar; History is its own route, `<object page>/history`, so
  the admin section stays the object's and a link to a history can be shared.
  Built-in groups and roles show the tab too: their history is simply empty.
- **Compare any two versions.** Two pickers, From and To, default to the version
  before the latest and the latest; From can also be "nothing", which shows the
  whole first version. The diff reuses the change request screen's field diff.
- **Roll back** is offered on every version but the latest and deletions, while the
  object exists, to people whose permissions include the kind's edit permission.
  It goes through the shared reason prompt (D-206): with approval on, the new
  change request opens; with approval off, the page says it applied.

## D-209: Igloos record the policy versions behind them (§13.2)

Slice 7f3, on top of D-208.

- **One column, one event per change.** `igloos.policy_versions_json` holds the
  policies, at the versions read, that had a say on any of the owner's entitlements
  at the last reconcile, sorted by name. The reconcile loop writes it only when the
  list changes, and keeps an igloo event `reconcile.policies` with the list before
  and after, so the igloo's own history says which versions shaped it when. It is
  not audited: no setting of the igloo changed (a clamp that follows is, as before).
- **Every policy with a say**, not only the one that decided each value: a
  restrict that capped nothing still shaped the result.
- **Shown where the igloo is.** The API returns `policy_versions` on every igloo,
  and the dashboard card lists them ("Dev-Standard v7"). The explanation map
  already names each step's policy and version, from the person's
  current entitlements.

## D-210: A setting's history from the same versions (§5.7, §13.2)

Slice 7f4, on top of D-209.

- **One version per setting.** A settings PATCH can change many keys; each key it
  changed keeps its own `setting` version (`{value, ceiling}` as the save left it),
  so a setting's history reads like any object's. The version number counts that
  key's own saves.
- **A group's value is a policy.** Saving a group's own value for a setting writes
  the group's policy, so it keeps a `policy` version and shows on that policy's
  History tab.
- **Roll back is a settings PATCH.** Rolling a setting back sends
  `PATCH /api/admin/settings` with the old value and, where it differs, the old
  ceiling (a missing ceiling becomes a ceiling reset), as the caller with their
  reason, so validation, `settings.manage` and approval apply as to a hand edit.
- **Sensitive settings are not rolled back.** Their stored values are not shown,
  so rolling back to one would restore a secret nobody can see; the API answers
  409 `sensitive`. Unknown keys answer the same.
- **The link sits on each setting.** The settings page shows a History link beside
  every setting, for everyone who can read settings; the page is
  `/admin/settings/history/<key>`.

## D-211: Access reviews (§13.3)

Slice 7g1, on top of D-210. The reviewer page (7g2) and reports (7g3) follow.

- **A campaign is one run.** A recurring campaign inserts its next run, dates
  moved by its cadence and pointing back at it (`previous_id`, unique), when it
  starts, so a run is never made twice and each can be read on its own.
- **What a review covers.** A review of groups lists their direct members, and
  for information the members a linked Entra group or GitHub team makes. A
  review of everything (no groups) adds user overrides, temporary grants and
  role assignments, which belong to no group. Pending members, data access
  grants, wall crossings, team templates and firm-wide hosted sites join the
  item list when those features land (rows 4.2, 8, 5.9, 12.15 and 24).
- **Reviewers are chosen at the start**, one per item: the group's owners in
  turn, the person's manager, or the named reviewers in turn, never the person
  themselves. Items with nobody left (no other owner, no manager) and role
  assignments are left to a permission held for the whole organisation:
  `access_requests.decide` (the helpdesk, which the spec names for these) and
  `roles.assign` (admins other than the assignee). Holding a role, like owning
  a group for access requests, counts only in a Microsoft session.
- **Delegating** a group's item needs another owner of the group ("to another
  owner"); an item outside a group can go to anyone but its subject.
- **Removals are applied directly, not as change requests.** The review is the
  second look; the removal is audited as `access_review.remove` with the
  reviewer as actor. A membership row is deleted (the entitlements step that
  ignores "removed" memberships then holds trivially), an override is deleted,
  a grant ends now, and a role assignment goes through the roles service so the
  admin minimum still holds; a refusal stays on the item as `apply_error`. A
  removal nobody decided is made in the creator's name.
- **Decisions can change until they apply**: until the close, or never after
  a removal that took effect at once (`admins.review_remove_immediately`).
- **Reminders** go out once each at 7, 3 and 1 day before the due date; a
  review that starts closer than that sends only the reminders still ahead.
  Kind `access_review.due`, mutable like other work notices.
- **Creating a review is not governed**: it changes no access by itself.

## D-212: The access review pages (§13.3)

Slice 7g2, on top of D-211.

- **A Reviews link for whoever has items.** `GET /api/me` gains `review_items`,
  the items of open reviews the person may decide, so managers and named
  reviewers without any role or group find the page. The top bar wraps on a
  phone when a person has several page links.
- **Context per item:** last sign-in, last igloo use (the latest `last_active_at`
  of their igloos), and the policies the group carries, at their versions, as
  "what this membership gives". Cost this quarter and training status are not
  shown yet: usage and chargeback (§14) and tutorials (§29.2) do not exist; each
  joins the item when it lands (§14 in a later tier, tutorials in P1 row 29).
- **"Inactive 60+ days"** means neither a sign-in nor igloo use in 60 days; it
  is computed in the page from those two dates.
- **Bulk actions** send one decision per item and report any that failed, so a
  partial failure never hides which items were saved.
- **Delegate** is offered for group memberships and lists the group's other
  owners, the only people the server accepts.

## D-213: The access review report (§13.3)

Slice 7g3, on top of D-212.

- **Completion counts what a person answered.** Items that followed the review's
  rule at the close are decided but not answered, so a review nobody touched reads
  0%, not 100%. Members through a linked group are left out: nobody decides them.
- **Overdue reviewers** are those with items unanswered once the due date has
  passed (or the review closed). An item left to a pool is listed under the
  pool's name (Helpdesk, Admins), since nobody in particular owned it.
- **CSV is one row per item** with an `overdue` column, so it filters in a
  spreadsheet; the summary is in the printable page. Cells starting with a
  formula character are prefixed with `'`, as in the audit export.
- **"PDF-ready HTML"** is a self-contained page with print CSS (`@page` A4) that
  any browser prints or saves as PDF; no PDF library on the server. It is served
  as an attachment, so it never renders on Iglu's origin, and `html/template`
  escapes every name and reason.
- **"Kept with the audit log"**: the close event `access_review.close` carries the
  summary (counts, completion, overdue reviewers), so it lives as long as the
  audit log and sits in its hash chain. The full report can be made again from
  the items at any time. Downloading a report is audited as `access_review.report`.

## D-214: Configuration export bundles (§13.4)

Row 8 starts with slice 8a; the slices are in STATUS.md.

- **The signing key comes from Key Vault when named.** `configio.signing_key_ref`
  names a Key Vault secret holding the Ed25519 seed (32 bytes, base64). Left
  empty, for a deployment without Key Vault and in mock mode, Iglu makes a key on
  first export and seals its seed with the server's keyring (`IGLU_ENC_KEYS`) in
  `config_signing_keys` (migration 00105). A named key that is missing or not 32
  bytes fails the export rather than falling back, and the error never echoes the
  value. The Key Vault client is now made once at start and shared with secret
  delivery.
- **The signature is a file beside the manifest**: `manifest.sig` holds the
  base64 Ed25519 signature of the exact `manifest.yaml` bytes. The manifest
  names the key (id and public key), so a reader can verify it and then decide
  whether it trusts that key; trusting is the import's job (8e).
- **Every file in the zip must be in the manifest** with a matching SHA-256, and
  nothing else may be there; names that could leave the folder are refused. A
  reader caps files at 8 MiB, the bundle at 256 MiB and 20,000 files.
- **Slugs come from names** (lower case, words joined by dashes, `&` as `and`),
  since groups, policies and roles have unique names but no slug column. Two
  names that give the same slug get `-2`, `-3` in the order exported; import
  matches objects by name.
- **Settings are every global setting with the value in force**, one file per
  category named by its dashboard order (`settings/04-igloos-and-resources.yaml`),
  so a bundle restores defaults too. A sensitive setting, and a sensitive field
  of a policy, is `<redacted>`; no setting is marked sensitive yet.
- **Policy history** (`policy_versions=all`) adds each version from the history
  (§13.2) with when, by whom and under which change request.
- **JSON is the same bundle with `.json` files** and `manifest.json`.
- **Same moment, same bytes**: files are sorted and every zip entry carries the
  export time, so two exports of an unchanged configuration differ only in time.
- **8a needs `config.export` everywhere**; scoped export comes with groups (8d),
  where there are objects inside a scope.

## D-215: Groups, roles and assignments in a bundle (§13.4)

Slice 8b, on top of D-214.

- **People are named by UPN**: the Microsoft sign-in name, or the address for
  someone who never signed in with Microsoft. Entra group object IDs and GitHub
  team references stay as they are; import maps them (8e).
- **Only members added by hand are exported**, with their expiry, and only when
  `group_members=true`. Members a link brings come back with the link.
- **One assignments file per role** (`role-assignments/<role>.yaml`), listing
  every stored assignment of that role, so roles and assignments can be chosen
  apart. A scope of groups names them by slug.
- **Built-in groups and roles are exported too**, marked `builtin`, so a bundle
  shows the whole picture; import will leave their built-in parts alone.
- **Lists are sorted** (owners, parents, policies, permissions, members,
  assignments), so two exports of the same configuration compare line by line.

## D-216: Catalogues and review definitions in a bundle (§13.4)

Slice 8c, on top of D-215.

- **What exists is exported now; each later row adds its own kinds.** Data
  sources, AI providers, DLP patterns, anomaly rules, naming rules, repo
  locations and templates, branch protection, usage rates and budgets,
  tutorials, the runtime catalogue, code-quality profiles, status page
  components, projects, pending users and igloo configurations arrive with the
  rows that build them, each adding a kind to `configio.Kinds`.
- **Catalogue files are named by id**, since egress sets, registries, profiles,
  CA bundles and catalogue secrets already have slug ids.
- **Templates carry metadata only**: name, flavour, and per version its status,
  minimum role and build time. VM ids, enrolment key hashes, manifests, SBOMs and
  scans belong to the Proxmox node, not to configuration.
- **An access review definition is the head of its chain**: a recurring review
  exports its next run, an open one-off exports itself, and closed one-offs stay
  out as history. Items and decisions are never exported.

## D-217: Export as YAML (§13.4)

Slice 8d1, on top of D-216.

- **One object's file is the file a bundle would hold, by itself.**
  `GET /api/admin/config/objects/{kind}/{id}` reuses the bundle's builders with
  an id filter, so a single export and a bundle never drift apart. It is not
  signed: only bundles import, and a lone file has no manifest to sign.
- **The same permission as a bundle**: `config.export` held for the whole
  organisation. Scoped exports are slice 8d2.
- **A group can carry its entitlements**, what membership of it gives (the
  merge of its own and inherited policies, as the group page shows), sensitive
  values redacted. Bundles leave them out, since they follow from the policies.
- **A role page also offers its assignments**, the role's
  `role-assignments/<role>` file; a role given to nobody exports an empty list.
- **An access review asked for by id exports itself**, whatever its state;
  bundles still export only each chain's head (D-216).
- **Overrides have no Export as YAML** until a row adds overrides to bundles;
  the spec's export list does not name them.
- Each download is audited as `config.export_object`.

## D-218: Scoped exports (§13.4)

Slice 8d2, on top of D-217.

- **Only groups, role assignments and access reviews sit inside a scope.**
  A scope is groups or cost centres (§4.1). Settings, policies, roles,
  templates and the catalogues belong to no part of the organisation, which
  only a whole-organisation grant covers (the zero `roles.Resource`), so a
  scoped exporter asking for them gets 403 with the reason.
- **What is inside**: a group whose resource (itself, its cost centre and the
  groups above it) the exporter's grant covers; a role assignment whose scope
  lies wholly inside theirs, by the same test that decides whether someone may
  give a role at that scope (`roles.Service.Within`); an access review whose
  groups are all inside, so a review of everything is never inside.
- **Outside objects are left out of a bundle, and are not found one at a
  time** (404), so a scoped export does not reveal what lies beyond it.
  Group files still name parents by slug, as the group page does.
- **The manifest says `scoped: true`**, so an import (8e, 8f) knows the bundle
  holds only part of the organisation; mirror mode must not delete what a
  scoped bundle could never hold.
- **The Export as YAML buttons show for anyone holding `config.export`**,
  since the session's permission list does not say where it is held; the
  server refuses what is outside, as it does for every screen.

## D-219: Igloo configurations and personal exports (§13.4)

Slice 8d3, on top of D-218.

- **An igloo's file leads with `.iglu.yml` keys.** `.iglu.yml` is a P2 row
  (§11.1) with no schema file yet, so the file follows the spec's example:
  `version: 1`, `template`, `size`, `network.egress_sets`,
  `packages.profiles`, `ai_providers` and `secrets`, taken from the igloo's
  settings. Then `name`, `owner` (UPN), `workspace_kind` and `settings`, every
  igloo setting with sensitive ones redacted, which `.iglu.yml` would warn
  about and ignore and an import reads. Data attachments and runtimes stay in
  `settings` only, since their `.iglu.yml` shapes (requests, versions) differ
  from what an igloo holds. Hosted sites, jobs and projects join as their
  rows land.
- **One object type, `igloos`, holds igloos and presets**, as the spec lists
  presets under igloo configurations; the manifest counts them apart
  (`igloos`, `presets`). Paths are `igloos/<owner>/<name>` and
  `presets/<owner>/<name>`, the owner as the slug of their UPN.
- **An igloo's own export is open to whoever may see the igloo**, the same
  test as its page, and is unsigned like Export as YAML. **A person's own
  bundle is signed** with the same key, its selection naming the owner, so
  an import can tell a personal bundle from an admin's.
- **A scoped export holds the igloos of people its scope covers.**
- The admin object endpoint refuses `igloos`; an igloo exports from its page.

## D-220: Export routes as §28 names them (§13.4, §28)

Slice 8d4. Slices 8a to 8d3 used `GET /api/admin/config/export` and
`GET /api/admin/config/objects/{kind}/{id}`; §28 names the routes
`POST /api/admin/export` and `GET /api/admin/{type}/{slug}/export`.

- **`POST /api/admin/export` takes the selection as JSON.** It changes
  nothing, so it is `ungoverned` and needs no step-up, like Check access.
- **One route per object type.** A single `/api/admin/{type}/{slug}/export`
  is ambiguous beside `/api/admin/history/{kind}/{object}` (§28 too) in Go's
  router, which refuses both. Each type gets its own literal route
  (`/api/admin/groups/{slug}/export`, …), every one an instance of the §28
  pattern, sharing one handler. Types are named as their admin routes are
  (`egress-sets`, `secrets-catalog`, `role-assignments`, …).
- **The slug is the bundle's slug, or the object's id.** Groups, policies,
  roles and access reviews have slugs only in bundles (computed from names,
  D-214), which the pages do not know; accepting the id too lets the pages
  link without computing slugs.
- **Every bundle is kept in `config_exports`** (migration 00106, §27):
  selection, scope (`global`, `scoped` with the exporter's reach, or
  `personal`), SHA-256 and who. A single object's file is audited only;
  it is not a bundle. `path` is for the nightly backup (8h).

## D-221: The import's dry run (§13.4)

Slice 8e.

- **The diff is against a fresh export.** Iglu exports its own configuration
  with the bundle's selection and compares file by file, as plain values, so
  YAML against JSON, key order and number types do not count. Both sides come
  from the same code, so the comparison cannot drift from what export writes.
  A policy's `version` and `versions` are left out: they number this Iglu's
  history, not the policy.
- **The bundle is kept** in `config_imports.bundle` (a column beyond §27's
  list), so the import names a validation by id and its change request
  stores a small JSON body rather than a zip of up to 64 MB.
- **Uploads are `application/zip`.** The guard's JSON-only rule exists so a
  cross-site form cannot post; `application/zip` is not a type a form can
  send either, so only this operation accepts it. Its body limit is 64 MB
  (`largeBodies`); unzipped, `Read` keeps its 256 MB cap.
- **Signature status.** `trusted` means a key in `config_signing_keys`,
  current or retired; any other valid signature is `foreign`. The import's
  extra confirmation for both untrusted kinds comes with 8f.
- **What counts as found.** People by UPN as export writes them. An Entra
  group or GitHub team is found once Iglu has seen it, in `external_groups`,
  an existing link or an existing role assignment, since Iglu cannot list a
  tenant's groups. Key Vault
  names are kept as they are, and checked when they are used.
- **Deletes.** Mirror mode never deletes settings (they always have a
  value), templates (built images), igloo configurations or presets (they
  carry disks; §13.4 says imports never touch them). A scoped or personal
  bundle lists no deletes, since it holds only part of each kind.
- **The dry run is ungoverned and needs no step-up**, like export: it keeps
  the upload and changes no configuration.
- A bundle that cannot be read, or has another schema version, is not kept:
  it cannot be imported.

## D-222: Applying an import (§13.4)

Slice 8f1: settings, policies, roles, groups and role assignments. The
catalogues, templates and access reviews follow in 8f2, igloo
configurations and presets in 8f3; until then an import that would apply
them is refused, naming the file.

- **Through Iglu's own routes.** `POST /api/admin/import` is a governed
  operation (kind `config_import`). Its handler sends each object's
  requests through the same routes an admin uses (`s.run`), as the person
  importing, inside the change request's transaction. Every step is
  validated, permission-checked and audited as if made by hand, and keeps
  its version (§13.2); nothing in the import path duplicates the services'
  rules. The versions it keeps name who imported, not the change request:
  inner steps run before the request exists. `config_imports` links the
  import to its request.
- **It runs twice.** Proposing tries it in a transaction that is rolled
  back, so a refusal comes back at once, naming the file; approving runs it
  again against Iglu as it is then, with a fresh dry run, so the diff
  cannot be stale.
- **Always four-eyes** (§13.4): with `REQUIRE_FOUR_EYES=false` an import
  still waits for a second person. Bootstrap mode (fewer than two
  approvers) still applies it at once, as the first-run wizard's "Import a
  configuration bundle" needs, and puts it in the review queue (D-203).
- **Strategies.** `skip` leaves objects Iglu has alone. `overwrite`
  replaces them, including their links, policies, members and assignments.
  `keep_both` creates the bundle's object beside Iglu's, named
  "<name> (imported)" (roles "<name>_imported"), and the bundle's own
  references to it follow the copy; for a role's assignments it adds the
  missing ones and removes none; a settings category has one value, so it
  overwrites.
- **Built-in objects** are the same in every Iglu: built-in policies and
  roles are passed over, and a built-in group only gets its policies.
  Mirror mode never deletes them.
- **Owners left out.** A group whose every owner the mapping leaves out is
  owned by the person importing, since a group needs an owner.
- **Untrusted bundles** need `accept_untrusted`; every mapping the dry run
  listed needs a choice (a person's UPN who has signed in, a group id, or
  empty to leave the reference out).
- **Status.** `config_imports.status` is `validated`, `proposed` (with the
  change request) or `applied`; a rejected or withdrawn import reads its
  request's status, so the two cannot disagree.

## D-223: Importing catalogues, templates and access reviews (§13.4)

Slice 8f2. The same importer (D-222) sends each object through the admin
routes, in this order: CA bundles, package registries, package profiles,
egress sets, the secrets catalogue, then settings, policies, roles, groups
and assignments (policies name the catalogues), then template statuses and
access reviews (which name groups). Mirror deletes run the other way round.

- **Catalogue ids are the bundle's.** Entries already have slug ids, so an
  import creates them under the same id; `keep_both` uses `<id>-imported`
  and "<name> (imported)", and a registry's CA bundle or a profile's
  registries in the same bundle follow the copy. An npm scope option that
  names a registry still names the original (a `shortcut:` comment in the
  importer): the copy is for side-by-side review, and the admin edits it.
- **Templates are only statuses.** A template is a built image, not
  configuration, so an import sets `current`, `deprecated` or `blocked` on
  the versions Iglu has built and never creates or copies a template; the
  dry run warns about versions built only elsewhere.
- **Access reviews are created, never changed.** Iglu has no route to
  change or delete a campaign (it is the record of a review), so an import
  creates the definitions Iglu lacks, passes over those it has, and mirror
  mode leaves them (`access_reviews` joins the kinds it never deletes).
- **Owners.** An egress set needs an owner: one the mapping left out
  becomes the person importing, as with groups. A secret's owner is
  optional and is simply left out.
- **Two writes escaped the change request's transaction.** The CA bundle
  catalogue and template statuses wrote through the pool, not
  `store.Route`, so proposing a CA bundle stored it before approval and a
  rolled-back import would have kept them. Both now use the request's
  transaction (D-201), with a test that a proposed bundle is not stored.

## D-224: Saved igloo definitions (§13.4)

Slice 8f3. "Importing an igloo configuration creates it only in the saved
definition state, and the user or admin then provisions it."

- **A table of its own, not an igloo status.** `igloo_definitions` (migration
  00108) holds the owner, name, description, template and settings. A new
  igloo status would have put never-built rows in front of every query the
  reconcile loop, the counts, capacity and the console run; a definition
  has no VM, address or agent, so it lives apart and no existing path can
  mistake it for an igloo.
- **Provisioning is the ordinary create.** `POST /api/me/igloo-definitions/{id}/provision`
  replays the definition through `POST /api/igloos` as its owner, so
  entitlements, allowed templates, limits and naming are checked at that
  moment, as when it was saved they may differ; its answer is passed on.
  The definition is deleted once the igloo is queued. An admin provisions
  for someone by asking them to: Iglu has no route to make an igloo in
  another person's name, and this slice adds none (#275).
- **Kept as imported, checked when used**, like presets (§6): an import
  stores definitions and presets without checking them against the owner's
  entitlements, since those can change before use. Redacted values are
  left out; a file's `.iglu.yml` keys win over its settings block, as
  someone may have edited them.
- **Owner by mapping.** An import saves each definition and preset for its
  owner's mapped UPN; one left out is passed over. `keep_both` saves
  "<name>-imported" (definitions) or "<name> (imported)" (presets).
  `POST /api/igloos/import-settings` always saves for the caller.
- **In the transaction.** Saving presets used its own pool transaction, so
  an import's presets would have survived a rolled-back proposal; it now
  takes the request's transaction (a savepoint inside it).

## D-225: The configuration export & import page (§13.4)

Slice 8g. Admin → Settings → Configuration export & import shows an Export
and an Import panel above the category's own settings, each only to holders
of its permission.

- **The client builds no rules of its own.** Every check stays on the server
  (the dry run, the strategies, four-eyes); the page only gathers choices,
  and lists what still stops the proposal (problems, the trust confirmation
  for a foreign or unsigned bundle, an open mapping, nothing chosen).
- **Unchanged objects are hidden by default**: a whole-Iglu bundle lists
  hundreds, and the admin acts on what differs.
- **Deletes need mirror mode first**: they are listed but cannot be ticked
  until mirror mode is on, and then are ticked, since turning it on is the
  intent to delete.
- **Proposing is the usual governed path**: a 202 opens the change request
  (client.ts), a 200 in bootstrap mode shows what was applied.
- An unreadable upload now answers with an `unsigned` signature rather than
  an empty one, so the schema's required fields always hold.

## D-226: nightly configuration backups (§13.4)

Slice 8h.

- **A worker every 15 minutes, backing up when the last is 23 hours old.** The
  spec says nightly. Counting from the last recorded backup, not a wall-clock
  time, means a restart or a missed run catches up at once and never doubles a
  day. There is no hour setting; the spec asks for none.
- **The same signed bundle as an export of everything,** in YAML, with all
  policy versions and hand-added group members, so a backup is restored with the
  ordinary import and its dry run. Recorded in `config_exports` with its path
  and no exporter; no audit event, since it changes nothing, and the server
  logs `config.backup`.
- **Iglu prunes only what it wrote.** Retention deletes regular files named
  `iglu-config-YYYYMMDD-HHMMSS.zip` older than `configio.backup_retention_days`
  (1-3650, default 90), by the time in the name. Other files, folders and
  links in the folder stay, so a shared folder is safe.
- **Files readable by Iglu alone.** Folder 0700, files 0600, written aside and
  renamed. Encryption at rest is the storage's, as the spec's "encrypted
  storage" says; the folder must be an absolute, clean path.
- **Read-only API.** `GET /api/admin/config-backups` needs `config.export`.
  The two settings are changed on the settings page like any other, so their
  permission, approval and history are the settings route's own.

## D-301: counters and histograms (§19.2)

- **Counted where it happens, in process-wide collectors** (`internal/metrics/events.go`).
  The packages that do the work call them directly; no metrics object is threaded
  through every service. Tests compare before and after, since the test binary shares
  them.
- **`op` on external requests is the HTTP method**, lower case. Paths hold node names,
  ids, repository names and tenant ids, so they cannot be labels. One `http.RoundTripper`
  (`metrics.Transport`) times every client, so a new client cannot forget to. Marked as
  a shortcut in the code: name operations when a dashboard needs them apart.
- **An external error is no answer or a 5xx.** A 4xx is the other system answering
  (a 404 for a repository, a 401 for an expired token) and says nothing of its health.
- **Entra and Graph share a client**; the request's host decides which one is counted.
  Key Vault joins with row 4.
- **`iglu_logins_total` takes its provider from a fixed list** (`microsoft`, `github`,
  `breakglass`), anything else is `unknown`: a refused attempt's provider comes from
  the address, and must not let a stranger add series. Outcomes are the audit log's.
- **`iglu_egress_requests_total`**: `decision` is `allow` or `deny`; `reason` is the
  proxy's own refusal code, empty for an allow. Counted on the request, before any
  byte moves. Direction of `iglu_egress_bytes_total` is `out` (igloo to destination) and
  `in`.
- **`iglu_queue_wait_seconds`** is measured in the database when a worker claims the
  igloo (`now() - status_at`), so it is right across instances and restarts.
- **`iglu_reconcile_duration_seconds`** is observed only by the instance that ran the
  pass, not by those that skipped it.
- **Not in this slice**, because their features come later in the P1 order: capacity and
  host usage (row 11), credentials and secrets (rows 4, 5), jobs, downloads (row 15),
  alerts, change requests (row 7), data and drive mounts (row 6), sites and tunnels
  (row 24), live consoles (row 26), node state and backups (row 12), GPUs, search
  (row 29) and tickets. Each row adds its metrics and its line in `docs/admin/metrics.md`.

## D-302: per-igloo graph data (§19.3)

- **25c splits in three**: 25c1 the statistics from Proxmox (`rrddata`); 25c2 the
  event timeline; 25c3 disk usage per path from the agent. "Preview" and "Host…" on
  listening ports come with hosting (row 24), which owns them (§24.5).
- **Checked against Proxmox's API schema** (`apidoc.js`) and `PVE/RRD.pm`:
  `GET /nodes/{node}/lxc/{vmid}/rrddata` takes `timeframe` (hour, day, week, month,
  year) and `cf` (AVERAGE or MAX), needs `VM.Audit`, and returns objects with `time`
  and the fields `cpu`, `maxcpu`, `mem`, `maxmem`, `disk`, `maxdisk`, `netin`,
  `netout`, `diskread`, `diskwrite`. A value Proxmox did not record is left out, so
  every field is a pointer and the API sends `null`: a gap, not a zero. Iglu asks for
  AVERAGE.
- **One route, `GET /api/igloos/{id}/graphs?timeframe=`**, default hour, open to whoever
  may see the igloo (owner, or an admin with `igloos.read_all` or `igloos.control`
  in scope); 404 otherwise, like the igloo itself. A timeframe other than hour, day or
  week is a 400.
- **The cache is per container and timeframe, for 60 s**, in the server process, shared
  by everyone who looks. Stale entries are dropped on each write, so it holds only what
  was read in the last minute. Two readers missing at once both ask Proxmox (marked as
  a shortcut).
- **Saved igloos show storage only** (§19.3): the disk values, nothing else, and
  `storageOnly` says so. An igloo with no container (queued, being created, archived)
  answers an empty list, not an error.
- **Proxmox unreachable is a 503 `statistics_unavailable`** with fixed words; Proxmox's
  own message goes to the log only.
- **Mock series** (§30): smooth waves that depend only on the container and the time,
  sized from its `cores`, `memory` and `rootfs`, at the sample periods Proxmox used
  before version 9 (60 points for an hour, 70 for a day or week). A stopped container
  uses no CPU, memory or network.
- **Numbers are `double`** in the API, so byte counts keep their precision.

## D-303: the igloo's event timeline (§19.3)

- **Read from `igloo_events`**, which Iglu already writes for every action, its end,
  settings edits, reconcile fixes, clones and failures. No new table.
- **An allowlist of kinds** (`igloos.TimelineKinds`), kept equal to the API's enum by a
  test. Provisioning's step timings (`provision.step`) stay out: they are for metrics,
  not for the owner. A kind added later is hidden until it is listed, so a new event
  that carries something private is not shown by accident.
- **Typed fields, never the raw event data**: who asked (display name, for actions and
  edits), the action a done or failed event ends, the error the igloo showed, the
  repository, the setting keys an edit changed, and what reconcile put right. The
  reconcile event's before and after values are not sent.
- **`created` comes from the igloo itself**, as the last entry of the last page, with no
  id. Policy changes applied show as `reconcile.fixed` (`settings`, `restart_needed`).
  Jobs and alerts join when they exist (rows of later tiers and §22 rules).
- **Paging by event id** (`before`, `limit` up to 200, default 50, `nextBefore` when the
  page was full), like notifications. Visibility is the igloo's own.

## D-304: disk usage per folder (§19.3)

- **"Top 10 directories" means the ten largest folders directly inside
  `/home/dev/work`**, as `du -d1 | sort -rn | head` would give, plus one figure for
  the rest (files directly inside it and the smaller folders). That is what a person
  can act on: a folder to clean up or delete.
- **The agent walks the folder in Go** (`GET /disk-usage`) instead of running `du`: the
  agent runs no command for this, and the result is the same: allocated blocks
  (`st_blocks × 512`), symbolic links not followed (the link itself counts), unreadable
  entries skipped. A hard-linked file counts once per link (du counts it once); the
  difference is small in a work folder and marked by this note.
- **A walk stops after 20 seconds** and says `complete: false`, so a folder with
  millions of files answers with a lower bound instead of timing out.
- **Iglu reuses an answer for ten minutes per igloo** (§19.3), with the same expiring
  cache as the graphs, now generic. `measuredAt` says when it was taken. Only a running
  igloo is measured; otherwise `checked` is false, as for unsaved work.
- **Mock mode** (§30): the fake agent reports three folders.

## D-305: the igloo page's overview (§19.3, §29)

- **The igloo detail page starts here, at `/igloos/{id}`, with its Overview only**:
  usage charts, disk usage by folder and events. The other tabs of §29 (Apps, Settings,
  Save points, Data, Hosting, Jobs, Sessions, Downloads, Logs) arrive with their rows;
  the card's actions stay on the dashboard until then. The igloo's name on its card
  links to the page.
- **The chart is `LineChart`, hand-written SVG** (§3: no chart library): one scale per
  chart, topping out at the igloo's own limit (all its cores, its memory, its disk) so a
  full chart means a full igloo; network fits its data. Gaps in the samples stay gaps.
  Hover or arrow keys show a crosshair and the sample's values; every chart also opens
  as a table, and its accessible name gives the latest value and the peak. Two series
  (network in and out) get a legend; one series none.
- **Series colours are new tokens** `--color-chart-1` (ice 500) and `--color-chart-2`
  (ember 500). Run through a colour-blind separation check: ΔE 20.9 at worst (protan),
  both at least 3:1 on the surface.
- **The charts reload every 60 s while the page is open**, matching the server's cache;
  the previous charts stay up while a reload runs. Live 5-second charts are the live
  view's (§19.5, row 26).
- **Events page by 50** with "Show older events"; failures are drawn in the danger
  colour with the reason in words.

## D-306: Grafana dashboard and alert rules (§19.4)

- **Row 25e in two slices**: 25e1 the dashboard and the alert rules; 25e2 the log
  fields, which touch every log line in the server.
- **"readyz failing" alerts on a new gauge, `iglu_ready{check}`**, filled from the same
  checks `/readyz` runs (now `api.RunChecks`), at each scrape. Prometheus cannot read
  `/readyz`'s JSON without a blackbox exporter, and the gauge also names the check.
- **"Queue stuck > 15 min"** is igloos queued while `iglu_queue_wait_seconds_count`
  has not grown in 15 minutes: nothing left the queue. No new metric needed.
- **"Proxmox errors"** is more than 5% of Proxmox requests failing for 10 minutes, so a
  single timeout does not page anyone. **"Worker stale"** is no clean pass in an hour:
  the slowest worker runs every 15 minutes.
- **"Disk ceiling" reads `iglu_host_usage_ratio{resource="disk"}` above 85%.** That
  gauge, and the capacity panels' `iglu_capacity_committed_ratio`, are §19.2 metrics of
  capacity and admission control (row 11), so the rule and panels ship now and start
  working when that row publishes them. A Go test checks that every metric the two
  files name is published or listed as pending, so a typo cannot leave an alert silent.
- **The rules have promtool unit tests** (`deploy/prometheus/alerts_test.yml`), checked
  with promtool 3.9.1; CI has no promtool, so `docs/admin/metrics.md` gives the commands.
- **The dashboard picks its data source and instance from variables**, so it imports
  into any Grafana without editing, and every query was parsed by promtool.

## D-307: log fields (§19.4)

- **Every server log call names its `event`**: a stable dotted name, area first
  (`auth.sign_in_refused`, `provision.failed`, `http.request`), so operators filter on it
  while `msg` stays free to be reworded. A test parses the server's Go files and fails on
  any `slog` call without one.
- **`ts` is slog's `time`, renamed**; `level` and `msg` are slog's own.
- **`request_id`, `user_id` and `igloo_id` come from the request**: the request
  middleware puts a small holder in the context, the session check fills in the person,
  and a path of the form `/api/igloos/{uuid}` fills in the igloo (only a well-formed ID,
  so a caller cannot write other text into the log). Lines outside a request, from the
  workers, name `igloo_id` or `user_id` themselves; a field the line gives itself is not
  repeated. The old `igloo`, `user` and `actor` keys on log lines are now `igloo_id` and
  `user_id`.
- **The agent and `iglu-hostd` keep plain text to journald**: they run on their own
  machines, where journald adds its own timestamp and unit, and §19.4 describes the
  server's log.

## D-308: the live console's sampler and slices (§19.5)

- **Row 26 ships in slices**: 26a1 the sampler, the snapshot and delta model and the
  polling endpoint; 26a2 the WebSocket and Server-Sent Events transports; 26b the Live
  page; 26c row actions and the detail drawer; 26d live logs; 26e workspace logs; 26f the
  owners' own view. Header items whose features are not built yet (alerts, freeze and
  kill switch, sessions, tunnels, hosted sites, GPUs, drain) join the header with their
  rows.
- **The sampler runs on demand, not on a timer.** A console (or the polling fallback)
  asks for a snapshot; the sampler asks Proxmox only when the last one is older than 5
  seconds. Many consoles cost one `GET /cluster/resources?type=vm` per 5 seconds, and
  with no console open nothing is asked. Nodes and the sign-in count are read once a
  minute, like the metering sampler.
- **Network rates come from Proxmox's cumulative counters** (`netin`, `netout` since the
  container started, verified in pve-manager's `PVE/API2/Cluster.pm`) against the
  previous sample. A counter that went backwards (a restart) gives no rate that tick.
- **Deltas carry only changed fields**, found by comparing each field's JSON, so a field
  added to a row is diffed with no new code.
- **Scope is applied per request**: a role limited to cost centres or groups gets the
  igloos of the owners inside them (the same rule as the users list); the header holds no
  people and stays whole.
- **`live.open` is audited once per session**, remembered in memory by session for a day;
  a restart of the server can log a session's opening again.
- **The polling endpoint writes the live package's JSON directly**; a test decodes it into
  the generated `LiveSnapshot` type with unknown fields refused, so the schema and the
  code cannot drift apart.

## D-309: the live console's transports (§19.5)

- **WebSocket library: `github.com/coder/websocket` v1.8.17**, already in the module
  graph; it reaches the hijacker through the middleware's `Unwrap`. Its own origin check
  lets a request with no `Origin` through, so Iglu checks first with the same rule as
  every state-changing request: `Origin` must name this server, and a missing one is
  refused. WebSockets are outside CORS, so this check is what keeps other sites out.
- **The Server-Sent Events fallback has no origin check**: EventSource sends no `Origin`
  to its own server, a page elsewhere cannot read the stream (CORS), and the session
  cookie is `SameSite=Lax`, so it is not sent on another site's subresource request.
- **Every minute a console reads its session again and recomputes its reach**: signing
  out, suspension, an expired session or a lost role closes a WebSocket with 1008 and
  ends a stream. `live.open` is still audited once per session.
- **Deltas are checked every 2 seconds (15 while hidden) but the sampler refreshes at
  most every 5**, so a tick with nothing new sends nothing; a heartbeat follows 30 quiet
  seconds so proxies keep the connection.
- **Topics now are `igloos`, `host` and `events`** (status changes found between
  samples). `alerts` and `logs:<source>` are refused by name until their features exist,
  rather than accepted and left silent.
- **Consoles close when the server stops** (the server's context is passed in), so a
  graceful shutdown is not held up by open streams.
- **Limits** (10 per person, 100 in all) count WebSockets and streams together and answer
  429 `too_many_consoles`.

## D-310: the Live page (§19.5, §29)

- **Virtualisation is hand-rolled** (`windowed()` in `liveView.ts`): fixed 44 px rows,
  only the visible rows plus 8 either side are drawn. A library would add a dependency for
  twenty lines.
- **The table is a `div` grid with ARIA table roles**, not a `<table>`, because
  virtualised rows need absolute positions; headers are buttons carrying `aria-sort`.
- **Connection chain**: the page reads the snapshot over HTTP first (so a refusal shows
  its reason), then opens the WebSocket; if that never opens it tries Server-Sent Events,
  and if no event arrives it polls the snapshot every 5 seconds. A socket closed with
  1008 means the session or permission went and shows the access error, not a retry.
- **History for the sparklines is kept in the browser** from deltas (120 points, as the
  server keeps), so a delta does not resend ten minutes of numbers.
- **"Hot" is CPU over 80% and "idle" is no use for 2 hours**, matching the dashboard's
  idle wording; both are filters, not settings, until someone asks to tune them.
- **The e2e test plays back a fixed snapshot for sorting and filters**: every mock person
  allowed to make igloos is already used by another e2e file (one running igloo per
  person), and a fixed snapshot makes the screenshot stable. A second test uses the real
  WebSocket against the mock server.
- **The owner's primary group and the group filter wait for 26b2**: the snapshot has no
  group per owner yet, and "primary" needs a rule when a person is in several groups.

## D-311: live console views and groups (§19.5)

- **An owner's primary group** is the group they joined directly first (`added_at`);
  someone whose groups all come through Entra or GitHub has the first of those by name.
  The spec names a primary group without a rule; the oldest direct membership is the one
  an admin chose for the person, and it does not change when a team is added. Built-in
  groups (Everyone) are left out because they say nothing.
- **The group filter matches any of the owner's groups**, not only the primary one, so
  "Quants" finds every quant's igloo.
- **Saved views live in the browser** (`localStorage`, 20 at most), and are read back
  through a parser that drops anything malformed. shortcut: views do not follow an admin
  to another browser; move them to a per-user table if admins ask for that.
- **CSV export is built in the browser** from the rows and columns on screen, so it is
  exactly the current view and needs no endpoint. Numbers are in plain units; cells that
  start with `= + - @`, a tab or a return get a leading `'` (CSV injection).
- **Columns and filters that depend on other rows wait for them** (26g in STATUS.md):
  workspace apps, GPU, sessions, jobs, data sources, hosted sites, alerts and template
  flags have no data in the snapshot yet.

## D-312: the live console's drawer and row actions (§19.5)

- **Row actions live in the drawer**: each row has one **Details** button, and the
  drawer holds the actions with an inline confirmation. A menu per row would need a new
  component and a second way to reach the same actions.
- **Start, stop and save and stop reuse the igloo endpoints** (`igloos.control`, a fresh
  sign-in, `Idempotency-Key`, audited as before), so an admin action is the same request
  an owner makes. Save and stop sends `save_anyway`: an admin cannot push someone else's
  work, and a save point keeps it rather than refusing.
- **Messaging the owner** is `POST /api/admin/igloos/{id}/message` (`igloos.control` for
  the owner, no fresh sign-in, as it changes nothing of theirs). It is a notice of the new
  kind `igloo.admin_message` with the sender's name; owners may mute it, and the sender
  is told when it was not delivered. The text is kept in the audit event.
- **The drawer's charts are Proxmox's** (the igloo page's, once a minute) until the
  agent's `/stats/stream` lands (26c2); processes, ports, sessions, data, sites and logs
  come with 26c2 and 26d. Quarantine, legal hold, support access and site or tunnel
  actions come with rows 14, P2 §12.14 and 24.
- **The drawer's e2e test plays back its data**, for the reason in D-310.

## D-313: live log sources (§19.5)

- **The platform log is a ring in the server's memory** (50,000 lines, as §19.5 says),
  filled by teeing the server's slog JSON output. A worker copies new lines to
  `platform_logs` every 5 seconds and deletes rows older than 7 days once an hour. Lines
  pushed out of the ring before a copy (more than 50,000 in 5 seconds) are lost.
  shortcut: the live tail reads this server's ring only; P1 runs one server, so when
  server HA arrives the tail must read the table or a shared stream.
- **Log topics need a global grant**: `logs:platform` needs `ops.logs.read` and
  `logs:audit` needs `audit.read`, both unscoped, because these logs are not about one
  group. A refused topic gets one `error` message; the rest of the connection carries on.
- **Tails start at the moment of subscribing**; older lines come from the history
  endpoints (`/api/admin/logs/platform`, `/api/admin/logs/audit`), newest first. Each
  tick sends at most 400 lines per topic and counts the rest as skipped, so a burst
  cannot stall the console.
- **Audit lines leave out the IP address and user agent**: the console shows what
  happened; the audit page with `audit.read` already shows the full event.
- **The level filter is a minimum** (WARN means WARN and ERROR) and search is a
  case-insensitive substring of the message, escaped for `LIKE`.
- Egress (≤200 lines/s), provisioning and the viewer's controls come in 26d2 and 26d3.

## D-314: the live console's log viewer (§19.5)

- **Logs is a section of the Live page**, below the igloos, rather than a tab: the
  console has one view, and a section keeps the igloos and logs on screen together. The
  drawer's Logs tab comes with workspace logs (26e).
- **Sources are offered from the session's organisation-wide permissions** (`/api/me`),
  matching the server's global-only rule (D-313); the server still refuses a topic the
  role does not grant, and the viewer says so.
- **The viewer keeps 2,000 lines** in the browser. Older lines are read on request
  (Load older, Jump to), so the page stays light while following all day.
- **Pause holds lines instead of dropping them**, and Follow after a jump reloads the
  newest page, since lines between the jump and now are not in the buffer.
- **Copy and download give JSON lines of what is shown** (filters applied), each object
  as Iglu wrote it plus its source. Only `audit.export` holders see the buttons; the
  lines were already readable on screen, so there is no server-side export to audit.
- **When the page polls** (no WebSocket or stream), the viewer reads the newest page
  every 5 seconds instead of following.
- **The e2e test plays back lines and permissions**: no mock person holds
  `ops.live.view`, `audit.read` and `audit.export` together. A second test follows the
  real server's platform log as Harry.

## D-315: egress and provisioning log sources (§19.5)

- **Egress decisions are sampled where they are written**: one limiter (200 a second,
  bursts of 200) in front of a 10,000-line memory ring of its own, so every console sees
  the same lines and a flood of refusals costs nothing past the limit. Lines over the
  limit are not kept anywhere for the console; refusals are still audited one by one
  (D-155, `egress.deny`) and counted in `iglu_egress_requests_total`.
- **Egress lines are not saved to a table**: §19.5 gives the table to platform lines
  only. Older egress lines come from the ring, by line number or by time.
- **Provisioning is the platform log filtered to `provision.*` events**, not a store of
  its own: each step now logs its start (`provision.step_started`, with the step's
  description) and finish (`provision.step_done`, with its duration), and failures
  already log `provision.failed`. History reads the platform ring and table with an
  event prefix (`event=provision.`), so the 7 days apply.
- **Per-igloo egress** (§19.5 "per igloo or all") is a search on the igloo's id for
  now; the drawer's Logs tab (26e) will filter to its igloo.
- The generated server does not check query patterns or lengths, so the log endpoints
  check the search (200 characters) and event (64, `[a-z0-9_.]`) themselves.

## D-316: the agent's log stream (§19.5, §12.3)

- **`GET /logs/stream` runs `journalctl --no-pager --output=json --unit=<unit>.service`**
  with `--since=@<epoch seconds>` or `--lines=200`, and `--follow` when asked. The flags
  and the JSON form (MESSAGE as a string, a byte array when not printable UTF-8, null
  when over 4,096 bytes; `__REALTIME_TIMESTAMP` in microseconds) were checked against
  journalctl(1) and systemd's Journal JSON Format. Iglu never names a flag; the agent
  builds them.
- **Units are one fixed list** (`agentapi.LogUnit`): `iglu-agent`, `code-server`,
  `iglu-static`, `iglu-site-<name>` and `iglu-job-<name>`, names in `[a-z0-9-]`, so no
  glob or other unit can be asked for. Both sides share the pattern.
- **Levels come from syslog priorities**: 0-3 ERROR, 4 WARN, 5-6 INFO, 7 DEBUG.
- **Masking happens in the igloo**: every value in the secrets file (re-read per stream,
  so a new secret is masked at once; values under 4 characters are left, as masking
  them would hide ordinary words), then JWTs, AWS access key IDs, `password=`/`pwd=`
  values and a URL's `user:password@`. Messages are cut at 16 KiB.
- **Lines that are not JSON, or carry several messages, are skipped** rather than shown
  half-read.
- The relay, the reason per session, the audit and the owner's notice come in 26e2.

## D-317: workspace logs in the console (§19.5)

- **They live in the igloo's drawer**, not as a fifth source of the console-wide viewer.
  A workspace session belongs to one igloo, one service and one reason, so it opens where
  the admin has already picked the igloo. The drawer keeps the viewer's controls (pause
  and follow, level, search with marks, wrap, copy and download with `audit.export`);
  "jump to a time" becomes **Read from**, the start of a new session.
- **`POST /api/admin/igloos/{id}/workspace-logs` answers JSON lines** and is read with
  `fetch`. A POST keeps the reason out of URLs and access logs, and nothing reopens a
  dropped stream by itself (as EventSource would), so every session has exactly one
  reason, one audit event and one notice.
- **The session is audited and the owner told before the agent is asked**, so even a
  session that reads nothing is on record. A notice failure fails the request.
- **The notice kind `igloo.workspace_logs` is critical**, so the owner cannot mute it;
  §19.5 says the owner is notified.
- **A security investigation needs `forensics.export` for that igloo's owner**, checked
  like the other scoped permissions; the audit event says `security_investigation`
  and `notified: false`.
- **A session lasts at most an hour**; reading again opens a new one with a new record.
- **The drawer offers the section from the org-wide permission list**, like the
  console's log sources (D-314); the server still checks the igloo's scope, and a 403
  shows its message.
- **Mock mode's agent** streams four lines, then one every 2 seconds while following.

## D-318: the owners' live view (§19.5)

- **`/api/live` reuses the console**: same sampler, deltas, seats and session recheck,
  with the reach set to one owner. `Snapshot.Own` keeps only their igloos and blanks the
  host header, node names and addresses, which the owner's igloo API never shows either.
- **Topics are `igloos` and `events`.** Site status and job logs join when hosted sites
  (§24) and jobs (§23) exist; asking for any other topic is refused, as on the console.
- **WebSocket only, no Server-Sent Events or polling fallback.** The page already
  refreshes its charts every minute, so a blocked socket loses only the 2-second figures;
  the page says so. This keeps one more streaming endpoint off the public surface.
- **Not audited.** Watching one's own igloos is no access to anyone else's data; the
  console's `live.open` is about seeing others.
- **The page shows a Now row and a live status**, and reads its events again when the
  igloo's status changes, rather than drawing 2-second points into the minute charts.

## D-319: the agent's stats and processes (§19.5, §12.3)

- **`GET /stats/stream` reads the container's own cgroup v2** (`cpu.stat`, `cpu.max`,
  `memory.current`, `memory.max`, `io.stat`) and `/proc/net/dev` without `lo`, and sends
  a JSON line every 5 seconds with the use since the last one. CPU is a share of the
  cores `cpu.max` allows (all host cores when it says `max`); a counter that went
  backwards counts as 0.
- **`GET /ps` measures over one second**: `/proc/PID/stat` CPU ticks twice, then the 15
  busiest (ties by memory), with the user name, resident memory and the command line.
  `USER_HZ` is taken as 100, which every Linux build the images use sets.
- **Command lines are masked like workspace logs** (the igloo's secret values, JWTs, AWS
  keys, `password=`, a URL's password), then by the command-audit rules: `password`,
  `passwd`, `pwd`, `token`, `secret`, `api-key` and `access-key` as `name=value` or
  `--name value`. They are built in until command auditing (§12.13, P2) makes the rules
  admin-editable. Lines are cut to 120 characters; a kernel thread shows `[name]`.
- **Listening ports come with `/ps`**: `/proc/net/tcp` and `tcp6` sockets in LISTEN,
  matched to processes through `/proc/PID/fd` socket inodes. The drawer shows both
  together, so one call answers it.
- The relay and the drawer come in 26c2b.
## D-321: the status page's states and who sees it (§19.6)

- **Row 27 has three slices.** 27a: component states, `/status`, `/status.json`,
  `status.public_on_lan` and admin overrides. 27b: incidents and scheduled maintenance
  with 90 days of history and uptime. 27c: the Atom feed, the static export, `iglu-admin
  status post`, and the header dot and banner.
- **One fixed table maps signals to components** (`internal/status`): readiness checks
  that take a component down, workers whose silence or failure degrades it, external
  systems whose error rate degrades it, and whether it runs on the compute nodes. The
  database down takes everything down. The egress proxy not listening takes Egress and
  Package downloads down. Data access and backups have no signals until their rows land;
  their workers join the table then.
- **Error rate**: at least 3 failed requests and at least 25% of requests to a system
  over 5 minutes, from the `iglu_external_*` counters the process already keeps.
- **Nodes are "Compute node N"**, numbered by sorted Proxmox node name. The name never
  leaves the package. All nodes offline is an outage of Workspaces and Hosting; some
  offline degrades them.
- **The worst component is the page's state**, ranking operational < maintenance <
  degraded < outage.
- **Worked out at most every 15 seconds** and served from memory in between, because the
  page is open without signing in and working it out runs every readiness check. An
  override clears the cache so it shows at once.
- **`/status` is rendered by the server** (html/template, no JavaScript), not by the
  app: it must work when the app's bundle cannot load, and the same page becomes the
  static export in 27c. Its stylesheet copies the design tokens it uses, and a test keeps
  each copy equal to `web/src/styles/tokens.css`. The inline style is allowed by its
  SHA-256 in that response's Content-Security-Policy; nothing else in the policy changes.
- **`status.public_on_lan` unreadable means closed**: the page is then for signed-in
  people only. Signed-in people always see it.
- **Overrides** (`status_overrides`, migration 00201): `PUT` and `DELETE
  /api/admin/status/components/{component}/override` with `status.manage`, a state,
  a plain-text message of at most 280 characters (one line, public), and an optional
  future end. Only components the page currently shows can be overridden. Audited;
  not change requests, because they change what the page says, not anyone's access.
  `DELETE` is added to the spec's `PUT` so clearing is explicit.

## D-322: incidents, maintenance and history on the status page (§19.6)

- **Precedence**: override, then a post in force, then the worked-out state. An open
  incident makes its components at least as bad as its impact (degraded or outage).
  Maintenance sets them to `maintenance` within its window whatever the checks say,
  because failures during planned work are expected.
- **Maintenance needs an end**, so it finishes by itself; an incident runs until resolved.
  A resolved post is never reopened. Edits use a version (409 `stale`).
- **Sanitised markdown is goldmark** (v1.8.8, pure Go, no dependencies) with its
  defaults: no raw HTML, and `javascript:`, `vbscript:`, `file:` and non-image `data:`
  links dropped (checked in its README and `html.IsDangerousURL`). An AST transformer
  turns images into their alt text so neither the page nor its static copy loads
  anything from elsewhere. Hand-writing a markdown subset was the alternative; a
  well-used parser is safer than a new one.
- **History is minutes per component per UTC day** (`status_days`), recorded by the
  `status-history` worker each minute and kept 90 days. A day's colour is its worst
  state with at least one minute. Uptime counts unmeasured minutes as down (Iglu was
  not running to measure), except on a component's first day; degraded and maintenance
  count as up. Every server records its own minute, which is right only while P1 runs
  one server (shortcut comment).
- **Admin → Status page** (`status.manage`) sets and clears overrides, posts, adds
  updates and resolves. `GET /api/admin/status/overrides` was added so the screen can
  show which states were set by hand without exposing that on the public page.

## D-323: the feed, the static copy and the header dot (§19.6)

- **Atom, not RSS**, as the spec says: one entry per post, newest change first,
  `urn:uuid` ids, the rendered (sanitised) markdown and updates as escaped HTML.
  Written with `encoding/xml`; no dependency. Same access rule as `/status`.
- **The static copy is three files** (`status.html`, `status.json`, `feed.atom`), each
  written to a temporary file beside it and renamed over it, so a reader never sees half
  a file. Mode 0644 because another web server or share serves them. The copy's links
  are relative so it works wherever it is served, and it says it is a copy written each
  minute. The setting must be an absolute path and changing it needs a second admin:
  it makes the server write files on the host.
- **`iglu-admin status post` needs `--dir`** rather than reading the setting, because
  it is for when Iglu (and maybe its database) is down. It validates the post as the
  API does (the checks moved to `status.Incident.Check`), stores and audits it when
  the database answers so the next minute's copy keeps it, and otherwise writes the
  copy alone and says the post must be made again in the app once Iglu is back. An
  override set in the app is not re-applied to the copy: the post wins there.
- **The header dot** asks `/status.json` on each page change and each minute, like the
  bell. It has a white ring so every state colour stands out from the navy bar, and
  the state's word beside it unless all works (hidden on phones, where its accessible
  name and the banner carry it). **The banner is one line** naming the newest incident
  in force and counting the rest; maintenance changes the dot but adds no banner,
  since the spec asks for a banner during incidents.

## D-320: the drawer's 5-second charts and processes (§19.5)

- **`GET /api/admin/igloos/{id}/stats` relays the agent's stream as JSON lines**, read
  with `fetch` like workspace logs; the drawer keeps the last 5 minutes (60 samples). It
  needs `ops.live.view` for the owner, so a role limited to some groups gets it for their
  igloos (the operation is a reach list, and the handler checks the igloo).
- **Falling back to Proxmox**: when the igloo is not running, or the stream fails or ends
  before any sample, the drawer shows the Proxmox charts (hour, day, week). Once samples
  have arrived they stay, with a note if the agent stops.
- **`GET /api/admin/igloos/{id}/processes` needs `ops.logs.read_workspace`** and is not
  audited: it is watching, which §19.5 does not log, and command lines are masked in the
  igloo. The drawer offers it from the org-wide permission list, like workspace logs.
  It asks once on open and on **Refresh**, since each call costs the agent a second.
- **Sessions, data attachments, hosted sites and the remaining row actions** wait for
  the rows that build those features (26c3 in STATUS.md).

## D-324: freezes (§15.1)

- **Row 14 is built on one branch** in slices: 14a freezes, 14b the emergency stop,
  14c `iglu-admin emergency-stop`, 14d quarantine, 14e agent tokens, 14f the forensic
  bundle and file viewer. Jobs (§23) do not exist yet, so freezing jobs and freezing
  running jobs on quarantine come with them.
- **A freeze is a row in `ops_freezes`**, scope `all`, `groups` or `templates` with
  their ids, a public one-line message, an optional ETA, a start (now or later, so it
  can be scheduled) and a reason for the audit log. Several can be open at once, for
  example a scheduled one and one an emergency stop left on. Lifting sets
  `lifted_at`; nothing is deleted.
- **What it blocks**: `igloos.Create` and `startable` (Start and Resume, which is a
  Start from `saved`) refuse with 409 `frozen` and the message. A group freeze covers
  members of the group and of groups below it, the same reach policies have. Running
  igloos are left alone.
- **Who sees it**: everyone signed in (`GET /api/freezes`, without targets or
  reasons) as a banner, and the status page shows Workspaces as `maintenance` with
  the message while any freeze is in force, unless something worse is already true.
- **`ops.freeze` without a change request** (listed in `ungoverned`): it is an urgent
  control that grants nothing. Step-up applies as for every admin change. Audited as
  `ops.freeze` and `ops.freeze_lift`. The routes are §26's: `POST /api/admin/freeze`
  creates, `GET` the same path lists, `POST /api/admin/freeze/{id}/lift` lifts.
- **Waiting requests.** A create, start or resume waiting for team capacity (§5.8) is
  checked against freezes again when its turn comes; a freeze in force then ends the wait
  with its message, as it would have refused the request.

## D-325: the emergency stop (§15.1)

- **A stop is a row in `ops_stops` with one `ops_stop_items` row per igloo** that has a
  container in scope (not queued, creating, deleting or archived; *amended by D-193: a
  build asks about the stop's freeze and does not start*). Items move from
  `pending` to `done`, `failed` (with the error) or `skipped` (nothing to do, such as a
  stop mode on an igloo that is not running). The counts are the live progress; the
  page asks `GET /api/admin/emergency-stop/{id}` every two seconds.
- **Scopes**: all, groups (members and members of groups below, as for freezes),
  templates, users, or one Proxmox tag (`proxmox.Tagged` reads `/cluster/resources`).
- **Ten at a time**: a pool of `ops.StopBatch` = 10 workers, each igloo bounded by ten
  minutes. An igloo busy with another action is waited for, every two seconds, then
  stopped. A stop a restart interrupted is resumed at startup after recovery.
  *Amended by D-193: another server takes a stalled stop over after 15 minutes. Amended by
  D-900: after ten seconds, once the server that carried it out has gone silent.*
- **Modes** use the igloo's own actions, so status, events and audit stay as for any
  action. `save_and_stop` is `Park` with the reason "emergency stop": a graceful
  shutdown, then the autosave of the stopped disk (the same save as the spec's "autosave
  then stop", taken when nothing writes to it), ending `saved`. `hard_stop` is the new
  action `igloo.hard_stop`: Proxmox `POST …/status/stop` with `overrule-shutdown=1`
  (verified against the Proxmox VE API viewer and the pve-devel patch adding the
  parameter), ending `stopped`. `network_cut` sets `igloos.network_cut_at` and applies
  `network.Cut`: policy DROP both ways with one rule, Iglu's address to the agent port
  8081. The reconciler keeps the cut while the column is set; `POST
  …/{id}/restore-network` (with a reason) clears it and the next pass puts the
  baseline back. Quarantine will reuse the column.
- **Confirmation**: `STOP ALL` for all, the tag, the one target's name, or
  `STOP <n> GROUPS|TEMPLATES|USERS` for several, so the phrase is short but names what
  is stopped. `POST /api/admin/emergency-stop/preview` gives the phrase and the counts
  of igloos and people before anything happens.
- **The freeze stays on**: the stop inserts a freeze with its id over the same scope; a
  stop by users or tag freezes the people it reached (new freeze scope `users`). A
  `users` freeze shows its banner only to those people and does not put the status
  page into maintenance.
- **Telling owners**: one notice of the new critical kind `igloo.emergency_stop` to each
  owner reached, worded by mode. It names no reason: the reason is for the audit log.
- **Audit**: one `ops.emergency_stop` event (scope, targets, mode, reason, count), and
  each igloo's own action record carries `stop_id`, which makes them its children.
- **`iglu-admin emergency-stop`** builds the same services from the database, the stored
  `cluster.*` and `network.*` settings and `IGLU_PVE_TOKEN_SECRET`, and runs the stop in
  the foreground. Its audit event has no actor and carries `via` and `host`, as
  `break_glass.*` does. If the server restarts while the tool runs, both may work on the
  same pending igloos; an item is finished only once, and stopping an igloo twice does
  nothing the second time.
- **Not yet**: hosted sites, tunnels and SSH gateway sessions (§24, §12.19) do not exist;
  a stopped igloo ends them all, and a cut one cannot carry their traffic. When they
  land they must also end them on a stop, as §15.1 and §24 say.

## D-400: template versions, slices and the status API (§12.7)

Ids D-400 to D-499 and migrations 00300 to 00399 belong to the thread building P1
rows 13, 20 and 21 in parallel with the other P1 rows.

- **Slices.** 13a the version list and status API; 13b vulnerability scan import,
  `VULN_BLOCK_SEVERITY` and the admin alert; 13c `scripts/build-template.sh` and
  `scripts/scan-template.sh` with manifest and SBOM import; 13d the admin Templates
  page; 13e version badges, vulnerability counts and the version choice in the
  dialog, "Update available" and the blocked banner on the Dashboard; 13f "Patch
  now"; 13g "Move to new template"; 13h Packer VM templates and
  `iglu-admin template build`.
- **Reading needs `policies.read`**, like the other catalogues: a version's row holds
  no key (only the key's hash is stored, and it is not returned), and policy editors
  choose templates. Changing a status needs `catalog.templates.manage` and step-up.
- **A status change applies at once.** §12.7 puts template changes under change
  approval, which is row 7 (§13.1); when that lands the status change becomes a
  change request, as settings do (D-067). It is audited as `template.status`.
- **The grace period restarts on a second block.** `blocked_at` is kept while a
  version stays blocked and cleared when it is not, so unblocking and blocking again
  gives owners the full `igloos.blocked_template_grace_days` again.
- **`min_role` is stored but not yet read.** The spec lists the column and says
  nothing else about it; `igloos.allowed_templates` already decides who may use a
  template. It gets its meaning with the dialog slice (13e).

## D-401: vulnerability scan import (§12.7)

- **Trivy's JSON report is what `import-scan` reads** (`Results[].Vulnerabilities[]`
  with `VulnerabilityID`, `PkgName`, `InstalledVersion`, `FixedVersion`, `Severity`,
  checked against Trivy's reporting docs and `pkg/types`). A report without
  `SchemaVersion` is refused, so another tool's JSON is not stored as "no findings".
  Grype's report, which §12.7 allows as the alternative, is read from slice 13c on,
  with `scripts/scan-template.sh`, once its format is verified the same way.
- **A summary is kept, not the report**: counts by severity, how many of each have a
  fix, and the worst twenty (severity, then fixable first, then id). The same CVE in
  the same package counts once.
- **`VULN_BLOCK_SEVERITY` is the setting `templates.vuln_block_severity`** (`none`,
  `low`, `medium`, `high`, `critical`; default `critical`), seeded from that variable.
  Only findings with a fixed version count, as §12.7 says ("with a fix available").
- **Only a `current` version is deprecated**, once: a rescan of a deprecated or blocked
  version stores the summary and changes nothing, so admins get one alert per
  version. Iglu never undoes a deprecation after a clean scan, because an admin may
  have deprecated the version for another reason.
- **The alert** is the notice `alert.template_vulnerable` to everyone holding
  `catalog.templates.manage` globally. It can be muted, unlike the break-glass and
  audit-chain alerts: the version stays usable and the Templates page shows it.
- **`import-scan` needs `IGLU_ENC_KEYS`** because it writes an audit event
  (`template.scan`), like the break-glass commands.

## D-402: manifest, SBOM and Grype import (§12.7)

- **13c is split**: 13c1 is the import side in Go (this entry); 13c2 is
  `scripts/build-template.sh`, `scripts/scan-template.sh` and the nightly rescan on the
  host.
- **The manifest is JSON** `{"code-server", "agent", "dpkg": [{name, version, arch}],
  "pip": [{name, version}]}`, the shape `build-template.sh` will write from
  `dpkg-query` and `pip list --format=json`. `code-server` is the key System status
  already reads. Every package needs a name and a version; 16 MiB at most.
- **The SBOM is stored in the database** (`templates.sbom_json`, migration 00300) and
  `sbom_ref` is its `sha256:`. A ref to a file on the host would be lost when Iglu
  moves; a template's SBOM is a few megabytes at most. Only CycloneDX JSON is
  accepted (`bomFormat`, `specVersion`, `components`), as syft writes with
  `-o cyclonedx-json`.
- **The derived SBOM** is CycloneDX 1.5 with one component per package: Debian
  packages as `pkg:deb/debian/NAME@VERSION?arch=ARCH`, Python packages as
  `pkg:pypi/NAME@VERSION` (name lower-cased, `_` as `-`, as the purl spec says), and
  code-server as `pkg:generic/code-server@VERSION`. Versions are percent-encoded.
- **An SBOM needs the manifest of the same build**, so an SBOM cannot be attached to a
  version whose packages Iglu does not know. A version registered without either keeps
  `{}` and no SBOM, as before.
- **Grype's report** was checked by running grype 0.124.0 (`grype dir:DIR -o json`):
  `matches[]` with `vulnerability.{id, severity, fix.{versions, state}}` and
  `artifact.{name, version}`; severities are title case (`High`). A match counts as
  fixable only with `fix.state` `fixed` and a version. Grype's `Negligible` counts as
  `low`. A report is Grype's when it has `matches` and no `SchemaVersion`.

## D-403: the template build and scan scripts (§12.7)

- **Two scripts.** `scripts/build-template.sh` runs on the node and drives `pct`;
  `deploy/template/provision.sh` runs inside the container and installs everything. The
  inside half can be tested in a plain Debian 12 container, and was, for all three
  flavours.
- **Pinned and hashed.** code-server, gitleaks, mise, uv and the Oracle Instant Client
  are downloaded at a pinned version and refused unless their SHA-256 matches. For
  gitleaks, mise, uv and SQL*Plus the hash was checked against the publisher's own
  checksums; code-server and the Instant Client Basic zip publish none for these files,
  so their hashes are the ones the build was tested with. Debian and Microsoft packages
  rely on apt's signature checks; Microsoft's repository package is fetched over HTTPS
  as Microsoft's instructions do.
- **Python 3.12 comes from uv** (`uv python install`), because Debian 12 ships 3.11;
  it lives in `/opt/iglu/python` with one virtual environment in `/opt/iglu/venv` for
  the notebook tools, registered as the system-wide Jupyter kernel `python3`. Python
  packages are not pinned; the manifest records what was installed.
- **The build has the internet** through `BRIDGE` with DHCP. Igloos made from the
  template do not: their traffic goes through the egress proxy.
- **The machine ID is emptied** before `pct template`, so each clone gets its own.
- **The node keeps a list** (`/etc/iglu/templates.list`: vmid, id, version) for the
  nightly rescan, instead of relying on container tags, whose format the Proxmox docs
  do not pin down.
- **Nightly rescans reach Iglu over SSH with a forced command**
  (`scripts/import-scan-ssh.sh`) that accepts only `--id ID --version VERSION`, checked
  against the id and version rules, with globbing off. The node gets no other access to
  the Iglu host. Scanning through `iglu-hostd` (as §12.22 suggests for runtimes) can
  replace this when that call exists.
- **`pct mount` prints where it mounted the disk**; the scripts read that path and fall
  back to `/var/lib/lxc/VMID/rootfs`. The Proxmox manual does not name the path.
- **`iglu-agent -version`** prints the agent's version, so the manifest records it.
- **Not yet in the image**: mise runtimes (row 20), the editor integrations (row 22),
  code-quality hooks (row 23), the credential helper (row 5) and the `iglu-data` helpers
  (row 6). Each row adds its part to `provision.sh`.

## D-404: the admin Templates page (§12.7)

- **One page, no detail page.** Each template is a section with its versions as rows,
  newest first, so an admin compares versions side by side. The worst findings sit in
  a disclosure on the row.
- **Status changes ask first.** Each change opens a dialog saying what happens to new
  and existing igloos, and how many igloos use the version. Block is the danger button.
- **Readers see everything but the buttons.** The page needs `policies.read`, like the
  list API; the buttons need `catalog.templates.manage`.
- **No SBOM download on the page.** The spec does not ask for one there; the SBOM stays
  in the database for the configuration export (row 8).
- **Mock mode seeds a second version.** Base 2026.11.1, built a month earlier, is
  deprecated with two fixable criticals, and both versions carry made-up scans, so the
  page and its browser test show a real history. `UpsertTemplate` gained an optional
  `built_at` for it. Only the desktop browser test changes the old version's status, so
  the two viewport runs never race.

## D-405: the version new igloos get, and the dialog's template cards (§6, §12.7)

- **Row 13e is split.** 13e1 the dialog (this); 13e2 "Update available" and the
  blocked banner on the Dashboard.
- **The newest version that is not blocked.** Before, the dialog and create took the
  newest version whatever its status, so blocking a bad new build closed the template
  even with a good older one. Now a blocked version is skipped; a template is closed
  only when all its versions are blocked. A deprecated version is still used, as the
  spec allows new igloos from it.
- **No version picker.** The spec asks for version badges, not a choice of version;
  people get one version per template, the one above. D-400's "version choice" means
  this rule.
- **Counts, not fixable counts, in the dialog.** People choosing a template need a
  sense of risk, not patch detail; the admin page has the rest.
- **"Recommended for analysts" is the flavour.** The spec names the tag but no rule;
  `python-data` and `data-plus` are the flavours §12.7 builds for non-developers, so
  their templates carry it. A setting can replace this if admins need other tags.
- **`min_role` stays unread.** The spec gives it no behaviour, and
  `igloos.allowed_templates` already decides who may use a template; reading it would
  add a second, conflicting gate.

## D-406: "Update available" and the blocked warning (§12.7)

- **"Newer" means built later, and only current versions count.** A deprecated
  version built after the igloo's is not offered as an update. The badge names the
  newest current version.
- **Computed on read.** `GET /api/igloos` and `GET /api/igloos/{id}` read the
  template table once per request (it holds a few dozen rows) and add
  `template_update` and `template_blocked_until`; nothing is stored on the igloo, so a
  status change shows at once.
- **The warning sits on the card, not across the page.** Each blocked igloo gets its
  own warning with its own stop date, which a page banner would blur when several
  igloos are on different versions. Until "Move to new template" (13g) lands, it tells
  the owner to make a new igloo from a newer template.
- **Notifications.** The blocked-template notice (§22) already exists
  (`igloo.template_blocked`, from the reconcile loop). The "update available" notice is
  slice 13e3: owners are told when a newer version becomes current.

## D-407: the "update available" notice (§12.7, §22)

- **Sent by the reconcile loop, not by the status change.** A version becomes current
  by registration or by an admin's status change; the loop sees both, within a minute,
  and covers stopped igloos too (one query per pass, outside the per-igloo workers).
- **Once per igloo and version** (`SendOnce` key `igloo:ID/update:VERSION`): a second
  newer version sends a second notice; nothing repeats.
- **Info, and mutable.** It asks nothing urgent of the owner, unlike the blocked notice.

## D-170: Data sources and data access (§8)

Row 6 is one branch and one pull request. Its slices, each a commit:
6a the catalogue (table, checks per type, network targets, `DATA_ALLOWED_CIDRS`);
6b its admin API under change approval, Test connection, Disable, Who has access;
6c the policy rules (selectors, restrict ceilings, firm guardrails, the explanation);
6d grants and access requests for data; 6e the dialog's Data section and the igloo's
Data tab (attach, detach, conditions); 6f delivery of databases, storage and APIs
(`/apply-data`, firewall and proxy rules); 6g the data broker, the helpers and
Profile → Data credentials; 6h drives through `iglu-hostd`; 6i hours windows,
reporting and activity; 6j the admin pages.

- **6a, one config struct for every type.** `datasources.Config` carries every type's
  fields and `check` validates those its type uses, filling in the secure default
  (SMB 3.1.1, `sslmode=verify-full`, `Encrypt=Strict`, `VERIFY_IDENTITY`, NFS 4.2).
  One shape keeps the API schema, the form and the versioned history simple.
- **6a, the slug is the handle.** Paths, rules (`slug:`) and igloo files name the
  slug, so it and the type cannot change after creation; the uuid stays internal.
- **6a, `DATA_ALLOWED_CIDRS`** is the global setting `data.allowed_cidrs`, empty by
  default, which allows no direct target: an admin must name the data networks
  before the first source. A target given as an address is checked when the source
  is saved; a host name is checked when the gateway resolves it (6f). Sources
  reached over HTTPS through the egress proxy (Snowflake, Databricks, Azure storage,
  HTTP APIs) are host names on the proxy allowlist, not firewall rules, so the
  guardrail, which is about private ranges, does not apply to them.
- **6a, authentication per type.** Entra tokens only where Microsoft issues them
  (Azure SQL via `mssql`, Snowflake, Databricks, Azure storage, APIs); anonymous only
  for `http_api` and `nfs` (§8.2); Kerberos is not offered (§8.2). A service account
  needs a Key Vault secret name, except NFS (the host mounts with `sec=sys`) and S3
  with a role ARN.
- **6a, `odbc_generic`** takes the host and port as their own fields, because the
  firewall rule needs them and DSN keys differ per driver; DSN keys are plain words
  and never carry `UID`, `PWD`, `User` or `Password`.
- **6a, owners** are active Iglu users, at least one, because they approve requests.
  A merge of two accounts replaces the merged one in every source's owners.
- **6b, the API's JSON is the catalogue's.** `datasources.Source` and `Draft` carry
  the API's field names, so the handlers convert by JSON and the history's versions
  are the API's view. `keep` stores only the type's own `config` fields, so a field
  of another type never reaches an igloo's files; free-text names (schema, catalog,
  region, prefix) are checked like the others.
- **6b, versions by slug.** A source's history is kept under its slug, the name its
  paths use; a governed create names the answer's field that holds it (`key`), as
  the other kinds use `id`.
- **6b, disabling is a change** of `enabled`, under approval like any other, so no
  separate route. Test connection and Who has access move to 6d (they need the
  data broker's probes and the grants), and the YAML export of a source to 6j.
- **6c, the rules engine is pure.** `datasources.Options` takes the sources, the
  person's rules and limits (read from their entitlement's steps with the policy,
  group and version each came from, by `RulesOf` and `LimitsOf`) and the firm's
  guardrails, and returns per source every usable option, most permissive first:
  a wider mode, then less approval, then a longer grant. `Option.Unmet` checks an
  igloo against the rule's, each limit's and each guardrail's conditions, all of
  which must hold; conditions are kept as a list rather than merged into one, so
  two hours windows both apply and the explanation names each. The per-source
  explanation is shown where it is used, in the dialog and the igloo's Data tab
  (6e), rather than as a new admin page.
- **6c, defaults of a rule.** Mode `read`, approval `none`, 90-day grants, and the
  sign-in `service` when the source allows it, else the source's first. A rule
  whose sign-in the source does not allow gives no option, and subpaths are kept
  only for drives.
- **6c, guardrails** are the global settings `data.prod_requires_approval` (on),
  `data.prod_deny_open_network` (on) and `data.rw_on_prod_allowed` (off), seeded
  from the spec's environment names; each needs four-eyes to change. Production
  means the source's environment `prod`.
- **6c, a user override replaces** the rules before it, as the merge does (D-102).
- **6d, requests.** A person asks for a source only through a rule that needs
  approval; a rule without approval needs no request (`not_needed`). The ask
  is checked against the person's options at that moment (mode, subpaths, days
  up to the rule's `max_grant_days`). One open request per person and source.
  A rule needing the manager is refused up front (`no_manager`) when the person
  has none, rather than waiting forever.
- **6d, deciding.** Any one owner approves for the owners; the manager decides
  as manager; a person who is both decides as both at once. The requester never
  decides. One denial ends the request. A decision needs a recent sign-in, like
  other changes that give access. The grant runs from the decision for the
  days asked.
- **6d, a grant lasts while it is still askable**: it is shown and used only
  while a current rule would let the person ask for that mode again (or, with
  no rule, while the source lets owners grant directly). Removing the policy
  ends the access without touching the grant row.
- **6d, API.** `/api/data-sources` (my sources, options, grant, open request),
  `/api/data-access-requests` (`mine` and `to_decide`; POST asks),
  `DELETE …/{id}` withdraws, `POST …/{id}/decision` decides. Owners and the
  manager are notified of a new request, the requester of the outcome.
- **6d, Who has access** (`GET /api/data-sources/{source}/access`) is for the
  source's owners, its steward group, and holders of `catalog.data.manage` or
  `policies.read`; anyone else gets 404. It works out each active person's
  rules with the same engine as the dialog, so restrictions and guardrails are
  applied, and lists one row per way: a rule needing no approval, a grant from
  a request, or an owner grant. Grants whose rule has gone are not listed.
- **6d, owner grants** need the source's `owner_can_grant`, come from one of
  its owners, never to themselves, need a recent sign-in, take a reason for
  the audit log, and follow the read-write-on-production guardrail. Owners and
  catalogue admins revoke; the person is told either way.
- **6d, Test connection** runs on the server, which is the igloos' gateway
  path, and needs `catalog.data.manage` but no recent sign-in (it changes
  nothing, like a registry test). The handshakes follow the protocols'
  documents: PostgreSQL SSLRequest (an `N` answer is Postgres without TLS,
  reported as a failure since sources require TLS), the MySQL initial
  handshake (protocol 10, or an error packet), MS-TDS PRELOGIN (type 0x12,
  VERSION and ENCRYPTION, answered by type 0x04), MS-SMB2 NEGOTIATE over direct
  TCP offering only 3.0 and 3.0.2 (no negotiate contexts without 3.1.1), a TLS
  handshake for HTTPS sources, and S3 HEAD bucket without credentials (any
  answer but 404). Oracle, NFS and generic ODBC get TCP reachability.
- **6d, the test reaches only allowed addresses**, checked on the address
  dialled after resolution (so a name cannot redirect it): inside
  `DATA_ALLOWED_CIDRS` for a direct target, a public address for one through
  the egress proxy, using the proxy's own rule (`egress.Public`). The test
  with the service credential needs the broker's secret fetch, so it comes
  with 6g.
- **6e, attaching** stands on the most permissive rule needing no approval
  whose conditions the igloo meets, else on a grant in force (with the
  conditions of the rules it was asked under; an owner's grant keeps only the
  production open-network guardrail). Only the igloo's owner attaches; the
  owner or an admin with `igloos.control` detaches. Each attachment is checked
  again whenever the Data tab reads it (`blocked`, `outside_hours` when only
  an hours window is unmet, `expired`); the reconcile loop that acts on that
  comes with delivery (6f).
- **6e, a new igloo's data** is checked with its settings before it is made,
  and any refusal answers 422 `data_not_allowed`. A moved igloo takes the old
  one's attachments that still pass and leaves the rest (spec §12.7: re-
  attached, not copied). An approved request attaches its source to the igloos
  it named that are still the requester's; requests may name only one's own
  igloos.
- **6e, hours windows are read in `system.display_tz`** (seeded from
  `IGLU_DISPLAY_TZ`, default UTC; an unknown name counts as UTC). Hosted-site
  exposure and tutorial conditions see none until rows 24 and §29.3 land.
- **6e2, the igloo page gets a Data section, not a tab.** The page has no
  tabs (it is one overview, §19.3), so Data is a card on it, like Disk usage
  and Events. It lists each attachment with its environment (PROD in red, and
  in words), mode, where it came from and its status, waiting requests, and
  for the owner a choice of the sources a rule lets them attach now or a
  grant covers. Asking for access lives in the dialog and the requests page
  (next slice). Copy snippet and Test from the igloo wait for delivery (6f,
  6g); drive mount paths for 6h.
- **6e2, mock data sources** are the eight of §30, owned by fiona (research,
  trades) and carol (technology). Their hosts are names under
  `firm.example` (6f1 resolves them in mock mode). Analysts
  get the research drive (auto-attach, read), Trades UAT (service, read) and
  Trades PROD (own sign-in, owner approval, 30 days); Developers the team
  share (read-write), reference data, risk Azure SQL (Entra), the research
  bucket and the market-data API. The research drive is PROD, so the PROD
  guardrail makes it need approval: the demo shows that guardrail at work.
- **6e2, the dialog's Data section** groups the sources a person may attach
  now under Drives, Databases, Storage and APIs, with the environment beside
  each (PROD in red and in words), auto-attach ones ticked, the access mode
  where a rule offers more than one, and each condition the dialog's own
  settings miss (template, network access, file download, command audit)
  with a one-click fix that sets that setting. Hours, igloo counts and
  tutorials are said in words, since the dialog cannot settle them. Sources
  that need approval offer **Ask for access** instead; from the dialog the
  request names no igloo (the igloo does not exist yet), from the igloo page
  it names that igloo, so approval attaches it there. Create checks it all
  again (422 `data_not_allowed`, shown source by source).
- **Command audit is the enum the registry defines** (`off`, `commands`):
  a rule's `require_command_audit` is met by `commands`. 6e1 read it as a
  boolean, so the condition could never be met; fixed with a test.
- **6e2, data requests live on the Requests page**, below the access
  requests: owners and managers decide them there (step-up as for any
  decision, kept across the sign-in), and requesters follow theirs and
  withdraw one still open. `Me.data_requests` counts what waits for the
  person or is theirs, so the page's link shows for a requester who decides
  nothing else; the settings queue shows only to people who decide those.
- **6f1, the reconcile loop delivers the network.** Each pass re-checks every
  attachment with the same `datasources.Checker` the API uses (rules, grants,
  guardrails, the igloo's settings, hours) and records its status. For each
  one still attached it resolves the source's direct targets (re-resolved
  after 5 minutes) and adds an OUT rule per address and port, with comment
  `iglu:<igloo>:data-<slug>`. A name that does not resolve, or an address
  outside `DATA_ALLOWED_CIDRS`, opens nothing and puts the attachment in
  `error` with the reason, shown on the Data section. Rules of attachments
  that end (detach, expiry, a rule or condition gone, outside hours, a
  disabled source) go in the same pass, and their established flows are
  ended through `iglu-hostd conntrack_flush`, wired with hostd in 6h.
- **A disabled source stays listed as expired** rather than being deleted
  from igloos: its rules go at once, the owner is told, and enabling it
  again brings it back without re-attaching. Data rules are not drift: only
  baseline rules put back count as a `firewall` correction; status changes
  are their own `data` correction, and the owner gets a
  `data_attachment.changed` notice when data stops or starts working.
- **Mock mode resolves names under `firm.example`** to fixed addresses in
  `10.20.0.0/16`, and the demo and browser tests seed `DATA_ALLOWED_CIDRS`
  with that network, so the mock firewall shows the data rules.
- **Proxmox cluster IPSets** are `/cluster/firewall/ipset/{name}`: GET lists
  entries (`cidr`, `comment`, `nomatch`), POST adds `cidr` (with
  `comment`), and DELETE `/cluster/firewall/ipset/{name}/{cidr}` removes one
  (checked against the PVE API schema as published in the `pve` crate).
- **6f2, HTTPS sources go through the egress proxy.** The proxy's lookup adds
  the HTTPS targets (Snowflake, Databricks, Azure storage, HTTPS APIs) of the
  igloo's attachments the reconcile loop last saw as attached, allowed in
  every network mode after the block list. Such a name may resolve to an
  internal address only inside `DATA_ALLOWED_CIDRS`, and only for that host
  and port; every other name still has to resolve to public addresses. Open
  tunnels end at the next recheck (30 s) once the attachment ends.
- **6f2, `iglu_services`.** After each pass Iglu makes its own entries in the
  cluster IPSet (comment `iglu:data`, one plain address each) the addresses
  attached data reaches, and leaves other entries alone. After a pass in which
  an igloo failed or was autosaving it only adds, so a failure never cuts
  another igloo off (since D-186 only a failure before the igloo's addresses
  are known counts). The IPSet itself is still created by hand (D-162).
- **6f3, connection files.** The reconcile loop sends `POST /apply-data` the
  attached sources whenever that list changes (a hash kept in memory, so a
  restarted server sends each igloo its files once more; since D-186 also
  after every change of the igloo's status). The agent writes
  each file whole and removes the ones nothing needs: `/etc/odbc.ini`,
  `pg_service.conf`, `tnsnames.ora`, the AWS config, `iglu-<slug>.cnf`,
  `~/.iglu/data/<slug>.json`, `/etc/profile.d/iglu-data.sh` and
  `~/data/README.md`. System-wide files live under `/etc/iglu/data/` and the
  profile script points `PGSERVICEFILE`, `TNS_ADMIN` and `AWS_CONFIG_FILE`
  at them; a shell that already sets `AWS_CONFIG_FILE` keeps its own.
- **6f3, `/etc/odbcinst.ini` is only added to.** The driver packages
  register themselves there, and a generic source names a driver the
  template installed, so the agent adds an entry only for a shipped driver
  (SQL Server 18, PostgreSQL Unicode, MariaDB Unicode) whose library is
  installed and whose entry is missing, and never removes one.
- **6f3, what reaches the files.** Only connection settings, never a secret
  or a secret's reference. The agent refuses a value with a quote, backtick,
  backslash, control character, `;` or bracket, since values go into ini
  files and single-quoted shell lines; a source whose settings would be
  refused shows as an error instead of breaking the other sources' files.
  Drives (smb, nfs) appear in the README only; the host mounts them (6h).
  HTTPS sources need no `no_proxy` entry: their traffic goes through the
  proxy (6f2), and database drivers do not read the proxy variables.
- **6g1, Profile → Data credentials.** `GET/PUT/DELETE
  /api/me/data-credentials/{source}` as §26 lists them, plus `GET
  /api/me/data-credentials`, which the Profile section needs: the enabled
  sources that allow `user_password` and that the person can see (a rule, a
  grant, or discoverable), each with the stored user name. A source the
  person cannot see answers 404, so a restricted slug is not confirmed. The
  password is sealed with the keyring bound to person and source
  (`data_credentials.secret_enc:<user>:<source>`) and is never returned;
  audit records the source and `remember`, never the user name.
- **6g1, `remember: false`.** Nothing is written: the server keeps it in
  memory with the session's key and drops it once that session no longer
  exists or has expired (sign-out deletes the session row). Shortcut: one
  server's memory, so behind several replicas only the server that took it
  can hand it to the broker. *Replaced by D-188: it is kept in an
  unlogged table that every server reads.*
- **6g1, deleting needs no visibility.** A person may delete their sign-in
  for a source they can no longer see, since access may have ended.
- **6g1, merging accounts deletes the merged person's data sign-ins.** They
  are sealed to that person and source, so they cannot move; the kept
  person sets their own again.
- **6g2, the broker.** `POST /internal/data-credential` takes the igloo's
  agent token like the other internal calls. Each call checks again, in
  order: purpose (`^[a-z][a-z0-9_-]{0,31}$`), the igloo is running and its
  owner active, the source is attached, the policy still allows the mode
  (`Choose`), and the rate limit. A refusal is audited with its reason.
- **6g2, Key Vault value format.** A service account's secret is either a
  JSON object (`username` and `password`, `token`, or `access_key_id` and
  `secret_access_key`) or a plain value, which is the
  password, or the token for `http_api`. Admins keep one secret per source
  and mode, so no second "user name" setting is needed.
- **6g2, `entra_token` and S3 roles refuse with `not_available`** until 6g3
  adds token exchange; `anonymous` issues nothing but is still recorded.
- **6g2, 120 credentials an hour per igloo** (`IssuesPerHour`), counted from
  `data_credential_issues`, which keeps who, which source, mode and purpose,
  never the value. Shortcut: count and insert are separate statements, so a
  burst can pass the limit by a few; a row lock per igloo fixes it if needed.
  Helpers may cache a credential for 8 hours (`expires`).
- **6g2, the metric** `iglu_data_credentials_issued_total{type,auth_mode}`.
- **6g2, helpers will reach the broker through the agent** (6g4): the agent
  token is root-only, so a local socket relays requests from the igloo user
  and the agent adds its token.
- **6g3, `entra_token`.** The broker redeems the owner's stored Microsoft
  refresh token for the source's scope (one refresh token serves every
  resource the person consented to). Standard scopes: Azure SQL
  `https://database.windows.net/.default`, Azure storage
  `https://storage.azure.com/.default`, Databricks
  `2ff814a6-3304-4ab8-85cb-cd0e6f879c1d/.default` (Microsoft's documented
  application ID). Snowflake and APIs need a new `token_scope` config field,
  since their app is the firm's. A token is kept in memory until five minutes
  before it expires; a rotated refresh token is sealed and stored. No
  Microsoft account gives `no_credential`; a refusal (say, no consent) gives
  `not_available` and keeps only Microsoft's error number.
- **6g3, S3 roles.** STS `AssumeRole` (Query API 2011-06-15, Signature
  Version 4 written in a few lines with the standard library rather than
  adding the AWS SDK; tested against AWS's `get-vanilla` vector),
  `DurationSeconds` 3600, `RoleSessionName` the owner's UPN with characters
  AWS refuses replaced by `-`. A source with an endpoint (MinIO) is asked
  there, else `sts.<region>.amazonaws.com`. The caller is the source's own
  service account when named, else Iglu's key from
  `IGLU_DATA_AWS_ACCESS_KEY_ID`/`IGLU_DATA_AWS_SECRET_ACCESS_KEY` (secrets
  stay in the environment, like the other client secrets). Errors keep
  AWS's code only.
- **6g3, mock mode.** The mock directory redeems Microsoft tokens for any
  scope, and a mock STS hands out fake temporary keys, so the spec's Azure
  SQL and MinIO sources work end to end.
- **6g4, helpers reach the broker through the agent's socket.**
  `POST /v1/data-credential` on `/run/iglu/agent.sock` (group `dev`): the
  agent checks only the request's shape and relays it with its own token,
  which stays root-only, so a process in the igloo cannot use the token for
  the agent's other internal calls. Iglu still decides everything. This is
  the socket's first call with an effect (an audited issuance); its other
  calls stay read-only.
- **6g4, `iglu-data` is a Go binary** (`cmd/iglu-data`, stdlib) with `env`,
  `get` and `aws-credentials` (the AWS `credential_process` version 1
  format the 6f3 profiles name). `env` replaces itself with the command
  (no shell) and sets `IGLU_DATA_<NAME>_USER/PASSWORD/TOKEN/EXPIRES`, the
  `AWS_*` trio, and the variables the type's own client reads (`PGUSER`
  and `PGPASSWORD`, `MYSQL_PWD`, `SQLCMDUSER` and `SQLCMDPASSWORD`). The
  cache is `/run/iglu/data/<slug>.env` as the spec names it, one Go-quoted
  `KEY="value"` per line, written whole with mode 0600; the agent makes the
  folder (0700, `dev`) and deletes a detached source's file.
- **6g4, `iglu_data` is one stdlib file** that calls `iglu-data get`
  instead of speaking to the socket itself, so caching lives in one place.
  It reads non-secret settings from `/etc/profile.d/iglu-data.sh` (which now
  also exports `IGLU_DATA_<NAME>_TYPE`), so Jupyter kernels that skip login
  shells still find them. Adapters: pyodbc (Entra tokens through
  `SQL_COPT_SS_ACCESS_TOKEN`, 1256, UTF-16-LE with a length prefix),
  psycopg or psycopg2 through `pg_service.conf`, PyMySQL, SQLAlchemy URLs
  and engines, boto3 through the `iglu-<slug>` profile, Snowflake and
  Databricks connectors, and `read()` for pandas, which the editor snippets
  use. Templates install it in `/usr/local/lib/iglu/python`, on PYTHONPATH,
  so every mise Python finds it.
- **6g5, Test connection can sign in.** `POST /api/admin/data-sources/{slug}/test`
  takes `{"sign_in": true}`: after the handshakes, Iglu asks the broker for
  the service credential (owner `iglu-connection-test`, so the issuance and
  any STS session name say what it was) and signs in once. Postgres signs in
  with pgconn through the same Allowed-checked dialer and the source's CA
  bundle; S3 sends a SigV4-signed HEAD bucket; HTTP APIs send the bearer or
  header credential to the base URL. Other types report `skipped` with the
  reason instead of guessing a protocol we would have to add a driver for
  (shortcut: SQL Server, MySQL, Oracle, SMB and Snowflake sign-ins come with
  their drivers, when a deployment asks). A skipped probe does not fail the
  test. Errors keep the server's words, never the secret.
- **6h1, node helpers are listed, not discovered.** `IGLU_HOSTD_NODES`
  (`pve1=10.0.10.11,...`) with `IGLU_HOSTD_CA`, `IGLU_HOSTD_CERT` and
  `IGLU_HOSTD_KEY`. Proxmox's `/cluster/status` gives node IPs, but not
  always (a single node outside a cluster leaves it out), and it may be the
  cluster network rather than the management address the node certificate
  names; the install script already takes the name and address per node, so
  the same pair is configured once. A host name is refused for the same
  reason. Half a configuration (nodes without certificates) stops startup.
- **6h1, `hostapi.Host` is an interface** so mock mode can use an in-memory
  helper (`hostapi.Fake`, checking requests as the helper does) next to
  `proxmox.Fake`. With no nodes configured the reconcile loop still removes
  rules and leaves open flows to close by themselves, as before.
- **6h2, iglu-hostd binds drives (`bind_drives`).** §8.5's `mpN` bind mounts
  can be set by `root@pam` only (D-120), so the helper, already root on the
  node, runs `pct config` and `pct set` for them; it is a seventh action next
  to §8.5's six. It only binds drives that are mounted under
  `/srv/iglu/drives`, works the host path out itself, and adds or removes
  only mount points whose `mp=` is under `/mnt/drives/`, so it cannot expose
  another host folder or disturb an admin's own mount points. Options are the
  spec's (`ro`, `backup=0`, `replicate=0`, checked against the pct.conf manual).
- **6h2, drives are prepared before every start**, in provisioning, Start
  and a move's copy start: a stop unmounts the igloo's own mounts and removes
  their mount points, and Proxmox refuses to start a container whose bind
  source is missing. Each start fetches the sign-in again (recorded with the
  purpose `mount`), so a changed password or an ended grant takes effect then.
  A drive that cannot be mounted is left out and the igloo starts; its
  attachment shows `error` with the reason until the next start.
- **6h2, subpaths.** One mount per subpath (rule or grant, else the
  source's allowed subpaths, else the whole share), at
  `shared/<slug>/<mode>+<sub>` or `igloo-<id>/<slug>+<sub>`, where `<sub>` is
  the subpath in lower case with other characters as hyphens; `+` is in no
  slug, so the path splits back. In the igloo it is `/mnt/drives/<slug>/<sub>`.
  SMB remotes may hold spaces (`mount` takes the remote as its own argument).
- **6h2, drives open no igloo firewall rule**: the node mounts them, so the
  igloo never talks SMB or NFS itself. Their host names are still resolved
  and checked against the data networks.
- **6h2, what a running igloo does not lose yet.** A drive detached, expired
  or outside its hours stays bound until the next stop (Proxmox applies mount
  points at start). Cutting it live needs `suspend_mount`, which waits on
  checking real CIFS and NFS behaviour (D-153) and comes with hours windows
  in 6i (shortcut, marked in `Drives.Prepare`). Shared mounts nobody binds
  are unmounted by the health pass in 6h3.
- **6h3, health is checked by the helper on each call.** `list_mounts`
  runs `statfs` on each drive with a 5 second limit, one call per path at a
  time (a dead CIFS server can hang a call for minutes; such a path stays
  stale until it returns). The reconcile loop reads each node once a pass,
  every minute, which is §8.5's 60-second report without a second timer.
- **6h3, the alert goes to the source's owners** (`alert.drive_unavailable`,
  critical, once per outage keyed by node, path and start), since they run
  the file server relationship; the igloo's owner already gets the attachment
  change notice when the drive turns to error.
- **6h3, unused mounts.** A host mount (shared or an igloo's own) that no
  running igloo binds for 5 minutes is unmounted, not after an incomplete
  pass, and not within 5 minutes of a start that mounted it (kept in the
  instance's memory, shortcut). The next start mounts it again.
- **6h3, `download_from_drives` waits for its consumers.** §8.5 has Iglu's
  file viewer, download panel and published-site snapshots refuse
  `/mnt/drives`; none of the three exists yet (download approval is row 15,
  site snapshots come with hosting), so the check lands with them; the
  STATUS row 6h3 says so for whoever builds them. The README note on copying files out of drives is the
  admin guide's.
- **6i1, a closed drive is covered, not remounted.** §8.4 says iglu-hostd
  "remounts with no access", but a container's bind mount keeps the mount it
  was given at start: remounting or unmounting the node's copy changes nothing
  inside, and CIFS and NFS have no "no access" option. So `suspend_mount`
  mounts an empty read-only tmpfs over `/mnt/drives/<name>` inside the
  container and `resume_mount` takes it away. It runs through `pct exec` as
  the container's own unprivileged root, never with `nsenter` as the node's
  root, so no binary of the container's runs with the node's rights. The
  limit: an igloo with sudo on can unmount the cover; the admin guide says to
  give timed drives to policies with sudo off (off by default, §12.3).
- **6i1, drives are bound outside their window too.** An igloo started
  before 07:00 would otherwise lose a 07:00-20:00 drive until a restart. A
  drive refused only for its hours is mounted and bound at start and closed
  right after the container starts, then held by the reconcile loop. Which
  folders are closed is kept in memory per igloo (shortcut); after a restart
  of Iglu nothing is known, so each bound folder is set once and iglu-hostd
  answers the same either way.
- **6i1, the 15-minute warning** re-checks an attachment with the clock 15
  minutes ahead; the notice is sent once per igloo, source and day.
- **6i2, two counters, one table.** Proxied sources already pass the egress
  proxy, which counts per igloo and host; a flush now also adds the rows for
  hosts that are an attached source's target to `data_usage`. Direct sources
  never reach the proxy, so the gateway's nftables file counts them: three
  dynamic sets with per-element counters (`data_up`, `data_down`, `data_new`,
  keyed igloo . service . port, forgotten after three idle hours), checked
  with nft 1.0.9. iglu-hostd's `flow_counts` reads them as JSON, and the
  reconcile loop takes the growth since its last read and books it to the
  source the igloo's rule for that address belongs to. The first read after a
  restart of Iglu only sets the starting point, so nothing is counted twice
  (replaced by D-186: the last read is kept in the database);
  a counter lower than last time was forgotten and restarted, and counts in
  full.
- **6i2, the proxy counts by host,** so a host two attached sources share on
  different ports is booked to the first. Hourly rows are kept 25 months, as
  §14 keeps hourly metering.
- **6i2, drives are not counted per igloo.** The node mounts them and one
  shared mount serves every igloo with that drive, so no counter can tell
  igloos apart; the report shows no bytes for drives.
- **6i2, a router VM gateway is not read** (shortcut): flow counts come from
  the iglu-hostd of nodes running igloos. The bulk data extraction rule of
  §17 has no home yet; STATUS row 6i2 says it reads `data_usage`.
- **6i3, the report is Who has access for every source.** One function works
  out the holders of a list of sources (each active person's rules once, then
  each source's grants), so the report and a source's page can never
  disagree. It lives at `/api/admin/data-access-report` rather than under
  `/api/admin/data-sources/`, where a source slugged `report` would clash.
  CSV cells go through the same formula guard as the audit export. Each run
  is audited, since it lists who can reach what.
- **6i3, issuances are kept as long as usage** (25 months), purged with it
  once an hour (shortcut until §21.1 sets a period per data type); every
  issuance is also in the audit log, which has its own retention.
- **6j1, a data source's config goes through JSON in a bundle**, so YAML and
  JSON bundles name the type's fields the same way (`host`, `ca_bundle`),
  matching the API. The service account appears as `keyvault_secret_names`,
  names only, like the registries and the secrets catalogue.
- **6j1, saved definitions keep their data attachments** (`data_json`) and
  send them with the new-igloo request when provisioned, so they are checked
  against the owner's rules at that moment, never at import. The migration is
  numbered 00199, after 00108 which made `igloo_definitions`: this row's own
  range (below 00100) sorts before it, and Iglu runs migrations out of order.
- **6j2, the admin pages fix the type once made**: the type picker shows only
  on a new source, as the server refuses a type change. An owner or steward who
  gets 403 on the admin read sees Who has access instead, so a notice link to
  `/admin/data-sources/<slug>` works for them too. List and read answers name
  owners and steward in `people` so the pages need no extra lookups.
- **6j3, the report page filters on the server**, so Download CSV carries the
  same filters and the file matches the screen. Owners to filter by come from
  the catalogue list, which auditors and compliance read through `viewer`.

## D-408: Patch now (§12.7)

- **`unattended-upgrade`, not `apt-get upgrade`.** The spec says "the security
  upgrade"; the template installs `unattended-upgrades`, whose default Debian origins
  are the security ones, so the agent runs it after `apt-get update`. Both are fixed
  commands: Iglu sends no arguments.
- **Changes come from `dpkg-query` before and after**, not from parsing apt's output,
  which changes between releases.
- **The igloo shows `configuring`, "Installing security updates".** A new status would
  need a schema change and every status list touched; `configuring` already keeps the
  egress proxy open for the igloo and is recovered if Iglu stops part way. The upgrade
  is bounded at 10 minutes, under `StuckAfter`.
- **A failed upgrade is the owner's to see, not an igloo error**, as for a failed
  clone: the igloo is running again, the event `patch.failed` and a warning notice say
  why.
- **Who may:** as for start and stop (the owner, or `igloos.control` with step-up).

## D-409: Move to new template, the work folder archive (§12.7)

- **Split in two.** 13g1 adds the agent's two routes that carry `/home/dev/work`; 13g2
  adds the move itself (a new igloo with the same settings, the copy through Iglu
  capped by `MIGRATE_MAX_GB`, progress, then the offer to delete the old igloo) and its
  UI.
- **A tar stream, agent to Iglu to agent.** The spec says "an Iglu-mediated tar
  stream through both agents": the old agent writes the tar, Iglu copies it to the new
  agent without storing it, so neither igloo reaches the other. Go's `archive/tar` is
  the standard library; no `tar` binary runs.
- **The size comes first.** The archive walks the folder once to total its file bytes
  and sends that in `X-Iglu-Work-Bytes` before the tar, so Iglu can refuse a folder
  over the cap before anything moves and show progress against a known total.
- **Safe extraction.** Only folders, regular files and symbolic links are restored. A
  name that is absolute, contains `..` or passes through a link or file is refused;
  files are created with `O_EXCL`, so nothing already there (including a link planted
  by an earlier entry) is written through or replaced. Owners in the tar are ignored:
  every entry becomes `dev`'s, and only permission bits are kept (no set-uid).
- **No deadline but the caller's.** A 20 GB folder takes as long as it takes, so the
  client drops its usual request timeout for these two calls and the move bounds them
  (`MoveTimeout`, D-410).

## D-410: Move to new template, the move (§12.7)

- **A new igloo through the create path.** `POST /api/igloos/{id}/move` takes only the
  new name; the description, settings and repository list come from the old igloo,
  and the request goes through the same checks as the new-igloo dialog (allowed
  templates, settings against the owner's entitlements now, count limits). Settings
  the owner may no longer have are refused (422) rather than silently lowered, as
  for any create. The template is the old igloo's; its version is the one new
  igloos get.
- **Only from a running igloo, only by its owner.** The old agent sends the folder,
  so it must be up; the new igloo is the owner's, so an admin's `igloos.control`
  does not reach. A move is offered only when a newer current version exists.
  Moving a stopped igloo (including one blocked past its grace period, which cannot
  start) is row 13g3 (D-411).
- **The cap is checked twice.** Before anything is made (the old agent's size
  header, then the stream is closed) and again when the copy starts, since the
  folder may have grown.
- **The copy is the new igloo's first-configure step**, after the base snapshot,
  in place of cloning: the repositories are in the work folder, so none is cloned
  and the provider tokens are not needed. Progress is in `status_detail`, at most
  every 2 seconds; the copy is bounded by `MoveTimeout` (2 hours).
- **A failed copy does not fail the igloo.** As for a failed clone, the new igloo
  is running and empty, the owner gets a warning notice and the old igloo is as it
  was. `moved_from` is cleared then, so the Dashboard offers to delete the old igloo
  only after a copy that worked.
- **"Offer to delete the old one after the user confirms"**: the new card shows
  "Your work was copied from X. Check it, then delete X." with the usual delete
  dialog (the name typed). Iglu never deletes it on its own.
- **The old igloo keeps running during the copy.** Freezing it would need a new
  status; the dialog says changes made meanwhile may be left behind.
- **Not carried yet:** data attachments, drives and secrets (spec: "re-attached, not
  copied") do not exist yet; their features re-attach them when they arrive (§8.5,
  §11).

## D-411: Move to new template from a stopped igloo (§12.7)

- **Iglu starts the old container for the copy only.** A blocked igloo past its grace
  period "cannot start until it moves to a newer version", so the move cannot ask the
  owner to start it. The copy step starts the container itself, bypassing the start
  rules (suspended owner aside: a suspended owner cannot sign in to ask), reads the
  work folder through the agent and shuts the container down again, whatever the
  copy's outcome.
- **The old igloo shows `starting` meanwhile** ("Starting to copy its work folder",
  then "Sending its work folder"), then `stopping`, then the status it had. Being in a
  transitional status keeps every other action off it, and a crash part way is found
  by recovery as for any start. Its configuration is not re-applied and its egress
  stays shut: only Iglu talks to it.
- **The cap is checked at the copy** for a stopped igloo, since its agent is not up
  when the move is asked for. One over the cap gives a new, empty igloo and a notice
  saying why; the owner can delete it.
- **Archived igloos do not move**: their container is gone. Restoring one first is
  the way (§12.8).

## D-412: Runtime catalogue, the slices and the first choices (§12.22)

- **Slices.** 20a the catalogue (table, list and status API, mock catalogue); 20b the
  runtime store and import (download, checksum and signature check, scan, encrypted
  store served on the internal listener); 20c "Check for updates" from the upstream
  release indexes, with a fake index in mock mode; 20d the admin Runtimes page and its
  report; 20e the agent's `POST /runtimes/apply` with mise, the Languages picker and
  Jupyter kernels; 20f repo pins; 20g upgrades (staged patch rollout, opt-in minor
  upgrades, blocked grace and forced switch).
- **`settings.manage` publishes and blocks.** The spec's permission list has no
  runtime permission and places the catalogue in Admin → Settings → Languages, tools &
  code quality, so the permission for that page applies. Listing needs `policies.read`,
  as for templates, so policy editors see what `runtimes.allowed` chooses from.
- **Unpublished is `published_at` null**, not a fifth status: the spec's statuses are
  current, supported, deprecated and blocked, and "publishing a version (status
  current or supported)" is the first move to one of those. An imported version
  waits unpublished and is offered to no igloo.
- **Languages and tools are fixed lists in code** (`runtimes.Languages`,
  `runtimes.Tools`): the seven languages and the tools the spec names, with the
  database CLIs as `psql`, `sqlcmd` and `mariadb` (the clients the templates install).
- **Versions sort by their parts**, numbers as numbers (`3.12.10` after `3.12.8`).
- **No change approval yet.** Publishing and blocking are in §13.1's scope; they apply
  at once until row 7 lands, as template statuses do (D-400).

## D-413: Runtime import, the store and its checks (§12.22)

- **20b split.** 20b1 downloads with the checksum check into the store; 20b2 adds the
  signature check where upstream signs; 20b3 adds the Trivy scan, and publishing then
  needs a scan without blocking findings. Installing in igloos (20e) serves the store
  on the internal listener.
- **Content-addressed store.** An artifact is kept as `<runtimes.store_dir>/<sha256>`,
  mode 0640, written to a temporary file in the same folder, synced and renamed, so a
  half-written or unverified file never carries a checksum name. `artifact_ref` is
  that name. "Encrypted Iglu storage" is the folder's storage, as for other on-disk
  data: the setting's help says to put it on encrypted storage.
- **The admin gives the published checksum.** Upstream checksum formats differ
  (`SHASUMS256.txt`, `.sha256` files, JSON indexes); "Check for updates" (20c) will
  read them and fill it in. A mismatch throws the file away and is audited as a failure.
- **Allowed hosts, not open egress.** `runtimes.download_hosts` (four-eyes) lists the
  only hosts an import may use, checked for the first address and every redirect (at
  most five), HTTPS on 443 only, no credentials in the address. This is "the Iglu
  host's own allowlisted egress" for imports; the firm's Artifactory joins the list to
  be the source. The default lists the upstream hosts of the seven languages and tools.
- **Caps.** 2 GB and 30 minutes a download; the largest upstream builds are a few
  hundred MB. The download runs in the request; the admin page (20d) shows it.
- **A published version's artifact never changes.** Re-importing replaces only an
  unpublished one, guarded in the database so a publish in between wins.
- **Mock upstream.** In mock mode every download answers `iglu mock runtime <URL>` and
  the store defaults to a folder under the temporary folder, so imports work end to
  end with nothing external.

## D-414: Checking upstream signatures at import (§12.22)

- **Who signs.** Checked against the projects' own docs and files: Node.js signs each
  release's `SHASUMS256.txt` (clearsigned `SHASUMS256.txt.asc`) with its releasers'
  keys; Adoptium signs each Temurin artifact (binary `.sig`, the API's
  `signature_link`); Rust signs each artifact (armored `.asc`). Go, .NET, Posit R
  builds and python-build-standalone publish checksums only; ruff and uv publish
  GitHub artifact attestations (Sigstore), not OpenPGP signatures, and are not checked
  here (STATUS follow-up). All three real formats were verified with the library
  against downloaded releases (Node 16, 18, 20 and 22, Temurin 21.0.13.1, Rust 1.83.0).
- **Keys ship with Iglu, pinned.** `internal/runtimes/keys/{node,java,rust}.asc`, from
  Node's `nodejs/release-keys` `keys.list`, `static.rust-lang.org/rust-key.gpg.ascii`
  and Adoptium's key (fingerprint as in Adoptium's and Rust's own scripts). A test pins
  every fingerprint, so a changed key file fails CI. Keys are not an admin setting:
  whoever could edit them could make any artifact "signed". Node's key that expired
  in 2021 is not loaded by the library and verifies nothing current.
- **Library.** `github.com/ProtonMail/go-crypto` (the maintained successor of the
  deprecated `x/crypto/openpgp`), v1.5.2. Its defaults refuse expired keys and weak
  hashes.
- **Required where upstream signs.** An import of node, java or rust without
  `signature_url` is refused; the signature address passes the same host checks as the
  artifact. A bad signature throws the artifact away and is audited as a failure, as a
  checksum mismatch is. `signature_ok` records that the check passed.
- **Node's list is checked before the download** (it must list the artifact's file
  name with the given checksum), so a mismatch costs no large download.
- **Mock.** A key made at start signs any `.asc`/`.sig` address and stands in for
  every upstream's keys, so signed imports work in mock mode.

## D-415: Scanning runtimes at import, and publishing on a clean scan (§12.22)

- **The host scanner.** Iglu runs the Iglu host's `trivy rootfs --format json
  --scanners vuln` on the artifact unpacked into a scratch folder beside it in the
  store (`.scan-*`, removed afterwards). `iglu-hostd` runs on the Proxmox nodes for
  drive mounts and never sees the store, so "the host scanner" is the one used. Trivy
  cannot look inside a tarball, so it has to be unpacked; GNU `tar` with
  `--no-same-owner --no-same-permissions` does it, as it refuses absolute and `..`
  names and defers links that point out of the folder, and the artifact has already
  passed its checksum (and signature, where upstream signs). Verified by hand against
  Temurin 21.0.13.1 with Trivy 0.77.
- **The same summary as templates** (`igloos.SummariseTrivy`): counts, fixable counts
  and the worst twenty, kept in `runtimes.scan_json` with `scanned_at` (migration
  00303), shown on the API row as `vulnerabilities`.
- **No scan, no catalogue row.** A failed scan (Trivy missing, an archive that will not
  unpack, a timeout of 15 minutes) refuses the import; the verified artifact stays in
  the store, so importing again only scans.
- **Publishing needs a clean scan.** Moving an unpublished version to current or
  supported is refused without a scan (`not_scanned`) or with a fixable finding at or
  above `templates.vuln_block_severity` (`vulnerable`). The spec names one threshold,
  `VULN_BLOCK_SEVERITY`, so runtimes use it rather than a second setting. Versions
  already published are not re-checked here; rescans and blocking belong with the
  upgrade work (20g).
- **The check sits in the API**, which already knows both the catalogue and the scan
  summary type, so `internal/runtimes` does not import `internal/igloos` (which will
  import it for installs, 20e).

## D-416: Checking for runtime updates (§12.22)

- **Indexes, checked live (December 2026) before use**: python-build-standalone's
  `latest-release.json` (the machine-readable file its docs point to, so no GitHub API
  token is needed) with the release's `SHA256SUMS`; `peps.python.org/api/release-cycle.json`
  for Python's support status and end of life; `nodejs.org/dist/index.json` with each
  release's `SHASUMS256.txt` and `nodejs/Release`'s `schedule.json`; `go.dev/dl/?mode=json`;
  Adoptium's `available_releases` and `assets/latest/{release}/hotspot`; Rust's
  `channel-rust-stable.toml`, read line by line for `[pkg.rust] version` and the x86_64
  Linux `xz_url`/`xz_hash` (no TOML library for three keys).
- **What is offered**: the newest build of each supported line that the catalogue
  lacks: Python minors in bugfix or security support, Node majors still in the
  schedule (no pre-releases), every Temurin LTS plus the newest feature release, Go's
  stable releases, Rust stable. x86_64 Linux only, which is what igloos run.
- **Through the download hosts.** "The Iglu host's own allowlisted egress" is the same
  four-eyes list as imports; `raw.githubusercontent.com` and `peps.python.org` join its
  default. One upstream failing is a problem in the answer, not a failed call.
- **Nothing is stored.** The answer is computed each time; the admin page (20d) imports
  from it. No audit: nothing changes.
- **Later (20c2)**: .NET publishes SHA-512 checksums only, so imports need a SHA-512
  path; Posit's R builds need their checksum source verified; the firm's Artifactory as
  the index source needs a mapping from upstream index addresses to its remote
  repositories.
- **Mock indexes** have the real shapes and offer one newer version per language, each
  with the mock upstream's checksum, so check-then-import works end to end.

## D-417: .NET and R in the update check (§12.22)

- **.NET, checked live (December 2026)**: `builds.dotnet.microsoft.com/dotnet/release-metadata/releases-index.json`
  lists each channel's `support-phase`, `eol-date` and `releases.json`; the newest
  release's `sdk.files` has the `linux-x64` `.tar.gz` with `hash`, a SHA-512 (128 hex
  characters). Microsoft publishes no SHA-256, so imports take `sha512` instead of
  `sha256` (exactly one of them), hash with both while downloading, and still name the
  stored file by its SHA-256 so the store and `artifact_ref` stay one scheme. Channels
  offered: active or maintenance, end of life still ahead; previews are not.
- **R from Posit, checked live**: `cdn.posit.co/r/versions.json` lists releases;
  Posit's portable build `manylinux_2_34/R-<v>-manylinux_2_34.tar.gz` runs on the
  Debian 12 templates (its `debian-12` `.deb`s lag behind). Posit publishes **no
  checksum or signature** (`.sha256`, `.sha512`, `.asc`, `.sig` all 403). The update
  check still lists R, with no checksum, and the import keeps requiring one: the admin
  brings it from a source the firm trusts (its Artifactory). Downloading and trusting
  whatever arrives would drop the checksum control. Offered: the newest release of the
  two newest minor versions.
- **CRAN's own R source tarballs** were not chosen: they would have to be compiled
  for every igloo, where the other languages install a prebuilt build.

## D-418: The admin Runtimes page (§12.22)

- **Where**: its own entry in the admin navigation, after Templates, at
  `/admin/runtimes`. The spec names it both "Admin → Settings → Languages, tools & code
  quality → Runtimes" and "Admin → Runtimes → Report"; the settings pages are generic
  registry forms, and a catalogue with actions reads better as a page of its own, like
  Templates. The store and download-host settings stay in that settings category.
- **Who sees what**: the list needs `policies.read` (as the API); checking, importing
  and status changes need `settings.manage`, so a policy editor or auditor sees no
  buttons.
- **Checksum field**: prefilled with upstream's checksum and editable, so an admin can
  give one from the firm's Artifactory; the page sends `sha256` or `sha512` by length.
- **End of life**: the 90-day warning is bold text with the days left, not a colour
  alone. The report (versions by group, deprecated and blocked use) is 20d2.

## D-419: The runtime report (§12.22)

- **Permission**: `igloos.read_all`, not `policies.read`, because it names igloos and
  their owners. It covers the owners that permission reaches (global, cost centres or
  groups, the same filter as the users list), so a scoped helpdesk sees only its people.
- **By group** uses `member_groups_of`: direct members and members through linked Entra
  or GitHub groups, without walking up to parent groups. An igloo counts in each of its
  owner's groups; owners in no group are not listed by group but still appear under
  deprecated or blocked use.
- **End of life** comes from the catalogue the page already reads: published, not
  blocked, end of life 90 days away or less, including past dates. No extra query.
- **Mock**: no igloo has runtimes installed until 20e, so the usage sections show their
  empty states; a Go test covers the queries with installed runtimes.

## D-420: Serving the runtime store to igloos (§12.22)

- **Pull over the internal listener**, as the spec says: the agent fetches
  `GET /internal/runtimes/{sha256}` rather than Iglu pushing the file to the agent.
- **Who may download**: the agent's own token (the one enrolment returns for calls to
  Iglu, kept only as `igloos.agent_token_hash`), from the address of the igloo that
  holds it. This is the first agent-to-Iglu call after enrolment; the control token,
  which Iglu presents to the agent, does not work here.
- **What is served**: artifacts of published versions that are not blocked, looked up
  by SHA-256, and only where the stored ref is itself a bare SHA-256, so no path from
  the database is ever joined unchecked. Whether this igloo's policy allows the version
  is decided by Iglu when it tells the agent what to install (20e3), not here: the
  artifacts are not secret, and an agent that asks for another version gains nothing
  it could not get from upstream.
- **Logs, not audit**: each download is logged with `event=runtime.download` and the
  igloo; the install itself is audited at apply time (spec: rollouts and per-igloo
  upgrades are audited).

## D-421: Installing runtimes in igloos with mise (§12.22)

- **mise checked on the shipped version (2026.12.14)**, offline, as the spec asks:
  `mise link --force <tool>@<version> <folder>` registers a local folder as an
  installed version (a symlink under `MISE_DATA_DIR/installs`); `[tools]` in
  `/etc/mise/config.toml` sets the system default; `mise reshim` writes the shims.
  This works, with working shims, for python, node, java, go, uv, ruff,
  prettier and pre-commit. (It was written here for rust too, which was wrong: D-1017.)
- **Where mise falls short**: `r` is not in mise's registry; a linked `dotnet` shows
  as "missing" (its backend keeps one shared root); Quarto's aqua backend links but
  makes no shims offline; `path:` versions make no shims. For these the agent puts the
  default version on `PATH` itself (`DOTNET_ROOT` for .NET); repo pins for them are
  20f's job. Recorded rather than forcing mise to download plugins.
- **No downloads by mise**: `MISE_AUTO_INSTALL=0` and `MISE_OFFLINE=1` for the agent
  and every shell, and `MISE_DATA_DIR=/opt/iglu/mise` so links and shims are shared by
  all users.
- **Unpacking**: GNU tar (Python, Node and Rust ship `.tar.xz` or `.tar.gz`; Go's
  standard library has no xz) with `--no-same-owner`; GNU tar refuses members that
  leave the folder, and a test proves it. A single top folder is the version (most
  builds; Posit's R is `<version>/`, and its `bin/R` finds its home with `readlink`, so
  it runs from anywhere); otherwise the whole archive is (.NET). Rust runs its own
  `install.sh --prefix=<folder> --without=rust-docs,rust-docs-json-preview
  --disable-ldconfig` (options read from the 1.92.0 installer).
- **Idempotent**: a `.iglu-sha256` marker in each version folder; an apply skips
  versions already unpacked from the same artifact.

## D-422: The Languages picker and installing at first configure (§12.22)

- **The choice is its own field, not `runtimes.allowed`.** `runtimes.allowed` is an
  igloo setting meaning what the igloo *may* use (repo pins rely on it, 20f); the
  picker's choice is a concrete version per language, sent as `runtimes` on Create and
  kept in `igloos.runtimes_json` (migration 00304) until the first configure records
  it in `igloo_runtimes`. This matches `.iglu.yml`'s `runtimes: {python: "3.12"}`.
- **Pattern rule**: a pattern matches the version, a glob, or whole leading parts
  (`3.12` matches 3.12.8 but `3.1` does not). The same rule reads `runtimes.defaults`;
  the newest matching offered version is the default.
- **Offered**: published, not blocked, allowed. Deprecated versions are offered with
  a warning (the spec warns rather than hides them). Tools appear too, as they share
  the catalogue.
- **Leaving `runtimes` out installs every default**, so API callers get the policy's
  versions; `{}` installs none. A version not offered is a 422 violation on field
  `runtimes`, recorded with the other violations as `settings.tamper`.
- **Installed before the base snapshot**, so Reset keeps the languages. A version
  blocked after Create is skipped and logged rather than failing the build; the
  blocked-version switch (20g) handles igloos that already have one.
- **Move to new template keeps the old igloo's versions**, checked again; if one is
  no longer allowed the move is refused with the violation. shortcut: no fallback to
  the nearest allowed version yet; that arrives with 20g's nearest-version logic.

## D-423: A Jupyter kernel for each Python and R version (§12.22)

- **The kernel package comes from the firm's registries.** python-build-standalone and
  Posit's R builds ship without `ipykernel` or `IRkernel`. The agent adds them with the
  version's own pip (`python3 -m pip install ipykernel`) or R
  (`install.packages("IRkernel", lib = .Library)`), using the package profiles' pip.conf
  and Rprofile.site and the egress proxy's environment (`/etc/iglu/proxy.env`). Bundling
  the packages into the store's artifacts would need Iglu to repackage upstream builds,
  which breaks their published checksums.
- **The kernel spec is written by the agent** (`kernel.json` under
  `/usr/local/share/jupyter/kernels/<lang>-<version>`), not by `jupyter kernelspec`, so it
  works whatever Jupyter the template carries. Python runs `-m ipykernel_launcher`, R runs
  `IRkernel::main()` with `R_PROFILE` set.
- **No kernel is not a failure**: the language works without one. The agent reports the
  versions with none (`no_kernel`) and Iglu logs `runtime.no_kernel`.
- **Checked**: unit tests with stand-in programs cover the commands, the proxy
  environment and the kernel files. A real `pip install ipykernel` into a
  python-build-standalone 3.12.8 build was not run from the build container (its
  automation policy refused the package download), so the first real igloo is the
  check of that step.

## D-424: Honouring repository pins (§12.22)

- **mise does the per-folder switching.** Checked on mise 2026.12.14 offline: its
  idiomatic files (`.python-version`, `.nvmrc`, …) are off by default and are turned on
  with `[settings] idiomatic_version_file_enable_tools` in the system config; it reads
  go.mod's `toolchain` line itself; `.python-version` `3.12` resolves to an installed
  3.12.8; `.mise.local.toml` wins over `.python-version`. A pinned version that is not
  installed makes mise warn and fall back to the program on PATH, so Iglu installs the
  resolved version.
- **When**: pins are read by the agent right after a clone and sent back with the
  clone's answer; Iglu resolves them and installs in the same action. "On demand" for a
  pin changed later in the repository waits for a re-read (20f2).
- **Fallback**: the nearest allowed version shares the most leading version parts with
  the pin, newest on a tie. The override is a `.mise.local.toml` written by the agent as
  the dev user (so a link in the repository reaches only their own files), excluded from
  git in `.git/info/exclude`; a file of the person's own is never replaced.
- **The warning** is an owner notice (`igloo.runtime_fallback`) linking to the igloo,
  whose Edit settings offer Request access on Language versions. The terminal and
  extension warnings wait for the extension (§12.20).
- **Scope**: Python, Node.js, Java, Go and Rust, which mise switches per folder. R and
  .NET (`global.json` needs SDKs in one root) are read and reported but not honoured yet.


## D-425: The grace period of a blocked language version (§12.22)

- **Clock**: `runtimes.block_grace_days` (default 14, global) counts from the version's
  `blocked_at`, set the first time it is blocked and kept if it is blocked again.
- **Warnings** come from the reconcile loop: one `igloo.runtime_blocked` notice per
  igloo, version and block, sent once (`SendOnce`), naming the day the switch is due.
  The spec asks for owners to be notified; a notice is the channel every other igloo
  rule uses.
- **The switch waits for a start.** The spec says "at their next start", so a running
  igloo is never switched; it may run past the grace period. Before the container
  starts, Iglu takes an autosave of the stopped disk (consistent, and pruned with the
  other autosaves) as the spec's snapshot. If the save point fails, the start fails.
- **Nearest allowed version** uses the pin rule of D-424: the version the igloo's
  `runtimes.allowed` offers that shares the most leading parts with the blocked one,
  newest on a tie (3.12.7 → 3.12.8 before 3.13.1). It becomes the default wherever the
  blocked one was. A language with nothing allowed left loses the blocked version only.
- **The blocked version is removed**, not just demoted, since a block is usually a
  security issue: the agent's `POST /runtimes/apply` gained `remove`. Checked on mise
  2026.12.14 offline: `mise uninstall <tool>@<version>` on a version made with
  `mise link` removes the link and its aliases and leaves the linked folder, and exits 0
  for a version not installed; the agent then deletes the folder and the kernel, and the
  usual `mise reshim` drops the shims.
- **Audit** `igloo.runtime.forced_switch` (the versions swapped), plus a second notice
  saying what changed and that the save point is kept.
- **Not yet**: the mock seeds no igloos at all, and a blocked version cannot be chosen,
  so the mock has no "igloo inside its grace period" (§30) until mock igloos are seeded
  (STATUS 20g1). Go tests cover the warning and the switch on the fake Proxmox.

## D-426: Runtime status changes go through change approval (§12.22, §13.1)

- `SetRuntimeStatus` is a governed operation of kind `runtime_version`, as
  `SetTemplateStatus` is: the spec puts "runtime catalogue publishing and blocks" in
  scope and asks for four-eyes approval of publishing. As for templates, the change
  request's target is the language, so a pending change to one version goes stale when
  another version of that language changes.
- `ImportRuntime` and `CheckRuntimeUpdates` stay outside it: an import adds an
  unpublished version that no igloo can install, and a check changes nothing.

## D-231: barrier anomalies and reconcile report (§5.9)

Slice 9e.

- **The anomaly rule is §17's "more than 3 blocked a day"**: the fourth attempt
  by the same person in 24 hours (rolling, counted in `barrier_events`) sends one
  `alert.barrier_attempts` warning to `barriers.manage` holders other than that
  person. Later attempts that day do not alert again, so a loop cannot flood
  compliance.
- **Reconcile means people on both sides.** Objects shared across a barrier (shares,
  sites, projects) do not exist yet; when they land they use the same check
  (D-228). Today the existing objects that can break a new barrier are group
  memberships, so creating or changing an enabled barrier lists who is on both
  sides, audits `barrier.report` and tells compliance and the owner. Nothing is
  removed: membership comes from the directory or group owners, and taking someone
  out of a group is their call.
- **Routes.** `GET /api/admin/barrier-events` (last 30 days, at most 500, optional
  `barrier`) and `GET /api/admin/barriers/{id}/members`, both `barriers.manage`.
  A deleted person or barrier keeps its name in the list with a nil id.
- Group changes after a barrier exists are refused at the join (D-229); nesting
  and link changes that create overlap show up in the members list.

## D-232: the barriers page, crossing requests and the badge (§5.9)

Slice 9f.

- **One admin page, "Barriers & crossings",** as §28 names it, shown to holders of
  `barriers.manage` or `barriers.cross_approve`; each part shows only to the
  permission its API needs (barriers and stopped attempts: manage; register and
  decisions: cross_approve). A barrier's own page lists members per side, its
  crossings and its stopped attempts, with the History tab of D-208.
- **Sides are chosen from Iglu's groups as checkboxes,** the way access reviews pick
  groups; the owner defaults to whoever creates the barrier and changes through the
  person search. Barriers are switched off, never deleted (no delete route in §28).
- **The badge.** `GET /api/igloos/{id}` read by someone other than the owner carries
  `crossing`, the crossing in force between the two, and the igloo page shows "Wall
  crossing until …". The objects of later rows (shares, sites, collaborations) show
  the same badge from the same lookup (`barriers.Service.Between`).
- **Profile → Information barriers** lists the crossings you are in and asks for one
  by the other person's email or sign-in name (D-230).
- **Mock seed (§30).** "Research and Trading" between the Research and Trading
  groups, owned by quinn, crossing required, with an approved 14-day crossing between
  bob and pete written directly (neither has memberships before first sign-in). A
  database seeded before barriers existed gets it at the next start.

## D-233: active wall crossings in access reviews (§5.9, §13.3)

Slice 9g.

- **A campaign over everything lists each crossing in force** (approved, not yet
  expired) as an item `barrier_crossing` whose subject is the crossing, under the
  person who asked for it. Like role assignments, a campaign over some groups does not
  list them: crossings belong to no group. Migration 00110 widens the item's type
  check.
- **Compliance reviews them:** the item is left to the pool `barriers.cross_approve`
  ("Compliance" in reports). Neither person in the crossing reviews it: the asker is
  the item's own person, and the counterpart is left out of their list and refused
  (`own_access`) on deciding.
- **Removing it revokes the crossing** when the removal applies (at once or at close,
  as for every item), with the note "Removed in an access review."
- Items carry `crossing_detail` ("Pete Park, across Research and Trading") so the
  reviewer sees with whom and across which barrier.

## D-427: Opt-in minor and major upgrades per igloo (§12.22)

- **Where**: the spec puts the button on "the igloo's Settings", which is the Edit
  settings dialog; it gains a Languages part listing the default version of each
  language with its status, and an upgrade button per offer. The upgrade is its own
  action, not part of saving the settings.
- **What is offered**: a release line is a version's first two parts. Offers are the
  newest published, unblocked version of each line newer than the current one that the
  igloo's `runtimes.allowed` matches, newest first. The same line's patches are left to
  the patch rollout (20g3).
- **Running igloos only**: installing needs the agent. The snapshot is an autosave of
  the live disk (crash-consistent, after the agent flushes), like the forced switch's
  (D-425), so it does not use one of the owner's named save points and is pruned with
  the other autosaves.
- **The old version stays installed**, so a project pinned to it keeps working and
  going back needs no restore; only the default moves. The upgrade is recorded with
  source `user`.
- **Dirty-work check** reuses Finish's (`unsaved_work` with the repositories, and
  `upgrade_anyway` to go ahead).

## D-428: Staged patch rollouts (§12.22, §15.4)

- **Started by publishing.** A rollout starts when a version is first published and the
  catalogue has a published older patch of its line (first two parts); otherwise no
  igloo could be on that line. A newer patch completes the older rollouts of the line,
  so one rollout per line is active and it covers igloos two patches behind.
- **Stages as the agent rollout's**: 5%, 25%, 100%, pausing above 2% failures of the
  igloos reached (§15.4). The spec names no soak time, so `runtimes.rollout_stage_hours`
  (global, default 24, 1-720) sets it. An igloo's bucket is FNV-32a of its id and the
  patch, modulo 100, so stages nest and different patches canary on different igloos.
- **The reconcile loop applies it** to running igloos only (installing needs the
  agent), reading the owner's `runtimes.auto_patch` from the same entitlements pass
  and the igloo's clamped `runtimes.allowed`. No save point: a patch installs side by
  side and only moves the default, and the old patch stays until the next Finish.
- **Repository pins are left alone** (source `repo`): an exact pin is the
  repository's choice; the owner's or policy's defaults move.
- **Rollouts do not complete on a timer.** A rollout at 100% stays active until a newer
  patch takes over, so an igloo stopped during the stages is patched when it next runs.
- **Resume retries the failed igloos** and restarts the stage's wait, so a fix to the
  cause lets the rollout carry on instead of re-pausing on old failures.
- **Pause and resume are not governed** (change approval): they control a rollout
  already approved with its publish, and a pause is an emergency brake. Both need
  `settings.manage`, like publishing, and are audited.
- **Finish takes the replaced patch out** before stopping, best effort: a failure is
  logged and the patch stays until the next Finish, so a Finish never fails on it.
- **Mock**: the mock seeds Python 3.12.8 at stage 25 (once), as replacing the blocked
  3.12.7, so the page shows a rollout; the mock seeds no igloos, so it updates none.

## D-429: Pins read again at each start, and the terminal warning (§12.22)

- **When pins are read again**: at every start, once the agent answers (after any
  blocked-version switch), through a new agent route `GET /pins` that reads each folder
  of the work folder holding a `.git` folder, never through a link. "Installed on
  demand" then covers a pin changed since the clone at the next start. Watching files
  for changes while running would need an inotify loop in the agent for little gain.
- **A failure does not fail the start**: the igloo works on its defaults; it is logged
  as `igloo.pins_failed`.
- **Told once**: the fallback notice is sent with `SendOnce`, keyed by igloo, folder and
  what was said, so a restart with the same pins tells nothing new; a changed set of
  fallbacks tells again. The `runtime.pin_fallback` event follows the notice.
- **The terminal warning** is part of the profile the agent writes
  (`/etc/profile.d/iglu-runtimes.sh`): in an interactive bash it adds `__iglu_pins` to
  `PROMPT_COMMAND`, which finds the nearest `.mise.local.toml` above the current folder
  and, if Iglu wrote it (its first line), prints its "is pinned; is used" lines and
  where to ask, once per repository per shell. No extra state file: the override
  already says what was replaced. Other shells source the file without effect.
- **The Iglu extension's warning** waits for the extension (row 22).

## D-430: R and .NET repository pins (§12.22)

- **Wrappers, not mise.** mise 2026.12 has no R and cannot link .NET (D-421), so the
  agent writes `R`, `Rscript` and `dotnet` wrappers in `/opt/iglu/runtimes/.wrappers`,
  first on PATH. Each looks up `/etc/iglu/pins/<repository>/<lang>` for the repository
  the current folder is in (under `/home/dev/work`) and runs that version's program,
  else the default (or the newest installed when the policy names none). `dotnet` gets
  `DOTNET_ROOT` set to the version's folder.
- **Selections, not overrides.** Iglu sends `selected` (folder, language, version, and
  the pin it replaces for a fallback) with the install; the agent replaces that
  folder's selections. Nothing is written in the repository, and mise is never given a
  tool it does not know (a `.mise.local.toml` naming `r` would break mise there).
- **.NET side by side in one root** (Microsoft: "Different versions of .NET can be
  extracted to the same folder", learn.microsoft.com/dotnet/core/install/linux-scripted-manual)
  was the alternative; it would make `global.json` choose natively but the default
  then needs a `global.json` in the person's home, and removing a blocked version
  means picking its files out of a shared folder. Per-version folders keep removal
  and defaults as for every other language; an allowed pin resolves to the exact SDK.
  A fallback works only within the repository's `rollForward`; otherwise `dotnet`
  refuses after Iglu's warning.
- **The warning** for R and .NET comes from the wrapper, on every run, since there is
  no `.mise.local.toml` for the terminal hook to read.
- Not verified against a real R or .NET build in this container; the wrappers were
  tested with stand-in programs, as the kernels were (D-423).

## D-431: The firm's Artifactory as the runtime index source (§12.22)

- **Per-host mirrors.** `runtimes.index_mirrors` (global, four-eyes) maps an upstream
  host to an Artifactory remote repository address; every request Iglu makes for a
  runtime (update-check indexes, imports, signatures) to that host goes to the address
  plus the upstream path and query instead, and the host allowlist then applies to the
  mirror's host. One list for both, because the spec's "the firm's Artifactory if
  configured as the source" covers the check, and an import of what the check offered
  should take the same road.
- **Offers keep upstream addresses**, so an offer reads the same with or without a
  mirror and the import maps it; changing the mirror needs no data migration.
- **Verified:** JFrog documents remote-repository downloads as
  `/artifactory/<remote-repository-name>/<artifact-path>` and an opt-in "Propagate Query
  Params" for Generic remotes (docs.jfrog.com/artifactory/docs/remote-repositories,
  read 2026-12-20). **Not verified:** that the artifact path maps one-to-one onto the
  upstream URL's path; the page read does not say so verbatim. It is how Generic
  remotes behave in practice, and the admin guide tells admins to set the remote's URL
  to the upstream root. No Artifactory was available to test against.
- **Integrity:** checksums still come from upstream's own index and signatures are
  checked against keys pinned in Iglu, so a mirror cannot substitute an artifact
  without failing verification, except R (no published checksum; the admin supplies one).


## D-326: quarantine, release, destroy and legal hold (§15.2)

- **Who may quarantine.** §15.2 names security, helpdesk or admin; the role table gives
  `igloos.quarantine` to security and admin only. Both hold: quarantining one igloo, or
  all of a person's, and reading the list also accept `igloos.control` (helpdesk).
  Release, destroy and the quota exclusion stay `igloos.quarantine`, as §15.2 says
  ("security or admin"). The `{igloo}` path value scopes the check like `{user}`.
- **Order of effects, and what is not built yet.** The network cut (the emergency stop's
  `network.Cut`: one rule in, from Iglu to the agent port) and the egress refusal
  (`EgressIgloo` skips cut igloos) come first, then the secrets are emptied on tmpfs,
  the `forensic-<ts>` save point is taken live and, when asked, a second one after a
  stop. Legal hold and status `quarantined` are set together in one CAS. The credential
  broker, sites, tunnels, SSH, shares, data credentials and jobs do not exist yet: their
  rows will check the igloo's status when they land (each owner row's follow-up). A step
  that fails is kept in `problems` and the quarantine holds anyway: stopping half way
  would leave the igloo open. *Amended by D-193: quarantining again runs the failed
  cut, revocation and wipe.*
- **Release** restores to saved, never running: a running igloo is stopped first. It
  keeps the forensic save points (legal hold stays until removed). The new agent token
  is issued by the next start, as every start does (D-327), before anything else talks
  to the agent; a saved igloo has no running agent to give it to sooner.
- **Removing a legal hold always waits for a second admin.** The governed operation has
  `always`: it is four-eyes even where change approval is off or in bootstrap, and it can
  never be an emergency change (403), so destroy can't skip the second person.
- **Quota.** A quarantined igloo counts toward its owner's `max_igloos` unless security
  excludes it (`quarantine_json.quota_excluded`); it never counts as running.
- **Owner view.** The card and the igloo page show "This igloo is under review by IT";
  open, start, edit, save points and delete are hidden, and the server refuses them
  because no action runs from `quarantined` except destroy.
- **Where admins act.** Quarantine one igloo from its row in the live console's drawer;
  the Operations page lists the quarantined igloos with release, hold, quota and destroy
  controls, and quarantines all of one person's igloos.

## D-327: agent token rotation and revocation (§12.3, D-122)

- **Rotated on every start.** §12.3 rotates the tokens "on every resume". Every start
  (start, resume, restart, restore) asks `/status`, then sends `POST /rotate` with a new
  agent token and control token over the channel the old control token authenticates,
  and dials again with the new one before the config and secrets go. Both tokens are
  new: rotating only the agent token would leave the control token, the one that opens
  the agent, valid for the igloo's whole life.
- **Neither side is stranded.** Iglu writes the new hash and sealed control token in a
  transaction (a CAS on the old sealed value, so `rotate-keys` cannot race it) and
  commits only after the agent answers 204. The agent writes the token, then the
  control hash, then swaps its in-memory hash under a lock: a crash before the swap
  leaves the old pair on both sides. If the commit itself fails after the agent took
  the new pair, Iglu cannot reach it again and says so: rebuild the igloo.
  *Amended by D-192: when the answer to `/rotate` is lost, Iglu asks with the new control
  token before it gives up the new pair.*
- **Revoked on quarantine** by replacing the agent token's hash with the hash of a token
  nobody holds. The control token stays, because a quarantined igloo keeps agent access
  (§15.2 step 1) for the secrets wipe and the forensic work; the next start after a
  release issues a fresh pair. Iglu's internal listener finds the calling igloo by
  this hash (`IglooOfAgent`), so a revoked agent's calls to Iglu are refused.
- **The mock agent** accepts any rotation (spec §30).

## D-328: the forensic bundle (§15.2)

- **`IGLU_FORENSIC_EXPORT_PATH`**, the spec's `FORENSIC_EXPORT_PATH` with the prefix every
  Iglu variable carries. Unset outside mock mode, exports are refused with 409
  `exports_off`; mock mode writes to a folder in the temporary directory so `make demo`
  can export. The folder is made 0700 and each tar 0600, written under a temporary name
  and renamed. The encrypted-volume check of §31 (`ENCRYPTED_PATHS` from the host check)
  is not built yet; it lands with the host check and covers this path and the download
  staging store together. Until then the README tells operators to use an encrypted
  volume.
- **Only for quarantined igloos.** The bundle is the investigation step of a quarantine;
  anything else is a 409 `not_quarantined`. It needs `forensics.export` (security) for
  the igloo's owner, not `igloos.control`: helpdesk may quarantine but not take evidence.
- **One key.** The manifest is signed with the Ed25519 key that signs configuration
  bundles (`configio`, in Key Vault when `configio.signing_key_ref` is set), and carries
  its id and public key. A second key would add a rotation story for no gain.
- **What goes in** (as JSON files): the igloo and its settings and quarantine record, its
  save points (the forensic snapshot references), every `igloo_events` row (the settings
  history), every audit event about it (egress denials among them), its `egress_usage`
  rows, and the egress proxy's recent decisions about it from the in-memory ring
  (`shortcut:` only what the ring still holds). Command events, alerts and job logs do
  not exist yet and are named in `not_included` with the reason; each joins the bundle
  with its feature (jobs: D-627). Command events will need the exporter to hold `command_auditor`.
- **Synchronous.** The bundle is a few database reads and one Proxmox call, so the
  answer waits for the file and returns its path, size and SHA-256, which also go in
  the audit event.

## D-329: security's read-only file viewer (§15.2)

- **Through the agent, confined by `os.Root`.** The agent's `GET /files` and `GET /file`
  open the dev user's home (the work folder's parent, so dotfiles such as shell history
  are in reach) as an `os.Root`, which refuses `..`, absolute paths and symbolic links
  that leave it. Links are listed as links and never followed; only regular files are
  read.
- **Shown, never handed over.** A file read returns its first 128 KiB as text when it is
  UTF-8 without NUL bytes, otherwise only `binary: true`. There is no download: the
  evidence leaves only as the forensic bundle, on the host. 128 KiB keeps the JSON (at
  most six bytes per byte) inside the agent client's 1 MiB answer limit.
- **Who and when.** `forensics.export` (security), quarantined igloos only. Each file
  opened is audited (`igloo.file_view`, with the path); folder listings are not, as for
  the share viewer's "per file opened".
- `shortcut:` a quarantine that stopped the igloo has no viewer (409 `unreachable`); its
  files are in the forensic save points. A host-side reader of the stopped disk
  (iglu-hostd) would lift that.
## D-432: Which workspace apps an igloo runs (§12.15)

- **Templates record their apps** in `templates.apps`, taken from the build manifest's
  `apps` list. Versions registered before that, and manifests without the list, get
  `{vscode}`, because code-server is the only app every template has shipped so far.
- **The igloo's apps** are its `workspace.apps` setting, already limited to the policy by
  the usual entitlement check. They are then cut to what the template ships and, with
  `features.terminal` off, the terminal is dropped. `workspace.default_app` is moved to
  the front when it is one of them. The spec says "the first is the default", and a
  checkbox list has no order, so the existing Default app setting supplies it.
- **No app chosen means code-server.** `workspace.apps` defaults to an empty list, and
  every igloo made before this change runs code-server. Running nothing would leave those
  igloos unreachable. An admin who wants no code-server allows other apps and people pick
  those.
- **Creating an igloo with an app the template lacks is refused** (`app_not_shipped`),
  not silently trimmed, so the person learns why. The dialog only offers shipped apps.

## D-433: How the agent runs workspace apps (§12.15)

- **The agent writes the units.** JupyterLab, RStudio and ttyd units are written by the
  agent, not the template, so the flags that carry policy (downloads, uploads) and the
  port live in one place that tests cover. code-server keeps its template unit.
- **Health** comes from `systemctl is-active`. It is returned by `POST /apps/apply`, and
  by `GET /status` for the last request, which the agent keeps in `/etc/iglu/apps.json`.
  The reconciler now reads the status once per pass, because locked-package drift is
  reported only once per read.
- **Verified** (2026-12-20):
  - JupyterLab: `IdentityProvider.token` replaces the deprecated `ServerApp.token` in
    jupyter_server 2.x (jupyter-server.readthedocs.io full-config).
  - ttyd 1.7.7: `-W` is needed since 1.7.4 made terminals read-only, and the default bind
    moved to 127.0.0.1, so the unit names `eth0`. The ttyd man page.
  - RStudio: `www-port`, `www-address`, `auth-none` and `server-user` in `rserver.conf`,
    and `allow-file-downloads`/`allow-file-uploads` in `rsession.conf`. These come from
    Posit's 2026.12 admin reference, which covers Workbench. The options carry no
    Workbench-only mark.
- **RStudio runs in single-user mode as `dev`.** With `auth-none`, rserver signs people
  in as the `$USER` of its own process (RStudio source, `ServerPAMAuth.cpp`). The
  packaged root unit would make sessions run as root. Posit documents single-user mode
  (systemd `User=`, `auth-none=1`). Not yet tested in a real igloo.


## D-434: Each workspace app has its own address (§12.15, §20)

- **One host per app**: `<short>--<label>` under the workspace domain, where the label is
  `jupyter`, `rstudio` or `terminal`. code-server keeps the plain `<short>` host, so links
  people already have keep working. `--` cannot occur in a short id, so the split is
  unambiguous. A separate origin per app keeps each app's cookies, storage and service
  workers apart, which a path prefix would not.
- **Tickets and sessions carry the app.** A ticket minted for one app is refused on
  another app's host, and so is a session cookie; each cookie name includes the host
  label. An unknown label, or an app the igloo does not run, answers 404.
- **Session audit**: `igloo.app.session_start` when the ticket is exchanged,
  `igloo.app.session_end` when the expiry sweep removes the session. Sessions removed by
  sign-out are not logged one by one; the sign-out event covers them.
- The download and session-tail refusals that read code-server URLs stay code-server
  only. Per-app download controls come in 21d.

## D-435: JupyterLab download and upload controls (§12.15)

- **Downloads**: Iglu's proxy refuses `/files/`, `/nbconvert/` and any request with a
  `download` query on the JupyterLab host, unless downloads are fully on. In the igloo,
  `ContentsManager.files_handler_class` is set to null, which drops the `/files/` route
  (jupyter_server `get_extra_handlers` adds it only when set), and the plugins
  `@jupyterlab/docmanager-extension:download` and
  `@jupyterlab/filebrowser-extension:download` are disabled in
  `/etc/jupyter/labconfig/page_config.json`, which jupyterlab_server reads from the
  system config path. `/api/contents` reads stay, because the editor needs them.
- **Uploads**: `ContentsManager.pre_save_hook` names a hook that raises tornado's
  `HTTPError(403)` for a model of type `file` in `base64`. jupyter_server re-raises a
  hook's `HTTPError` and refuses the save. JupyterLab's uploader sends every file, notebooks
  included, that way (filebrowser `model.ts`), and editors save text or JSON.
  `AsyncLargeFileManager` runs hooks on the first chunk only, so with uploads off the
  server uses `AsyncFileContentsManager`, which runs them on every save.
- Verified 2026-12-20 against jupyter_server and jupyterlab `main` sources. Not yet run
  in a real igloo.

## D-436: Workspace apps in the template images (§12.15)

- **What a template ships is what the build installed.** `provision.sh` writes `apps` to
  the manifest from the programs present, so a flavour cannot claim an app it lacks.
- **ttyd 1.7.7** is the release's static `ttyd.x86_64`, checked against the release's
  `SHA256SUMS`, because Debian 12 has no package.
- **RStudio Server 2026.12.0+298** is Posit's jammy (Ubuntu 22.04) amd64 package, which
  Posit offers for Debian 12 too. The SHA-256 is from Posit's `downloads.json`. The
  package's `rstudio-server.service` runs as root on port 8787, so it is masked. The
  agent's unit runs `rserver` as `dev` (D-433).
- **R for RStudio**: `rsession-which-r` (an rserver option in RStudio's
  `ServerOptions.gen.hpp`) points at the runtime wrapper, so RStudio uses the igloo's R
  version and repository pins (D-430). This is not yet tested with a real rsession.
- **jupyter-collaboration** is installed next to JupyterLab for real-time collaboration
  (§12.19). It enables `jupyter_server_ydoc` when installed, so the agent's config needs
  nothing more.

## D-437: The agent's editor socket (§12.20)

- **Iglu sends, the agent serves.** The agent knows nothing of idle stops,
  template updates or data sources, so Iglu sends an `EditorInfo` document
  (`POST /editor`) and the socket serves it as it is. Iglu sends it on its
  reconcile pass when `GET /status` reports a different `editor_hash`, which
  also covers an agent that restarted with nothing.
- **One read route and Keep working.** `GET /v1/igloo` returns everything; the
  panels filter it. `POST /v1/keep-working` only records a time, which
  `GET /status` reports as `kept_working_at`. The reconciler then moves
  `last_active_at` (never past Iglu's clock), so the idle stop moves too. It
  takes effect at the next pass, well inside the 10-minute warning.
- **Deep links** use the existing igloo page, `/igloos/<id>`, with `action`
  and `source=editor` query parameters.
- **Socket rights**: created by root, then chowned to group `dev` and set to
  0660. A stale socket from an earlier run is removed first. If there is no
  `dev` group the agent logs it and serves Iglu without the socket.
- Lists for data sources, ports, sites, jobs and tutorials are part of the
  contract now and stay empty until rows 6, 24 and 29 fill them, so the
  extensions do not change when they arrive.

## D-438: Editor deep links and their audit tag (§12.20)

- **Deep links go through the Dashboard.** `/igloos/<id>?action=…` sends the
  browser to `/?igloo=<id>&action=…&source=editor`, and the igloo's card opens
  the same dialog its button opens: Finish, Edit settings or Save points. The
  dialog's own checks and confirmations stay. An action the igloo cannot take
  now is explained on the card. The address is cleared at once, so a reload
  does not open the dialog again.
- **The tag is a header.** While the deep-linked dialog is open, the API
  client sends `Iglu-Source: editor` on changes (never on reads). The API
  accepts only that value and puts it in the request context, and the audit
  log adds `source: editor` to every event the request records. A user could
  send the header by hand, but it only labels their own actions.
- **Report a problem** (§13.5) has no link until that feature exists.

## D-439: The VS Code extension's build and shape (§12.20)

- **Plain TypeScript, no bundler.** `tsc` compiles to `out/`, and `vsce package
  --no-dependencies` makes the `.vsix`. The extension has no runtime dependencies,
  only Node's `http` over the socket (`socketPath`), so nothing is bundled.
- **The logic is testable without VS Code.** `src/view.ts` and `src/socket.ts` import no
  `vscode`, and `node --test` covers them, including a real Unix-socket server. The
  `vscode` glue in `src/extension.ts` is thin. `make test` runs the tests, and
  `make audit` audits the extension's npm tree. `minimatch` is overridden to 11.0.19
  because `@vscode/vsce` 4.1.1 pins a version with advisories GHSA-g3hv-75wg-m249
  and GHSA-c859-jr93-m5j4. The override is a dev dependency of packaging only.
- **Engine** `^1.100.0` with `@types/vscode` 1.100.0. code-server 4.151.0 in the
  templates is far newer.
- **Polling**: the extension asks the socket every 30 seconds. That is cheap (a local
  socket), and the idle warning has ten minutes of room.
- **Formatter defaults** use `configurationDefaults` per language. Users and
  workspaces can still override them. The ruff and prettier extensions themselves
  come with the code-quality row (§12.21).
- Not yet run inside a real code-server: that comes with the template build (22f).

## D-440: The JupyterLab extension's build and shape (§12.20)

- **One Python package, prebuilt.** `hatchling` with `hatch-jupyter-builder` runs
  `npm run build:prod` (`tsc`, then `jupyter-builder build .`) and ships the result
  as shared data, so templates install one wheel and need no Node.js in the igloo.
  JupyterLab 4.7's own `jupyter labextension build` (with `@jupyterlab/builder`)
  fails to resolve `@jupyterlab/core-meta`; the separate `@jupyter/builder` 1.4.0
  and the `jupyter-builder` Python command are the supported route and work.
- **Server extension as the bridge.** The browser cannot open a Unix socket, so two
  `APIHandler` routes under `<base_url>/iglu/` forward to the agent socket with
  JupyterLab's own authentication (`tornado.web.authenticated`). Socket calls run in
  `asyncio.to_thread` so they never block the server. Only the two read and
  Keep working actions pass through; everything with side effects stays a deep link
  into Iglu (D-438).
- **`%iglu` via `load_ipython_extension`** in the same package, talking to the socket
  directly from the kernel. Templates load it from the IPython profile (22f).
- **The sidebar sets text only** (no `innerHTML`), so names from the igloo cannot
  inject markup. It uses JupyterLab's theme variables only.
- **Tests**: `python3 -m unittest` against a fake agent socket (`IGLU_AGENT_SOCKET`
  points the client at it); no Jupyter packages needed, so `make test` runs it.
  Checked by hand in a real JupyterLab 4.7.0 with Playwright: sidebar, idle warning,
  Keep working and Insert snippet, no page errors.
- **Audit**: `make audit` audits the npm tree. `glob` is overridden to 15.0.9 and
  `katex` to 0.19.1 (GHSA-qxr8-q827-836c, GHSA-c6wh-w8c3-cv3g, GHSA-g3hv-75wg-m249,
  GHSA-238p-pmpm-9mq7). Both are build-time only: JupyterLab packages are shared
  singletons the extension never bundles. The wheel rebuilt and ran with them.

## D-441: The RStudio addin (§12.20)

- **A plain R package**, `igluaddin`, with `inst/rstudio/addins.dcf` binding
  "Insert data snippet" and "Finish". It imports only `jsonlite` and `rstudioapi`,
  both on CRAN, so the template installs them through the CRAN profile (§9).
- **The socket through the `curl` command.** Base R cannot open a Unix socket, and
  the R `curl` package would be one more compiled dependency; the template already
  ships the `curl` command (`provision.sh`). The socket path is passed through
  `shQuote`, and `IGLU_AGENT_SOCKET` overrides it for tests, as in JupyterLab.
- **Finish is a deep link** opened with `utils::browseURL`, which RStudio Server
  sends to the user's browser; nothing with side effects runs in the igloo (D-438).
- **Several sources** are offered with `utils::select.list`, which RStudio shows as
  a dialog; cancelling inserts nothing.
- **Checks**: `check/run.R` runs the addins against the JupyterLab tests' fake agent
  socket, with the RStudio calls injected. `R CMD check` on R 4.5.2 gives Status OK.
  `make test` runs `check/run.R` only where `Rscript` exists, because CI has no R
  (a `shortcut:` in the Makefile). Not yet run inside a real RStudio Server: that
  comes with the template build (22f).
- **Maintainer** in `DESCRIPTION` is a placeholder address, since R requires one and
  the project has no contact address; a firm publishing the package to its own
  CRAN-like repository sets its own.

## D-442: How templates get the editor integrations (§12.20)

- **Built once, pushed into the build.** `make clients` builds the `.vsix`, the wheel
  and the addin tarball into `bin/clients`, and `build-template.sh` refuses to build
  without them and pushes them like the agent binary. Templates then install pinned,
  local files and fetch nothing of Iglu's from the internet. The firm's Open VSX
  mirror and CRAN-like repository are not needed for Iglu's own clients.
- **`%iglu` everywhere** through `<venv>/etc/ipython/ipython_config.py`, which IPython
  reads from `sys.prefix` for every kernel of that Python. Checked with a fresh
  `IPYTHONDIR`: `%iglu` printed the fake agent's igloo.
- **The addin goes into each R version, by the agent.** R arrives from the runtime
  store after the template is built (row 20), so the template keeps the tarball in
  `/opt/iglu/clients/` and the agent installs it after applying runtimes, next to the
  Jupyter kernels, through the same proxy and CRAN profile. A failure is logged
  (`agent.addin_missing`), not reported: R works without it.
- **Pushing new versions to running igloos** needs the staged agent rollout (§15.4),
  which is P2. Until then new versions come with template rebuilds. (Built since: D-907.)

## D-330: hosted sites, web names and what caps them (§24.3–24.5)

- **The igloo picks its hosting settings.** `hosting.max_exposure`, `hosting.audience`,
  `hosting.keep_awake` and `hosting.wake_on_request` gain igloo scope, so the new-igloo
  dialog and Edit settings choose them within the owner's entitlements, as §24.3 says.
  An igloo made before them has none and its sites stay `private`, the narrowest choice.
- **A site's limits are read, never stored.** Every check takes the narrower of the
  igloo's setting and the owner's entitlement now, so a policy change reaches every site at
  its next request without a migration. The site keeps the exposure its owner chose; the
  API shows `effective_exposure` and the reason it is capped. `max_site_exposure` from the
  rules of attached data sources caps it too, and a source is blocked while a site is
  wider (D-181).
- **Names.** 3–40 lowercase letters, digits and hyphens, unique among sites that have not
  ended (a partial unique index). One `site_names` table holds what blocks a name:
  admin reservations (for everyone or one group, `owner_group`), an old name redirecting
  for 30 days after a rename, and a cooldown of `hosting.name_cooldown_days` after a site
  ends. The built-in list cannot be removed because it is code, not data; admins add words
  with `hosting.reserved_names`. Renaming a site back to the name it had takes its own
  redirect back.
- **Naming rules (§10.1) wait for row 18.** `hosting.naming_rule` is stored but not yet
  applied: the rule engine does not exist yet. Free choice within the checks above is
  what the built-in `site-default` rule would allow. *Amended by D-191: the rules are
  applied.*
- **`.local` is refused** by the registry with RFC 6762's reason. The check is keyed on the
  setting, because RE2 has no negative look-ahead for the pattern.
- **Always the relay.** A live port is always reached through the agent's loopback relay
  on 40000–40999, whether the app listens on 127.0.0.1 or 0.0.0.0. Both work the same way,
  the firewall opens only Iglu's own ports, and the user's port stays closed.
- **`paused`** joins the states in §24.6: the owner's own pause in the actions list needs a
  state viewers can be shown. Admins' suspensions say so in `state_reason`; a site held
  because its igloo is quarantined or its owner lost hosting cannot be unsuspended (409
  `held`).
- **Admin actions are ungoverned.** Narrowing, suspending and revoking only remove access,
  so waiting for a second admin would leave a site open longer. Reserving and releasing
  names give no access.
- **Audience.** `same_group` means a non-built-in group the owner counts as a member of
  (Everyone says nothing about a person); named people must share one. A site names at
  most 100 people and groups. "Include project collaborators" waits for projects (row 18).

## D-331: the edge router shares Iglu's listener, and how viewers get in (§24.1, §24.4, §24.6, §24.8)

- **One listener, routed by Host.** §2 lists 8443 for the workspace origin and the edge.
  Workspaces already come in on the main listener behind the firm's TLS reverse proxy
  (D-142), so sites do the same: a host under `hosting.web_zone` goes to the edge,
  through the same request ID, access log, recovery and rate-limit middleware. One
  TLS proxy and one wildcard certificate set-up serves all three. The access log
  records paths, never query strings.
- **Short names on their own listener.** `IGLU_SHORT_NAME_ADDR` (unset by default) is
  the §2 port-80 listener. It answers a bare name with a 308 to the full HTTPS name
  and 404 for anything else. Bare names are not accepted on the main listener, where
  `localhost` would look like one.
- **Sign-in.** The edge redirects a request without a valid cookie to
  `/sites/open?name=&next=` on Iglu (a GET; other methods and upgrades get 404). With
  no session, Iglu keeps the open address in a `__Host-iglu-return` cookie through
  sign-in, and `finishLogin` goes back to it (only to `/sites/open?…`). The ticket is
  bound to the user, their session, the site and the browser's user agent, lasts 30 s
  and is burned once; the `__Host-iglu-site` cookie lasts 8 h. Both are stored as
  SHA-256 hashes, as for workspaces.
- **Re-checks.** A cookie is re-checked every 5 minutes and whenever the in-process
  site generation changes (every create, change, pause, end or admin action bumps it);
  other Iglu instances are caught by rebuilding the route table every 15 s. WebSockets
  are re-checked each minute and on every change, and closed when no longer allowed.
  *Amended by D-191: the rebuilt route table did not make a cached cookie stale; a newer
  site in it now does, and answers still streaming are re-checked like sockets.*
- **Inspect as admin** (`hosting.inspect`) mints the same ticket marked with its reason.
  An inspect session skips the audience check, not the session check. The owner is told
  unless `security_investigation` is set. Information-barrier crossings for inspection
  wait for row 9.
- **Pass identity** sends `X-Iglu-Viewer: upn=…; name=…`, URL-encoded, after deleting
  any copy the browser sent.
- **Mock mode** seeds `hosting.web_zone = apps.localhost` (only when nothing is stored):
  browsers resolve `*.localhost` to the computer (RFC 6761), and the address keeps the
  base URL's plain HTTP and port, such as `http://myriskapp.apps.localhost:8787/`. A
  mock app answers for every live site.

## D-332: the agent serves sites in-process, and the reconciler keeps them (§24.1, §24.2)

- **Relays and static folders run inside the agent**, one listener per site on its
  relay (40000–40999) or static (41000–41999) port, rather than as separate
  `iglu-relay-<site>` and `iglu-static` units. The agent is already the one Go process
  Iglu trusts in the igloo; a listener per site keeps one binary, starts and stops with
  `POST /sites/apply`, and closes every open connection the moment a site stops being
  served. Each listener accepts only Iglu's address, as the firewall rule does.
- **Static folders** are served through `os.Root`, so no symlink leaves the folder;
  any path segment starting with a dot is a 404; a folder serves its `index.html` and
  never a listing; a missing path with no extension serves the root `index.html`, which
  is what single-page apps need. The spec's index-file and SPA options are these fixed
  behaviours; a per-site choice can come if anyone needs another index name.
- **Managed processes** are systemd units `iglu-site-<id>.service` as `dev`, argv
  quoted word by word (no shell), restarting on failure with a backoff from 2 s to
  2 minutes and no start limit. A unit whose site is no longer served is disabled and
  deleted.
- **The request is desired state.** The reconciler sends every site of the igloo that
  is not paused, suspended or ended (snapshots never go to the agent) on each pass and
  at every start; the agent keeps the last request in `/etc/iglu/sites.json` and serves
  it again after a restart. The firewall is the baseline plus one IN rule from
  `network.iglu_internal_ip` per served site's port (`iglu:<igloo>:site-<port>`), so a
  paused or ended site's port closes on the next pass.
- **`GET /ports`** lists listening sockets with process names; the API hides ports a
  site may never use and says when an app listens on 127.0.0.1 only.
- **Health** (`starting`, `live`, `down`) is set by the edge's health check (row 24f),
  not by the agent's report, so one writer owns a site's state.

## D-333: published snapshots live in Postgres, sealed per file (§24.2)

- **Where.** Each file of a published snapshot is sealed with Iglu's keyring (the same
  AES-GCM keys as every stored secret, bound to the site and the file's SHA-256) and
  stored once per site by content in `site_blobs`. Versions keep a manifest of path,
  size and hash, so a new version stores only the files that changed, the diff summary
  is a manifest comparison, and rollback only moves `live_version`. The database is
  already encrypted at rest by the host and backed up; a separate file store would be a
  second thing to back up and secure for at most 100 MB a site.
- **How many.** A site keeps its 10 newest versions and the live one; the rest, and
  files no kept version names, are deleted when a version goes live. Ending a site
  deletes its files at once (the version list stays for the record).
- **What is copied.** The agent sends regular files only: no dotfiles or dot folders,
  no symlinks, and it refuses with 413 before sending anything when the folder is over
  `hosting.snapshot_max_mb` or 5,000 files. Iglu checks every name and the totals again
  as it reads.
- **The download level.** `on` publishes. `approval` refuses with `download_approval`
  until the download approval workflow (§16, STATUS row 15) lands, rather than letting
  data out unapproved. `off` refuses. The "DLP warn-only" pass joins with the DLP engine.
- **Serving** is the live folder's rules: `index.html` for a folder and for an unknown
  path without an extension, never a listing, a strict CSP, `ETag` from the hash.

## D-334: site lifecycle and health (§24.3, §24.5, §24.6)

- **Two passes.** `site-lifecycle` runs every minute and holds each site's row lock
  while it applies the rules: a site whose igloo is being deleted or has another owner
  is revoked (name on cooldown); an expired site ends (`site.expire`, cooldown); a
  quarantined igloo, an owner no longer entitled to hosting, to the site's type, to a
  managed process or to its port suspends the site, and the site comes back by itself
  once that ends. A suspension an admin made (`state_reason` starts "Suspended by an
  admin:") is only lifted by an admin. A site wider than its owner's policies now allow
  is narrowed (exposure, audience, longest share, keep awake, wake on request); an
  audience the policies no longer allow makes the site private rather than guessing who
  may stay. Owners are told of every change, and warned once a day before the end.
- **Deletion** runs the same revoke from the delete action itself, before the igloo row
  (and with it the site rows) is removed, so the names go on cooldown even when deletion
  finishes inside one pass.
- **Health.** `site-health` asks each live-port and live-folder site in a running igloo
  `GET <health_path>` through its relay or static port, at most once per
  `hosting.health_check_interval`, eight at a time, five seconds each. 2xx and 3xx (not
  followed) are healthy; three failures in a row mark it `down` and tell the owner once.
  A site whose igloo is not running is `asleep`. The verdict is written only while the
  site is still starting, live, down or asleep, so a pause or a suspension that lands
  during a check wins. Mock mode counts every site healthy, since the mock upstream
  answers for them.
- **Keep awake.** A site with keep awake, shared beyond its owner and not paused or
  suspended, skips its igloo's idle stop (and the editor shows no idle stop time).
  `always_on` behaves like `while_shared` until budgets exist to pay for an igloo that
  never sleeps (follow-up); the budget hard stop that sleeps always-on sites joins then.
- **Access summary.** `site-access-summary` runs daily and writes one
  `site.access_summary` event per site and viewer with the requests since the last one,
  taken atomically. Hourly counts are kept 7 days (the sparklines need 24 hours, the
  Admin → Hosting viewer count 7 days).

## D-335: the hosting screens, port preview and process logs (§24.1, §24.3, §24.6)

- **Where it lives.** An igloo page gains a Hosting tab (`?tab=hosting`): detected
  servers with Preview and "Name it…", the site list, and "Host a folder". Each site has
  its own page (`/sites/:id`) with the address, a QR code, the audience in one sentence,
  Change, Publish, Pause or Resume, Revoke, 24-hour sparklines, viewers, versions with
  rollback, recent requests and the managed process's logs. Admins get Admin → Hosting
  (`hosting.read_all`) with the filters from §24.6 and the reserved names.
- **Preview** reuses the workspace open flow: `GET /api/igloos/{id}/open?port=N` opens
  the editor's workspace session and lands on its `/proxy/N/` path. The workspace host
  only follows `next` when it is exactly that path for a port 1–65535, so it cannot be
  turned into an open redirect. Preview is the owner's alone, as the workspace is.
- **Audience picker.** `GET /api/igloos/{id}/sites/audience` lists the groups and active
  people the owner's audience rule allows, so the dialog never offers a choice the server
  would refuse. Owner only.
- **Process logs.** `GET /api/sites/{site}/logs` streams the site's managed process unit
  (`iglu-site-<id>`) as NDJSON through the same agent path as the workspace logs; a site
  with no managed process, or an igloo that is not running, answers 409.
- **QR code.** `qrcode-generator` 2.0.4 (MIT, no dependencies, pinned exactly) draws the
  matrix; the page renders it as one SVG path, so no image or canvas is needed.
- **The end date** in the dialog is the end of the chosen local day, and the latest day
  offered is `max_days - 1` days from today, so the server's `now + max_days` cap always
  holds.
- **Firm viewers** need nothing new: any Microsoft sign-in already creates a user with
  no entitlements, and the `firm` check admits only active member accounts (an Entra
  guest, whose UPN carries `#EXT#`, is refused).
- **Mock mode** gives the Hosting-Firm and Analyst-Notebook entitlements hosting
  settings. It seeds no sites, because the mock seeds no igloos (as for 20g1); the e2e
  creates a site through the UI instead.
## D-443: Code-quality profiles name checks, not hook YAML (§12.21)

- **A profile names checks from Iglu's catalogue** (`internal/codequality`), and Iglu
  writes the `.pre-commit-config.yaml`. The spec's `code_quality_profiles` row has a
  `hooks_yaml` column; free YAML would let a profile name a remote hook repository or
  another language, which the spec rules out ("every hook is `repo: local` with
  `language: system`"). Generating the YAML enforces that by construction. The table
  keeps `hooks` (check ids) and `max_file_kb` instead, and the API shows the generated
  YAML as `pre_commit_config`.
- **The catalogue** is the spec's list: ruff check and ruff format, prettier,
  nbstripout, gitleaks, the end-of-file and trailing-whitespace fixers, YAML, JSON and
  TOML syntax, merge-conflict markers and the large-file guard. The fixers and syntax
  checks are the `pre-commit-hooks` package's console scripts (checked:
  `end-of-file-fixer`, `trailing-whitespace-fixer`, `check-yaml`, `check-json`,
  `check-toml`, `check-merge-conflict`, `check-added-large-files --maxkb`). Checks run
  read-only where the tool allows it (`ruff format --check`, `prettier --check`), so
  warn mode reports without rewriting code. The fixers and nbstripout change files
  by nature.
- **Verified** with pre-commit 4.7.0, ruff 0.17.8, nbstripout 0.9.2 and gitleaks
  8.30.1 (`gitleaks git --pre-commit --staged --redact --no-banner`): the generated
  config ran from a path outside the repository (`pre-commit run --config`), and each
  check failed on a bad file and passed on a clean one.
- **The firm default** (`firm`) is seeded by the migration and is what an empty
  `code_quality.profile` means. Profiles have no delete: the spec's API lists
  GET, POST and PATCH only.
- **Governed** (`code_quality_profile`, §13.1) with `settings.manage`; lists and reads
  need `policies.read`, like registry profiles. `ruff.toml` is checked for size and text
  only, since the module has no TOML parser and ruff reports a broken file in the
  igloo (a `shortcut:` in `check`).
- **The admin page** sits in the Admin nav as **Code quality**, next to Runtimes. The
  spec files it under Settings → Languages, tools & code quality, which Iglu's admin
  area doesn't have as its own page yet; the nav entry is where admins look for the
  other catalogues. Profiles get a History tab (`code_quality_profile` is versioned,
  §13.2).

## D-444: The commit hook dispatcher and how checks reach igloos (§12.21, §12.12)

- The reconciler reads `code_quality.profile` and `code_quality.mode` from the owner's
  entitlements (they are policy fields, not igloo settings) and sends the agent
  `POST /hooks/apply` when the hash of mode, generated config, ruff.toml, prettier config
  and fix hints differs from the agent's `hooks_hash`. Same push pattern as the editor info.
- The agent writes the files root-owned 0644 under `/etc/iglu/code-quality`; the request is
  capped at 256 KB and unknown fields are refused.
- One root-owned dispatcher (`deploy/template/iglu-hooks/pre-commit`) is installed as the
  system `core.hooksPath`. It runs the firm profile, then the repository's own
  `.pre-commit-config.yaml`, so repository hooks keep working. Row 17 (secret scanning)
  adds its own mode to the same dispatcher.
- Enforce-mode blocks append a UTC timestamp to `/var/spool/iglu-hooks/blocks`
  (dev-writable). The agent reads that file for the weekly per-group count, so the server
  only ever sees counts, never file names or contents.
- A missing named profile falls back to the firm default rather than to no checks.
- The dispatcher reads `IGLU_CODE_QUALITY` and `IGLU_HOOKS_SPOOL` only so its test can run
  outside an igloo; in an igloo they are unset and the fixed paths apply.

## D-445: How the template installs the code-quality tools (§12.21)

- uv now installs in every flavour, because the base flavour needs it for the tools too.
  Each PyPI tool goes into its own `uv tool` environment under `/opt/iglu/tools`, with its
  commands in `/usr/local/bin`, so the firm's `language: system` hooks find them and they
  stay apart from the notebook venv and the user's projects. Verified: the pinned
  pre-commit-hooks 6.0.0 install gives every entry the catalogue names.
- prettier has no dependencies, so its npm tarball is fetched and checked by SHA-256 (it
  matches the registry's sha512 integrity) and run with Debian's `nodejs`, instead of
  adding npm. Verified locally: prettier 3.10.3 `--check --config` flags a badly formatted
  file.
- Editors: verified in each extension's `package.json` that `ruff.configuration` takes a
  path to a `ruff.toml` and `prettier.configPath` takes a path; the Iglu extension sets
  both as configuration defaults. Open VSX versions checked: charliermarsh.ruff 2026.102.0,
  esbenp.prettier-vscode 12.4.0.
- JupyterLab: `jupyterlab-code-formatter` 3.1.0 has `ruff` (fix) and `ruffformat`
  formatters whose `args` are appended after `-`; verified that ruff 0.17.8 honours
  `--config` placed after `-`. Set through the venv's `share/jupyter/lab/settings/overrides.json`.
- The tool versions are pinned per template build. Upgrades through the tool catalogue
  (§12.22) use the runtime store's tool entries (`runtimes.Tools`), installed by the agent.
- Not run on a real Proxmox build from this container (no Proxmox here); shellcheck is clean.

## D-446: CI templates run the commit hook's checks on the pull request's changes (§12.21)

- The firm's files live in the repository under `.iglu/code-quality/`; CI has no Iglu
  credentials, and the starters (row 18) will write them. The generated config names
  `/etc/iglu/code-quality/...`, so CI copies the files there (hosted Ubuntu agents on both
  GitHub and Azure DevOps have passwordless sudo) rather than Iglu keeping a second,
  path-relative copy of every hook entry.
- CI runs `git reset --soft <merge-base>` and then plain `pre-commit run`: the whole pull
  request is staged as one commit, so `gitleaks --staged` and `check-added-large-files`
  (which only looks at added, staged files) judge exactly what an igloo's commit hook would.
  `--from-ref/--to-ref` would have skipped both. Verified locally with the generated firm
  config: a pull request adding an unused import fails ruff check and ruff format; a clean
  one passes.
- Tools are installed at the template's pinned versions with the runners' own Python and
  Node, so only `actions/checkout` (pinned by commit, as in Iglu's own CI) is used.

## D-447: Code-quality profiles in configuration export and import (§12.21, §13.4)

- Folder `code-quality-profiles/`, one file per profile with its checks, large-file limit,
  `ruff.toml` and prettier config, named by id. They import before policies (with the
  other catalogues), through the governed create and change routes, so an import of a
  profile is approved like any other change. The change route is PATCH, so catalogue routes
  now carry their change method.
- Mirror mode never deletes them (`kept`): profiles have no delete (D-443), and a policy
  may still name one.
- "Export as YAML" on the profile page: `GET /api/admin/code-quality-profiles/{slug}/export`.

## D-448: Blocked-commit counts and the weekly report (§12.21)

- The agent reports `hook_blocks` in its status: per UTC day, the last 8 days, counted from
  the last 64 KB of the spool (the dev user can write that file, so it is bounded and
  non-timestamp lines are skipped). The server keeps them in `code_quality_blocks` per igloo
  and day, dropping days outside the window by its own clock, clamping a day to 10,000 and
  never lowering a stored count (a restored disk has a shorter file).
- Rows carry the owner, not a foreign key to the igloo, so a deleted igloo's blocks stay in
  the report. The report groups by the owner's groups at the time it is read (like the
  runtime report) and is limited to the owners the caller's `igloos.read_all` reaches.
- Profile ids `new` and `report` are refused: they are the admin pages' own addresses.
## D-234: Pooled team quotas (§5.8)

- **One row per group** in `group_quotas`, with a `version` like policies, so a
  stale change is refused (409 `stale`) instead of overwriting someone else's. No
  row means no pooled limits; `GET` answers version 0.
- **Owners set their own group's quotas.** The spec puts quotas on the group's page;
  an owner of that group may read and change them, as admins with `groups.manage`
  may. Every change goes through change approval (`group_quota` kind) and keeps a
  version for history and rollback.
- **Usage is shown, not versioned.** `GET` adds the group's use now, counted over the
  group and every group below it. The version and the change view drop `usage`, so
  a rollback or a diff shows only the limits.
- **Disk is the size given to each igloo** (`igloos.disk_gb`), counting every igloo
  that is not archived or being deleted, plus what its save points take (D-605).
- **Team templates and sites** are stored and versioned now, and counted once those
  features exist.
- **Limits are 0 to 1,000,000**; 0 is a real limit (nothing may run), empty is none.

## D-235: Billing group and team admission (§5.8, §14.2)

- **The billing group is set at create**: the group of the grant that gave the most
  `igloos.cores`, the first on a tie. Someone whose cores come only from the global
  policy or an override has no billing group, so no pooled quota applies to them.
  Choosing another group in the dialog (`allow_billing_group_choice`) comes with
  cost reporting (§14.2).
- **One check, three doors.** Create, start and resume (restoring a saved igloo) run
  the same check inside the transaction that queues or moves the igloo. It locks the
  quota rows up the billing group's chain (`FOR UPDATE`), so two admissions in the
  same team wait for each other instead of both taking the last cores.
- **Running means what the owner's own limit counts**: every status but stopped,
  saved, archived, error, deleting and quarantined. Memory in use is rounded up to
  whole GB, as the limit is set in GB. Creating also asks for its disk; starting does
  not, as a stopped igloo's disk is counted already.
- **Over a pool, the request waits** with the spec's words ("Waiting for team
  capacity: Technology is using 4 of 6 cores."), in the waiting room of D-236.

## D-236: The waiting room (§5.8, §12.9)

- **The queue lives on the igloo.** Six `wait_*` columns on `igloos` say what waits,
  for which group, why and until when; the queue is every igloo with a `wait_action`,
  oldest first. The Igloo answer carries `waiting`, so the Dashboard needs no second
  call, and row 11's host-capacity admission can wait the same way.
- **A new igloo waits as `waiting`**, a status of its own, so the provisioner never
  takes it and nothing is made for it. A start or resume leaves the igloo stopped or
  saved with the wait recorded, so nothing else about it changes while it waits.
- **Waiting requests count against the owner's own running limit**, so nobody queues
  more starts than they may run. They count against a team's pool only once let in.
- **First in, first out per group.** A worker goes through the queue every 15 seconds
  (and the same check runs on every new request). Once a request for a group does
  not fit, later ones for that group wait their turn even if smaller.
- **Cancel** (`POST /api/igloos/{id}/cancel-wait`) is open to whoever may start the
  igloo. A waiting new igloo is deleted outright, as there is no container to remove.
- **Timeout** is `capacity.queue_timeout_minutes` (default 30, spec §12.9). A new
  igloo that times out goes to `error` with the reason; a start or resume is dropped
  with the reason in `error`. The owner gets an `igloo.admission` notice.

## D-237: Group owners' view of running igloos (§5.8)

- **Who sees what.** `GET /api/admin/groups/{group}/igloos` lists running igloos billed
  to the group or a group below it, longest idle first, to `groups.read` holders and
  the owners of the group or a group above it. Asking to finish and saving & stopping
  need `groups.manage` or owning it, the same rule as setting the group's quotas.
- **Idle** is the time since the later of the igloo's last use (`last_active_at`) and
  its last status change, as idle stop counts it.
- **Settings** are `quotas.group_owner_can_stop_idle` (default off) and
  `quotas.group_owner_stop_after_minutes` (default 120, 15 to 1,440), global, under
  Igloos & resources → Team quotas. The spec gives the names without a prefix;
  `quotas.` puts them with the feature.
- **Save & stop is idle stop by a person**: the same autosave and keep-three rule
  (`ParkAs`), recorded as `igloo.park` with the group owner as actor, and the owner
  gets the idle-stopped notice naming who stopped it. It is not governed: one idle
  igloo stopped under a setting that is itself governed.
- **Ask to finish** is a notice of its own kind, `igloo.finish_asked`, so people can
  mute it apart from admin messages.

## D-238: Quota samples, the metric and the 90% rule (§5.8)

- **One sampler for both.** Every five minutes Iglu records each group's use in
  `group_quota_samples` (kept 30 days). The group page's history reads the highest
  sample in each hour; the 90% rule reads the last hour.
- **"Sustained for an hour"** means every sample in the last hour is at 90% or more of
  the limit, and the samples reach back at least 55 minutes, so a sampler that just
  started does not alert early. Owners get an `alert.group_quota` notice once a day
  for each limit (a `SendOnce` key per group, limit and UTC day).
- **The metric is computed at scrape** from the quotas and live use, so it is exact
  at that moment. Only groups with quotas get a series, labelled with the group's
  name, which bounds the label as the spec asks. A limit of 0 reads 1 once anything
  uses it. The Prometheus rule `IgluGroupQuotaNearlyFull` mirrors the in-app rule for
  operators.
- **Mock mode** seeds 40 cores on Technology and 16 on Developers (§30), once, and
  only while no group has quotas.

## D-239: Where quotas show in the dashboard (§5.8)

- **A Quotas tab on the group page**, beside Details and History, rather than more
  sections on an already long page. Its version history lives at
  `/admin/groups/{id}/quotas/changes`, apart from the 30-day usage history on the tab.
- **Settings → Igloos & resources → Team quotas** is a list of the groups with quotas
  that links to each tab; quotas are edited in one place, the tab.
- **The dialog's team line** names the cores pool with the least room up the billing
  group's chain (`IglooChoices.team`), since that is the one that makes a new igloo
  wait. It says so when that pool is full.
- **A waiting start or resume keeps its status** (stopped or saved), so the card hides
  Start and shows the reason and **Stop waiting**; a waiting create shows **Cancel**.
  The dashboard keeps polling while anything waits.
- **The Live console's existing Group filter** covers "filter by group"; nothing new
  was needed there.


## D-449: The firm's secret-scanning rules are a global setting (§12.12)

- The spec asks for an admin-editable custom ruleset pushed with config. It is the global
  setting `hygiene.secret_rules` (Security & monitoring, four-eyes like the rest of that
  category): a list of rules, each with an id, a description, a Go regular expression
  (validated as one; gitleaks uses Go's regexp) and optional keywords. A structured list
  is validated field by field, where a raw TOML text box would not be.
- Iglu turns it into a gitleaks config with `[extend] useDefault = true`, so the firm's
  rules add to gitleaks' built-in ones. Strings are written as JSON strings, whose escapes
  are valid TOML basic-string escapes. Verified with gitleaks 8.30.1: a generated config
  with a firm rule finds both the firm rule and a built-in AWS key in staged changes, and
  the JSON report (with `--redact`) carries the rule id, file and line, with the secret
  replaced by REDACTED.

## D-450: One dispatcher scans commits and pushes for secrets (§12.12)

- The row 23 dispatcher is installed as both `pre-commit` and `pre-push` (a link) and
  branches on its name. The secret scan runs first: `gitleaks git --pre-commit --staged`
  for a commit; for a push, `--log-opts=<remote>..<local>`, or `<local> --not --remotes`
  for a new branch. Verified with gitleaks 8.30.1: a range of clean commits passes, and a
  new branch with a secret is found, the report naming the commit.
- The mode (`hygiene.secret_scanning`) and the gitleaks config travel in the existing
  `POST /hooks/apply` request and hash (`secret_mode`, `secret_rules`); the agent writes
  `secret-mode` and `gitleaks.toml` beside the code-quality files. The code-quality
  profile's gitleaks check uses the same config, so both scans apply the firm's rules.
- A finding is written to the dev-writable spool `/var/spool/iglu-hooks/secrets` as one
  JSON line with an id, time, hook, outcome, repository (the origin URL without
  credentials), rule, file, line and commit, built by `jq` from the redacted report's
  named fields only. gitleaks prints its findings with `--verbose --redact`, so the
  person sees what and where, never the value.
- If gitleaks cannot run (missing, a broken config), the hook says so and lets the commit
  through: the scan is advisory, and a broken scanner should not stop all work.

## D-451: Secret findings reach the audit log through the agent's status (§12.12)

- The agent reads the hook spool's `secrets` file (last 64 KB, the last 200 findings of
  the last 8 days) and reports it in `Status.secret_events`; the reconciler already pulls
  status every pass, so no new agent-to-Iglu call or credential is needed.
- The spool is written by the igloo's user, so Iglu treats each finding as untrusted:
  every field is checked for shape and length (hook, outcome, an RFC 3339 time, rule,
  file, line, commit), and a malformed one is dropped.
- `secret_scan_events (igloo_id, event_id)` remembers which findings were recorded, so
  a finding the agent repeats on each pass is audited once. Rows older than 30 days are
  pruned in the reconcile pass (the agent reports only 8 days back).
- Each new finding is an `igloo.secret_detected` audit event with the owner as actor,
  `denied` for a block and `success` for a warning, carrying rule, file, line, repo,
  commit and hook. The anomalies feed (§17, P2) reads these events for repeated blocks.
- Mock mode: Dev-Standard blocks, Analyst-Notebook warns.

## D-452: Personal secrets are flagged through a per-user gitleaks config on tmpfs (§12.10)

- §12.10 asks the secret scan to flag a personal secret's value if it is committed. The
  values must not reach the root-owned, world-readable firm config, so the agent writes
  a second config in `/run/iglu/scan/gitleaks.toml` (tmpfs, folder 0700 and file 0600,
  owned by `dev`, the same handling as `/run/iglu/personal`) whenever personal secrets
  are delivered, and removes it when none are.
- That config is `[extend] path = "/etc/iglu/code-quality/gitleaks.toml"` (the firm's
  config, which itself extends gitleaks' defaults; checked with gitleaks 8.30.1, all three
  rule sets fire) plus one rule per value, matched literally (`regexp.QuoteMeta`), id
  `personal-secret-<name>`. The hooks use it when it is readable, so mode, spool and
  audit work as for any finding, and the audit names the secret, never its value.
- `agentapi.Secret.personal` tells the agent which secrets are the owner's; catalogue
  secrets are not matched (§12.10 names personal secrets only).
- Short values (under 8 characters) and short lines of file secrets (under 20, and PEM
  armour lines) are skipped: matching them would block ordinary code. Marked as a
  shortcut in the code.

## D-500: The DLP pattern library is a governed catalogue (§16.1, §5.7 category 14)

- §16.1 asks for DLP scanning "with the firm's own patterns" and §5.7 lists a DLP pattern
  library under catalogues, with its own `catalog.dlp.manage` permission. The library is
  a table (`dlp_patterns`: slug id, name, description, regex, version) behind
  `/api/admin/dlp-patterns`, built like code-quality profiles: list and get with
  `policies.read`, create and change with `catalog.dlp.manage`, both governed by change
  approval (kind `dlp_pattern`) with history rollback, audited as `dlp_pattern.create` and
  `dlp_pattern.change`, and exported and imported as `dlp-patterns/<id>.yaml`.
- A policy's `download_approval.dlp_patterns` lists pattern ids, as the settings model
  already had it. Patterns are not deleted (mirror mode keeps them), so a policy never
  names a pattern that has gone; a version bump is how a pattern is retired.
- Expressions are Go regular expressions (RE2), so a scan runs in linear time whatever an
  admin writes; an expression that does not compile or that matches empty text is refused.
- Seeded with two common examples, ISIN (`isin`) and card-like numbers (`card-number`),
  which no policy uses until an admin names them.

## D-501: Download requests are staged per file, named by position (§16.2)

- Only the igloo's owner asks, through `/api/igloos/{id}/downloads`; the panel lists the
  work folder through the agent's `GET /files?root=work`, an `os.Root` at
  `/home/dev/work`, so a link inside it can never reach the rest of the home (the same
  confinement as §12.14). The agent's `POST /downloads/stage` sends 1 to 20 regular
  files as a tar and refuses links, folders and anything over the request's cap.
- The cap on one transfer is `max_file_mb` times the number of files; each file's own
  size is a check (D-502).
- Iglu writes the tar into `IGLU_DOWNLOAD_STAGING_PATH/<request id>/<n>`, one file per
  chosen path, named by its position, so no name from the igloo ever reaches a host
  path. The folder is 0700 and the files 0600. Like forensic bundles, the store must sit
  on an encrypted volume (§18); the files are not sealed again by Iglu.
- SHA-256 and size are taken while writing, and the MIME type from the first 512 bytes
  (`http.DetectContentType`), never the extension.
- Several files are zipped when downloaded, not when staged, so each file keeps its own
  hash and checks and nothing is stored twice.
- Staging runs inside the submit request.
- Request rows hold metadata only (paths, sizes, hashes, types, findings, decisions) and
  have no foreign key to the igloo, so they outlive it beside the audit log (§16.2
  step 8). `download.request` is audited with the same metadata.

## D-502: Download checks block by type, size and archive contents; DLP findings are stored (§16.2 step 4)

- A file is blocked, and the whole request refused with 422 `blocked` and
  `details.blocked` (file and reason), when its name ends in a blocked extension
  (`.env` catches `prod.env`), when an allow list is set and its extension is not on it,
  when it is over `max_file_mb`, or when it is a zip, tar or gzipped tar (by content)
  holding a blocked type, or an archive that cannot be read. Nothing is stored for a
  refused request; the staged files are deleted and `download.blocked` is audited as
  denied.
- These hold in `on` mode too (§16.1). DLP findings never block: in `approval` mode they
  go to the approvers and stop self-approval, in `on` mode they are a warning.
- DLP uses the gitleaks Go library (v8.30.1, its default rules, the same rule set the
  commit hooks extend), on text content only (valid UTF-8, no NUL). With
  `secrets_and_patterns`, the named library patterns run too, as `pattern:<id>`, at most
  100 matches each. A detector is made per file, since gitleaks does not say one is safe
  to share. Matches are stored masked: the first and last character, at most 24
  characters in all.
- An id in `dlp_patterns` that is not in the library is skipped, as an unknown
  code-quality profile is; patterns are never deleted, so this only happens with a typo.
- Shortcuts, marked in the code: archives are opened one level deep, and text inside
  office files and archives is not scanned.

## D-503: Approvers are resolved when a request is made (§16.2 step 5)

- Each rule of `approvers` becomes people when the request is stored, in
  `download_approvers`, so a later policy or membership change does not move a request
  someone is already looking at: `line_manager` is `users.manager_user_id` (the Graph
  `manager`, synced as D-037), `group_owners` the owners of the groups whose policy
  steps offered `approval` for `features.file_download` (from the entitlement steps,
  kept in `group_ids`), `group:<id>` that group's current members, `role:<name>` the
  holders of that role for the whole firm, and `user:<x>` a person by id or Microsoft
  sign-in name. Only active people, and never the requester.
- When no group set `approval` (the global default did), `group_owners` means the
  owners of every group the requester holds, by hand or through a linked Entra group
  or GitHub team, the nearest people who answer for them.
- The rules (`features.download_approval`) are read from the requester's entitlements
  when they ask, not from the igloo: an igloo's settings snapshot holds the download
  level but never the approval object. The rules are then stored with the request, so
  a later policy change does not move a request already asked.
- A request no one could decide is refused with 409 `no_approvers` before it is stored,
  rather than left to expire.
- Auto-approval: `on` mode always (after the blocking checks), and `approval` mode when
  `self_approve_below_kb` is above 0, the files together are under it, and DLP found
  nothing. The link gets `link_expiry_hours` and `link_max_uses` at once.
- Approvers get a `download.pending` notice (new kinds: `download.pending`,
  `download.decided`, `download.taken`) and see the request in My approvals,
  `GET /api/approvals/downloads`. A request is readable by its requester and its
  approvers only.
- Shortcut, marked in the code: holders of a role scoped to a cost centre or group are not
  asked, only firm-wide holders ([#299](https://github.com/mchrisgm/iglu-code/issues/299)).

## D-504: Decisions, the download link and the sweep (§16.2 steps 6 to 9)

- `POST /api/downloads/{id}/decision` is for the request's approvers only; its requester
  gets 409 `self_approval`. One rejection settles the request and needs a comment, so
  the requester knows what to change. With `min_approvals: 2`, two distinct approvers
  must approve (one row per approver, so a second click by the same person is 409
  `decided`). The requester gets a `download.decided` notice either way.
- `GET /api/downloads/{id}/file` serves only the requester's own session and spends one
  use atomically (`uses_left - 1` where it is above 0 and the link has not expired),
  before anything is sent; a failed transfer still spends it, the safer side. One file
  goes as it is, several as a zip built while sending. Headers: `Content-Type:
  application/octet-stream`, `Content-Disposition: attachment`,
  `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`. A spent or expired link
  is 410 `link_spent`. Each use is audited as `download.file`; with
  `notify_owner_on_download` the igloo's owner (the requester, as only owners ask) gets a
  `download.taken` notice, so a link used from a stolen session is noticed.
- A worker every 5 minutes expires pending requests past `IGLU_DOWNLOAD_REQUEST_TTL_HOURS`
  (with a notice), and deletes staged files of expired requests, used-up or expired
  links, and requests rejected 7 days ago. The last use deletes its files at once. Rows
  stay, with `staged` false.

## D-505: Safe previews are drawn by Iglu, never served (§16.2 step 6)

- `GET /api/downloads/{id}/files/{n}/preview` returns JSON for the requester and the
  approvers: text as its first 200 lines (of at most 256 KB read); `.csv` and `.tsv` as a
  table of up to 100 rows; the first sheet of an `.xlsx` (by extension and zip content)
  as a table, read with `encoding/xml` from `workbook.xml`, its relationships, shared
  strings and the sheet, each part capped at 32 MB decompressed; PNG, JPEG and GIF
  decoded within 16 million pixels and drawn again as a PNG at most 320 px on a side,
  sent as a `data:` URL, so no byte of the original image reaches the browser; PDFs as
  their page count only; anything else as `none`. Tables are clipped to 50 columns and
  200 characters a cell. The browser renders text and cells as text, never HTML.
- Shortcut, marked in the code: the page count reads uncompressed objects only, so a PDF
  whose page tree is in compressed object streams shows 0.

## D-506: Where people ask for, decide and take downloads (§16.2, §16.3)

- The Downloads panel is a tab on the igloo page (`?tab=downloads`), reached from the
  igloo card's **Downloads** link while an approval-level igloo runs. The status bar link
  inside the workspace waits for the editor extensions
  ([#297](https://github.com/mchrisgm/iglu-code/issues/297)).
- Approvers get an **Approvals** link in the top bar while `download_approvals` (in
  `GET /api/me`) counts requests waiting for them, a list at `/approvals/downloads`, and
  one page per request with everything step 6 names. People see every request of theirs
  at `/downloads`.
- Admins see the §16.3 metrics (requests, approval rate, median time to approve, per
  group that set approval, 90 days) and the DLP pattern library at Admin → Downloads,
  read with `policies.read`, the report with `igloos.read_all`.
- Mock mode adds two analysts, Uma Usher and Vic Vance, who ask for files in the browser
  tests; Jane Jones, owner of Analysts, approves.

## D-240: The capacity sampler and its tables (§12.9)

- **One read of `/cluster/resources`** (types `node` and `storage`) every minute gives
  each node's cores, memory and status and the igloo storage's size and use. It holds
  the same values as `/nodes/{node}/status` and `/nodes/{node}/storage/{storage}/status`
  in one call for the whole cluster, and the live console reads it already. Per-CT
  `status/current` is not needed: what igloos have *committed* comes from their stored
  sizes, which is what admission must compare.
- **`capacity_nodes`** keeps each node's last-read size, one row per node; nodes the
  cluster stops listing are removed. Admission locks these rows (D-241).
- **`capacity_samples`** keeps one cluster-wide row a minute: size, committed and used
  for CPU, memory and disk, and running igloos. Minutes older than 7 days fold into one
  row per hour holding the highest of each value; rows older than 90 days are deleted.
- **Committed** counts cores and memory of igloos that are running or on their way to
  running, and the disk of every igloo that has one, like team quotas (D-234); waiting
  requests count once admitted.
- **Settings:** `capacity.cpu_overcommit` (3.0), `capacity.mem_overcommit` (1.0),
  `capacity.disk_ceiling_pct` (85), `capacity.max_running_igloos_global` (0, no cap: the
  spec gives no default) and `capacity.priority_groups` (group names, so the setting
  reads well in Settings and exports cleanly between installations).

## D-241: Host admission and the queue position (§12.9)

- **One check, one transaction.** Creating, starting and resuming run the team check
  (D-235) and then the host check in the same transaction. The host check locks the
  online `capacity_nodes` rows after the quota rows, always in that order, so two
  requests cannot both take the last slot and cannot deadlock.
- **What it compares:** committed cores against cores × `capacity.cpu_overcommit`,
  committed memory against memory × `capacity.mem_overcommit`, committed disk against
  the igloo storage × `capacity.disk_ceiling_pct`, and running igloos against
  `capacity.max_running_igloos_global` when that is above 0. Until the sampler has
  seen a node, only the running cap applies, so a fresh install is not blocked.
- **Whole cluster for now.** Placement (§15.3, row 12) picks a node; until then the
  template's node takes every igloo and the cluster is checked as one pool. Row 12
  narrows the check to the chosen node's row.
- **First in, first out.** A new request that fits still waits while earlier requests
  wait for the cluster ("Waiting for capacity: requests made earlier go first."), so a
  small request cannot overtake a large one for ever. Team waits hold back only their
  own group (D-236).
- **Position** is the igloo's place in the whole queue, counted from 1, worked out when
  the owner's igloos are read. The card says "Position 2 in the queue" under the
  reason, rather than folding a changing number into the stored reason.
- **A wait's reason is kept current:** a request that moves from a team wait to a
  cluster wait keeps its place and timeout and gets the new reason.

## D-242: Priority groups, promote and cancel (§12.9)

- **Three bands in one queue.** `igloos.wait_priority` is 2 for a request an admin
  promoted, 1 when its owner is in a priority group (or a group below one), and 0
  otherwise. The queue runs by band, then oldest first. Promoting twice keeps the
  earlier-promoted request ahead; there is no "demote".
- **Priority is decided when a request starts waiting**, from
  `capacity.priority_groups` and the owner's memberships then (direct, nested and
  external-linked, as everywhere else). A request already waiting keeps its band if
  the setting changes, so the queue never reshuffles under people.
- **A priority request still waits for room.** It goes ahead of the queue, not past
  the limits.
- **Admins manage the queue with `ops.queue.manage`**, which already existed for this,
  scoped to the igloo's owner like other igloo actions, behind a recent sign-in and
  any information barrier. It counts for an admin's own igloos too, so promoting
  needs the permission even for one's own request. Cancel works like the owner's and
  tells the owner who did it. Neither goes through change approval: both are
  operations on one request, not configuration.

## D-243: The capacity API, the estimate and the metrics (§12.9, §19.2)

- **`GET /api/admin/capacity`** needs `ops.live.view`, the permission that already
  shows the live state of igloos. A role scoped to part of the organisation sees the
  cluster's totals and history (they name nobody) and, in the queue, top consumers
  and idle igloos, only the people it reaches. Top groups need an unscoped role,
  since a group's total mixes people from anywhere. `can_manage` on a queue row says
  whether `ops.queue.manage` reaches its owner.
- **History buckets:** 24 h in 15-minute points, 7 d in 2-hour points, 30 d in 6-hour
  points, each the highest value in its stretch, so a short peak is not averaged away.
- **Idle-but-running** means no use for over an hour, the 20 longest idle. Top
  consumers are the 10 with the most running cores.
- **Forecast:** a least-squares line through the last 7 days of each resource's
  committed share of its limit; a warning when the line reaches the limit within
  14 days, with at least 6 points so a new install does not warn on noise.
- **`GET /api/capacity/estimate`** runs the real admission check (team quotas and the
  cluster) inside a transaction that is rolled back, so it answers exactly what a
  create would do now and changes nothing. It is open to any signed-in person for
  themselves and says only their own wait reason and how many requests wait.
- **Metrics:** `iglu_capacity_committed_ratio{resource}` (cpu, memory, disk, and
  igloos when a global cap is set) and `iglu_host_usage_ratio{resource}` are read at
  scrape from the sampled nodes and the live commitment, so the shipped Grafana panels
  and `IgluDiskCeiling` now have data.


## D-244: The capacity page and the dialog's estimate (§12.9)

- **Admin → Capacity** sits beside Live under the same permission, `ops.live.view`,
  since both show the cluster as it runs. Queue actions show only on rows whose
  `can_manage` is true.
- **Range** is a select (24 h, 7 d, 30 d) that reloads the report; the charts draw
  committed and in-use on one scale whose top is the admission limit.
- **The dialog's estimate** is asked 300 ms after the last change to cores, memory or
  disk, as the settings check is. It shows nothing when the igloo would start, and a
  failed estimate shows nothing either: create checks again and queues it anyway.
- **Mock mode** sets no igloo storage, so the sampler reads the fake's
  snapshot-capable storage (`local-zfs`, 2 TiB) instead; the page then has every gauge.

## D-245: Igloo backups through Proxmox backup jobs (§15.3)

- **Proxmox schedules the backups.** Iglu writes cluster backup jobs
  (`/cluster/backup`, verified in the pve-docs API viewer) rather than running vzdump
  itself, so backups run when Iglu is down and use the backup storage's own pruning.
  `backup.storage` (empty is off) and `backup.window` (`01:00-05:00`) are global
  settings; the schedule and retention come from the owner's policies.
- **One job per schedule and hour slot:** `iglu-<daily|weekly>-<n>`, an igloo's slot
  being its container id modulo the window's hours, so a large estate does not start at
  one minute. Weekly runs on Sunday. The spec says one job per schedule class, but a
  Proxmox job has a single start time, so staggering across the window needs one job
  per start time within each class. Retention is the largest of each field across the
  job's igloos, or `keep-last=1` when none is set, since Proxmox prunes per job.
- **Idempotent sync every 10 minutes:** the job's comment carries a digest of its
  values, and a job is written only when the digest differs. Only `iglu-*` jobs are
  touched; with no storage set they are all deleted.
- **What a backup holds:** `snapshot` mode; `/var/lib/iglu` and `/run/iglu` are left
  out so a restored disk carries no agent token or certificate and has to enrol again
  (an old backup can never act as the igloo). Bind mounts are never in a vzdump backup.
  Quarantined igloos are not backed up, so forensic state is not copied out.
- **Restore in place** is an action like resume: anyone who may start the igloo, from
  running, stopped or saved; the confirmation names the save points that go (§12.8 "never
  silent"); refused with forensic save points or a legal hold. It stops the container,
  restores with `force`, clears the agent's token and certificate, and starts it, which
  re-enrols.
- **Restore as a new igloo** is owner-only and goes through create, so quotas,
  capacity, freezes and template blocks apply. It keeps the source's template version
  (refused if blocked or gone), settings and languages, and the provisioner restores
  the backup with `unique` instead of cloning; the first configure then skips the clone
  and move steps (`restore_from`, migration `00116`).
- **Permissions:** the token gets the backup storage and `Sys.Modify` on `/` without
  propagation (what Proxmox checks for backup jobs), only when the setup script is given
  a backup storage.
- **Not yet:** backups do not count toward storage in usage reporting (§14).

## D-246: Nodes in Admin → Cluster (§15.3)

- **One table:** the spec's `nodes` are the `capacity_nodes` rows the sampler already
  keeps (migration `00117` adds state, labels, GPUs, storages and `last_seen`), so
  admission and placement lock and read the same rows.
- **Offline is derived, not stored:** a node whose `last_seen` is over 2 minutes old
  shows as `offline` whatever its stored state, so maintenance survives the reboot it
  exists for, and a node that returns is back without anyone resetting it.
- **Labels** are lowercase letters, digits and dashes (up to 32), at most 20 a node,
  deduplicated. Setting them needs `cluster.manage`; reading the page needs
  `ops.live.view`, as Capacity does. Labels are left out of change approval: they
  steer placement and grant nothing.
- **GPUs** are a count an admin enters until GPU pass-through exists: Proxmox exposes
  devices through `/cluster/mapping/pci`, which nothing reads yet.
- **Mock mode** adds a second fake node, `pve-mock-2`, labelled `gpu` and `fast-disk`
  with one GPU.

## D-247: Placement (§15.3)

- **In admission, under the node locks.** Placement runs inside the host admission
  check, after the cluster-wide limits, with the node rows locked and each node's
  commitment read in the same transaction, so two requests cannot both take a node's
  last room. Each node must fit the igloo within the overcommit ratios on its own.
- **Offline** for placement is the same as Admin → Cluster: not seen online for 2
  minutes. Draining and maintenance nodes take nothing.
- **Scoring** is the spec's order: lowest committed share after placing (the larger of
  the CPU and memory shares), fewest of the owner's igloos, then the node holding the
  disk. **One deviation:** on local storage the node holding the disk wins whenever it
  passes the filters. Moving a local disk copies it, so a start would take minutes to
  hours to win a few points of balance; drain and recovery move igloos off a node when
  it matters.
- **New igloos clone on the template's node, then move.** Proxmox allows `clone
  --target` only from a template on shared storage, and Iglu cannot see a template's
  storage from the resource list, so it clones where the template is and migrates the
  stopped clone (instant on shared storage). For scoring, a new igloo's disk is on the
  template's node. Templates are found from the sampler's reading of `/cluster/resources`
  (`template` flag), and storage sharing from its `shared` flag.
- **Template labels** come from `iglu-admin template register --node-labels`, checked
  like node labels.
- **The decision is an igloo event** (`placement`, with the reasons, including skipped
  nodes), and a move is another (`moved`); both show on the igloo's timeline.
- **No node fits:** the request waits in the capacity queue with the reason, as any
  capacity wait does, and is retried when the queue is.
- **Not yet:** GPU models (GPU pass-through is not built; GPU count is), VM support
  (no VM igloos yet), and "can mount this igloo's drives" (data sources, row 6).
- **Mock mode** marks the fake's igloo storage shared, as Ceph would be.

## D-248: Draining a node (§15.3)

- **Stop, move, start rather than `pct migrate --restart`.** The spec names
  `pct migrate --restart` for running containers. Proxmox would then start the
  container itself, skipping Iglu's start steps: resizing, the agent's new control
  secret, blocked-version switches and re-applying configuration. Iglu stops the igloo
  as it does for any stop, migrates the stopped container (`POST
  /nodes/{node}/lxc/{vmid}/migrate` with `target`, checked against the Proxmox API
  viewer), and starts it on the new node. The owner sees the same short interruption,
  announced 10 minutes ahead. `MigrateRequest` lost its unused restart fields.
- **One move at a time per node**, from a 15-second worker. Placement for a move is not
  held until the move ends (`shortcut:` in `placeAway`), so moving one at a time keeps
  two moves from both taking one node's last room. Stopped and saved igloos go first.
- **The node chosen** is placement's (D-247) over the other nodes, with the moving
  igloo's own size and labels; a draining node is never chosen because only active
  nodes pass.
- **Nowhere to go** leaves the igloo where it is and writes why on the node
  (`drain_note`); the worker tries again on its next round.
- **Maintenance** comes when no running, stopped, saved or busy igloo is left. Igloos
  in error or quarantine do not hold the drain: their containers are not running.
- **A new status, `moving`**, counts as running for capacity, and every status list
  (stuck-igloo recovery, backups, metrics, emergency stop) knows it. Rolling back the
  migration turns any moving igloo into an error.
- **Step-up and a reason** for Drain; step-up for Return to service. Both are outside
  change approval: maintenance must start when the host needs it, and neither gives
  anyone access.
- **Notice:** `igloo.host_maintenance`, critical, so owners cannot mute the warning that
  their running igloo will restart.
- **`scripts/patch-node.sh`** refuses while any guest on the node runs, then follows
  Proxmox's upgrade guidance (`apt-get update`, `apt-get dist-upgrade`) and reboots.

## D-249: N+1 headroom (§15.3)

- **What is reserved:** the cores and the memory (each separately, the largest per node)
  that running igloos have committed on the busiest node, taken off the cluster-wide
  CPU and memory limits in admission. Disk is not reserved: a failed node's igloos keep
  their disks (shared storage) or cannot move at all (local).
- **Off by default.** On a single node it reserves everything already running, which is
  correct for N+1 but surprising, so admins switch it on knowingly.
- **Shown in the wait reason** only; the capacity page's limits stay the configured
  ones, so the gauges keep meaning what the settings say.

## D-250: "Can mount this igloo's drives" in placement (§15.3)

- **The test is whether the node has an iglu-hostd** (listed in `IGLU_HOSTD_NODES`).
  Whether a share is reachable from a node is not known before trying, and a mount that
  fails already leaves the igloo running with the attachment in error, so the
  filter checks what Iglu can know.
- **The mounts come first** because a start on the new node runs the usual drive
  preparation (mount, health check, bind) before Proxmox starts the container.
- **New igloos** have their data attached after placement; the filter reaches them
  from their first start, and the `shortcut:` in `spotOf` names it.
- With drives not configured at all, every node passes.

## D-453: The AI provider catalogue and the gateway settings (§12.11)

- `ai_providers(id, name, description, egress_domains[], extension_ids[], via_gateway,
  data_terms_url, enabled)` as the spec names it, with `version` for optimistic
  changes, governed as kind `ai_provider` (create and change through change approval,
  rollback from history). No delete: `enabled = false` closes a provider for every igloo
  and keeps its history, as code-quality profiles do. Ids `new` and `usage` are reserved
  for the admin pages.
- Domains use the egress-set syntax (host or `*.` wildcard, optional port, 443 by
  default). Extension ids are `publisher.name`, stored lower case (VS Code compares them
  without case). The data terms link must be https.
- §12.11 names `AI_GATEWAY_URL` as an environment value, while §5.7 keeps only what
  Iglu needs before its database outside the dashboard and the settings table lists the
  gateway URL under AI assistants. So it is the global setting `ai.gateway_url`, with
  `AI_GATEWAY_URL` as its first-start seed. `ai.gateway_only` is four-eyes because it
  opens or closes every provider at once. `ai.usage_ack_text` holds the tick-box text,
  default "I've read the firm's AI usage policy".
- Mock mode seeds the firm gateway (through the gateway, allowed by AI-Pilot) and GitHub
  Copilot (direct, allowed by no policy).

## D-454: Admin → AI providers and the catalogue in configuration bundles (§12.11, §13.4)

- Admin → AI providers lists the catalogue (gateway or direct, domains, turned off) and
  edits a provider with the domains and extensions as one entry per line. Same shape,
  step-up and change-approval handling as the other catalogue pages; History and Export
  as YAML through the shared object tabs.
- Bundles carry AI providers in `ai-providers/`, imported after code-quality profiles
  and before policies (which name them). Mirror mode never deletes them, as the
  catalogue has no delete; an import can turn one off.

## D-455: The egress proxy opens chosen AI providers and closes the rest of the catalogue (§12.11)

- "Anything not selected stays blocked at the egress proxy, in every network mode": the
  rules gain `AIOpen` (the reachable providers' domains, allowed in every mode, like a
  registry profile's hosts) and `AIClosed` (every other catalogue provider's domains,
  refused in every mode with reason `ai_provider_not_chosen`). They are checked right
  after the firm blocklist, so a catalogue domain under an always-open host (such as
  `copilot-proxy.githubusercontent.com` under `*.githubusercontent.com`) or in an egress
  set is still closed unless chosen.
- Reachable = chosen in the igloo's `ai.ai_providers`, enabled, in the owner's current
  `ai.ai_providers` entitlement, and through the gateway when gateway-only mode is in
  force. Gateway-only is in force only with both `ai.gateway_only` and
  `ai.gateway_url` set, as §12.11 words it.
- The rules are built per lookup, so a lowered policy or a provider turned off applies to
  new connections at once and to open ones at the next 30-second recheck (§5.4: lowering
  AI providers applies immediately).
- The extension half (provider extension ids join the allowlist) has nothing to plug into
  yet: no code-server allowlist is applied for `features.extensions` at all. VS Code 1.96+
  reads `extensions.allowed`, and blocking an installed extension disables it, so applying
  it needs the template's own extensions kept allowed. Tracked as #301;
  `aiproviders.Extensions` gives the ids.

## D-456: The AI usage policy is ticked once per person and provider (§12.11)

- "A one-time 'I've read the firm's AI usage policy' acknowledgement per provider": table
  `ai_policy_acks` (user, provider, the text ticked, when). `POST /api/me/ai-acknowledgements`
  records it with the current `ai.usage_ack_text`; a second tick changes nothing and is
  not audited again. A provider the person may not choose answers 404, like an unknown one.
- The server, not just the dialog, enforces it: `checkSettings` (create and edit) refuses
  a provider without the tick ("Tick the AI usage policy for X before choosing it."), and
  one beyond the entitlement or the gateway-only mode as `not_entitled`.
- `ai.ai_providers` is now `PickFromGlobs`, like `secrets.secret_names`: an igloo that
  chooses nothing gets nothing, instead of every entitled provider. AI access is opt-in
  per igloo, and a default of "all" would choose providers whose policy nobody ticked.
- Account merge moves the ticks, keeping the kept account's own where both ticked.

## D-457: AI usage is read from the egress counts (§12.11)

- "Record per-provider aggregates (requests and bytes per igloo per day)": the egress
  proxy already records every allowed connection per igloo, host and minute, with bytes
  each way, for 395 days (`egress_usage`, §7.5). AI usage is that table summed per UTC
  day for the hosts the catalogue's providers list, attributed to providers in Go with
  the proxy's own wildcard rule. No second table to keep in step, and a provider's
  domains changing later re-attributes old traffic by the current catalogue.
- "Requests" are connections: the proxy tunnels TLS and sees no requests inside it, and
  must never see prompts. A host two providers list counts for both.
- `GET /api/admin/ai-providers/usage?days=1..395` needs `igloos.read_all` and covers the
  owners that role reaches (as the runtime report). `usage` is a reserved provider id.
- Metering (§14) and anomalies (§17) are P2 and read the same counts.

## D-458: Invitations are checked like the grants they hold, at invite time (§4.2)

- An invitation is stored in `pending_users` with its groups (`pending_memberships`,
  keeping each expiry) and roles (`pending_role_assignments`). Email is normalised
  (address only, lower case) and unique among open invitations, as are the directory
  `oid` and the GitHub login: one person, one open invitation.
- The spec says pending role assignments "still need their approved change request".
  Iglu governs the invitation itself: `createPendingUser` and `changePendingUser` go
  through change approval (kind `pending_user`) when they give a role, and when they
  give groups while `admins.membership_changes_need_approval` is on. So the claim at
  first sign-in only applies what was approved, and no request has to wait for a person
  who has not signed in yet.
- Who may invite: `users.preprovision` (admin, helpdesk) for the whole organisation, or
  for the groups their role reaches, who must name one of those groups. Roles need the
  permission everywhere, pass the inviter's own role checks (no escalation, §4.1) and,
  when `admins.admin_upn_pattern` is set, an email that matches it. Information barriers
  are checked over the union of the groups and those above them.
- An email that belongs to someone already in Iglu, or a directory account an Iglu user
  already signed in with, is refused (`exists`): their access is managed directly.
- Group owners invite through `POST /api/groups/{id}/pending-members` (19c), not the
  admin routes, as the spec lists.

## D-459: Directory lookups use Graph `$filter` on the admin's token (§4.2)

- Verified in the Microsoft Graph docs (list users): delegated `User.ReadBasic.All` is
  the least permission, needs no admin consent, and returns `id`, `displayName`, `mail`
  and `userPrincipalName`; `proxyAddresses/any(x:x eq 'smtp:...')` is a supported filter
  but may need advanced query support, so Iglu retries without it on 400 or 403. The app
  permission is `User.Read.All` (client credentials, `/.default`).
- `User.ReadBasic.All` joins the sign-in scopes. A lookup redeems the inviter's refresh
  token for Graph; `identity.directory_app_lookup` (off) switches to Iglu's own app
  token once a tenant admin grants the application permission.
- Exactly one member account must match; guests are never resolved. A failed lookup is
  recorded as `failed`, not refused: the invitation is kept and looked up again daily.
- Mock mode's directory holds everyone in the mock firm with a Microsoft account.

## D-460: An invitation is claimed in the sign-in's own transaction (§4.2)

- `identity.Service.Claim` runs right after a new user and identity are created, in the
  same transaction, so the user, their groups, their roles and the `claimed` mark land
  together or not at all. Existing users never claim: the linking rule (§4) stands.
- Matching, strongest first: the Entra `oid` the lookup stored; for a Microsoft account
  whose directory entry says `userType` Member (the token's `tid` is already checked),
  its UPN or primary mail on an email-only invitation, in `identity.allowed_email_domains`;
  the GitHub login the admin entered (organisation membership is already checked); and,
  only with `identity.match_github_by_email` on, a verified GitHub email (GET
  `/user/emails`, the app's "Email addresses" read permission, verified in the GitHub
  docs) in the firm's domains. An invitation tied to one directory account is never
  claimed by email. `SELECT ... FOR UPDATE` plus `WHERE status = 'pending'` means a
  record is claimed once; a sign-in that loses the race is an ordinary first sign-in.
- Memberships end at the earlier of the group's own end and the invitation's
  `expires_at`; roles end at `expires_at`. Roles are inserted directly with the inviter
  as `created_by`: their approval happened at invite time (D-458).
- Before `active_from` the record is claimed but not applied (`applied_at` empty): the
  person has Everyone only, and `GET /api/me` gives `access_starts_on` and the welcome
  note for the "access starts on" page. An hourly worker applies due records and audits
  `pending_user.start`.

## D-461: Group owners invite through `/api/groups/{id}/pending-members` (§4.2)

- The spec names this path outside `/api/admin`, so the authorisation middleware now
  checks `/api/groups/` routes exactly as admin ones: `users.preprovision` for the
  group's part of the organisation, or owning the group, and a recent sign-in. The
  route check test covers both prefixes.
- Inviting someone who already has an open invitation adds the group to it (with its
  own end date), checking barriers over all its groups; the owner then sees that
  invitation. A person already in Iglu is refused: owners add members directly.
- Group member lists carry `pending` (email, directory name, start date, end) beside
  `members`; the screen shows them as "Not signed in yet".
- The invite form gives roles only for the whole organisation; scoped roles go through
  the API (`shortcut:` in `pendingView.ts`).

## D-462: Invitation import is checked whole, then applied row by row (§4.2)

- CSV with a header row; columns `email, groups, roles, persona, active_from,
  expires_at, github_login, welcome_note, note`; groups and roles by name, `;`-separated.
  Unknown columns, a missing email column, ragged rows and more than 500 rows refuse the
  file; parse errors quote only the line number, never the input.
- Without `apply` each row gets every check `createPendingUser` makes except the
  directory lookup, plus duplicates within the file. With `apply` any failing row
  refuses the whole file (`invalid_rows`), as the group member import does.
- A file with any role, or any groups while membership approval is on, is one change
  request. Roles from a file hold for the whole organisation.
- Rows are invited one by one after the check (`shortcut:` in the handler): a row that
  fails in between, because someone signed in meanwhile, is reported in its row while
  the rows before it stay invited; one transaction would hold the directory lookups.

## D-463: Invitations are retried, flagged, expired and reviewed by the hourly workers (§4.2)

- The lookup worker runs hourly but asks about each record at most once in 20 hours,
  100 records a pass, as the inviter (or as Iglu with `identity.directory_app_lookup`).
  An account that already signs in, or that another open record holds, is stored as
  `failed` with the reason in the `pending_user.lookup` event.
- The 60-day flag is fixed by the spec; the setting only moves the expiry. Expiry counts
  from the invitation's creation, not from its last edit.
- "After `expires_at` … suspended if nothing else grants them access": nothing else
  means no group membership in force (direct or through a linked group), no role
  assignment to the person and no temporary grant. The suspension uses reason `manual`
  so an admin lifts it as any other, and `lapsed_at` makes it happen once.
- Access reviews list one `pending_member` item per open invitation and group in scope,
  reviewed like a membership; `subject_id` is `<invitation>:<group>`. Removing it drops
  that group from the invitation; if the person signed in meanwhile the removal fails
  with a note, and their real membership is reviewed next time.

## D-464: First-day onboarding lives on groups and one `FirstDay` answer (§4.2, §29.1)

- Groups gain `default_persona`, `welcome_message`, `onboarding_tutorials` (up to 20
  tutorial ids, checked by form) and `tour_mandatory`, set with the group itself
  (`groups.manage`) and carried in config export and import. A bundle without them
  leaves a group's as they are.
- `users.persona` is set once at the claim: the invitation's persona, else the first
  default among its groups by name. The welcome flow (row 29) asks only when it is empty.
- `GET /api/me/first-day`, `GET /api/admin/pending-users/{id}/first-day` and
  `GET /api/admin/users/{id}/first-day` return the same `FirstDay`: persona and where it
  came from, the groups' welcome messages and the personal note, whether the tour is
  required, entitlements (an invitation's computed from its groups alone), and the
  tutorial path. The path holds only pinned tutorials until the learning centre orders
  required and entitled ones around them (issue #307), as is `learning.practice_before_start`.

## D-465: Invitations travel in bundles as open records only (§4.2, §13.4)

- Kind `pending_users`, folder `pending-users/`, slug from the email. Only open
  invitations are exported; claimed, expired and revoked ones are history.
- An import goes through `createPendingUser` / `changePendingUser`, so domain, barrier,
  role and change-approval checks and the directory lookup all apply. One open for the
  email is changed, whatever the strategy, since an email holds one open invitation.
- Mirror mode never revokes an invitation: revoking is a decision about a person.
- A scoped export holds an invitation only when all its groups are in scope and it gives
  no roles, since roles belong to the whole organisation's export.
## D-251: Recovering a failed node's igloos (§15.3)

- **How a container leaves a dead node.** Proxmox has no API call for it: `pct migrate`
  needs the source node up. Its documented manual recovery is moving the guest's
  configuration file in `/etc/pve` from the failed node's folder to a live one
  (pve-docs, pmxcfs "Recovery"), with a warning to make sure the failed node is really
  powered off or fenced. iglu-hostd gains one fixed action, `adopt_guest {vmid, from}`,
  run on the receiving node, that does exactly that.
- **Guards in iglu-hostd:** it reads pmxcfs's `/etc/pve/.members` (format checked in
  pve-cluster's `status.c`) and refuses unless this node's partition is quorate, the
  source is a cluster member, and the cluster sees it offline. The vmid and node name are
  validated; nothing else is taken from Iglu.
- **The admin confirms the node is powered off**, on every recovery, because quorum and
  "offline" do not stop a cut-off node's guests without fencing. The API refuses without
  `powered_off: true` and a reason, and needs `cluster.manage` and a recent sign-in.
- **Disk:** if the igloo storage is shared on the failed node (as Proxmox reported it),
  the disk is used as it was. Otherwise the newest backup is restored over the adopted
  configuration (`force`), and the igloo enrols again as after Restore in place; with no
  backup the igloo is refused and left for its node.
- **Recover all** sets `recover_at` on the node and a 15-second worker recovers one igloo
  at a time (placement is not held between moves, as in D-248), skipping refused ones and
  noting why on the node. It ends when none is left or the node is seen again.
- **Automatic recovery** (`ha.auto_recover`) goes through Proxmox HA: see D-252.
- **Mock mode:** the fake iglu-hostd's adoption moves the container in the Proxmox fake.

## D-252: Automatic recovery through Proxmox HA (§15.3)

- **Method (Chris chose, 2026-12-21):** with `ha.auto_recover` on, Iglu makes igloos
  Proxmox HA resources and leaves the restart to Proxmox, because only its HA stack fences
  a failed node (watchdog) before starting its guests elsewhere. Manual Recover (D-251)
  stays for everything else.
- **Shared storage only:** a resource is added only when the igloo storage is shared, as
  the spec says; on a node's own storage another node cannot start the disk, so those
  igloos still need manual Recover. Manual Recover refuses (`ha_recovers`) an igloo that
  HA covers.
- **Which resources:** a 30-second worker adds `ct:<vmid>` for each igloo with a container
  in a settled status (running as `started`; stopped and saved as `stopped`), with comment
  `iglu`, `max_restart` 1 and `max_relocate` 1. It never changes a resource's state
  afterwards, and only removes resources with its own comment: when the setting is off,
  or the igloo no longer has a container. An admin's own resources are left alone.
  Deleting a container already passes `purge=1`, which drops its resource.
- **HA tasks finish early.** For an HA guest Proxmox turns start, stop and migrate into
  `hastart`, `hastop` and `hamigrate` tasks that only queue the request for ha-manager
  (verified in pve-container `PVE/API2/LXC.pm`). The client's `Wait` then also waits until
  the guest is running, stopped, or listed on another node, so drain, start and stop keep
  working as before.
- **Following Proxmox:** the same worker compares each settled igloo's node with
  `/cluster/resources` and records a node Proxmox moved it to (event "moved"), only if
  the igloo did not change meanwhile. An igloo HA restarted reconnects by itself (its
  agent calls back and its firewall file is cluster-wide). One with network drives is
  started again by Iglu, because the new node has not mounted them, and a node placement
  would not have chosen is told to the admins (#359, OPS-9).
- **`ha.recover_after_minutes` is not added.** Proxmox HA decides the timing: it fences a
  node it lost after its watchdog expires (about two minutes) and restarts the guests at
  once, with no delay setting in the HA resource or group API. Chris accepted Proxmox's
  timing (2026-12-21, #304), so the setting is dropped rather than built.
- **Token:** listing HA resources needs `Sys.Audit` on `/`, changing them `Sys.Console` on
  `/` (apidoc). `scripts/create-proxmox-role.sh` grants both, not propagated, only with
  `IGLU_HA=1`, since it lets the token put any guest under HA. While the setting is off, a
  token that cannot read HA resources is not an error.

## D-253: Tutorial catalogue and progress (§29.3)

- **Built-ins:** one YAML file per tutorial in `tutorials/`, embedded in the server
  (`tutorials.Files`), parsed strictly (unknown fields refused) and checked when the
  server first needs them: id matches the file name, audiences and events from fixed
  lists, quiz answers among the options, prerequisites exist and do not loop. A test
  checks every `target` is a `data-tour` id in the web app.
- **Library:** every tutorial the spec's table lists, plus "Handling firm data in
  Iglu", the training its examples gate on. Steps inside an editor point at the
  in-workspace tutorials (row 29i) rather than at elements Iglu cannot spotlight.
- **Fields beyond the spec's example:** `summary`, a step's `where` (the target named in
  words, required with a target, for the accessibility rule) and `route` (the page the
  target is on, for "Take me back to this step"), and `pass_mark` (default 80).
- **Expressions:** CEL with `cel.dev/cel-go` (the module's current path; v0.33.5). The
  only variables are the policy field groups (`hosting`, `workspace`, ...) as maps of the
  person's effective entitlements, and `data_access`, the data sources they may use
  (`slug`, `classification`, `environment`, `type`). Only CEL's standard functions are
  registered, plus an `any(...)` macro so `data_access.any(source.slug == 'x')` reads as
  the spec writes it (`source` for data_access, `it` for other lists). An enum that merges
  by most or least permissive compares by its options' order, so
  `hosting.max_exposure >= 'iglu_users'` means "at least iglu_users" (value on the left).
  Expressions are capped at 500 characters and a cost limit; one that errors (such as a
  field with no value) does not hold. Compiled programs are cached.
- **Progress:** `tutorial_progress` per person and tutorial. The server marks quizzes:
  answers are never sent to the browser, the score is the share of the person's quiz
  steps answered right, and a pass is kept through later failed retries. Steps a `when`
  rules out are left out of both the steps and the score.
- **Not yet here:** custom tutorials stored in the database (29g), `{{...}}` step
  variables (29b), audit of required-tutorial completions and gate unlocks (29f).

## D-254: Tutorial player, live tutorial events and step variables (§29.3)

- **Server events:** a step's server event comes from the person's own audit entries
  (successful ones only), mapped to tutorial events (`igloo.finish` is `igloo.saved`,
  `igloo.start` is both `igloo.started` and `igloo.resumed`, and so on) and sent on a new
  `activity` topic of the live WebSocket (§19.5) that every person may subscribe to. It
  needs no new event bus, covers actions taken from the CLI, and shows a person only their
  own actions. `owner: me` in `complete_when` is therefore always true and is ignored.
- **UI events** go through an in-page event bus: `page.opened` on every route change,
  `dialog.opened` and `dialog.field_set` from the New igloo dialog. The palette and help
  panel emit theirs when they land (29d, 29e).
- **Player:** one panel for the whole app, mounted in the shell. The active tutorial is
  kept in the browser so it survives a reload; the place is kept on the server. A missing
  target with a different `route` shows "Take me back to this step"; a missing target on
  the right page says it may appear once the step before is done.
- **Step variables:** only `{{data.tutorial_source}}` and `{{first_entitled('<list>')}}`
  over five fixed lists. They are checked when a tutorial is loaded and filled by the
  server, so step text never runs an expression from the browser.
- **Permissions in expressions:** `permissions`, the list of admin permissions a person
  holds, joins the expression variables, and every admin, compliance and privacy tutorial
  requires the permission for its task (a test checks the names exist). Without it every
  person was offered the admin library.
- **Learning path order:** tutorials for everyone first, each after its prerequisites,
  then the rest; recommendations join in 29f.

## D-255: Practice igloos and the demo data (§29.3)

- **A flag, not a kind:** `igloos.practice` with the tutorial in
  `practice_tutorial` (the spec's data model names a `practice` flag). `kind`
  stays for pull request igloos.
- **One a person.** `POST /api/practice-igloo` returns the open one with 200,
  so a tutorial can always offer the button. Creating checks it under the
  owner's create lock, so two clicks make one.
- **Size and limits:** each practice igloo is 1 core, 2 GB, 10 GB disk and a
  1-day lifetime; the pool settings `learning.practice_cores` (default 8) and
  `learning.practice_memory_gb` (default 16) cap all running ones together.
  The settings are held to the owner's entitlements with fixed values put in
  place of theirs (network `none`, no egress sets, extra domains, AI, MCP,
  secrets, GPUs or package profiles, sites private), at creation and on every
  reconcile, so a practice igloo never has more than that and its size does not
  depend on the person's own. The template comes from the global setting
  `learning.practice_template` (default `base`), not from the person's allowed
  templates; apps are the person's own that the template ships.
- **Quotas:** practice igloos are left out of the personal count and have no
  billing group, so team pools never see them. Admission takes them from the
  practice pool under its own advisory lock and refuses with `practice_full`
  rather than queueing: a tutorial can go on without one. Cluster capacity
  still applies.
- **Deleted after 24 hours** by the reconcile loop (from `created_at`), like
  other lifetime rules; not backed up.
- **Demo data:** `demo-market-data` is attachable only to practice igloos,
  read-only, for everyone, and practice igloos may attach nothing else: the
  data check replaces a practice igloo's options and grants with that one
  option and removes the source from every other igloo's. A data source needs
  an owner, so Iglu does not register it on a fresh install with no people;
  mock mode seeds it and the setup wizard (29h) registers it with the admin as
  owner. The container is a compose profile with passwords from the
  environment, never from the repository.
- **Practice sites:** `practice-<user>-<name>`, `<user>` from the sign-in name
  before the @ (at most 12 name characters); private through the igloo's
  settings; the `practice-` prefix is kept from every other site.


## D-256: First-run onboarding, help and What's new (§29.1)

- **Welcome:** a dialog over the first page after the first sign-in, with the
  organisation's message (`onboarding.welcome_message`, plain text) and two
  answers, **Take the tour** (starts the five-step `welcome` tutorial) and
  **Skip for now**. Either answer is kept in `onboarding_progress.welcome`, so
  the dialog does not come back on its own; the help panel opens it again.
  With `onboarding.tour_mandatory` on, the dialog has no Close or Skip and
  Escape is ignored until the person takes the tour, and the server refuses
  `welcome: skipped` (409 `tour_mandatory`). The tour itself can still be
  paused, as every tutorial can. The persona question waits for row 19 (#310).
- **Checklist:** steps are ticked from the person's own successful audit
  entries (`igloo.create` that is not a practice igloo, `igloo.open`,
  `igloo.finish`, `site.create`, `data.attach`), not from anything the browser
  says, and the time a step was first seen done is kept in
  `onboarding_progress.steps` so purging old audit entries never unticks it.
  The site and data steps show only to people entitled to them (the same
  expressions as tutorials). "Run a sample" joins with the samples (#311).
- **Help:** `docs/user-guide.md` is embedded and split at `## ` headings; a
  `<!-- routes: -->` comment maps a section to pages, an exact route beating
  the longest `/prefix/*`. The server sends each section's markdown and the
  page renders it as text (paragraphs, lists, **bold**, `code`), never as
  HTML, so the guide cannot carry markup into the app. Support and extra links
  come from `onboarding.support_url` and `onboarding.help_links` (https only).
  `?` opens the panel unless the person is typing. Report a problem waits for
  §13.5 (#312).
- **What's new:** release notes are YAML embedded in the server
  (`releasenotes/notes.yaml`), newest first, each with an optional `requires`
  expression over entitlements. A person sees notes of releases newer than
  `whats_new_seen` that they are entitled to. A new person's record starts at
  the newest release, so someone new is not told what is new to others; "Got
  it" moves it to the newest. Versions compare as MAJOR.MINOR.PATCH numbers.
- **Tests:** Playwright specs stub `GET /api/me/onboarding` as done in the
  shared fixture, so the welcome does not stand over pages other specs test;
  `onboarding.spec.ts` turns the stub off with `test.use({ onboarding: true })`.

## D-257: Global search index and command palette (§29.2)

- **Index upkeep by triggers:** the spec asks for `search_index` to follow every
  create, update and delete. Rather than add a call to each of the dozens of
  write paths (and miss the next one), Postgres triggers on the source tables
  (igloos, projects and their repos, sites, site names, data sources, users and
  group members, groups, policies and group policies, roles, templates, change
  requests) rewrite the
  object's row in the same transaction as the change, so the index can never
  disagree with a committed write. Update triggers on the busiest tables fire
  only on the indexed columns. Help sections and settings come from the binary,
  so the server writes them once a process and drops ones that are gone.
- **Visibility in SQL before ranking:** each query carries the caller's id,
  groups, data sources they may see, people behind a barrier from them, and
  their admin reach per type (everywhere, groups, cost centres). One predicate
  decides each row: help for everyone; people unless barred (barrier-exempt
  callers bar no one); igloos, sites, change requests and site names by
  ownership, reserved names also by the caller's groups; projects and their
  repos by ownership or membership (a repo's id starts with its project's id;
  archived projects and their repos leave the index); data sources by
  entitlement; admin objects by the permission that reads them (settings by
  `system.read`, groups by `groups.read`, policies, templates, data sources and
  change requests by `policies.read`, people by `users.read`, roles by
  `roles.read`), with types that have no scope needing everywhere reach.
  Counts per group come from the same filtered rows, so nothing hidden is
  counted.
- **Matching:** each typed word (up to 8, letters and digits) becomes a prefix
  `tsquery` over a `simple`-configuration `tsvector` (names are not English
  words, so no stemming). Only when that finds nothing does a `pg_trgm`
  similarity match on the title run, so typos still find "risk model" from
  "rsk modl" without slowing every query. Rank is `ts_rank` plus a bonus when
  the title starts with the text.
- **Speed:** measured on 100,000 synthetic rows in the dev database: typical
  queries 7–26 ms, a query matching 20,000 visible rows about 106 ms, the
  fuzzy fallback about 95 ms, inside the 150 ms target. An earlier version
  with the trigram match OR'd into every query took 240 ms and was dropped.
- **Recent and pinned:** opening a result records it; the last 20 are kept.
  Up to 20 pins a person; pinning something not in the index is 404 and a
  21st pin is 409. Pins and recent results are shown only while still visible
  to the person, through the same predicate.
- **Palette:** Ctrl/Cmd+K or the header Search button opens a dialog with an
  ARIA 1.2 combobox and grouped listbox, arrow keys, Ctrl+Home/End, Enter, a
  polite live region with the count, and a "Show all results" link to
  `/search`, which filters by kind and pins. Actions (go to a page, new igloo,
  start/open an igloo, finish all running igloos except those with unsaved
  work, ask for data, open help) run from the palette. Settings results link
  to their category with `?q=` set, so the Settings and Users pages read the
  query from the URL.
- **Migration number:** `00499` because the triggers need `sites` (`00205`)
  and the 00400 block's owner has stopped.
- **Repos** are the repositories linked to the caller's projects: Iglu keeps no
  other cached provider list yet. "New project" opens the New project page,
  which says when projects are off.
- Gaps: jobs and alerts (#315); scoped hosting admins, held names, suspended
  people (#316).

## D-171: Naming rules and the name preview (§10.1)

- **`internal/naming`** renders templates and checks names; a rule is a row in
  `naming_rules`, managed under Admin → Settings → Projects & repositories by
  holders of `catalog.projects.manage` and read with `policies.read`, with four-eyes
  approval and history like the other catalogues (`naming_rule`).
- **Template language** is the spec's: tokens `{project} {name} {user} {group}
  {costcentre} {yyyy} {yy} {mm} {seq}` (`{seq:N}` pads to N, 1 to 9) and filters
  `|lower |upper |kebab |snake |trunc:N |ascii`. Kebab and snake lower-case the
  value and join its runs of letters and digits; `ascii` drops accents and then any
  other non-ASCII. Unknown tokens, filters and bad arguments are refused when the rule
  is saved, so a stored rule always renders.
- **`{user}`** is the part of the email before the @, else the first sign-in login,
  else the display name, reduced to lower-case letters and digits. **`{group}`** is the
  chosen group's name (the person's first non-built-in group when none is chosen);
  `{costcentre}` is the person's own, else that group's. The spec's "group slug" is the
  kebab of the name, which templates get with `{group|kebab}`.
- **Separator** has one job: when a name collides and the template has no `{seq}`,
  the suggestion is the name, the separator and the next number (`risk-2`). With
  `{seq}` the suggestion raises it.
- **Checks** run in a fixed order (pattern, too_short, too_long, case, reserved,
  provider) and report every failure, so the dialog can list them. Reserved words
  match anywhere in the name, whatever the case.
- **Provider rules.** Azure DevOps comes from Microsoft's "Naming restrictions" page
  (Git repository names, checked 2026-12-21): at most 64 characters, none of
  `\ / : * ? " < > ; # $ { } , + = [ ] |` or control characters, not starting with
  `_` or `.`, not ending in `.`, not a system reserved name (AUX, COM1-10, CON,
  DefaultCollection, LPT1-9, NUL, PRN, SERVER, SignalR, Web). GitHub publishes no
  formal rule; Iglu holds names to what its create form keeps (letters, digits, `.`,
  `_`, `-`, up to 100, not `.` or `..`), marked as a shortcut in the code.
- **`POST /api/naming/preview`** renders a rule by id for the signed-in person. A repo
  or project rule must be among their `projects.naming_rules`; igloo and site rules
  have no policy field and are open to anyone. Holders of `catalog.projects.manage`
  may send a draft rule and a sample user, which is how the editor shows examples.
  `edited` checks the person's own change with `CheckEdited`: refused outright for a
  locked rule, and the template's literal leading text must stay. Availability looks at
  the person's igloo names for igloo rules and live site names for site rules;
  repositories are checked against the provider once repo locations exist (row 18b).


## D-172: Repository locations and starter templates (§10.1)

- **Catalogues** `repo_locations` and `repo_templates` sit beside naming rules under
  Admin → Settings → Projects & repositories: read with `policies.read`, changed with
  `catalog.projects.manage`, with approval and history (`repo_location`,
  `repo_template`), and refused deletion while a policy names them.
- **A location** is one provider org: an Azure DevOps location must name its project
  and adds no team; a GitHub location may add one team. Visibility is `private` or
  `internal`, the default one of the allowed ones; the default branch is a plain git
  branch name (`main` when empty). `branch_protection_profile_id` is stored empty
  until branch protection profiles arrive (P2). A location can be switched off without
  being deleted.
- **Built-in starters** are seeded rows (`blank`, `python-package`, `data-analysis`,
  `streamlit-app`, `fastapi-service`, `react-vite`) whose content ships with Iglu.
  They cannot be deleted, only switched off, and their source and ref stay put on
  change. Each suggests an igloo template by flavour (`python-data`; `base` for React).
- **Template repositories** are the only kind added through the create call; the ref
  is `owner/repo` on GitHub or `org/project/repo` on Azure DevOps. Uploaded tarballs
  have their own call with the upload slice. Placeholders are lower-case names such as
  `project` or `owner_name`, rendered from `{{project}}` in files and file names.


## D-173: Projects, their repositories and collaborators (§10.1)

- **Who sees a project:** its owner, its collaborators, and holders of
  `catalog.projects.manage` (who also get `?all=true` on the list). Anyone else gets
  404, so a project's existence does not leak.
- **Who changes it:** the owner, or a manager. Collaborators read it and make igloos
  from its repositories. Setting collaborators also needs `projects.collaborators`
  for an owner. An archived project keeps its links and history and refuses every
  change with 409 `archived`; repositories are never touched by archiving.
- **Limits:** `projects.enabled` gates creating; `projects.max_projects` counts the
  owner's open projects, taken under a per-owner advisory lock so two creates at once
  cannot both pass. Archived projects do not count.
- **Slug** is the name as lower-case ASCII words joined by dashes (60 characters at
  most), with `-2`, `-3` and so on when another project has it. Project names are
  free text; a project naming rule shapes them in the dialog (row 18f).
- **Linking a repository** (on create or later) needs the person to be able to clone
  it now, through the same provider listing, providers and patterns as the clone
  dialog. Iglu stores where the repository is, never a copy of its access.
- **Access warnings:** after collaborators change, Iglu asks each provider as each
  collaborator, with their own sign-in and the 5-minute repository cache, whether they
  can see each linked repository; a collaborator who has not signed in with the
  provider gets a warning that Iglu cannot tell.
- **Activity** on the project page is the 20 latest audit events whose target is the
  project (create, repository linked or unlinked, collaborators changed, archive).
- **Igloos and sites** link through `igloos.project_id`; the dialog sets it with
  "New igloo for this project" (row 18f). Merging users moves project ownership and
  memberships.

## D-174: Creating a project's repository at the provider (§10.1)

Checked against the REST references (stored copies of December 2026):
[GitHub repositories](https://docs.github.com/en/rest/repos/repos),
[GitHub teams](https://docs.github.com/en/rest/teams/teams),
[Azure DevOps Repositories - Create](https://learn.microsoft.com/en-us/rest/api/azure/devops/git/repositories/create?view=azure-devops-rest-7.1) and
[Get Repository](https://learn.microsoft.com/en-us/rest/api/azure/devops/git/repositories/get-repository?view=azure-devops-rest-7.1).

- **As the person.** Every call uses the person's own provider token, so the provider's
  permissions and audit apply. A refusal (403) shows "ask its admins"; a missing
  sign-in asks them to sign in with the provider.
- **GitHub.** `POST /orgs/{org}/repos` with `name` and `visibility` (`private` or
  `internal`, as the spec says; the reference's table lists only public and private,
  so `internal` works only where the organisation has it, and GitHub's 422 then shows
  as a refusal). A GitHub template repository uses `POST .../generate` with `owner`,
  `name` and `private: true` (generate has no internal), and needs no first commit.
  A team gets `permission: push` with `PUT /orgs/{org}/teams/{team}/repos/{org}/{repo}`
  (204). The app needs Administration: write; this is in the GitHub sign-in guide.
  The template section's parameters were read from a summary of the page, not its
  verbatim text; the call is behind the provider interface and the mock.
- **Azure DevOps.** `POST {org}/{project}/_apis/git/repositories?api-version=7.1` with
  the name (201, scope `vso.code_manage`). Azure DevOps has no per-repository
  internal visibility: the project's applies. 409 for a race on the name is treated as
  taken (not in Microsoft's table, so marked `shortcut:`).
- **Availability.** `GET` on the repository: 200 is taken, 404 free (GitHub documents
  404; Azure DevOps documents only 200, so 404 is a `shortcut:`). A private GitHub
  repository the person cannot see also answers 404; create then answers 422, which is
  read as taken. The name preview takes a `location` and reports whether the provider
  could be asked.
- **Order and failure.** Everything is checked first (create_repos, location, rule,
  template, visibility within both the location and `projects.allowed_visibility`,
  default branch, name). The project row is made, then the repository. If the
  repository cannot be made the project is deleted, so a collision returns to the name
  step with 409 `name_taken` and the `{seq}` suggestion, and nothing is half-done.
  After the repository exists, the team and first-commit steps are recorded in
  `project_setups` (done, failed, pending or skipped) with the problem shown on the
  project, and `POST /api/projects/{id}/retry` runs a failed team step again. The
  first commit is pending until the project's igloo writes the starter (row 18e).
- **Patterns.** A location's org is admin-chosen; a person can create a repository
  there even if `source.repo_allow_patterns` would hide it from their clone list.
  Admins keep locations within the patterns they grant.
- **Mock mode.** The mock provider remembers what it creates (so it lists and
  collides), treats names starting `taken-` as taken, and fails a team named
  `missing`, so the demo shows a collision and a retry.

## D-175: Exporting and importing the projects catalogues (§10.1, §13.4)

- Naming rules, repository locations and repository templates are three more bundle
  kinds (`naming_rules`, `repo_locations`, `repo_templates`), one file per entry named by
  its id. Their fields are named as the admin API's create bodies, so an import sends
  them as they are, through the same routes and four-eyes rules as a person.
- They are imported before settings and policies, since policies name them by id; in
  mirror mode a rule or location the bundle lacks is deleted after policies, so a
  policy that still names it refuses the delete.
- Repository templates are never deleted by mirror mode: they hold the built-in
  starters, which cannot be removed. An uploaded starter's tarball is not in a bundle;
  its definition is (uploads arrive with slice 18g).

## D-176: Starter content and the initial commit (§10.1)

- **When:** the initial commit is made by the first igloo of the project that reaches
  running (after its other configure steps), since the credential broker serves only
  running igloos. A project whose commit step is pending or failed shows it; Retry runs
  it again in one of the person's running igloos of the project, and asks them to start
  one when there is none (`needs_igloo`). It is never made by the server itself.
- **How:** Iglu calls the agent's `POST /init-repo` with the folder, the default branch,
  the placeholder values and the author. The agent downloads the starter from
  `GET /internal/starter` with its igloo token (403 for any other caller; 404 when the
  project owes no commit; each download audited as `project.starter_download`), so no
  file content travels on the control channel, as the spec says.
- **Writing safely:** the agent unpacks the gzipped tar through an `os.Root` on the
  clone, so neither a starter entry nor a link planted in the folder can lead outside
  it. Only plain files and folders are taken; `.git`, absolute and `..` names, existing
  files, more than 5,000 files or 20 MB unpacked are refused. Files are owned by `dev`.
  A repository that already has commits is left alone.
- **Committing:** git runs as `dev`, with the author and committer from the person's
  profile (no email: `<user id>@users.iglu.invalid`, marked `shortcut:`), and the igloo's
  own commit hooks (code quality, secret scanning) still run: a starter they block shows
  as a failed commit rather than being forced through. The push goes through
  `git-credential-iglu` like any push, so `source.git_push` and provider permissions
  apply. The result is audited as `project.initial_commit`.
- **Placeholders:** `{{project}}`, `{{repo}}`, `{{package}}` (the repository name in snake
  case), `{{owner_name}}`, `{{owner_email}}` and `{{year}}`, in names and in text files
  (files holding a NUL byte are copied as they are). An unknown placeholder is kept as
  written. Values may not hold `/`, `\`, NUL or line breaks.
- **Built-in starters** are embedded in the server (`internal/projects/starters`), each
  with an `.iglu.yml` naming its igloo template. The Python package's pre-commit config
  runs ruff; igloos run the firm's code-quality profile on every commit as well (§12.21).

## D-177: Uploaded starters (§10.1)

- An admin with `catalog.projects.manage` uploads a starter as a `.tar.gz` to
  `POST /api/admin/repo-templates/archives` (at most 20 MB packed and unpacked, 5,000
  entries, only files and folders, no `..`, absolute or `.git` names: the agent checks
  the same again when it unpacks). The archive is stored in `repo_template_archives`
  sealed with the platform keyring, its SHA-256 as the sealing context, and that hash is
  the upload's `ref`.
- Uploading changes no template, so it is not four-eyes governed; creating or changing
  an upload template (`source: upload`, `ref` = the hash) is, like any template change.
  A template can only name an archive that is stored. Changing an upload template's
  `ref` swaps its files; a built-in starter keeps its ref.
- The same archive uploaded twice is stored once. An archive no template names stays
  stored. shortcut: unused archives are not purged; add a purge when uploads become
  frequent enough to matter.
- A configuration bundle carries an upload template's definition but not its archive
  (D-175): importing it elsewhere needs the same archive uploaded there first, or the
  import reports the `ref` as invalid.

## D-178: Finding collaborators, and {group} through linked groups (§10.1)

- Project owners add collaborators, but the people list (`GET /api/admin/users`) needs
  `users.read`, which owners do not hold. `GET /api/projects/people?q=` answers those
  who may share a project (`projects.collaborators`, or `catalog.projects.manage`) with
  the id and name of active people whose name or sign-in name contains `q` (2 to 100
  characters), at most 20, skipping anyone across an information barrier from the
  asker (§5.9). Nothing else about a person is shown, and `q` must be typed, so it is
  not a directory dump.
- `{group}` in a naming rule is the person's first group, held by hand or through an
  Entra or GitHub link (the same union as everywhere else). It first read hand-added
  members only, which left it empty for nearly everyone.

## D-258: First-day path, persona question and recommendations (§4.2, §29.3)

- **One path:** `learning.Catalogue.Path` builds the first-day path the
  welcome, the Learn page, the Dashboard and the admin previews share:
  `learning.required_tutorials` first ("Required by policy"), then the
  tutorials the person's groups pin (`groups.onboarding_tutorials`, "Pinned by
  <group>"), then every other tutorial written for them that their
  entitlements offer, in learning order with the welcome tour first. Each id
  appears once. A required or pinned id that is not a tutorial, that their
  access does not offer, or that they have passed stays on the preview as
  skipped with that reason (#307); the person sees only what is on it.
- **Who it is for:** audiences come from the persona (developer, or analyst
  for analyst and "other", the path for non-technical staff), owning a group
  (group owner) and holding `access_requests.decide`, `downloads.approve_any`
  or `changes.approve` (approver). Admin, compliance and privacy tutorials
  are always candidates because their `requires` names the permission they
  need. "Features not used yet" reads as "not passed yet": a tutorial leaves
  the path once passed, and the next one moves up.
- **Invitations:** a preview of someone not yet in Iglu has only their
  groups' entitlements, so tutorials gated on data sources or permissions
  appear once they sign in.
- **Persona question (#310):** the welcome asks "What kind of work do you
  do?" only when neither the invitation nor a group sets a persona, and the
  answer (optional) is saved to `users.persona` with the welcome's answer.
  Groups' welcome messages and the invitation's note show in the welcome, and
  the tour is mandatory when the setting or any of the person's groups says.
- **Recommended for you:** the Dashboard shows the first three path tutorials
  and the Learn page the first five, each with its reason and Start.
- **Practice before the start date:** a new global setting,
  `learning.practice_before_start` (default off), lets someone whose access
  has not started use practice igloos; otherwise `POST /api/practice-igloo`
  answers 403 `not_started`. It is global because before the start date the
  person is in no group for a policy to reach.

## D-259: Required training, retakes, overdue notices and data gates (§29.3)

- **Due dates:** a tutorial in `learning.required_tutorials` is due
  `due_days` after the person's first sign-in (`users.created_at`). A pass
  counts while it is of the tutorial's current version (the integer
  `version` is the major version; wording fixes do not bump it) and, with
  `learning.recert_days` above 0, until that many days after it. A pass that
  stops counting is due again `due_days` after Iglu first sees it lapse; that
  date is kept in `training_due` (migration `00122`) so it does not move, and
  is removed at the next pass. A policy naming a tutorial that is not in the
  library requires nothing.
- **Where it shows:** `GET /api/me/onboarding` carries `required` (passed,
  due or overdue, with dates). The Dashboard lists what is due, overdue
  first, with Start; the Learn page lists all of it, passes with their retake
  date. A lapsed pass also returns the tutorial to the first-day path.
- **Notices:** an hourly pass (`learning.Reminders`) tells the person when a
  pass has lapsed (`training.due`), and the person and the owners of their
  groups when training is overdue (`training.overdue`), once per due date
  however many instances run it. Overdue training blocks nothing by itself.
- **Gates:** the data checker's `require_tutorials` condition now reads the
  person's passes that count (`learning.Progress.PassedNow`), so a pass, or a
  lapse, takes effect at the next check with no admin action: attach checks
  run live, and the reconcile that re-checks attachments uses the same
  checker. `GET /api/data-sources` names the gating tutorials with their
  titles and whether the person has passed, and the New igloo dialog shows
  "Complete <title> to unlock." with Start. Gates on firm hosting, team
  templates and collaboration follow (#319).
- **Audit:** a pass of a required tutorial is `tutorial.passed` (version,
  score); a first counting pass of a tutorial a data option needs is
  `tutorial.gate_unlocked` with the sources. Both are written just after the
  progress, not in its transaction (`shortcut:` in `auditPass`).

## D-260: Contextual nudges and What's new tutorials (§29.3)

- **When a chip shows:** "the first time someone opens a feature" is read as
  until the person acts on it: the chip shows while `learning.nudges` is on
  for them, they have not switched nudges off, the feature is not dismissed,
  and its tutorial is offered and never started. Starting the tutorial also
  dismisses it. Showing it once and hiding it on the next visit would hide
  it from someone who never saw it (a page left in a background tab).
- **Storage:** `onboarding_progress.nudges_off` and `nudges_dismissed text[]`
  (migration `00123`), capped at 100 ids by a check; ids match
  `^[a-z0-9]+(-[a-z0-9]+)*$`, at most 40 characters. `PUT /api/me/onboarding`
  takes `nudges_off` and `dismiss_nudge` (the spec's API list also names
  `PUT /api/me/learning`; the persona and nudge choices sit with the rest of
  onboarding in one row, so one endpoint keeps them). `GET` returns `nudges`
  (policy and own choice together), so the page decides nothing itself.
- **Features and tutorials:** new-igloo dialog → first-igloo; Data tab →
  query-demo-data; Hosting → host-web-app; Access requests →
  decide-access-requests; Groups → group-and-policies; Data sources →
  add-data-source; Package registries → package-registries; Live →
  live-console; Settings → per-group-setting. Admin pages show a chip only
  when the person may use the tutorial (its `requires` holds).
- **What's new:** a release note may name a `tutorial`; it is sent only when
  that tutorial is offered to the person, and the card shows "Show me".

## D-261: Tutorial completion report and training in access reviews (§29.3)

- **Rows:** one per group and tutorial that someone in the group has
  started or is required to take; a tutorial nobody touched has no row.
  "Completed" counts passes that still count (current version, within
  `learning.recert_days`), so a lapsed pass shows as not passed; "in
  progress" counts started and not passed; "overdue" counts required and
  overdue. The average is of members' last quiz scores, rounded.
- **Groups:** a member of a nested group counts in every group above it
  (as the Groups page says), and Everyone lists everyone, so the
  organisation-wide figure is one row.
- **Who sees what:** `learning.report` everywhere sees every group; a scope
  to groups covers those groups and the ones under them, a scope to cost
  centres the people in them. Owning a group opens the report for that
  group (spec: "group owners see their own group") through the same admin
  gate as Groups. Reading or downloading is audited as `learning.report`.
- **Access reviews:** each item about a person carries `training` (required,
  passed, overdue) when their policies require any; invitations never
  signed in have none. Standing is worked out per person when the review
  is read (a `shortcut:` notes the per-person entitlements).

## D-262: Custom tutorials (§29.3 authoring)

- **Format:** a custom tutorial is the built-in YAML format sent as JSON
  (`TutorialDocument`), parsed by the same strict parser, so the editor,
  the files in `tutorials/` and config bundles share one shape. Stored in
  `custom_tutorials` (migration `00124`); the library people see is the
  built-ins plus every custom tutorial that parses.
- **Publishing:** saving publishes. There are no drafts on the server: the
  editor previews before saving, and with `learning.publish_needs_approval`
  the save waits as a change request (spec: four-eyes), even where change
  approval is otherwise off (`always`; a `when` that lets a request through
  now skips `always`, so the setting decides). Each publish is an object
  version (§13.2) and can be rolled back; a roll back keeps the old
  document's `version`, so going back does not make training due again.
- **Built-ins:** read with answers to be duplicated under a new id; editing
  or deleting one is refused (409 `builtin`) so upgrades can update them.
  An id a built-in or another tutorial has is refused (409 `id_taken`).
- **Deleting:** refused (409 `in_use`) while a policy's
  `learning.required_tutorials` or a data rule's `require_tutorials` names
  it, or another tutorial lists it as a prerequisite, since a policy naming
  a missing tutorial quietly requires nothing. Progress is kept.
- **Concurrency:** `revision` from the read must match on change (409
  `stale`), as the other catalogues do with `version`; `version` in the
  document is the tutorial's major version.


## D-263: Tutorial editor (§29.3 authoring UI)

- **Where:** Admin → Learning → Tutorials lists your tutorials and the
  built-ins. Built-ins open read-only with **Duplicate to change it**; the
  editor covers every field of the format (about, audience, prerequisites,
  practice igloo, "offered when", pass mark, steps with markdown text, page,
  target, words for where, "shown when", "done when" event and values, and
  a quiz builder) and checks it before sending, the server checking again.
- **Picking an element:** spec asks for "a picker that lets the admin click
  an element in the real UI". The app sends `frame-ancestors 'none'` and
  `X-Frame-Options: DENY`, so an iframe picker would mean relaxing
  clickjacking protection. Instead the editor keeps the draft in
  `sessionStorage`, opens the step's page in the app itself in pick mode
  (a bar at the top; the next click on an element with a `data-tour` id is
  taken, not acted on; or choose from the page's ids; Esc cancels), and
  comes back to the editor with the target filled in. Only `data-tour` ids
  can be picked, so targets survive restyling.
- **Preview:** the step card is shown beside the form as a chosen persona
  would see it; audience and "offered when" are shown as words.
- **Saving:** saving publishes (D-262). When a change waits for approval the
  editor says so and links to the request; step-up is asked for and the
  draft kept across it.

## D-264: Tutorial images and tutorials in configuration bundles (§29.3)

- **Images:** uploaded as raw bytes to `POST /api/admin/tutorial-images`
  (`learning.manage`), at most 2 MB, kept in `tutorial_images` (migration
  `00125`) and named by their SHA-256, so the same picture is stored once
  and a bundle can carry it under the same name. The type is read from the
  bytes, never the uploader's word, and only PNG, JPEG, GIF and WebP are
  kept: an SVG can carry script. `GET /api/tutorial-images/{id}` serves them
  to anyone signed in with that type, `nosniff`, a `default-src 'none';
  sandbox` policy and a long private cache (the name never changes).
  *Amended by D-189: an upload is drawn again, and that is what is kept and named.*
- **In a step:** `image` names the picture and `image_alt` says what it
  shows (required with an image, so the picture is never the only way to
  learn the step). Publishing refuses a step whose image was not uploaded.
  The upload itself is not governed: it changes no tutorial; publishing one
  that shows it is.
- **Bundles:** kind `tutorials` holds `tutorials/<id>` (the document with
  answers) and `tutorial-images/<sha256>` (type and base64), one file per
  image so the 8 MB file limit holds. Import checks each image against its
  name, publishes tutorials through their routes after their prerequisites,
  and keep-both copies follow each other's new ids. Mirror mode never deletes
  images. Required-training assignments live in policies and travel with
  them, so they need no kind of their own.

## D-265: Admin first-run setup wizard (§29.3)

- **Where:** Admin → Setup (`/admin/setup`, `settings.manage`). Every admin
  page shows "Setup: 6 of 8 done · Continue setup" until all eight steps are
  done; there is no separate Admin home page, so the card sits where the
  admin warnings do. On a fresh install (nothing recorded) the wizard opens
  itself once per browser for the first admin who reaches an admin page.
- **Done means seen done where Iglu can see it:** a sign-in with every
  enabled provider (step 1), a passing DNS and TLS test of the current web
  zone (4), an applied import or groups in place (5), `MIN_ADMINS` admins and
  two or more approvers (6), a current template (7). Network verification
  (2: `scripts/verify-network.sh` runs on a host), storage encryption (3)
  and the security review (8) need a person to confirm them, audited.
  Storage encryption checks are §18 (P2); until they land the step is a
  confirmed checklist item, and it will read the host check then.
- **Skipping:** any step not done can be skipped; it stays flagged
  ("Skipped") and counts as not done, and the card stays.
- **Web zone test:** looks up a random name under the zone (only the
  wildcard record answers it) and opens TLS to it on 443, verifying the
  certificate and name against the server's trusted roots, where the firm's
  internal CA is installed. Mock mode reports a pass without looking.
- **Starter set:** built as a configuration bundle signed with Iglu's own key
  ("Developers" and "Analysts" groups owned by the admin, each with a modest
  grant policy; Everyone keeps no access, which is its state until a policy
  grants something) and validated like an upload, so applying it is the
  ordinary import with its diff, step-up and change approval.
- **Demo data:** the wizard offers to register `demo-market-data` (D-255)
  with the admin as owner through the data source route, so a fresh install
  gets the tutorials' database without mock mode.

## D-266: In-workspace tutorials report progress (§29.3)

- **Walkthroughs are fixed:** `vscode-start` (terminal, git, data, site,
  help), `jupyter-start` and `rstudio-start` (basics, demo-data, charting,
  schedule, share), listed in `internal/learning/workspace.go`. Clients and
  Iglu share these ids; Iglu refuses any other step.
- **Reporting:** an in-igloo client posts `{walkthrough, step}` to the
  agent's socket (`POST /v1/tutorial-event`); the agent relays it with its
  token to `POST /internal/tutorial-events`, which checks the caller's
  address and token like every internal route and audits
  `tutorial.workspace_step` as the igloo's owner. Learn reads the steps from
  the audit log, so no new table. Only steps are reported, never file
  contents or code.
- **VS Code:** steps tick through `onContext:iglu.tutorial.<step>` completion
  events, which the extension sets when the person really does the step: a
  terminal opens; a new commit reaches its upstream (the built-in git
  extension's API v1, `Repository.state.HEAD.commit/upstream/ahead`, checked
  against `extensions/git/src/api/git.d.ts`); a data snippet is inserted or
  copied; the igloo has a named site; an Iglu view is shown. Each step is
  reported once per editor profile (`globalState`).
- **JupyterLab and RStudio:** the agent embeds five notebooks and five R
  Markdown files and writes `~/tutorials` on every start (the apps push
  follows each start), for the apps the igloo has. The folder and files are
  root's (0755, 0644): people read and copy them but cannot change them, and
  root never writes into a folder dev controls. Anything else found at
  `~/tutorials` is moved aside as `tutorials.moved-<time>`, never deleted.
  Each file ends with a cell that ticks its step: `%iglu done <step>` (the
  JupyterLab extension's magic) or `igluaddin::tutorial_done("<step>")`.
- **JupyterLab's root is now `/home/dev`** with `preferred_dir` `work`, so
  the file browser still opens in work and `tutorials` sits beside it
  (jupyter_server `ContentsManager.preferred_dir`). Hidden files stay hidden.
- **R data access:** `igluaddin::data_connect(source)` gets the credential
  from `iglu-data get` and connects with DBI and odbc through the source's
  ODBC data source. shortcut: it needs those R packages in the template.
- **Learn** gains "In your igloo": each walkthrough for an app the person's
  policies grant (`workspace.apps`), or one with steps already done, with
  its steps ticked and where to open it.
- **Windows desktops** ("Start here" shortcut, §12.18) are P2: issue #321.

## D-267: The data-tour check (§29.3, §33)

- Two Go tests, both in `go test ./...` and so in `make test` and CI:
  `internal/learning` reads `web/src` for literal `data-tour="…"` ids (fast,
  runs without a build), and `internal/webui` reads the embedded, built
  bundle, which is what the spec asks for: "every built-in tutorial's
  targets exist as data-tour ids in the built frontend".
- Targets must be literal ids. Templated ids (`learn-start-${id}`) stay
  usable on pages but a built-in tutorial cannot point at them, so the
  check never guesses what a template expands to.
- The bundle test skips when the app is not built, except under `CI`,
  where a missing build fails it. It also fails if it finds fewer than 100
  ids, so a change in how the bundler writes the attribute cannot make it
  pass by finding nothing.
- Custom tutorials pick their targets from the live page (D-263), so they
  cannot name a missing id when written; a later UI change can still
  orphan one, which the player shows as "Take me back to this step".

## D-466: One nightly privacy purge owns every retention period (§21.1)

- **One job, one report.** `internal/privacy` runs once a day from `privacy.purge_hour`
  (UTC). Claiming the day's row in `privacy_purge_runs` picks the instance. It replaces
  the per-package prunes (platform logs hourly at 7 days, egress usage at 395 days, data
  usage and credential issuances at 25 months), so the settings, not constants, decide.
- **Audit events** are purged by the same job: it verifies the chain and purges only a
  whole one, as before. `AUDIT_RETENTION_DAYS` became the seed of
  `privacy.retention_audit_days` (spec §5.7: every upper-case name but the bootstrap list
  is a setting). The 03:00 check stays and only verifies.
- **Mapping data types to tables.** "Egress and edge logs": the hosting edge's
  `site_request_hours` and `site_viewers`. `egress_usage` is the metering record that AI
  usage (D-457) and metering (§14) read, so it follows "usage hourly" (25 months, which
  keeps the 395 days those reports need), with `data_usage` and `data_credential_issues`.
  Command events, session recordings and download and ticket metadata have settings now
  and report `not stored yet`; the rows that build their stores add their purge.
- **Viewer users** are accounts with no igloos, group memberships or user role
  assignments. Activity is the latest of creation, last sign-in and last site visit.
- **Pseudonymisation delay** defaults to 30 days after `identity.suspended_delete_days`.
  A suspended person is deleted only once their igloos are gone. Deleting the user
  cascades to the data key, which crypto-shreds their audit entries.
- **Legal hold** is on igloos, so the purge skips rows tied to a held igloo and every
  row about a person who owns one. Break-glass accounts and group owners are never
  deleted (their foreign keys refuse it, and both need a person to act).
- **Batches:** 5,000 rows, at most 200 batches per kind per night.

## D-467: A subject access export is one zip, built from one query (§21.1)

- **Shape.** `GET /api/admin/users/{user}/personal-data` (`privacy.manage`) answers with
  a zip of `export.json` and `summary.html`. One SQL query (`PersonalData`) gathers every
  section as JSON: profile, identities, groups and groups owned, roles, sessions, igloos,
  access, change and data-access requests the person made or decided, data grants, daily
  egress and data usage, notifications, hosted sites and sites visited. Audit events where
  they acted or were the target are read through the audit log, so their personal fields
  are opened (or show a former user).
- **The summary** is the same data as one escaped HTML table per section, with no
  scripts or outside resources, so it opens safely anywhere.
- **Command events and recordings** are not stored yet (command audit and recording are
  P2). The bundle's `not_included` says so; the command auditor's co-approval comes with
  the store that needs it. A person's own download says command logs are never included.
- **Delivery.** The download staging store comes with download approval (row 15, PR #300),
  not merged yet, so the zip is streamed directly to the officer and audited first
  (`privacy.export`, with the number of audit events). Moving it to staging is
  [#314](https://github.com/mchrisgm/iglu-code/issues/314).
- **Admins are not privacy officers.** `privacy.manage` stays with `privacy_officer`, as
  the built-in roles already had it.

## D-468: Erasure is blocked, then finished in the background (§21.1)

- **Blockers** are an igloo on legal hold, one under investigation (quarantined; Iglu has
  no other investigation record), one in use (any state but stopped, saved, error or
  deleting: the owner or an admin saves, transfers or stops it first, which is the spec's
  "save and transfer options"), the break-glass account and groups the person owns (the
  database refuses to delete either). Erase answers 409 `blocked` with the list.
- **Then** it suspends the person (the same minimum-admin rules as a hand suspension),
  records the request (`privacy_erasures`, `privacy.erase.request`) and starts deleting
  their igloos. Igloo deletion is asynchronous, so a worker every five minutes finishes
  erasures whose igloos are gone: in one transaction it deletes the account (cascading to
  identities, sessions, memberships, notifications, personal secrets, data requests and
  grants, sites, site visits and the data key), deletes user role assignments, and writes
  the certificate as `privacy.erase`. The certificate lists what was deleted and what was
  kept under a retention obligation (the pseudonymised audit log; usage counts that keep
  only the bare user id). It is also kept in `privacy_erasures` for Admin → Privacy.
- **Not governed by change approval:** erasure is outside §13.1's scope, and a person's
  legal request should not wait on a second approver; blockers and the audited
  certificate are the controls. Nobody can erase themselves.

## D-469: My data reads the export, and admins' reach is stated, not inferred (§21.1)

- `GET /api/me/data` counts the records of each kind from the same query as a subject
  access export, so the page and the download can never disagree. `GET /api/me/data/export`
  is that download with `self` (no command logs, ever), audited as `privacy.export` with
  `self: true`.
- **Monitoring per igloo** comes from the igloo's own settings snapshot
  (`audit.command_audit`, `audit.session_recording`) and the count of
  `workspace_logs.open` events on it. Live-console visibility is a fact for every igloo
  (people with `ops.live.view` see its state and resource use), so the page states it
  once rather than per igloo.
- `GET /api/admin/privacy/purges` (`privacy.manage`) shows the last 30 purge reports
  beside the retention periods now set.

## D-470: The personal data inventory is generated, and every table must be classified (§21.1)

- "Generated in part from a `personal_data` annotation on registry and schema
  definitions": settings carry `PersonalData` in the registry (today only
  `features.download_approval`, whose approvers can be `user:<UPN>`); a registry test fails
  when a setting that accepts `user:` is not marked. Tables are annotated in
  `internal/privacy/inventory.go` (what each holds, purpose, source, retention), because
  goose SQL has no place for structured annotations; a test against a migrated database
  fails when a table is in neither `Tables` nor `Impersonal`.
- `docs/privacy.md` is written by `go generate` (`internal/privacy/gen`), checked by a test
  and by `make lint`, and holds the logs outside the database, the records retention map
  (with empty columns for the firm's references and confirmation) and a DPIA template.
- A table holding only "who changed it" ids counts as personal: an id is personal data
  until the person is erased.
- Sent-reminder keys hold ids of people's grants and secrets, and were never dropped; the
  purge now drops them with notifications.

## D-471: Owning a project blocks erasure, like owning a group (§21.1)

- Row 18's `projects.owner_id` references `users` with no `ON DELETE`, so deleting a
  project owner would fail. Erasure lists `project_owner` as a blocker, and the nightly
  purge never picks a project owner as an inactive viewer.
- Making the column nullable would change row 18's code and leave projects without an
  owner; handing the project to the privacy officer would be wrong. Projects need an
  owner transfer, tracked as [#317](https://github.com/mchrisgm/iglu-code/issues/317).
- The export and My data gain a `projects` section: projects the person owns or works on.
- Row 18's other tables are classified in the inventory: members, linked repositories,
  setups and uploaded starters hold people; naming rules, locations and starters do not.

## D-507: Download records follow the privacy rules (§16.2, §21.1)

- Download approval and privacy were built in parallel and meet here.
  `privacy.retention_downloads_days` now purges `download_requests` whose files are
  gone, skipping legal holds; download tickets stay "not stored yet" until ticketing.
- Erasing a person deletes their download requests, staged files first through the
  downloads service, and their decisions on other people's requests
  (`ON DELETE CASCADE` on `requester_id` and `approver_id`, matching access requests).
  The audit log keeps both, pseudonymised. `approver_id` is part of the decisions' key,
  so it cannot become NULL the way `decided_by` columns do elsewhere.
- Subject access exports and My data show the person's requests and decisions.

## D-508: Live console sessions, data and site counts (§19.5)

- Browser sessions are the workspace WebSockets open on this Iglu instance, one per igloo
  and app since its earliest socket. Only the owner's cookie opens a workspace, so the
  person shown is the owner. Two tabs on the same app read as one session.
  `shortcut:` in `workspace.OpenSessions`; tell tabs apart once the console kills sessions.
- "Live connection counts" for data sources are the broker's connections counted this
  hour (`data_usage`), and site rates are this hour's requests and errors (≥ 500) from
  `site_request_hours`. Both are hourly rows already kept for metering; a per-second
  count would need a new counter for a number that changes slowly.
- The access-log tail in the drawer is the last 20 requests from the edge's in-memory log
  (paths only), and needs `ops.logs.read`, as the Edge log source does. The rest of the
  drawer needs `ops.live.view` for the owner (`GET /api/admin/igloos/{id}/live`).
- Site chips open the site's address with the admin's own viewer rights; "Inspect as
  admin" and "Revoke" in the drawer reuse Admin → Hosting's dialogs and endpoints. Legal
  hold reuses the Operations endpoints, so removing one still waits for a second admin.
- Jobs, SSH/tunnel/desktop/collaboration sessions, alerts, GPU utilisation and support
  access wait for their features (#322).

## D-509: The installable app's worker, icons and update check (§29.4)

- The service worker is written by a small Vite plugin, not `vite-plugin-pwa`/Workbox.
  The plugin lists the build's hashed scripts, styles and fonts, plus the icons and
  offline page, and derives a version from them. That is about 20 lines, against a
  dependency tree for features we would switch off.
- Shell files are served from the cache first. Page navigations go to the network and get
  the offline page only when the network fails. `index.html` is not cached, so a page
  never starts with a stale release or data. `/api`, `/auth` and path-mode workspaces
  under `/w/` are never touched, and other origins are outside its scope.
- New releases: the worker waits after installing. The page offers **Reload**, which asks
  it to take over and then reloads once. Pages check on load and every 30 minutes.
- Sign-out deletes the `iglu-` caches and unregisters the worker, which go beyond
  "caches are cleared". The next page load registers it again.
- Icons are drawn from the inline igloo mark on navy by `web/scripts/icons.mjs` (Playwright
  renders the SVGs) and committed: 192, 512, maskable 512 (mark inside the 80% safe
  zone), and a 180 px Apple touch icon.
- The rest of the e2e suite blocks service workers (`serviceWorkers: 'block'`), so the
  worker can't answer requests out of `page.route`'s sight. `pwa.spec.ts` lets it run.
  Its update test uses a stand-in worker container, because the browser fetches a worker
  script beyond Playwright's routing and one server binary can't stage a deploy.

## D-268: The agent reaches dev's folders only through an os.Root (§31, #320)

- iglu-agent runs as root, and dev controls every name under `/home/dev`. Files the agent
  writes or removes there (`~/data/README.md`, `~/.iglu/data/*`, the Gradle init script)
  now go through an `os.Root` opened on the home: a link dev plants can lead a write, a
  removal or a change of owner only to somewhere else inside the home, never to `/etc`.
- Replacing a file there writes a new file with a random name, opened `O_EXCL`, and
  renames it into place, so a link at the file's name or at a fixed temporary name is
  replaced, never followed. Folders the agent makes for dev are made and given to dev
  inside the root, and one already there must be a real folder.
- The work folder (clone and restore) is given to dev with `Lchown` after checking it is a
  real folder, and a restore unpacks through an `os.Root` on it, so a link swapped in
  mid-restore stays inside. Secrets in dev-owned tmpfs folders get their owner through the
  open file (`fchown`), not by name.
- An igloo with no `/home/dev` now fails a data or package apply instead of skipping the
  home's files: every template has the home, so a missing one is a broken image.

## D-179: The P1 close: what was fixed, what became issues, and why P1 stays open (§31, §33)

- The close audit was stopped early to save model usage (the owner's call, 2026-12-21).
  It read 8 of 11 code areas and 14 of 18 spec parts. The areas not read and the findings
  nobody double-checked are one issue (#371), so the gap is a tracked task, not a guess.
- Only findings a second reader confirmed were fixed in the close, plus one more that a
  failing test confirmed (backups on a reused container number). The other must-fix
  findings are claims until traced, so each got its own issue (#328 to #348) instead of a
  fix written on trust. P1 is therefore not closed: STATUS says so, and the tier closes
  when those issues are fixed or closed with the reason.
- Information barriers now also stand between a project's owner and a new collaborator,
  a hosted site's owner and a viewer, and a download's requester and its approvers
  (§5.9). Where no session is at hand (site views, approver routing), a person counts as
  exempt when they hold `barriers.exempt` at all, switched on or not. Naming a barred
  viewer and listing a request to an approver barred since are still possible (#372).
- A data source's "Barrier side" stays a label. The form and the guide said it blocked
  access; they now say it does not. Enforcing it needs a rule for which barrier side a
  free-text label means, so it is an issue (#327), not a quick fix. (Enforced since
  D-183.)
- A limit in a data rule reaches restricted sources by class, type or tag. Only rules
  need a restricted source named by slug (§8.3); a ceiling that skipped them capped
  nothing.
- A restrict policy or ceiling sets a part of a fieldwise setting when 0 or missing means
  unlimited for that part (`ZeroIsUnlimited`), even if no grant set it. Otherwise the cap
  fails open. For every other part a cap still never adds what no grant gave.
- A merge meets the checks for joining a group: roles the actor could not give by hand,
  and barriers over both people's groups together. Nobody merges someone into
  themselves; another admin has to.
- An approver cannot approve a role for a group they are in (Iglu group or Entra group),
  as §4.1 says. Roles reached through a group link, a parent group or a membership
  approval are not checked yet (#372).
- An igloo's backups are the ones made after it was created. Proxmox keeps a deleted
  container's backups under its number and Iglu reuses numbers, so the number alone is
  not ownership. Matching by igloo id, and what Delete does with old backups, is #338.
  (Delete removes them since D-185.)
- A download opens its staged files before it spends the link. Staged files live on the
  instance that staged them, so several instances need the staging folder on shared
  storage; `docs/admin/downloads.md` says so.
- Audit events and the notice after a download decision are written on a context that
  does not follow the caller's cancellation: a dropped connection must not lose them.
- Pages load when first opened (the first script went from 300 kB to 138 kB gzip). A
  page whose script is gone after an upgrade shows "This page didn't load" with Try
  again, which reloads, instead of a blank screen.

## D-180: The agent and what dev can put in its own home (§31)

Row 32 traced the audit's must-fix findings one by one (#327 to #348). All of them were
real. D-180 to D-186 record what the fixes decided.

- The agent runs as root and `dev` owns `/home/dev`, so every path under it is input. The
  agent reaches the site folder, `~/work`, a clone target and a restore target through an
  `os.Root` opened on the home, and opens a target before any slow step (git, a
  download), so a folder swapped for a link later changes nothing.
- An absolute link at the site folder or at `~/work` is refused even when it points back
  into the home. A relative link inside the home still works. Telling the two apart by
  where the link ends would need the path walked by hand, which is the thing `os.Root`
  is there to avoid.
- `os.Root` stops links but not named pipes. A file `dev` could have replaced is opened
  without waiting and used only if it is a regular file. This covers the hook spool, the
  files apply-config and apply-data write, the locked override files and the work
  archive.
- Locking tool overrides (`~/.pip` and the like) replaces a plain file or an outside link
  that sits where a folder goes. An error on one entry is kept and the others are still
  locked: one bad path must not switch the lock off for every tool.
- The work archive leaves out a file that vanishes during the walk and carries on. A
  folder swapped for a link that leads out ends the stream with an error, so a move
  fails instead of copying root's files.
- Not done: disk usage and version pins still read `~/work` by path as root. They leak
  names, sizes and version-looking first lines only (#353).

## D-181: Data rules cap sites, and a halt closes open sockets (§8.3, §15.2, §24.3)

- `max_site_exposure` works both ways. A source cannot be attached or used while the
  igloo has a live site wider than its rule allows, and a site is capped at what the
  attached sources' rules allow. The site keeps the exposure its owner chose; the cap is
  read at each request, and the API gives the reason in the spec's words ("Capped at
  Iglu users because trades-prod is attached.").
- The cap is the widest level at which some rule still lets the person use the source.
  If no rule does right now (outside its hours), the narrowest cap among the person's
  rules stands, so a site does not widen for the hours the source is closed.
- Detaching a source lifts the cap, although its data may still be in the igloo or in a
  published snapshot. Tracking where data went is outside what Iglu can see (#354).
- Quarantine and a network cut close open workspace sockets within 30 seconds (the
  workspace re-reads the igloo) and site sockets within a minute (the edge's tick), and
  the edge serves no request to a cut igloo. Only these two states close sockets: an
  autosave, a save point, a clone and patching hold a running igloo in another status for
  a while, and dropping editors at each would be a regression. A stopped igloo ends its
  own connections.
- Not done: a long HTTP response already in flight is not cut, the SSH relay and
  collaboration channels were not checked (#354), and flushing the node's connection
  table on a cut is still the spec gap in #359. *Amended by D-191: responses in flight
  are cut. D-934 cuts the connections of collaboration guests too.*

## D-182: Failed actions, stuck igloos and idle time (§12.1, §12.2, §12.5)

- A failure that leaves the igloo as it was is not an error state. A failed save point,
  autosave, save-point delete or language upgrade leaves the igloo `running` (or
  `stopped`, when its container had already shut down cleanly), records `action.failed`
  and tells the owner.
- **Retry** on an igloo in `error` is Stop allowed from `error`, with no new endpoint. It
  shuts down what still runs and ends in `stopped`, from where Start works. It is
  refused for a quarantined igloo, and for one with no base save point: that one never
  finished building and may have no firewall yet, so Delete is its only way out. The
  spec's Retry of a failed build (§12.2) is still not built (#355).
- Stuck igloos are failed by the reconcile pass, every minute, not only at startup. The
  limit is the longest single step plus a minute: 21 minutes without progress (an action
  may take 15, installing languages 20). Each build step, each cloned repository and
  copy progress restart the timer. An enrolled igloo waiting for a worker is not stuck.
- A failure is written on a context that outlives the work's own, so a deploy in the
  middle of a build marks the igloo `error` at once instead of leaving it for recovery.
- Idle time counts from `last_active_at` alone. A start sets it; coming back from
  `saving` does not, or autosaves more frequent than the idle limit would keep an unused
  igloo up for ever. There is no migration: at upgrade a running igloo nobody has used
  since its last start may be stopped as idle on the first pass. CHANGELOG says so.
- Editing a practice igloo is checked against the practice limits, as create and the
  reconcile loop already were.

## D-183: A data source's barrier side is enforced (§5.9)

- `barrier_side` holds a group's id. The source is on that group's side of every enabled
  barrier that has the group, or a group above it, on a side. A person on the other
  side, or on both sides, is never entitled to the source: it is not listed, and a
  request, a decision, a grant, an attachment and a credential are refused (`barred`).
  A running igloo loses it at the next reconcile and a bound drive is closed.
- Approved crossings and `barriers.exempt` do not lift this. A crossing lets two people
  work together; it does not move data to the other side, and an exemption held by an
  admin must not open every sided source to them.
- Only the igloo owner's side is checked. The approver's side does not matter: approving
  is not access.
- Create and change refuse a side that is not an existing group's id. Older free-text
  values count as no side, are shown as such in the form, and get no migration: nobody
  can know which group a label meant. CHANGELOG tells admins to choose a group.
- Bundles carry the side as a group slug, like the steward group. A side with no
  matching group fails the import, because dropping it would open the source.
- A group that is a source's side cannot be deleted (409 `is_side`), as for a group a
  barrier names. The column has no foreign key, since it also holds the old free text.
- Not done: a credential already inside a running igloo lasts until it expires, though
  the route closes at the next reconcile; shared igloos are checked on the owner only
  (#350). *Amended by D-188: the cached credential is dropped at the next reconcile
  that reaches the agent, and igloos are not shared yet.*

## D-184: Admission for restores and races, the team queue, and igloos in error that still run (§5.8, §12.9, §15.1, §15.2)

- A restore in place and recovery from a backup end in a start, so they pass admission
  like a start (amends D-245). When there is no room they are refused (`no_capacity`),
  not queued: a queued restore would hold a half-replaced container. An igloo that was
  running already counts and is not checked again.
- Every action locks the igloo's row and re-reads its status before admission, so two
  starts at once cannot both be admitted. The order is always row, then quota, the same
  as the waiting room uses.
- A new request waits while an earlier one of its team waits for a pool up its chain.
  D-236 already said so; the team check now does what the cluster check did. A waiting
  request too big to ever fit holds back the team's new starts until it times out (#376).
- The emergency stop also stops the container of an igloo in `error` (amends D-325).
  The igloo stays in `error` and gets no save point: its state is not known to be sound.
- Quarantine asks Proxmox whether the container of an igloo in `error` runs, stops it,
  and records secrets as cleared only when the agent said so (amends D-326).
- A container whose node is offline reports no state and counts as not running. Iglu
  cannot stop it anyway; recovery deals with the node.

## D-185: An igloo's backups go with it (§15.3)

- Delete removes every backup filed under the igloo's container id on `backup.storage`
  before it deletes the container. Proxmox keeps them otherwise, Iglu gives the id to a
  later igloo, and the API token may only touch a backup while its container exists in
  the pool. If one cannot be removed (protected, storage down) the delete fails, the
  container is kept and the igloo ends in `error`; deleting again finishes the job. The
  id is free only when nothing is filed under it.
- Checked against the Proxmox API schema and `PVE::Storage::check_volume_access`
  (2026-12-21): `DELETE /nodes/{node}/storage/{storage}/content/{volume}` answers with a
  task id or with nothing when it is done at once, and needs `Datastore.Allocate`, or
  `Datastore.AllocateSpace` with `VM.Backup` on the owning guest. Seeing and restoring a
  backup need that same pair, and the listing silently leaves out what the token may not
  touch. The role had no `VM.Backup`, so on a real cluster Iglu saw no backups at all.
  The role now holds it, and the script can be run again on an existing install.
- The created-at filter stays as a second line of defence, for backups left from before
  this change or on a storage that was the backup storage earlier.
- Delete is refused (409 `in_use`) while a new igloo made with "Restore as new igloo" is
  still waiting to be built from one of the backups. Someone at their limit will delete
  the old igloo to make room, and the backup is all the new one has.
- Admin Destroy, the deletion of long-suspended people's igloos and practice expiry use
  the same path, so they remove backups too. Legal hold still blocks all of them.
- Not done: an install that upgrades without running the script again lists no backups,
  so its deletes leave them behind; a backup that finishes between the listing and the
  container delete is left too. Both are hidden from a later igloo by the filter (#355).

## D-186: Reconcile without the agent, data files after a reset, and traffic counted once (§8.6, §8.7, §12.5)

- The agent runs in the igloo, where its owner can make it fail. A failed agent step
  stops only the agent's own steps in the reconcile pass. The firewall, drive holds and
  the clean-up of `iglu_services` still run, so taking data away works on an igloo whose
  agent does not answer. Only a failure before an igloo's data addresses are known makes
  the pass add-only (amends D-170 6f2). The agent's error is still logged.
- Data files are sent again after every change of an igloo's status, because a reset or
  a restore puts back a disk without them (amends D-170 6f3). An autosave sends them
  once more too, which costs one call and changes nothing.
- The gateway counters as last read live in `data_flow_reads`, by node, and are written
  in the same transaction as the usage they lead to (replaces the in-memory read of
  D-170 6i2). Every Iglu instance counts on from the same place, and a restart loses
  nothing. A node not read in a pass (no igloo runs there) keeps its rows, since the
  gateway keeps its counters for three hours: an igloo that stops and starts again is
  not counted twice. Rows go when the node has no igloo left.
- With nothing on record, a server's first read only sets where counting begins. The
  counters may be older than Iglu's record of them (an upgrade). The cost: a first flow
  that began while the server was down loses what it sent before that read.
- Not done: the hash of sent data files is still per instance, so with several servers
  a file can be sent once more than needed; a slow language rollout can still delay one
  pass's firewall step, though it no longer skips it (#355). *Amended by D-192: the hash
  is on the igloo's row, and the patch is the pass's last step for an igloo.*

## D-187: Scoped roles on igloos and sites, the break-glass account, and whose name a person carries (§4, §4.1, §4.2, §13)

- The admin guard resolves a site (`{site}` in the path) to its owner's part of the firm,
  as it does a person and an igloo. The site handlers check no owner themselves, so this
  is the only scope check they get. The live console's row actions (details, processes,
  workspace logs, message the owner) take an igloo by `{id}` and check its owner in the
  handler; the guard lets any holder with some reach through to that check, as it does
  for the live stream.
- Messaging an igloo's owner needs no fresh sign-in. D-312 said so; the guard asked for
  one anyway.
- The break-glass account cannot be suspended (409 `conflict`). Suspended, it took the
  one-time password and then had no session, so the emergency way in was gone exactly
  when the sign-in provider was down. `iglu-admin breakglass enable` reinstates an
  account suspended before this, and now alerts the admins before it writes the audit
  event, so a failed audit write cannot leave the account on with nobody told.
- A person with a Microsoft account keeps its name and e-mail when they sign in with
  GitHub. A GitHub profile is whatever the person types, and audit records and notices
  name people by these two columns. Someone with GitHub alone is still named by GitHub,
  and follows its changes (amends D-024).
- Check access asks about the target's cost centre and groups, which is what the real
  request is checked against. It used the cost centre alone, so it said Denied where a
  role limited to a group allows the action.
- Changing or revoking an invitation acts on the whole of it. A helper whose role covers
  only some groups may do either only when the invitation holds no role and no group
  outside theirs (403 otherwise). They can still see it.
- The list of all sites shows a scoped role the sites it may act on, and the user list and
  the invitations page offer only what the server would allow (#376).

## D-188: Session-only data passwords, S3 roles, naming, and deleting a data source (§8.1 to §8.6, §10.1, §5.9)

- **A data password kept for the session only lives in an unlogged Postgres table**
  (`data_session_credentials`, migration `00065`), sealed like a stored one and tied to
  the session row, so it goes at sign-out, revocation and the session sweep, and is not
  issued once the session has expired. §8.2 says it stays "in memory"; §15.3 runs two or
  more servers that are "stateless apart from Postgres". One server's memory met the
  first and broke the second: another server answered `no_credential`, or kept issuing a
  password the person had removed. A row in `data_credentials` would meet the second and
  break the first, since it reaches the WAL archive, the base backups and the replicas.
  An unlogged table is never written to the WAL, so it reaches none of them, and it is
  emptied after a database crash or a failover, when people enter the password again.
  A `pg_dump` does include it: pass `--no-unlogged-table-data`. Replaces D-170 6g1.
- Read mode on an S3 source with a role sends STS a session policy: list the bucket,
  read objects under the prefix. A session policy can only narrow a role, so read is
  now enforced by Iglu whatever the role allows (§8.6). Listing is not held to the
  prefix, because Test connection's `HEAD bucket` names none.
- S3 sources are the internal, S3-compatible kind of §8.1 (MinIO, Ceph): the endpoint is
  required and STS is asked at that endpoint. AWS itself, whose STS has an address of its
  own, is not supported; the `sts.amazonaws.com` branches in `sts.go` cannot be reached.
- The STS call uses the checked client of Test connection: it dials only addresses in
  `DATA_ALLOWED_CIDRS`, checked on the address dialled, follows no redirect and does not
  use `HTTPS_PROXY`.
- Under a locked naming rule a sent name counts as generated when it is one of the next
  99 names the rule would suggest. Before, the suggested next number was refused as an
  edit, so a taken name was a dead end. A person can skip numbers this way; every name
  still follows the rule.
- Once the provider has been asked to make a repository, the writes that record it no
  longer follow the request's cancellation, and the setup row is saved (team step
  failed) before the team is added, so Retry has a row to read after a dropped request
  or a crash. Not done: if the database write that links the repository fails, there is
  no setup row, and the owner links the repository by hand.
- A data source with an attachment, a live grant or a pending request cannot be deleted
  (409 `in_use`): disable it. Not done: once nothing is live, deleting still takes the
  old requests, grants, issue records and usage with it; the audit log keeps the trace.
  Keeping them needs a source that can be retired without being deleted (#376).
- A request goes through the rule that covers the asked mode and folders and then needs
  the least approval, then allows the longest grant. It was tied to the widest rule.
- `git archive` puts a `pax_global_header` entry first; the upload check and the agent
  both skip it. Igloos need the new agent for a starter made that way.
- A source that changes state in an igloo has its data files sent again, since the agent
  drops a cached credential as it takes them. A source already in error was out of the
  files, so barring it sent nothing and a credential cached meanwhile lasted up to eight
  hours (amends D-183). What cannot be taken back: a value a process already copied, and
  passwords that do not expire (Key Vault service passwords, personal passwords). Those
  need rotating at the source.
- `barriers.exempt` says in its description that it does not open data sources that
  have a barrier side.
- Igloos are not shared yet (`sharing.*` are policy fields only). When sharing is built
  it must check the viewer's barrier side, not only the owner's.

## D-189: Download approvers, tutorials that could not appear, long notices, and uploaded images (§16.2, §22, §29.3, §31)

- A `group:<id>` approver means the group's members however they belong: added by hand,
  or through a linked Entra group or GitHub team. Only hand-added members were asked.
- A download request is refused at once (409 `no_approvers`) when the rules resolve to
  fewer people than the approvals it needs. It used to wait 72 hours and expire.
- A tutorial's `requires` must be a rule that can be true. Two built-in ones named an
  enum field alone and were never offered; a test now holds every built-in tutorial to
  that, and every action the activity map waits for to one the code writes. Saving a
  tutorial tries each expression against the policy defaults, so one that names an enum
  field alone is refused (#376).
- A notice's title is cut to 200 characters and its body to 2,000, with "…". A long
  download reason broke the table's length check, so no approver was told.
- **An uploaded tutorial image is drawn again and only that is kept** (§31; amends
  D-264, which stored the bytes as sent). Iglu decodes it within 16 million pixels and
  writes it out: a JPEG as a JPEG (quality 85), anything else as a PNG. Metadata and
  bytes behind the image are gone. `golang.org/x/image` is added to read WebP, which the
  standard library cannot; Go writes no WebP, so a WebP is kept as a PNG.
  - A GIF is kept as its first frame. Go's decoder holds every frame of an animation in
    memory before it knows how many there are, so a 2 MB file could ask for gigabytes.
    D-264 took GIF although §31 names PNG, JPEG and WebP only; it stays accepted, still.
  - A photo that relies on its metadata to stand upright shows as the camera held it.
  - An image over 2 MB once drawn again is refused (422).
  - An imported bundle's images are kept as carried. Steps name an image by the hash of
    its bytes, and a bundle's images were drawn again where they were uploaded.

## D-190: Reviews that remove access, signed bundles, several barriers, and imports (§5.9, §13.1, §13.3, §13.4)

- A review whose automatic action is **remove** needs seven days between its start (or
  now, if later) and its due date, so reviewers get the two reminders §13.3 promises
  before access goes. An import skips a bundled review that does not leave them. A
  recurring review's later runs are scheduled without the check; month lengths can
  move a window by a day or two.
- A bundle signed with the Key Vault key named in `configio.signing_key_ref` is this
  instance's own, not foreign. If the vault cannot be read the bundle shows as foreign
  with a warning. The public half of each vault key Iglu signs with is kept, so a
  bundle signed before the vault key was rotated is still known (#376).
- Closing a review applies its removals under the review's row lock, and the sweeper
  also picks up a closed review with removals not yet applied. A server that stopped
  between the two left people with access the review had removed. **On upgrade, the
  removals of old closed reviews that never ran are applied at the first sweep.** A
  removal the database could not make is tried again at the next sweep; a refusal, such
  as the last admin, stays final (#376).
- A person kept apart by several barriers asks to cross each: a request takes the first
  barrier no crossing opens, a blocking one first, and answers `duplicate` when all are
  crossed. One request may cross several barriers at once (#376).
- The emergency header is refused for a configuration import. §13.4 and §31 say an
  import is always four-eyes; the bootstrap exception of D-222 stays. The
  server tells the reason prompt whether an emergency is possible (#376).
- A stored policy field, override or ceiling that the registry no longer knows, or
  that a ceiling cuts, is logged (`entitlements.field_ignored`,
  `settings.ceiling_ignored`). It was dropped without a trace.
- A dry run nobody proposed is deleted after 30 days, with the nightly configuration
  backup. If the clean-up fails it is logged and the backup still runs.

## D-191: The edge's header rules, viewers on other servers, site names, and answers in flight (§15.2, §20, §24.2 to §24.6)

- A site's answer never carries `Server`, `X-Powered-By`, a cookie for a wider scope or
  one that poses as Iglu's: that now holds for an early answer (1xx) and a switched one
  (101) too. An early answer carries no cookie at all. The reverse proxy clears every
  header after an early answer, which also took the edge's own (framing, `nosniff`,
  HSTS); they are put back on the real answer. The workspace proxy had the same fault
  and has the same fix.
- A cached site cookie is checked again when the route table shows a newer site than
  the one it was checked against (`updated_at`), so a change made through another
  server applies within 15 seconds, not 5 minutes (amends D-331). Changes to a
  group, a policy, a barrier, a session or a person's status reach every server at once
  since migration 00557.
- A site's redirect or cooldown never replaces an admin's reservation of the name.
  Renaming a site away from a reserved name therefore leaves no redirect behind.
- Health checks are claimed in the database (`site_health_checks`, migration 00078),
  so a site is asked once per interval however many servers run, and three failures
  mean three intervals. Each server still waits its own interval before it asks. The
  table has no foreign key to `sites`, which a new database creates later (00205); the
  row goes when the site ends, and the row of a site erased with its owner stays (an
  id and a time).
- A published file a browser already has is answered 304 from the manifest, without
  reading it. Requests for one file share one copy in memory, and files of 8 MB or more
  are loaded two at a time. `hosting.snapshot_max_mb` stops at 1000: one file is one
  Postgres value, which holds under 1 GB. A higher value already stored still applies.
  At most 1 GB of different large files is held at once; more are asked to try again (#376).
- **Site names follow the owner's site naming rules** (`hosting.naming_rule`; amends
  D-330). A name must follow one of them: §24.5 allows a list with the first as the
  default, and §10.1 lets a person choose among listed rules. Under a locked rule the
  whole template must match, with `{name}`, `{project}` and `{seq}` free and every other
  token the person's own value as a slug (any of their groups for `{group}`). Under an
  editable rule the name must start with the template's fixed text. With no rule any
  free name will do. Practice sites and names that exist keep theirs.
- The daily access summary locks the counts it reads, so two servers do not both write
  them to the audit log.
- What a server keeps in memory for a site (its last requests, its file list) is
  dropped once the site has ended, on every server. The site page and the live console
  now say that last requests and open browsers come from the server that answered.
- **An answer still being sent is checked like a socket** (amends D-181): the edge each
  minute and on every change, the workspace proxy every 30 seconds. A removed viewer, a
  quarantine or a network cut ends a download, an event stream or an upload, and the cut
  request is in the access log. A published file being sent from Iglu's own
  storage stops too (#376).
- Detaching a source still lifts its cap on sites (D-181 stands). The SSH relay and
  collaboration channels are not built; they need the same re-check when they are.

## D-192: Builds in a burst, a lost answer to rotation, stored settings above today's rights, and drives during a start (§5.4, §8.5, §8.6, §12.2, §12.3, §12.5)

- A provision worker finishes an igloo that has checked in before it builds the next
  queued one. The queue stays first in, first out. In a burst every igloo used to wait
  until the whole queue was built.
- When `/rotate` fails, the agent may already hold the new tokens. Iglu asks for its
  status with the new control token, up to three times within a minute, and keeps the
  new pair if the agent answers (amends D-327). Every agent route is behind the token
  check, so an answer proves the agent took them. Not done: if the igloo cannot be
  reached through all three tries, the old pair stays on record, and an agent that did
  take the new one needs a rebuild (#376).
- Move and Edit cut the settings Iglu stored back to what the owner may have now, as
  the reconcile loop does for a running igloo. `settings.tamper` is recorded only for a
  field the request itself held; a move sends only a name. An owner whose limits had
  shrunk was refused and logged as tampering. A move to a template or language version
  no longer allowed is still refused (422), without the tamper event.
- Before an unused drive is unmounted, the pass asks the database whether an igloo on
  that node attaches the source and is being built, started, configured, cloned,
  stopped, saved or restored, or runs but was not read this pass. The grace timer and
  the "prepared" stamp were per server, so another server could unmount a drive in the
  middle of a start. If the database cannot be asked, the drive stays.
- The hash of the data files an igloo's agent last took is on the igloo's row
  (`igloos.data_files_hash`, migration 00082), so every server's pass sees it (amends
  D-186).
- A language patch is the last step of an igloo's reconcile pass: the firewall is put
  right first. A long install still makes the next pass late.
- The timeline's last page ends at the "created" entry and offers nothing older.
- Admin → Backups says what a missing `VM.Backup` looks like when no backup is listed at
  all (#376): Proxmox leaves them out without an error.
- Not done, each in #376: a failed build cannot be retried in place (delete and create
  again, as D-182 says); a backup that finishes between the listing and a delete stays; a
  failed Destroy is finished with Delete; a node's first traffic read after an upgrade only
  sets where counting begins.

## D-193: A move's stream, the agent's old control token, builds under a freeze, quarantine steps tried again, and the barrier checks that were left (§4.1, §5.9, §12.3, §15.1, §15.2, §31)

- A move's copy is stopped once the stream passes `igloos.migrate_max_gb` plus 2 GB for
  the tar's own headers. Only the size announced before the copy was checked, and a
  folder can grow meanwhile. The agent unpacks at most 2,000,000 entries in one restore.
- The agent keeps the control hash it had before a rotation (`control.prev.sha256`) and
  accepts that token until the new one is used (amends D-327). With D-192, a lost answer
  to `/rotate` or a failed commit no longer needs a rebuild: Iglu asks with the new
  token, and if that fails too the next start rotates again with the old one. Igloos
  get this with the new agent. An old token therefore lives until the first call with
  the new one, which a start makes within seconds.
- Disk usage and version pins read `~/work` through an `os.Root` on the home, as the
  work archive does (D-180). A work folder linked out of the home gave the names and
  sizes of a root-only folder. Folders nested more than 256 deep are not counted, and
  the answer says it is incomplete.
- A build asks about freezes when a worker claims it and again once the igloo is
  `starting`, just before the container starts (amends D-325, which left queued and
  creating igloos out of an emergency stop and never asked). A build caught by any
  freeze, a maintenance freeze too, ends in `error` with the freeze's message; it is not
  held in the queue, since §15.1 says a freeze blocks starts. Not done: a stop scoped
  to a tag freezes only the owners it listed, so an owner whose only igloo is still
  being built is not covered (#376).
- Quarantining a quarantined igloo runs again the steps that failed and left it open:
  the network cut, the token revocation and the secrets wipe (amends D-326). A failed
  save point or stop is not tried again. The Quarantine list has **Try again** for it.
- The proxy's decisions are kept in the database (`egress_decisions`, counted per igloo,
  host and minute), so a forensic bundle holds the igloo's whole connection log up to the
  retention limit, from every server.
- Every server looks each minute for an emergency stop that is not finished and on
  which no igloo has ended for 15 minutes, and takes it over (amends D-325, where only
  a starting server resumed one).
- **Barriers, the parts D-179 left.** An approver who has come to stand across a barrier
  from a download's requester no longer sees it: the list, the count, the details, the
  preview and the files all apply the check. A site's owner cannot find or newly name
  a person across a barrier; someone named before stays listed and is refused when
  they open it, because removing them on save would have made the site private, and a
  named group is checked member by member at viewing (corrects D-228). An approver
  cannot approve a change that brings them into a group with a role: a Microsoft group
  link, a nesting, an added member or a member import (§4.1; GitHub links give no
  roles). Merging two people already counted groups held through linked teams.
- **The barrier exemption outside the API's own check** (site views, download approvals,
  approver routing, naming a viewer): a person is exempt when a standing or currently
  activated role gives `barriers.exempt`. An eligible role that is not switched on does
  not count, here or in the API. One difference stays: these checks judge the person,
  not the session, so someone with a standing exemption who signs in with GitHub may
  open a site or decide a download across a barrier, while the API's check, which goes
  by the session's roles, stops them elsewhere. §4.1 keeps a GitHub session off admin
  routes; neither of these is one. Making them go by the session is on the follow-up
  issue.
- Not done: a waiting request too big for its team's pool still holds back the team's
  later starts until it times out, since §5.8 says an over-quota request waits (#376).


## D-600: The pre-provisioning gaps (§4.2, §29)

- **Add people invites.** An email address nobody has signed in with goes through the
  invite path instead of "not found" (amends D-075 and D-461). Someone who may not
  invite into that group still sees "not found", so the form does not tell who exists.
- **Role scopes on an invitation** are set in the form (amends D-461). Giving roles still
  needs `users.preprovision` for the whole organisation (D-458 stands), and so do editing
  a whole invitation and previewing its first day: an invitation can hold groups and
  roles that a group's owner may not see. An owner can invite into, and take someone out
  of, a group they own.
- A group's owner removing someone takes the group off first and revokes the invitation
  only when nothing is left on it.
- **Before the start date** Learn, the welcome, the learning path and the practice igloo
  follow the invited groups (amends D-460 and D-258). The practice igloo takes those
  groups' apps under the usual practice limits. The first-day preview counts role
  permissions and data sources; data barriers are not applied in it, since there is no
  account yet to be on a side.
- **CSV import:** `note` is now the welcome note the person sees, and `admin_note` the
  one only admins do (amends D-462). A file written for the old meaning would show its
  note to the person, which the changelog and the guide say.
- An access review over everything has one item for each invitation that holds roles,
  with no group, decided by admins (amends D-463).
- Not done: resending the instructions through a ticket waits for ticketing (§22, P2).

## D-601: The quota and barrier gaps (§5.8, §5.9, §12.9)

- A team's hosted sites count against its pooled limit by the billing group of the igloo
  they are in. A new site past it is refused, not queued: a site has no queue to wait in.
- The owner's running limit is checked again under a lock when a start is admitted, and
  so now covers wake-on-request. Recovery from a failed node is exempt, because it
  brings back what already ran, and practice igloos never count.
- When no group's policy grants an igloo's cores, it is billed to one of its owner's own
  groups, one with a pooled quota first. This is set when the igloo is made; igloos made
  before are not changed.
- **Containment crosses a barrier.** Admin routes that act on a person or on what is
  theirs stop at an information barrier, except the ones that only take something away:
  signing someone out, revoking a session, suspending, removing from a group,
  quarantine, legal hold, and narrowing, revoking or suspending a site. §5.9 says "every
  cross-user action", but its purpose is to keep information from crossing. None of these
  shows the admin any, and refusing them would let a barrier protect a person from
  security.
- Admin lists (the queue, top people, idle and live igloos, sites) leave out owners the
  caller stands across a barrier from. An attempt a barrier stops at a hosted site is
  recorded and alerted like the others.
- Nesting a group and linking a provider group are checked like adding people, with the
  same override; only the API takes the override's reason. A directory sync is never
  refused, since the directory decides who is in a linked group; people it puts on both
  sides are reported once per person and barrier.

## D-602: The operations and backup gaps (§15.1 to §15.3)

- **A network cut ends open connections** through `iglu-hostd` (`conntrack -D -s`). A node
  without it cannot, which is logged and in the operations guide.
- **Quarantining a busy igloo** cuts its network at once, then waits up to ten minutes for
  what it was doing to end. If it does not, the answer is "busy" and the cut stays;
  quarantining it again, then releasing it, gives the network back.
- **The file viewer reads a stopped igloo** through `iglu-hostd` (amends D-329): `pct mount`,
  one folder or the start of one file, `pct unmount`, only when the agent does not
  answer and Proxmox says the container is stopped. Proxmox's `pct` prints `mounted CT
  <vmid> in '<path>'` (checked in `PVE/CLI/pct.pm`), which is where the path comes from.
- **The connection log is in the database** (`egress_decisions`, amends D-193): one row per
  igloo, destination, reason and minute, at most 500 destinations an igloo a minute,
  since a host name is the client's to choose. It is kept for
  `privacy.retention_usage_months` and under a legal hold.
- New settings for the stop form's starting mode, the freeze message, and whether a
  quarantine stops the igloo and counts toward the limit. Downloading a bundle through
  the browser stays off, with no setting: §15.2 writes it on the host.
- A recovery that would start an igloo obeys what refuses a start (a freeze, a
  suspension, a blocked template).
- **Drains** mount an igloo's drives on the new node first and try another if they do
  not mount. A drain waits on a quarantined igloo that still runs until security stops
  it; a stopped one moves and stays quarantined (amends D-248). Recovery of a quarantined
  igloo is from shared storage only, never from a backup, and leaves it stopped.
- **Backup jobs** carry their retention in their name (amends D-245): Proxmox prunes per
  job, so igloos with different retention cannot share one.
- Verify jobs are set up on the Proxmox Backup Server by its admin, since Iglu's token
  reaches Proxmox VE only. Iglu shows `verification.state` from the storage listing
  (documented as "only useful for PBS storages").
- Admin → Backups flags every igloo with no backup in 48 hours, as §15.3 words it, so one
  backed up weekly shows as uncovered most of the week. Drills and recovery targets are
  P2.

## D-603: The extension allowlist in code-server (§5.1, §12.11, #301)

- VS Code reads `extensions.allowed` (since 1.96). In code-server 4.151 (VS Code 1.151)
  the server process takes it from its machine settings,
  `~/.local/share/code-server/Machine/settings.json` (`serverServices.ts`,
  `serverEnvironmentService.ts`), and checks it before each install from the gallery or a
  `.vsix` (`abstractExtensionManagementService.ts`, `extensionManagementService.ts`). It
  watches the file, so nothing restarts.
- The page itself reads the setting from the person's own settings, and `code-server
  --install-extension` from `User/settings.json`. Iglu writes neither: both are the
  person's, and §5.2 calls the allowlist advisory. So a terminal gets around it, and an
  extension installed before stays installed.
- `none` allows what the template came with, and nothing from an AI provider either.
  `allowlist` adds the policy's ids and the chosen providers' extensions. `marketplace`
  allows everything but the extensions of catalogue providers the igloo did not choose.
  An id a policy lists by hand stays out while it belongs to a provider nobody chose.
- A template lists its own extensions in `/opt/iglu/extensions`, written at the end of
  its build. A template built before has no list: what it came with keeps working, but
  does not update.
- The file stays the person's, because extensions save machine settings there. One with
  comments, which Go's JSON reader does not take, is put aside as `.before-iglu`.

## D-604: What a barrier cuts off, and crossings to one thing (§5.9)

- **"Suspends them" is the check at each door, not a stored state.** A site, project or
  data source shared before a barrier refuses the people across it the moment the barrier
  is in force, and opens again when it is not. Changing the audience or the members would
  lose what the owner set up, and a second switch could disagree with the barrier. So the
  reconcile step keeps a report (`barrier_suspensions`) and tells the owners and
  compliance about what is new. This settles what D-231 left open.
- The report covers sites (named people, groups, the whole firm), project members, and
  data grants and attachments. A policy rule that offers a tagged source to the wrong side
  is not listed: evaluating every rule for everyone would be slow, and nobody across the
  barrier gets anything from it. Shares and live collaboration come with P2.
- Owners are told how many people the barrier keeps out, not who, because a group's
  members may be news to them. Compliance sees the names.
- **A crossing may open one igloo, site or project** (settles the rest of D-230 and
  D-232). It is asked for by link, since the thing is hidden from whoever asks. It opens
  that thing only, for the person who asked only, and its owner may not approve it. The
  answer to a link that leads nowhere is the same as to one Iglu does not know.
- No crossing opens a data source. §5.9's "with whom or which resource" is held back by
  its own rule that a tagged source is never entitled to the other side.
- The node and quarantine lists show an igloo across a barrier without its name, owner or
  reason, instead of leaving it out: whoever empties the node must know it is there. Log
  tails and the audit log are not filtered.
- Left as it is: a request whose every approver is across a barrier waits until one of
  them is not, or holds `barriers.exempt`. Handing it to anyone else would give the
  decision to someone the policy did not choose.

## D-605: Save points count against disk quotas (§5.8)

- "Disk counts rootfs plus snapshots of saved igloos too." Proxmox's API lists a
  container's snapshots without their sizes (`GET /nodes/{node}/lxc/{vmid}/snapshot`
  returns name, time, description and parent), so iglu-hostd reads them on the node:
  ZFS keeps `usedbysnapshots` per dataset, the space that deleting all of a dataset's
  snapshots would free (zfsprops(7), zfs-list(8)). One `zfs list` a node, every 15
  minutes, because a snapshot grows as the igloo changes after it.
- Every igloo's save points count, running or not: they take disk either way. Each
  igloo's are rounded up to a whole GB, as the limits are in GB. Only the node an igloo
  is on is read for it, so a replica elsewhere is not counted twice.
- A team that passes its pool because save points grew keeps what it has; the next
  create waits. This settles the open point in D-234 (#287).
- Storage other than ZFS has no such number at hand (LVM-thin shares blocks between
  volumes, Ceph needs `rbd du`), so save points there stay uncounted; the Proxmox and
  capacity guides say so.

## D-606: The network and registry gaps (§7, §9, #360)

- **Internal addresses the proxy may reach** are listed in
  `network.internal_service_cidrs` (empty until an admin fills it, and a four-eyes
  change). It opens a configured registry or AI gateway inside those networks and
  nothing else: loopback, link-local, multicast, the igloo subnet and the server's own
  interface addresses stay refused for every exception, data sources included. A
  wildcard AI provider domain never leads inside. Whoever runs the DNS of a configured
  name can point it anywhere in the listed networks on its port, so the guide says to
  keep the list narrow. A connection already open when a network is taken off the list
  stays open, as with `data.allowed_cidrs`.
- **The igloo resolver.** Containers get it as their `nameserver`, existing ones at their
  next restart. `iglu-admin resolver-config` prints the internal names it may forward:
  only hosts of enabled sources that igloos reach directly, because proxied APIs and
  drives need no name inside an igloo. unbound forwards a zone, so names under such a
  host are answered too.
- "Admin alert" for a full address pool (§7.2) means the people who hold `roles.manage`,
  once an hour.
- The per-igloo caps are the settings `network.egress_mbps_per_igloo` and
  `network.egress_max_connections_per_igloo`; the environment variables only seed them,
  as with the other seeded settings.
- **Mode `none`** allows only the source control of the repositories an igloo was made
  with or has cloned. A provider stays open once cloned from; a Git credential request
  from inside the igloo opens none, or anyone in it could widen its own network.
  Mode `allowlist` still allows both providers.
- **The gateway's `iglu_services` set mirrors the cluster IPSet**, entries made there by
  hand included, through `iglu-hostd` on whichever nodes are gateways. An entry added
  only in the nft file is removed. Entries that overlap a `nomatch`, aliases and IPv6 are
  left out. A gateway on a router VM has no `iglu-hostd` and is still kept by hand.
- **Cluster IPSets need `Sys.Audit` and `Sys.Modify` on `/`** (`rules_modify_permissions`
  in Proxmox's `PVE/Firewall.pm`), which is more than the rest of Iglu needs. So
  `scripts/create-proxmox-role.sh` grants them only with `IGLU_DATA=1`, on `/` without
  propagation, and an installation whose igloos reach no data source directly runs
  without them.

## D-607: The source control and project gaps (§10, §12.13, #362)

- **The Azure DevOps push app asks for `vso.code_manage`** only from people who may
  create Azure DevOps repositories, since nothing narrower creates one. Microsoft puts
  every scope a person has agreed to into each token, so the push credential in those
  people's igloos can also manage repositories they may manage. The sign-in guide says
  so; keeping them apart needs a third app registration.
- **`{seq}` is the next free number**, not a claim on one: an empty name takes it, and a
  typed name that is taken gets the next as its suggestion.
- **Naming rules cover igloos and projects** (`igloos.naming_rule`, and the project
  entries of `projects.naming_rules`). Moving an igloo and restoring one as new make new
  names, so the rule applies. Practice igloos are named by Iglu and exempt.
- A `global` rule looks at every repository Iglu has linked or made, barriers included.
  It can tell someone that a name exists across one, never what it is.
- **New repositories carry the firm's code-quality files** where its CI reads them. Root
  files are added only for hooks that run locally, and a file the starter already has
  wins.
- A clone's progress is kept in the igloo's status detail, with no column of its own. An
  agent from an older template shows no bar and refuses a ref with a hint.
- Only people who may change a project see which collaborators lack access to one of its
  repositories.
- nbstripout, gitleaks and pre-commit-hooks are pinned by the template and change with a
  template build. §12.22's list of tools names none of them.
- SOURCE-3 in #362 (who a push is made as) was settled by D-169.

## D-608: The metrics, console and status gaps (§19, #367)

- Owners watching their own igloos no longer take a live console seat (50, §19.5). Their
  streams have a pool of 2,000 a server, so a busy day on the Dashboard cannot shut the
  operations team out of the console.
- **An igloo's logs in the drawer** show only lines about that igloo, to someone with the
  log permission over it. One's own igloo needs the permission for the whole
  organisation, so nobody reads the platform's lines about themselves by owning an
  igloo.
- Lines from data connections and the edge proxy are kept in memory for the console, like
  the other sources, and not stored. The connection log (D-602) and the audit log are the
  records.
- A source reached directly shows no count of open connections: Iglu is not on that
  path, and a zero would be wrong.
- **The events feed is read from the audit log**, limited to a list of actions, and leaves
  the actor out: who did it is for the audit log, which has its own permission. A change
  request appears only to roles that cover everyone, a freeze or stop to every viewer, and
  nothing about an owner across a barrier.
- A freeze over named people is shown without its message, which may say why.
- Listening ports show to everyone who may open the drawer: they say what runs, as the
  apps do, and not what it holds.

## D-609: Status states under change approval, history for every kind, and three governance choices reversed (§13.1, §13.2, §13.4, #365)

- **A component state set by hand waits for a second approver**, as §13.1 lists status
  components (replaces the opposite choice in D-321). Posting or updating an incident or
  maintenance stays immediate, so news of one never waits; an admin with the emergency
  permission can still set a state at once.
- **Every kind of change now keeps versions** (replaces "or not at all" in D-207): policy
  attachments, role assignments, template and runtime version statuses, and component
  states. A whole list of a group's attachments can be set again, which is what roll back
  uses. A role assignment keeps its making and its end, and is not rolled back: making it
  again is a new, checked decision. Member lists and invitations keep no versions; the
  audit log has each addition and removal.
- **Key Vault and storage names are mapped on import** (updates D-221). The dry run lists
  the names nothing here uses, with a field for the name this Iglu has. A name left empty
  is imported as written, since the vault may be filled afterwards.
- **The nightly backup is audited** as `config.backup`, by no actor, with its selection and
  hash (replaces the exception in D-226): §13.4 audits every export.
- **An admin can build someone's saved igloo** (D-224, #275) with `igloos.control` over that
  person. The person's own entitlements, limits and freezes decide, not the admin's; the
  audit log names the admin with the owner in the details; the person is told. A
  suspended person's igloos cannot be built.

## D-610: Reviews and configuration bundles (§13.3, §13.4, #365)

- **Firm-wide sites older than 30 days are review items.** Age counts from the site's
  creation, since Iglu keeps no "shared since" time. Removing one makes it private and
  tells its owner. A campaign reviewed by group owners sends them to the helpdesk, as it
  does overrides.
- **Data access grants** join reviews over everything. An owner of the source reviews
  them, whatever the campaign's rule, and the admins when the holder is its only owner.
- "Entitlements granted by this group" lists the settings whose value through the group
  differs from what Everyone gives.
- **An import's versions name its change request** (replaces D-222's last line).
- `change_approval.off` is written to the audit log at every start while approval is off.
- **Bundles carry** projects, ceilings, overrides (updates D-217), barriers, pooled quotas,
  component states and the runtime catalogue. A settings file that lists ceilings removes
  the ones it leaves out; an older bundle without that part removes none.
- **A project import writes the record and repository links directly**, without the limits
  and naming checks of the create route, inside an approved change. It makes nothing at
  the provider and refuses a collaborator across a barrier, even where a crossing exists:
  crossings do not travel.
- Barriers are never deleted by an import, because Iglu has no route that deletes one.
- An igloo configuration carries its sites' names, types, ports, folders and audience, not
  a managed process (its environment may hold secrets) or named people; a named audience
  becomes private.
- **Uploaded starter packs travel on request** (replaces the line in D-177). The nightly
  backup leaves them out, to keep it small.
- One tutorial's own YAML file names its pictures and does not carry them.

## D-611: The data access gaps (§8, #361)

- **ODBC sources name a known driver** (Microsoft 18, PostgreSQL, MariaDB, Oracle 23) and
  only that driver's connection keys, since an unknown key can load a library or write a
  trace file. Another driver is added in `internal/datasources/config.go`.
- **Read access is labelled "enforced" or "advisory"**: enforced on drives, storage and
  service accounts, advisory where someone signs in as themselves, because the server
  decides then.
- **Anyone may ask for a discoverable source** no rule gives them, for up to 90 days, with
  an owner's approval. The grant stands on the source, so it ends by expiry, revocation,
  disabling or a barrier, not with a policy. `owner_can_grant` limits what owners give
  unasked and does not stop them answering a request.
- `data.download_from_drives` also lets Security's viewer read a quarantined igloo's
  drives. Drive files sit under `@drives/`; a real folder of that name at the top of the
  work folder is hidden by it. Sites never include drive files.
- **Upgrade `iglu-hostd` before the server**: an older one refuses the new mount fields.
- **Iglu does not push nft files.** `iglu-admin gateway-config` prints them with or without
  source translation. `network.snat_per_igloo` keeps the spec's variable name; on, all
  igloos leave through the one translated address `network.egress_snat_ip`.
- Recorded limits: sign-in probes exist for PostgreSQL, S3 and HTTP APIs only (DATA-19);
  bytes over drives are counted for the shared host mount, not for each igloo
  (DATA-25). Deleting a CA bundle that a source names is not refused; the source then
  says it is missing.
- The connection test inside an igloo runs as `dev` and does not follow redirects, so a
  source cannot send its credential on to another host.

## D-612: The template and runtime gaps (§6, §12.7, §12.10, §12.22, #363)

- **"Current default versions" baked into a template** are the newest published versions
  matching `runtimes.defaults` of any policy on a group. Overrides for one person do not
  count.
- **An igloo that runs RStudio always has an R version**, also when RStudio is added later.
- **Changing languages needs a running igloo** and takes no save point. A version left out
  is removed, versions a repository pins stay, and the old one stays installed after a
  change.
- **Stopping an igloo ends its app sessions** (replaces D-434's note), so an app opens
  again from Iglu after a resume and each end is audited with its reason.
- **Go's signature is checked** with Google's Linux package signing key, EB4C 1BFD 4F04 2F6D
  DDCC EC91 7721 F63B D38B 4796 (corrects D-414: Go does publish `.asc` files). Sigstore
  attestations of ruff, uv and python-build-standalone are not checked.
- **Personal secrets of 4 to 7 characters** are matched as whole words (updates D-452).
  Shorter ones, and short lines of a secret that also has long ones, are not matched.
- **An imported runtime catalogue adds missing versions, unpublished.** It never changes a
  status and never brings a signature result: this Iglu checks the file itself.
- `min_role` on templates stays unread (D-405), and Go strings holding a secret are not
  wiped (D-168): the Azure SDK, TLS and HTTP buffers keep copies either way.
- The mock seeds one igloo on a blocked version (updates D-425).

## D-613: The editor gaps (§12.20, #364)

- **Snippets are built once**, in `internal/datasources`, and served to the web and to both
  editors, so a fix reaches all three.
- The editors list **required tutorials only**, as §12.20 says.
- **A link from an editor opens a dialog that the person sends by hand.** It changes
  nothing by itself, so it needs no token; what the dialog sends is audited with
  `source: editor`.
- **A connection test counts as a read** on the agent's socket: it runs as `dev` with a
  credential `dev` can already fetch.
- The JupyterLab sidebar shows no warning about pins; §12.22 names the Iglu extension.

## D-614: The download and privacy gaps (§16, §21.1, #366, #88)

- **A restrict policy can only make approval stricter**: more approvers, more blocked
  types, smaller files. It can no longer lower a number or empty a list.
- **Holders of `downloads.approve_any`** see and decide any request in their scope, and it
  counts in their badge. They are not notified: they cover for approvers.
- The staging folder (`IGLU_DOWNLOAD_STAGING_PATH`) is read at start only, since moving it
  would strand the files in it.
- A suspended person's requests and links end within five minutes.
- **What Iglu cannot look inside is refused**: 7z, RAR, archives with a password, nested
  more than three deep, or unpacking to more than 1 GB (updates D-502).
- **With downloads on**, the workspace proxy checks the files JupyterLab, RStudio and VS Code
  send and records each one. VS Code's own Download item stays off, because it sends
  files over a WebSocket Iglu cannot check. `allowed_extensions` applies only under
  approval, as §16.1 writes it (updates D-505).
- **One "My approvals" list** (updates D-503) covers access, data, downloads, sites,
  policy changes and wall crossings. It asks each kind's own rule, so nobody sees a
  request they could not decide.
- **After 90 days** the counts of hosts an igloo reached are summed per igloo and hour, and
  name only AI services, which the usage page needs for 25 months (updates D-466). The
  connection log also goes at 90 days (updates D-602).
- **Personal data exports wait in the staging store** behind a link that works once, for 24
  hours, for whoever asked (updates D-467). Without a staging store they are refused. An
  officer who has lost `privacy.manage` by then loses the link too.
- Erasing a person also deletes the invitation they came in with.
- **Object settings are edited by parts built from the registry** (#88, replaces the JSON
  text in D-086 and D-099). A part can be left unset, which is what lets policies add up.

## D-615: The hosting gaps, and publishing through download approval (§24, #368, #298)

- **Publishing a site from an approval-level igloo is a download request that names the
  site** (replaces the refusal in D-333). It uses the same checks, approvers, expiry and
  report.
  - It never approves itself, however small, and gives no link.
  - `allowed_extensions` does not apply: a firm lists `csv` and `xlsx` there, and a site is
    HTML, CSS and scripts. The blocked types, sizes, archive checks and scan do.
  - A newer request replaces the one that waits.
  - Approving publishes the staged files once, after checking that their hashes match what
    the approver saw. If the copy fails, a sweep tries again until the link time.
  - Nothing is published if downloads were switched off, or the site was suspended or
    ended, in the meantime.
  - The approver reads who can open the site now. Widening it later asks for no new
    approval: §24.2 says there is "nothing extra to approve", and the hosting settings cap
    it.
- **Publishing at once runs the owner's scan and only warns.** The first 100 matches are
  shown, masked, and audited.
- "Include project collaborators" is kept only on a private site of an igloo in a project.
- **An emergency stop suspends the sites** of every igloo it covers until its freeze is
  lifted, not when only the network comes back.
- Viewers are checked again as soon as a session, account, project or barrier changes, on
  the channel that already announces entitlement changes.
- No `site-default` naming rule is seeded. Without a rule any free name will do, which is
  what that rule would say.

## D-616: Groups in the app, guides, and how Iglu is installed (§5.1, §32, §33, #370)

- Groups can be made, edited, linked and deleted in the app. The routes existed; the
  "Create a group" tutorial pointed at a button that did not.
- The README links the guides instead of repeating them. `docs/audit-events.md`,
  `docs/data-model.md`, the policy reference and the tutorial reference are checked
  against the code or the database by tests, so they cannot fall behind.
- **The container image is distroless with static binaries** and has no Trivy. Template
  scans need the host install, or Trivy beside it.
- **Compose**: the host network, because Iglu must reach Proxmox and the igloo network; the
  database is a bind mount, because `make db-down` runs `down --volumes`; required
  variables use `:-` and are checked by the server, because `:?` also fails for profiles
  that are not used.
- **An igloo that Proxmox HA restarted elsewhere** (#359) is started once more by Iglu when
  the node has mounted its drives, because no start step of Iglu's ran there. Admins are
  told when the node cannot take it or lacks a label, a GPU or the room.

## D-617: The learning, search and Dashboard gaps (§29, #369)

- **Samples** are two built-in starters, offered by the per-group policy field
  `learning.samples`. Running one creates a project, so it needs the right to create
  repositories. The step ticks when the person owns a project made from one.
- **Quick starts** open the new-igloo dialog with a template and an app picked. An
  analyst's default app is JupyterLab only while no policy sets `workspace.default_app`.
  "Open a PR to review" waits for §11.2.
- **Provider repositories in search** come from the lists Iglu read for that person in the
  last five minutes. Search never asks a provider, and they cannot be pinned.
- **Tutorial videos** play only from hosts in `learning.video_hosts`. The host is checked
  when the tutorial is saved, and the page's content policy names the same hosts, so a
  host taken off the list stops playing. A step with a video must say it in words.
- **`hosting.require_tutorials`** caps a person's sites at Iglu users until they have passed
  the tutorials. It is a cap and not a check at saving, so a site already shown to the whole
  firm narrows when the field is set or a pass runs out, and opens again on the next pass.
  Gates on team templates and collaboration wait for those features (#319).
- **A tutorial previewed as a person** uses that person's real access, needs `roles.read`
  over them, stops at an information barrier and is audited. There are no made-up personas.
- **"Shared with me"** lists sites, each checked as the site's own page would be. A site for
  the whole firm counts, and so does a private one open to a project the person is in.
  Files come with §12.14.
- **Dashboard sections**: Running also holds what is starting, stopping or failed; Saved also
  holds stopped igloos. Patch, Refresh secrets, Reset and Delete moved under More.
- **Times are shown, and typed dates are read, in `system.display_tz`** (default UTC). Times
  within a week read as "in 3 hours", with the full time on hover. Logs, CSV files and
  other exports stay exact. A date without a time is the same day everywhere.
- **Search speed** has an opt-in test (`IGLU_SEARCH_PERF=1`) on 100,000 objects and a
  latency histogram, since the target is for a server and not for a busy laptop.
- Jobs and alerts in search (#315), the Report a problem link (#312) and the Windows
  shortcut (#321) wait for P2.

## D-618: Encryption to MySQL and PostgreSQL sources (§8.6, #371)

Checked with Debian 12's own clients against real servers with a right certificate, a
certificate for another name, and no TLS at all.

- **One file of CAs.** Every client is pointed at `/etc/ssl/certs/ca-certificates.crt`.
  `sslrootcert=system` needs libpq 16, and Debian 12 has 15.
- **MySQL `VERIFY_CA` also checks the name** in ODBC and the `mysql` command, because
  MariaDB's connector 3.1 has one switch for both. It is stricter than asked, never looser.
- **MySQL `REQUIRED` cannot be enforced there.** The same connector refuses a server without
  TLS only when it also checks the certificate. `iglu_data` looks at the socket and refuses.
  The default stays `VERIFY_IDENTITY`, and the guide says why.
- **`iglu_data.engine` opens every connection through `connect`**, so the TLS rules and the
  credential come from one place, and a pool never keeps a password that has expired.

## D-619: Docker igloos get `keyctl=1` from `iglu-hostd` (§12.2, §8.5, #128)

Amends D-120. Checked against the source of `pve-container`: only `root@pam` may set a
feature flag other than `nesting`, or remove flags that include one; a restore keeps the
flags of an unprivileged container; and a container takes new flags only when it starts.

- **One more fixed action, `set_docker`.** It names a container and says on or off, and
  runs `pct set --features nesting=1,keyctl=1` or takes the flags away. §8.5 lists hostd's
  actions and this is not one of them, but §12.2 asks for the flag and no API token can set
  it. The action takes no flag names, so a caller cannot ask for any other flag.
- **Provisioning and editing an igloo both use it.** On a node without a helper the igloo
  gets `nesting=1` through the API as before, and the log says `igloo.keyctl_missing`:
  docker may then not start containers, which is better than no igloo.

## D-620: `IGLU_DEMO`, the demo data beside the lean mock seed (§30, §33)

- **Two sizes.** The browser tests run on mock mode's lean seed, where each test makes what
  it looks at. The story §30 describes (igloos in each editor, hosted sites, projects,
  registries, custom roles, a half-finished learning path, a status page with a past
  incident) would change what they see. `IGLU_DEMO=1` adds it, and `make demo` sets it.
  Iglu refuses to start with `IGLU_DEMO` outside mock mode.
- **`make demo-fresh`** is `IGLU_DEMO=fresh` on a database of its own: the lean seed with
  four of the setup wizard's eight steps done.
- **Written once per database**, so what someone deletes stays deleted. The parts are not
  one transaction: a first start that fails half way needs a new database (`shortcut:`).
- **The igloos are real to Iglu.** They go through the provisioner, the mock Proxmox and
  the mock agent. That Proxmox lives in memory, so each start of the demo makes the
  containers again; the lean mode does not, and its one igloo is reported missing after a
  restart.
- **Test connection passes in mock mode** through a small server that answers as each kind
  of source does. It stands in for DNS and the network only: the check that an address is
  one Iglu may reach still decides.
- **`data_steward`** reads the data report, which admins do not hold and nobody may give
  without holding. The seed lends Carol the auditors' group while she makes it.
- The signed bundle for the import wizard is written to `deploy/demo/` at each start and is
  not committed, since the key that signs it is made with the database.

## D-621: The project gaps, the API reference and unsaved changes (§10.1, §28, #317, #309, #68, #59, #81)

- **Editing a project** holds the new name and group to the owner's naming rules and
  groups, whoever edits. Only the owner is offered the list of groups.
- **A new owner** may be given by the owner, or by someone with `catalog.projects.manage`,
  who gets "Show everyone's projects" to find it. Archived projects can be given away too,
  since they also keep a person from being erased; the limit on projects counts only open
  ones. The project keeps its group. The former owner stays as a collaborator unless their
  account is suspended or being erased. A barrier between two people stops it.
- **A new repository for an existing project** goes through the same naming, creation and
  starter steps as one made with a project, with the rights and the provider token of the
  person asking. A project keeps one setup record, so a second repository waits until the
  first has no failed or waiting step (409 `setup_unfinished`).
- **Uploaded starters** that nothing names are deleted after a day. A template, any earlier
  version of it (which can be restored) and an open change request all count as a name.
- **`/api/docs`** is drawn by the server from `api/openapi.yaml` with Go's templates and no
  script, for anyone who holds an admin permission in a session where roles count. A
  viewer such as Swagger UI would be a dependency §3 does not list, and needs a looser
  content policy.
- **Unsaved changes.** Settings and the role editor ask before a link, Back or closing the
  tab loses them. A change sent for approval, a fresh sign-in and signing out ask nothing.
  React Router offers this only with its data router, so the app now uses that one. Other
  editors do not ask yet: they hold one form each.
- **"Last admin action"** in the admin directory is the newest successful event whose action
  is in a list in `internal/audit/admin.go`. Work on one's own igloos and projects is not in
  it, and a new admin action must be added by hand.

## D-622: What closing P1 settled in small (§5.7, §12.2, §12.5, §27, §28, §33, #371, #376)

- **Catalogue changes reach running igloos at once** (§12.5). Migration 00576 makes a change
  to a template, a data source, a registry, an egress set or an igloo's settings wake the
  reconcile loop, as groups, policies and grants already did.
- **Agent connections close after two seconds unused.** Iglu makes a client for each thing it
  does with an igloo, and nothing closed their connections on either side.
- **Every external system's failures are counted.** §19.2 names six for
  `iglu_external_errors_total`; agents, `iglu-hostd`, language downloads, registry tests and
  STS join them, since §33 asks for a metric of each. The status page still judges the six.
- **Settings → System** lists every variable the server reads, held to the code by the same
  test as the README. Break-glass is not there: it is switched on from the host with
  `iglu-admin`, not by the environment.
- **Pulled, not pushed.** §28 names `/internal/scan-events` and `/internal/heartbeat`. Iglu
  asks agents for both over the pinned control connection instead, so an igloo has two
  fewer things it can send.
- **Not kept yet:** the bytes a hosted site served and the size of each save point. Only
  metering reads them (§14, P2), and it adds the columns.
- **Core Web Vitals** (§29) are held by the page-load browser test on a local build. No
  number from real users exists before an installation does.

## D-623: How jobs are scheduled (§23.1, §23.3, #295)

- **Five cron fields only.** Descriptors (`@daily`), a seconds field and a `CRON_TZ=` prefix
  are refused: the zone is a field of the job, and one way to write a schedule is enough. The
  zone names come from Go's embedded `time/tzdata`, so the server's image needs no package.
- **The night the clocks change** runs a job once. `robfig/cron` skips a time that does not
  exist and repeats one that happens twice, so in `internal/jobs` a job set for 01:30 on the
  night 01:00 becomes 02:00 runs at 02:30, and one in a repeated hour runs the first
  time. A `*` in the hour field goes by elapsed time instead: an hourly job still runs every
  hour.
- **A pass every 10 seconds**, where §23.3 says 30, because the same pass starts, follows and
  ends runs, and a person who presses Run now is waiting. An advisory lock keeps it to one
  server.
- **Missed runs.** The hour of §23.3 is the setting `jobs.missed_run_grace_minutes`, 60 at
  first. However many times were missed, one late run is made.
- **Queue.** `concurrency: queue` holds at most five waiting runs. With `skip`, a run asked for
  by hand while another runs is refused with the reason, and one by the schedule is recorded
  as skipped. A skipped run tells its owner at most once a day per job. The run that is going
  comes first in a job's history, before any skipped since.

## D-624: How an igloo runs a job (§23.3)

- **A program and a list.** The agent gives `systemd-run` the argv after `--`, in the unit
  `iglu-job-<run>`, as `dev`. A login shell gives it `dev`'s environment, with a fixed script
  that execs its own arguments, so nothing in the argv is ever read as shell. It was run
  against systemd 252 on Debian 12, not only against the fake.
- **The working folder** must be under `/home/dev/work` after links are followed; the agent
  checks it when the run starts, since a folder can become a link after the job was made.
- **Lost runs.** A run whose agent has said nothing for 10 minutes is failed. An agent from
  before jobs answers 404, and its run says that the igloo needs a newer template.
- **Frozen jobs.** Quarantine freezes the job units with the igloo and asks nothing of them, so
  the evidence stays. It cuts the network first, and from then on no run is sent to the igloo. The time limit goes on counting, because systemd counts it.
- **A cancel is recorded before the agent is asked**, so an igloo that does not answer cannot
  keep a run alive in Iglu. The next answer from the agent stops the unit.
- **Only the owner** makes, changes and runs a job, and reads what it wrote. An administrator
  with `igloos.control` for the owner sees jobs and runs, and may cancel after a step-up. The
  owner's output is under the live console's reasoned log reading, like the igloo's other logs.
- **Events carry no arguments, parameters or variable values**, which may hold what someone
  typed by mistake. They carry the program's name and how many there are.

## D-625: What happens to the igloo around a job (§23.2, §23.3, §12.8, §12.9)

- **Admission** is the igloo's own start, with the reason `job`: quotas, capacity, the queue
  and freezes hold as for a person. The hard stop of a budget joins here with metering (P2
  row 2).
- **`return_to_previous`** saves and stops an igloo that a job started, and leaves one that ran
  before or that a person started while the run waited. If its owner opened or used it meanwhile, it stays up. The end of a job counts as
  use, so idle-stop waits its full time after it.
- **0 at once, or 0 hours**, means no jobs, and the tab says which limit does it.
- **Finish while a job runs** offers to wait for the jobs or to cancel them. Waiting is kept on
  the igloo (`finish_after_jobs`) and can be taken back. The check for unsaved work comes
  first, before any job is cancelled. A schedule that comes due while the igloo waits to be
  finished is skipped with that reason; otherwise a quick one would put the Finish off for ever.
- **A policy that turns jobs off** hides the tab and My jobs, unless the person has jobs from
  before: those stay readable and can be deleted.
- **A job with an open run** cannot be deleted; it is cancelled first.

## D-626: Jobs in the interface and in the editors (§23.4, §12.20, §29)

- **The address names the job and the run**, so a notice opens what it is about.
- **The log** follows the run over the same newline-delimited stream as the other logs. The
  page shows at most the last 5,000 lines that match a search, out of the last 10 MB.
- **Variables are one line each**, as the editor shows them. The agent would take more.
- **Saving a job sends all of it.** The editor holds the whole job, and a partial change would
  need its own rules for what a missing schedule means.
- **The notebook picker** lists folders and `.ipynb` names only, also where downloads are off:
  names of the owner's own files leave nothing, and without them the picker is a guess.
- **Run now from an editor** opens Iglu, which asks before it runs. A link that ran a job by
  being opened could be planted in a README.
- **Mock jobs** end well after a few seconds. The variables `IGLU_MOCK_EXIT` and
  `IGLU_MOCK_SECONDS` on a job make one fail or last, in mock mode alone.
- **Suggested jobs** from `.iglu.yml` come with the file itself (P2 row 12).

## D-627: Jobs in evidence, privacy and configuration (§15.2, §21.1, §13.4)

- **The forensic bundle** now holds the igloo's jobs, runs and job events, and the logs of the
  runs, newest first up to 200 MB. Logs live in the igloo alone, so they are read through its
  agent; what could not be read is named in `not_included`, and stays in the forensic save
  point. This closes the part of D-328 that waited for jobs.
- **Legal hold** on any of a person's igloos keeps their runs in the database and has the
  agents of all their igloos prune no logs.
- **Exported igloo configurations carry their jobs**, with variables, which §23.1 defines as not
  secret, and without runs. Imported jobs are made switched off, so nothing starts on a
  schedule nobody looked at. A job the importer's policy refuses is named in `jobs_not_added`,
  as sites are.

## D-628: How usage is measured and attributed (§14.1, §14.2, #290)

- **One sample is one minute.** The metering pass runs every 30 seconds and does nothing when the
  minute is already recorded, so a late tick skips none. An advisory lock keeps it to one server.
  Minutes when no server ran are not billed: nobody can say what an igloo did then.
- **What an igloo was given counts even when Proxmox does not answer.** Only the used figures are
  then 0. Memory used, data source, site, backup, GPU and Windows figures have columns too, since
  §14.1 lists them although its table does not.
- **Hours are worked out again** for the current hour and the one before on every pass, because
  traffic is written a little late. Whose hour it is comes from its first minute and is never
  changed: this is how a new billing group or cost centre counts from the next hour.
- **A practice igloo is not metered** (§29.3). A request still in the queue has no container and
  is not metered either.
- **Internet traffic holds everything the egress proxy carried**, a data source reached through it
  included. Data gateway traffic is separate. It has no price, because §14.3 names none.
- **AI requests are connections** to a provider's hosts, as in the AI usage report (D-457). The
  proxy does not read inside TLS, so one connection that carries several prompts counts once.
- **Archive storage** has its column and price and stays 0 until cold archive (P2 row 8).
- **`usage.allow_billing_group_choice` is off at first.** The billing group decides which quota and
  budget an igloo counts against, so letting people pick is the firm's decision. The igloo has to be
  stopped or saved for a change, as for its size: quotas count running igloos.

## D-629: Rates (§14.3)

- **Rates that have begun are never changed or removed**, and new ones begin at a full hour that is
  still to come. The cost of a past hour is therefore the same in every report. A wrong price is
  corrected from the next hour on.
- **`allocated` or `used` is part of the rates**, so switching it does not rewrite history.
- **One currency a month.** A new currency begins on the first of a month, in the organisation's
  time zone. Budgets are monthly and hold an amount in the currency of the rates.
- **An AI provider or GPU model without a price is free**, and hours before the first rates have no
  cost and no currency. Neither is an error, so metering can run before anyone has set a price.
- **Published site snapshots** are priced as save points: §14.3 has no rate of their own for them.
- **Rounding.** Prices and costs are floating point until a report. A statement rounds each part to
  the penny before it adds, so what is printed adds up.
- **The estimate** in the new-igloo dialog is the hourly price of the size for the hours and days in
  `usage.estimate_hours_per_day` and `usage.estimate_days` (8 and 21, from §14.3), and its disk for
  30 days, because a disk is there on every day of the month.

## D-630: Budgets (§14.4, §23.3, §24.5, #285, #383)

- **A budget covers the group and every group below it**, as pooled quotas do (§5.8). An igloo is
  held by any used-up budget up its billing group's chain.
- **The figures are up to five minutes old.** Adding up a month on every start would make starts
  wait for reports.
- **Refused, not queued.** Capacity comes back when someone stops; a month's money does not. An igloo
  accepted before the budget ran out is still built, so nobody gets half of one.
- **The hard stop is the owner's policy field** `budget.hard_budget_stop`. It holds creates, starts,
  resumes, a site waking its igloo and job runs, which are recorded as skipped with the reason.
- **Top-ups** last for their month, one can wait at a time, and the person who asked cannot decide
  it. Asking and deciding are already two people, so they do not go through change approval again.
  Setting a budget does.
- **An alert is sent once** for each budget and percentage in a month. If a top-up lifts a team back
  under a percentage, crossing it again tells people again.
- **Members see percentages.** Amounts show what colleagues cost, so they are for group owners and
  people with `budgets.manage` or `usage.read_all`. "Near" means past the highest alert percentage
  below 100.
- **An always-on igloo** needs a budget up its chain. Once the hard stop holds, the igloo goes back to
  its idle stop.

## D-631: Usage in reports, reviews and configuration (§14.5, §13.3, §13.4)

- **Who sees what** is one parameter, `scope`: `mine`, `groups` (what is billed to groups one owns
  and those below) and `all` (what a role with `usage.read_all` reaches).
- **The statement is one HTML file** with a part for each cost centre, sent as a download so that it
  can be filed. It prints without the site around it.
- **Charts use one colour and direct labels.** The parts of a cost are compared by length, and a
  ten-colour stack cannot be told apart.
- **An access review shows a person's cost** since the calendar quarter began, in the organisation's
  time zone. It covers all their igloos, whichever group is reviewed, since the question is whether
  they still use what they have.
- **A bundle carries the rates in force without a date**, and an import starts them at the next full
  hour. Past rates are not exported: they price another Iglu's hours. An import refuses rates whose
  date has passed, because starting them late would be a guess.
- **Exported igloo configurations name no billing group.** An igloo made from one is billed to its new
  owner's own team.

## D-632: How commands are recorded (§12.13)

- **The hook hands each command to the agent over a Unix datagram socket**, with `logger` from
  Debian's essential `bsdutils`. `dev` can write to the socket and not read it, nothing goes to the
  journal, and a prompt never waits when the agent is down.
- **bash reads its own history** for the line, so that a multi-line command comes whole. The hook
  takes over `HISTCONTROL`: lines that start with a space are recorded, then taken out of the
  history as the person asked. Its place in `PROMPT_COMMAND` survives a `~/.bashrc` that sets the
  variable. zsh has `preexec` and `precmd` for this.
- **Known ways around it** are a shell that does not read the hook, history switched off, and
  commands that are not typed at a prompt. §12.13 accepts these: the control is advisory. They are
  listed in the admin guide.
- **On means the igloo's setting or its owner's policies now**, so a new requirement reaches igloos
  made before it. No restart is needed: the agent adds the hook, and terminals opened from then on
  are recorded. The registry said a restart was needed; it no longer does. The agent looks every 10
  seconds whether the hook is still there, and adds it to zsh when that is installed later.
- **Redaction rules** are regular expressions in Go's syntax, as RE2 runs in linear time on hostile
  input. A group named `value` says what to hide, so the rest of the line stays readable. The rules at
  the start cover what §12.13 names, and also variables such as `PGPASSWORD=`, passwords in URLs and
  `Authorization` headers. The console's process list uses the same rules.
- **Hidden twice.** The agent masks before sending, as §12.13 asks. Iglu masks again before it
  stores, because an igloo's owner may have root in it, and an agent may hold older rules.

## D-633: Storing commands and session ends (§12.13)

- **A command has an ID made by the agent**, so a report sent twice is stored once.
- **Limits:** 200 commands and 512 KB in a report, 4,096 characters in a line, 10,000 commands an hour
  from one igloo. The agent keeps up to 5,000 while Iglu does not answer. What it drops is counted
  and audited as `igloo.commands_lost`, so a gap is visible. An igloo that stops sends all it holds
  first, and what Iglu does not take then is counted for the next start.
- **Retention counts from when Iglu received a command.** The time of the command comes from the igloo,
  whose clock its owner may be able to change.
- **Commands outlive the igloo** until their retention ends, and go with the person when that person is
  erased. Merging two records of one person moves them.
- **A session's end is found once a minute** and audited with its length. A database trigger keeps ended
  sessions until that has happened, in the same transaction. During a rolling upgrade an end may be
  audited twice.

## D-634: Who reads recorded commands (§12.13, §21.1, §15.2)

- **The reason travels in a request header**, so that it stays out of addresses and access logs.
- **The read is audited before the answer.** If the event cannot be written, nothing is returned.
- **The igloo picker lists names without a reason.** It shows which igloos have commands and whose they
  are, not what was typed. Deleted igloos stay in it while their commands are kept.
- **Personal data exports need a command auditor's yes**, which §21.1 leaves open in form. A yes covers
  one export, of one person, by the officer who asked, within 7 days. The officer and the person
  concerned cannot give it. Merging the records of either drops the request. While a yes is unused
  the officer cannot ask again, so auditors are not asked twice for one export.
- **A person who wants their own commands asks the privacy officer.** §21.1 keeps them out of the
  download on My data. That download also leaves out that a command auditor read them, because the
  reason may name an investigation, and it always says so, whether anyone did or not.
- **A forensic bundle holds commands only when its exporter is also a command auditor.** Holding
  `forensics.export` alone would otherwise be a way around §12.13.
- **Exports and bundles hold the newest 50 MB of commands** and name what was left out. Without a
  limit, whoever types enough could make the evidence too big to export. 50 MB is about 270,000
  commands and takes the server about 500 MB of memory for a few seconds.

## D-635: Telling people that commands are recorded (§12.13)

- **VS Code and JupyterLab have a status bar item.** RStudio and the terminal app offer no place for
  one, so every recorded shell prints a line when it opens, in every app.
- **The dialog names the policy and the group** that ask for it, and how long commands are kept. The
  igloo's page says the same for as long as it is on.
- **In the demo organisation, contractors are recorded** (`Contractor-Basic`). It is the likeliest place
  for a firm to begin, and it leaves other people's igloos free of the notice.

## D-636: How the anomaly rules are checked (§17.1 to §17.3)

- **One pass a minute, by one server.** An advisory lock keeps the other servers out. Each signal
  reads the tables that already hold sums (usage samples, minute counts of the proxy and the
  gateway, hourly site counts) or an indexed time range of the few event tables, over the rule's own
  window.
- **What a rule measures is fixed when it is made.** The 17 built-in rules cover every signal of
  §17.1 but memory and job run time, which a new rule can use. A rule can be changed and turned off.
  A built-in one cannot be deleted, so that an upgrade never brings back what someone removed.
- **Usual is the 95th percentile of the hours that had any traffic**, over 14 days, or 7 for a site.
  With less than 3 days of it only the fixed limit counts; work at night needs 7 days. A usual under
  0.1 GB, or 10 requests, an hour counts as that much, since 10 times almost nothing is not a
  finding.
- **"No proxied interactive traffic" is an igloo nobody uses**, read from the same last-used time as
  the idle stop.
- **Local time is the firm's** (`system.display_tz`): Iglu does not know where a person is.
- **A new country needs a database file** (`GEOIP_DATABASE_FILE`, MaxMind's format, read with
  `oschwald/maxminddb-golang`). Without one, a new /16 or IPv6 /32 counts. Iglu keeps the range and
  the country of a sign-in for 90 days, and never the address.
- **The same thing again is one alert.** The same thing is the person and the igloo: someone who goes
  on from another igloo gets a second alert, so that a quarantine of the first is not all that is
  done. Within the cooldown it is counted on the alert, and only when there is something newer than
  what was counted before. After someone closes an alert, the
  cooldown runs from then. The audit log has the alert when it is raised, and not each count: a rule
  that stays true would add 1,440 events a day.

- **The hours people work come from people**: the workspace, an editor's Keep working and tunnels. A
  job that starts an igloo at night does not count.

## D-637: What a rule may do (§17.2, §17.3)

- **Actions run apart from the check**, every 15 seconds, so that a slow stop does not hold up the
  rules. Each is done at most once in a cooldown. One that fails says so on the alert and waits for
  a person.
- **Save and stop can wait.** The GPU rule tells the owner first and stops 2 hours later. The stop
  is called off once the rule no longer applies, is turned off or deleted, or someone closes the
  alert. A wait that starts again tells the owner again.
- **Closing an alert calls off all that is not done yet.** An action that is under way is finished,
  and the alert says so.
- **An igloo between two states is stopped after it.** An autosave ends with the igloo running, so
  taking it for a stop would leave the igloo on.
- **A signal offers only the actions that make sense for it.** A team's quota has no igloo to stop,
  and failed sign-ins have none to quarantine.
- **Freeze is a freeze like any other** (§15.1), of that person, for new starts, until someone lifts
  it.
- **Team quota pressure and barrier attempts** were notices of their own (D-231, D-238). They are
  rules now, with the same people told, so their limits can be changed and each firing is an alert.

## D-638: Who sees and hears of an alert (§17.4)

- **`alerts.read` and `alerts.manage` follow a role's reach**, as elsewhere. Nobody sees, handles or
  hears of an alert about themselves, whatever their role: an admin who is mining must not be able
  to close the alert.
- **The audit log is whole.** Whoever holds `audit.read` can find there that an alert was raised
  about them, or about someone behind a barrier, as with any other event. A gap would be worse: the
  log is the evidence, and the SIEM reads it. The platform log, which more people read, names
  neither the person nor the igloo.
- **Information barriers hold.** An alert about someone behind a barrier is left out, and a notice
  to people who are all behind one says only that there is an alert. An open crossing shows it.
- **The roles that are told are settings**, `security` and, for high and critical alerts, also
  `admin`. Changing them takes a second person, because an empty list would silence every alert.
- **The evidence shows no names and no command lines.** The recorded lines stay behind
  `command_audit.read` (D-634).
- **False positives suggest, and do not act.** Two in 90 days about people of one group offer an
  exemption for it, as a change to the rule that someone has to save and, with change approval,
  another person approve.
- **In the live console** the counts follow `alerts.read`, which `helpdesk` does not have. An
  igloo's owner sees an alert on the timeline only when the rule told them.
- **The forensic bundle has every alert about the igloo**, since its exporter investigates that
  igloo.

## D-639: The alert webhook (§17.4)

- **The address is a setting** (`alerts.webhook_url`, first set from `ALERT_WEBHOOK_URL`), and
  sensitive, because chat channels put a token in it. **The signing secret is an environment
  variable** (`IGLU_ALERT_WEBHOOK_SECRET`), as the settings never hold one. Without it nothing is
  sent, and the server says so in its log.
- **The signature covers the time and the body:** `Iglu-Signature: t=<time>,v1=<HMAC-SHA256>`. A
  receiver can refuse an old message that is sent again.
- **No name is in it**, only IDs, the numbers and a link. A chat channel is read by people who may
  not see the alert, and an igloo's or a team's name can give away what a barrier hides.
- **Internal addresses are allowed.** The spec names Splunk, which usually is on the firm's own
  network, and only an admin can set the address. Iglu follows no redirect and shows nothing of the
  answer.
- **It is tried for about a day**, with a wait that doubles up to an hour, and may arrive twice.

## D-640: Alerts in privacy and configuration (§21.1, §13.4)

- **Closed alerts are kept for a year** (`privacy.retention_alerts_days`), counted from when they
  last fired. §21.1 names no period. Open ones stay.
- **An open alert blocks an erasure**, as an investigation does. An export of someone's data has
  their closed alerts only, so that it does not warn someone who is being looked into.
- **Out-of-hours activity is off** until someone turns it on, as §17.2 says. Only while it is on
  does Iglu keep the hours people work, for 30 days.
- **Rules are in bundles as `anomaly-rules/`**, with groups by name. An import refuses a rule that
  names a group the target does not have, because leaving it out would widen the rule. A group that
  a rule names cannot be deleted.
- **The connection pool holds at least 20 connections.** Background passes hold one for their lock
  and use another to work. The driver's default of one for each core was less than the passes that
  can run at once on a small host, and they waited for each other.

## D-706: Who may duplicate, transfer and export (§5.3, §25)

- **The three levels are read from the owner's policies when someone asks**, not from the igloo's
  settings. They say what the owner may do with an igloo, so nothing is stored on the igloo that
  could go out of date.
- **`off` means nobody**, an admin included, for duplicate and export. An admin can always
  transfer, as §25.2 says.
- **`admin_only`** is for the people who already look after others' igloos: `igloos.control`
  (helpdesk, admin) to duplicate, `igloos.support_access` (helpdesk, admin) to export work files.
  They give a reason, step up, and the owner is told. No permission is new.
- **An admin can duplicate someone else's igloo under `approval` too**, with a reason, instead of asking an
  approver: an approval is there for the owner's own wish. Under `admin_only` an admin's own igloo
  needs `igloos.control` over themselves and a reason, like anyone's.
- **Under `approval` staff cannot export the work of their own igloo as staff**: their reason would be
  the only approval.
- **A request about an igloo that is deleted or no longer the requester's ends by itself** at the next
  pass, without a notice: nobody needs to decide it.
- **`approval`** means a yes for each use. For an export it is the download approval of §16. For a
  duplicate it is one approver of the same chain, whose yes is good for one duplicate within 7
  days. For a transfer it is the recipient's own yes, which §18 already lists as the approval for a
  transfer, so `approval` lets the owner offer an igloo and `admin_only` does not.
- **Nobody approves for themselves**, and an information barrier between the approver and the
  requester rules the approver out when they are asked and again when they decide.

## D-707: How an igloo is duplicated (§25.1)

- **The copy belongs to the owner of the source**, whoever makes it. Giving a copy to someone else
  is a transfer, with its checks and the other person's yes.
- **A running igloo is copied from a snapshot.** Proxmox refuses a full clone of a running
  container without one (source and mailing list of pve-container, `PVE/API2/LXC.pm`). The agent
  flushes open files first and Iglu then takes a snapshot named as an autosave, copies from it with
  `snapname`, and removes it. If the server stops half way, an ordinary autosave is left, which the
  normal retention removes. The Proxmox documentation does not say that ZFS storage allows a full
  clone from a container's snapshot; the code copies the mounted snapshot, so it does not depend on
  the storage. The first real cluster has to confirm it.
- **The source shows as being saved while it is copied.** Proxmox locks it (`lock: disk`), so
  nothing else could be done with it either. Open connections go on; new requests to the
  workspace are refused, as for any igloo that is not running. The save and stop modes of an
  emergency stop wait for the copy. Cutting the network works at once.
- **An igloo that runs with network drives is stopped for the copy.** Proxmox refuses to clone a
  container with a bind mount ("unable to clone mount point 'mp0' (type bind)", `PVE/API2/LXC.pm`), and
  a snapshot keeps the configuration it was taken with. Iglu unbinds the drives of the stopped
  container and the next start binds them again. A save point taken with drives connected is refused.
- **The copy is built like any new igloo:** admission, quotas, placement, address, firewall. It is
  cloned on the source's node and then moved if placement chose another. It keeps the source's
  template version and starts with the source's settings, checked against what the owner may have
  now. Its disk may not be smaller than the source's.
- **A copy starts as nobody.** The agent keeps the MAC address that its state belongs to. When it
  finds another one, it deletes its tokens, certificate, host keys and job records and enrols
  again. A source whose template has an agent from before this row cannot do that: its copy fails to
  enrol and ends in error, and the source must move to a newer template first.
- **An igloo that changed hands is not copied for its previous owner**, also when they asked before. One
  that an emergency stop cut off is not copied: the copy would have a network.
- **What does not come along:** secrets, data sources (chosen again in the dialog and checked),
  shares, sites, and the project, as when an igloo moves to a newer template. Jobs come along only when
  asked, and are off until someone turns them on.

## D-708: How a transfer works (§25.2)

- **An admin's transfer is an offer too.** The recipient accepts it, because the igloo then counts
  against their quota and its files become theirs to answer for. An admin gives a reason; the owner
  need not be there.
- **One open offer for each igloo**, and it ends after 7 days, when it is withdrawn, or when the
  igloo or either person goes. The recipient, the limits and the barrier are checked when it is
  made and again when it is accepted.
- **Repository access is checked as the recipient, with their own connection.** When they have not
  connected the provider, the check says that it could not tell. With
  `igloos.transfer_requires_repo_access` on, that counts as missing.
- **A practice igloo, one in quarantine and one on legal hold cannot be transferred.**
- **The change of owner is one transaction**, after the igloo is stopped and saved. If a step before
  it fails, the igloo stays with its owner. The agent's token is revoked in the same transaction,
  and the agent enrols again on the next start. Its sites end right after, so that a transfer that fails
  costs the owner none; hosting's own pass ends them if the server stops in between.
- **The timeline goes along without what it says of the previous owner:** editor settings, dotfiles,
  alerts about them, and the output of setup steps. The audit log keeps its own records.
- **The home folder goes along as it is.** Iglu removes what it put there. It cannot know what else
  someone keeps in it, so both dialogs say so.
- **Only an owner under `approval`, or an admin, offers an igloo.** The admin's offer is not the owner's to
  withdraw. The owner reads the reason and can talk to them.
- **The barrier is judged between owner and recipient**, whoever acts. An admin who may reach both sides
  would otherwise carry files across it.
- **Only repositories that Iglu cloned are checked.** One that someone cloned by hand is not known to Iglu.
  The credential broker refuses the new owner there anyway.
- **The recipient sees only the data sources they could find in the catalogue**, and a count of the others.
  Data access rules and secret names are left out of the settings that change, for the same reason. The
  audit log has the full list.
- **A disk is never made smaller**, so an igloo with a larger one than the recipient may have is refused, and
  so is one from a template they may not use. An AI provider whose policy they have not accepted, and a
  package profile with credentials that are not for them, are taken off.
- **An igloo in the archive changes hands at once.** One for a pull request becomes an ordinary igloo. One
  that another copy waits for, or that an emergency stop cut off, is refused.
- **The recipient's own editor settings replace the old ones if they have saved any.** Their dotfiles are not
  run in an igloo that is already set up. The project is kept only if they are in it.
- **Shares and support access end with the ownership.** They were given for the previous owner's files. The
  new owner shares anew, and support staff ask again.
- **Closed offers are deleted after 30 days.** They hold a message and names; the audit log keeps the facts.

## D-709: Exporting work files (§25.3, §16)

- **It is a download request of another kind.** It has the same approvers, link, watermarking
  rules, staging store and history. Making the archive takes minutes, so the request starts as
  `preparing`.
- **The server makes the archive it hands out.** The agent streams the folder, and the server
  checks each file as for any download and writes what passes into a new `.tar.zst`. Files of a
  blocked type are left out and named in the manifest, as one `.pem` should not stop an export of a
  whole project.
- **The approver sees a manifest instead of a preview**, with sizes, what was left out and what the
  scan found.
- **An export is never approved automatically**, however small. When someone with
  `igloos.support_access` exports, their reason is the approval. They may under `approval` too, as for
  a duplicate (D-706).
- **One export holds at most 10 GB before compression** (`downloads.export_max_gb`) and 500,000 entries, and a server
  makes two at a time, one for each owner. §25.3 names no limit, and an export fills the staging store that downloads
  share.
- **Links are in the manifest with where they point**, as a target is text that leaves too. A link is kept only
  if it stays in the work folder whatever other links it meets, so `..` may only come first in it.
- **The Git history is not scanned.** It goes along as Git stores it, compressed. Unpacking every version of every file
  would take longer than the export, and hooks look for secrets before a commit.
- **`file_download` clamps `export`** (§5.3): `export` counts as off while the igloo or its owner's
  policies allow no plain download (#101).

## D-710: Full exports and imports (§25.3, §15.3)

- **`EXPORT_PATH` is a Proxmox directory storage**, named in `igloos.export_storage`. The Proxmox
  API takes a path (`dumpdir`) only from root, and Iglu's token is never root. An admin mounts the
  path as a storage; the installation guide says how.
- **Only an admin, with a reason and a step-up.** The export is a `vzdump` backup with the same
  exclusions as Iglu's own backups, so secrets and network drives are not in it.
- **An import is a new igloo for someone an admin picks**, restored from a file in that storage.
  Its settings are clamped to what that person may have. A file that Iglu did not write can be
  imported when the admin says which template it came from.
- **The storage is its own**, neither the one for backups nor the archive: backup jobs prune what
  they find of a container, and an import may read any file there.
- **`features.export: off` stops an admin too**, as it says that nothing leaves these igloos. The
  admin changes the policy first, which is on the record.
- **A running igloo is stopped while its disk is copied**, and starts again, so the copy is
  consistent.
- **The exported igloo's owner is told**, with the reason, when it is exported and again when
  someone else gets an igloo made from it. An information barrier between the owner and the admin
  hides the export; one between the two owners stops the import.
- **An imported container is checked before it starts.** Iglu refuses one with extra mounts,
  devices, network cards, raw LXC options or features that Docker does not need, and one whose disk
  is larger than the new igloo may have. What is on the disk is the admin's judgement, as for a
  template.
- **An export stays until an admin deletes it**, also after its igloo is gone, and stops the
  erasure of its owner (§21.1) until then. So does a failed one: Proxmox may finish the file after the
  server that asked for it has stopped, and Iglu finds it by the export's number in its note. Iglu never
  deletes a file there that it has no record of.
- **A file on a node that left the cluster counts as removed**, or it would block that erasure for good.

## D-711: How a team template is made (§12.16)

- **A copy is cleaned, and a copy of that becomes the template.** The spec's "full-clones the sanitised
  snapshot" is this second clone. Files deleted from a disk can be read from its free blocks, so the
  disk that held them never becomes a template.
- **It is made of a saved or stopped igloo**, as the spec says "from a saved igloo". Its disk is then whole,
  and the person's programs are not writing to it.
- **The copy boots shut in**, as in a restore drill: its firewall lets it reach Iglu alone, and its agent enrols
  again under an identity of its own. The request to clean names the copy's network address, so no other
  igloo cleans itself by mistake.
- **The agent removes more than the spec lists.** The sign-ins of the usual tools (cloud commands, package
  managers, database clients, AI assistants), what the person did as root, the cron spools and the journal go too. A
  template with somebody's `~/.aws` in it is what the list is there to prevent.
- **What Docker and Podman keep goes too**, images included. A container's settings often hold a password, its
  volumes hold data, and the scan does not look into images. Igloos fetch or build their images again.
- **The Iglu CA is replaced with the current one.** The spec removes the pin. Without any the agent of a new
  igloo could not check Iglu.
- **The report counts, and names nothing.** Approvers see how many files of each kind went. File names can
  be personal as well.
- **What an install script copied somewhere else stays**, and so does a password in a script. The dialog and the
  guide say it. Looking for secrets in every file would seem to promise more than it can keep.
- **An author with `sudo` could mislead the agent that cleans.** Nothing inside an igloo can prevent that. The guide
  says who should not have both rights; the second copy, the scan and the approval do not rely on the
  igloo's own programs.
- **The work folder cannot be kept while firm data is attached.** Only what is attached now is looked at: Iglu does
  not know what somebody copied earlier.
- **Both are checked again when the copy begins**, as the request may have waited while its author started the igloo or
  attached data. It then fails with the reason. A server that stops during this first copy leaves the igloo in
  error, as with a duplicate, and the author asks again; the later steps begin again by themselves.
- **A link in the place of something that has to be cleaned, or on the way to it, stops it**, with a sentence that says
  which. Removing the link would leave what it leads to. A link to nothing, or to `/dev/null`, is just removed.
- **`POST /sanitise` belongs to agent protocol 1.** That protocol came with this same release and no agent was
  built with it before.
- **The Proxmox call is `POST /nodes/{node}/lxc/{vmid}/template`** ("Create a Template" in the API viewer). It answers with
  a task or with nothing, depending on the version, so Iglu takes both and then looks whether the
  container is a template. It was tried against the simulated Proxmox only.
- **Virtual machine igloos are refused.** The spec speaks of containers and `/home/dev`.

## D-712: Who approves a team template, and versions (§12.16)

- **Every group's owners answer**, also when the author owns one of them: nobody approves their own. For a group
  that nobody else owns, someone with `catalog.templates.manage` answers.
- **`auto` falls back to approval** when the scan found a critical vulnerability with a fix, as the spec says,
  and also when there was no scan. "Nobody looked" is not "nothing found".
- **Versions count 1, 2, 3.** The date in an official version says when it was rebuilt; here the author's note says
  what is new. A deleted version keeps its number, so that an igloo's "version 2" means one thing.
- **A next version keeps the name and the groups**, needs membership of the group it belongs to, and is approved by
  every group again. Sharing with one more group needs a new template, or its owners would get versions they
  have not seen.
- **The id is `team-<name>-<4 hex digits>`.** Two groups can use the same name. Official ids may not start with `team-`.
  An id is never given out twice, since igloos and rules name a template by it.
- **The built-in group Everyone is not offered.** A template for the whole firm is an official one.
- **An unanswered one is withdrawn after 30 days**, and one that came to nothing is kept for 90. The clean copy's
  container goes at once.
- **The leading server makes them one after the other.** After a server stopped, the work begins again from the
  start, three times at most. A freeze holds it up and does not fail it.

## D-713: Who may use a team template, and barriers (§12.16, §5.9)

- **Membership and the base.** Someone needs a group it is shared with, and the official template it came from in
  their `igloos.allowed_templates`. A `team-…` id in that list opens nothing, or an edit of a policy would
  get round the approval.
- **A barrier looks at the authors' groups** of all versions, as they were when each was published, and at the group it
  belongs to. No crossing opens it: a crossing is for two people and some days, and a template's igloos stay.
  A group's owner on the other side neither sees nor manages it, and nobody across publishes its next version. The same
  holds while it waits for approval: such an owner counts as none, so a manager of templates may answer instead.
- **Data rules do not take a team template for its base.** A rule that says "only from `python-data`" is about an
  image the firm built.
- **Freeze and emergency stop of an official template include what came from it.** Someone who stops a template does it
  because of what is in it.
- **Two policy fields are new:** `templates.naming_rule`, for the naming rule that §12.16 mentions, and
  `templates.require_tutorials`, for §29.3's list of what training can unlock. Both start empty.
- **The Team templates link shows only to people with something there**: one they can see, make, manage or decide.

## D-714: Looking after team templates (§12.16, §13.3, §14)

- **Only an admin lifts a block**, since a block may be an admin's. Owners of the group do the rest.
- **`current` is refused while the official version below is blocked.** Otherwise one click would undo what the block
  was for.
- **They are scanned every night like official ones**, by Iglu through iglu-hostd, one at a time. Proxmox locks a template
  while its disk is mounted, so an igloo that is made from it then waits up to the time a scan may take.
- **A new name follows the naming rules of the owner who gives it.**
- **Deleting keeps the row and removes the container** once no igloo is being made from it. Igloos made from it stay, and
  their agents can still enrol, but such an igloo cannot be copied, handed over or restored as new: a copy
  needs a template that is there. An admin's delete is a governed change; an owner's is not, as with
  their members.
- **The group pays for the disk**, by its size in GB, from a usage row without a person, until the container is gone. It does
  not count towards the pooled `total_disk_gb`, which queues igloos: a template would hold up people's work.
- **Access reviews ask the owners of the group** whatever rule the campaign has for other items. When only the author owns
  it, or the group is gone, an admin is asked. Removing means every version.
- **They outlive their author.** An erased author leaves an empty name. A publishing that is still open holds the erasure up
  until it ends, because its copy still has their files.
- **`template_publishes.control_sealed` is not rotated.** It is the token of a copy's agent and is erased when the copy
  is clean.
- **A configuration export leaves them out**: they are disks that exist on one cluster.

## D-715: What becomes a ticket, and what never does (§13.5)

- **Connections and mappings are governed changes**, with a history, an export and the permission
  `integrations.manage`. They have no delete, because tickets point to them: a connection is switched off.
- **Changes to ticketing itself get no ticket**, are always decided in Iglu and need no change number. Otherwise a
  broken connection could keep admins from repairing it.
- **The ninth kind, the collaboration invite, came with live collaboration** (D-941). A new kind of request needs an entry in
  `internal/ticketing/mappings.go`, its rows in the view `ticket_requests` and what decides it.
- **A kind that is not mapped, or whose connection is off, is decided in Iglu.** So is a request whose ticket somebody
  deleted.
- **Tickets are plain text.** ServiceNow and Jira show no Markdown in a description, so the preview shows the text as
  the tool gets it. What a person wrote cannot become markup, a journal tag or a link; only Iglu's own addresses
  are links.

## D-716: The APIs of ServiceNow and Jira (§13.5)

Checked in the makers' documentation in December 2026. Nothing here was tried against a real instance: the tests and mock mode use a
simulated tool that follows these pages.

| What | Source |
|---|---|
| ServiceNow records: `/api/now/table/<table>`, `sysparm_query`, `sysparm_fields`, `sysparm_display_value` | servicenow.com/docs, Table API |
| ServiceNow attachments: `/api/now/attachment/file` | servicenow.com/docs, Attachment API |
| ServiceNow client credentials: `/oauth_token.do`, since Washington DC, with `glide.oauth.inbound.client.credential.grant_type.enabled` | servicenow.com/docs, OAuth client credentials |
| Jira Cloud, version 3 | [OpenAPI file](https://developer.atlassian.com/cloud/jira/platform/swagger-v3.v3.json) |
| Jira Data Center, version 2 | [OpenAPI file](https://developer.atlassian.com/server/jira/platform/jira_software_dc_11003_swagger.v3.json) |
| Text in Jira Cloud | [Atlassian Document Format](https://developer.atlassian.com/cloud/jira/platform/apis/document/structure/) |
| Jira webhooks, signed in `X-Hub-Signature` | [Webhooks](https://developer.atlassian.com/cloud/jira/platform/webhooks/) |
| Client credentials of an Atlassian service account | [OAuth 2.0 credentials](https://support.atlassian.com/user-management/docs/create-oauth-2-0-credential-for-service-accounts/) |
| Personal access tokens | [Data Center](https://confluence.atlassian.com/enterprise/using-personal-access-tokens-1026032365.html) |

- **ServiceNow leaves out the parts of a query that it does not understand.** Iglu compares what comes back with what it asked for.
- **The states that mean yes, no and closed are the admin's to give.** The documentation does not list the stored values of
  every approval and state field, and firms change them. They match by value or by the words people see.
- **OAuth on Jira Cloud goes through `api.atlassian.com`** and needs the site's cloud ID, a field of its own in the
  connection. Data Center takes a personal access token where Cloud takes client credentials.

## D-717: Tickets are made in the background (§13.5)

- **The database notes which requests need a ticket**, so a request never waits and none is forgotten when a server
  stops. One server at a time works through them, every 10 seconds, one connection beside the other.
- **Waits grow from 30 seconds to 10 minutes and never end.** A tool that is down stops the work on its own connection
  only.
- **A lost answer makes no second record in ServiceNow**, which carries Iglu's id. Jira has no field that every project
  lets Iglu set and search by, so there a second issue is possible.
- **The retry queue shows no request content**, only the kind and the ticket's number, because not every admin may read every
  kind of request.
- **A ticket still to be made follows the mapping.** Once its connection is off, or its kind is mapped to another one,
  Iglu forgets it and starts again where the mapping points now.
- **"Not found" ends a ticket only when the connection itself answers.** A wrong address says the same of every ticket,
  and would otherwise end them all.
- **A request that was over before its ticket was made gets none**, unless somebody decided it: then the firm's record
  is complete.
- **Links are kept as long as download records**, `privacy.retention_downloads_days` after they close, and are part of a
  person's data.

## D-718: Decisions from tickets (§13.5, §33)

- **The ticketing tool chooses who may decide. Iglu enforces separation of duties**: nobody who is part of the request,
  nobody across an information barrier, nobody whose account is suspended, and nobody who goes by the requester's name under an
  address Iglu does not know.
- **An approval needs a person whose address or sign-in name the tool shows.** Without one Iglu cannot rule out the
  requester. A rejection is taken without one, since it gives nothing away.
- **One accepted approver is enough**, and the ticket's decision is the whole decision, also where Iglu asks for two people
  or for owners of several groups. The number of approvers is the tool's to require.
- **An approver without an Iglu account is recorded by name** on the ticket's link. Audit events carry
  `source: ticket` and the ticket's number.
- **A refused decision is answered once** with a comment, and counts again after the ticket was set back or somebody else
  decided.
- **Under `ticket` the decide calls answer 409 `decided_in_ticket`**, for approving and rejecting alike. Withdrawing a
  request, declining an igloo and revoking a crossing stay possible: they are not the approval.
- **Webhooks are believed in nothing.** They only make the next look at a ticket due now, and Iglu reads the ticket itself.
  A stolen webhook secret therefore decides nothing. ServiceNow's needs the allowed addresses too, or it is refused.

## D-719: Change numbers (§13.5, §13.1)

- **`change_requests.require_ticket_ref` asks for one only where a change would skip the second person**: an emergency while
  change approval is on.
- **The number has to be an open record of `change_request`** in a ServiceNow connection that is on. When none can be asked,
  the emergency is refused, and a second approver can still approve the change.
- **Switching the setting off is not exempt.** Repairing the connection is (D-715), so nobody is locked out.

## D-720: Report a problem (§13.5)

- **Two steps.** The server gathers the diagnostics and keeps them as a draft; the person reads them and sends. What
  they saw is what helpdesk and the ticket get, because the browser never sends it back.
- **The spec's "never includes" is met by what is gathered**: status, settings, events, the agent's own log and refused
  connections. Every line from an igloo is masked like the live log, shortened, and kept to one line.
- **Only about one's own igloo, or Iglu itself.** One draft per person, at most 20 open reports.
- **Helpdesk is whoever has `igloos.support_access` over the person**, on their side of any barrier. They are notified
  only when no ticket is made. Helpdesk's page lists all reports either way.
- **Closing goes both ways**: the ticket's closed state closes the report, and closing the report closes the ticket. The
  person is told in both cases.
- **Drafts are deleted after a day**, diagnostics with the platform logs and closed reports with the download records.
- **RStudio gets no entry.** The spec asks for two addins there, and Report a problem is one click away on the igloo's page.

## D-721: The invite message on a ticket, and simulated tools (§4.2, §13.5, §30)

- **Iglu comments on an onboarding ticket that exists already**, by its number, and makes none: HR's process starts it.
  The server writes the message, so no free text of a request goes along. A number that two tools have is refused.
- **Links to simulated tickets lead to `/mock/tickets`**, because the simulated tools have no address of their own. The page and its two
  calls answer 404 outside mock mode.
- **Simulated tickets live in memory.** After a restart Iglu finds them gone, and their requests are decided in Iglu.
  That is what happens with a deleted ticket in a real tool too.

## D-800: The iglu command signs in with the OAuth device flow (§24.7, §15.4)

- **RFC 8628, word for word.** `POST /api/device/code`, `/token` and `/revoke` take and give
  what the RFCs say, so the command uses `golang.org/x/oauth2` and a test signs in with that
  library. The command is a public client with no secret.
- **User codes** have eight letters without vowels, about 34 bits. They live ten minutes, and
  approving one needs a signed-in browser under the usual rate limit.
- **The refresh token works once.** Using a spent one again means two machines hold the same
  sign-in, so it ends (RFC 9700 §4.14.2). 30 days are counted from the approval; renewing
  does not extend them.
- **The `tunnel` scope also lets the command start an igloo.** The spec gives a token two
  scopes and lists `iglu start` among the commands. A tunnel needs a running igloo, so the
  right to start one belongs to that scope.
- **A trigger ends the tokens** when an account stops being active, whichever of the several
  ways that happens. They stay ended if the account comes back.
- **The version check** is part of getting a token: the command sends its version, and the
  answer carries the server's. A build that is not a release is not compared.
- **The machine's name** is shown to its person on `/device` and Profile. It is not in the
  audit log, because people name machines after themselves.
- **The break-glass account** can approve no machine.

## D-801: Tunnels are HTTP/2 streams on one WebSocket (§24.7, §19.5)

- **One WebSocket per run of the command**, with HTTP/2 without TLS inside it. Go's standard
  library then does the streams, their flow control, pings and limits. Each TCP connection is
  a `POST` to `/igloos/{id}/ports/{port}` or `/sites/{id}` inside it, and a refusal is an HTTP
  answer in Iglu's usual form.
- **The agent dials.** The spec suggests the loopback relay for apps that listen on
  127.0.0.1. The agent's new `/tunnel` route connects to the igloo's own loopback for any
  port, so there is no relay to set up per port and nothing listens on the igloo's address.
  If 127.0.0.1 refuses, it tries `::1`, where Node 17 and later listen. Site relays do the
  same now.
- **A tunnel is a port or a site in one run of the command**, not a TCP connection: a page load
  can take dozens. The live console, the audit log and the byte counts use that unit.
- **Checks repeat every 5 seconds**, and the full policy every 30. A command lives in the
  memory of one server, and whatever closes a tunnel writes to the database, so quarantine,
  an emergency stop, a revoked site or a suspended person all work the same way. After a
  minute without a working check everything closes.
- **A tunnel an admin closed stays closed** for that run of the command, or it would open again
  with the browser's next request. Closing one is part of `igloos.control`.
- **Limits:** 20 commands per person and 1,000 per server, as the live console has.

## D-802: What the iglu command does on a person's computer (§24.7, §31)

- **The sign-in is a file** with access for its owner alone, as `gh`, `aws` and `kubectl` keep
  theirs. A keychain would need a library per system, and any program of the same person can
  ask a keychain too. A lock file lets several terminals renew without spending the refresh
  token twice.
- **Plain HTTP only to this computer.** Any other server address must be `https`.
- **It listens on 127.0.0.1 only**, and no option changes that.
- **`iglu up` answers for `<site>.localhost` and nothing else**, so a DNS name that points at
  127.0.0.1 gets nothing. It refuses requests other websites cause, by `Sec-Fetch-Site` or
  `Origin`, except for following a link. The apps behind it often have no sign-in, because
  Iglu's edge is theirs on the network.
- **`iglu forward` passes bytes on unread**, as `ssh -L` does, so any protocol works. The threat
  model says what that leaves open.
- **"`iglu host`"** in the plan's row 9 is read as `iglu hosts`, the command the spec names.

## D-803: Releases of the iglu command (§3, §24.7)

- **GoReleaser 2** builds six archives when a tag `vX.Y.Z` is pushed, and `checksums.txt` is
  signed with cosign. There is no signing key: the certificate names this repository's
  release workflow and the tag, and Sigstore's public log records it.
- **No Authenticode signature and no notarisation.** Both need a certificate in the firm's or
  the maintainer's name, which costs money and an identity check. Windows and macOS warn about
  a download until there is one; the guide says to hand the command out through the firm's own
  software centre.
- **Only the command is released.** Iglu itself is still built from a checkout, as
  `docs/admin/installing.md` says.
- `make lint` vets the command for Windows and macOS too, so a break shows before a release.

## D-804: The SSH gateway signs in to igloos itself (§26.3)

- **Two SSH connections, joined by Iglu.** The person's ends at the gateway, which opens a second
  one to the igloo with a key made for that connection. The person's key never reaches an
  igloo, and nothing a person leaves in an igloo's `~/.ssh` opens the port.
- **The igloo is reached before the sign-in succeeds**, so every reason it cannot be shows in the
  same way: a line above `Permission denied` that starts with `Iglu:`. Refusals are audited
  once the key is recognised, except those an editor runs into while it waits for its igloo
  (not running, starting, too many connections).
- **Connections are rows of `tunnels`** with the kind `ssh`, so the checks every 5 seconds, the
  policy check every 30, the byte counts, the live console and its close button are those of
  the `iglu` command. The audit log names them `ssh_session`.
- **The gateway forwards ports itself**, through the igloo's agent and by `hosting.ports`. The
  igloo's own SSH server forwards nothing, so it needs no list of ports.
  `hosting.local_forward` is not asked: it is about the `iglu` command, and SSH already needs
  uploads and downloads on.
- **`sync.local_ide` is an igloo setting**, off until the owner turns it on, because the spec
  checks the igloo's settings and most igloos never need the port. Other settings that are left
  out start from what the policy allows (D-098), so the registry marks this one
  `OptIn`. A policy's `defaults.dialog` can still suggest it. The rule that it needs uploads and
  downloads holds for the igloo's own values too.
- **The gateway's host key is a sealed server key** in the database, made on first use, so
  several Iglu servers have the same key and there is no file to look after.
- **Limits:** ten connections signing in at once from one address and 100 in all, 30 seconds to
  sign in, 100 channels on a connection, 20 connections for each person.
- **`SSH_GATEWAY_PORT=off`** runs without it. A port that is taken is logged, and the rest of
  Iglu starts: people would lose their igloos' web editor over it otherwise.
- **VS Code's own server** needs a forwarded port. The guide gives the VS Code setting that picks
  one within `hosting.ports`. Its socket mode needs forwarded sockets, which Iglu refuses,
  because a socket is not a port that policy can name. This is not tested with VS Code itself.

## D-805: The igloo's SSH server is the agent's (§26.3)

- **A unit of its own, `iglu-sshd.service`,** with a configuration of its own, written while the
  switch is on and removed with it. Debian's `ssh.service` is masked in the template. Nothing in
  `/etc/ssh` is read, so a package upgrade or the person cannot loosen it.
- **It takes `dev`, a key and Iglu's address only,** and the container's firewall lets nobody
  else reach port 22. The keys are in `/run`, owned by root, each with an `expiry-time` one
  minute away, which OpenSSH enforces even if the agent stops.
- **The host key is made in the igloo** and reaches Iglu over the agent's pinned TLS for every
  connection. That is the pin the spec asks for, and a reset igloo needs no attention.
- **A template without OpenSSH** makes igloos that work and refuse local editors with a line
  that says to move to the newest template.

## D-806: How settings sync decides which igloo's settings count (§26.1)

- **An igloo saves only what changed in it.** The spec says the most recent export wins. Taken as
  written, an old igloo that runs for half an hour would replace what the person set up elsewhere
  this morning. So Iglu keeps, for each igloo, a hash of the settings the two last agreed on, and
  a save makes a version only when the igloo's hash is another one.
- **An old state that comes back is no change.** After a restore, a rollback or a failed import,
  what the igloo holds is taken as its starting point and is not saved.
- **The first save** of an igloo that existed before the feature counts only if its owner has no
  version yet.
- **Versions are rows of `user_settings_sync`**, five for each person. Going back to one makes it
  the newest.
- **The files are encrypted** with `IGLU_ENC_KEYS`, because people keep tokens in `settings.json`.
  The spec's `files_json` is therefore `files_enc`. The personal data export lists the versions
  and says where to see the text, so that My data is no way around `features.file_download`.
- **Extensions are checked by Iglu's server** against the igloo's own policy and installed one at
  a time once the igloo runs, so a slow gallery does not hold up a new igloo. A skipped or failed
  one stays on the person's list. One that the template already brings is not listed as theirs.
- **Machine settings.** The agent writes `telemetry.telemetryLevel`, `http.proxy` and
  `extensions.allowed` to code-server's machine settings. The gallery is `EXTENSIONS_GALLERY` in
  code-server's environment, as its
  [FAQ](https://coder.com/docs/code-server/FAQ) says, so no setting can change it.
- **Stopping an igloo waits 20 seconds** at most for the save. An emergency stop and a quarantine do
  not wait. A failure never keeps an igloo from starting or stopping: it is tried five times and
  then shown in the igloo's events.
- **An igloo under an emergency stop gives and gets nothing.** It may be compromised, so its
  settings do not reach the person's other igloos, and it is not sent the token that clones their
  dotfiles. What was still to come waits until the stop is lifted.

## D-807: Dotfiles run once, as the person (§26.2)

- **They are applied after the igloo runs**, by the same worker as the extensions. The person can
  work meanwhile, and Iglu can restart in between. A new igloo, a reset one and one that moves
  to a newer template get them. A restored or resumed one has them already.
- **The script runs in a login shell as `dev`** with the environment of the person's own terminal, in
  a process group that is stopped whole after 5 minutes. A script without its execute bit runs
  with `bash`.
- **A script that fails is not run again**, because it may have done half its work. The person gets a
  notification, the event shows the last 4,000 characters it printed, and injected secrets are
  masked in them.
- **Linked files replace the template's.** What was there is kept as `NAME.before-dotfiles`.
- **Only `on` lets files be downloaded** from Profile, as the spec says. With `approval`, a person
  can still read the files on the page.
- **`DELETE /api/me/dotfiles`** is added to the spec's `GET` and `PUT`, to remove the choice.

## D-808: The tools of iglu mcp run on the server (§26.4)

- **`iglu mcp` only passes calls on.** The tools, their texts and schemas, the policy, the previews,
  the limit and the audit are the server's (`GET /api/mcp`, `POST /api/mcp/tools/{tool}`). An old
  command on a laptop cannot skip a check, and a new tool needs no new command. The command reads
  the list once, when the assistant starts it, and the server checks every call again.
- **A tool calls the handler of the page it stands for**, as the person and without their roles, and
  passes on only the fields it names. So it can do no more than the page, and a field added to a
  page later does not reach an AI service by itself.
- **Built with the official Go SDK, v1.9.1.** It answers with the newest protocol version that it and
  the assistant both know. The types of its tools' arguments become the JSON Schemas it lists.
- **Only the `iglu` command's sign-in may call a tool.** A browser session is refused, because it
  can hold roles.
- **The scope `mcp` opens these two operations alone.** An existing sign-in cannot gain it:
  `iglu login --mcp` makes a new one, which the person approves in the browser.

## D-809: What an AI assistant is told, and when it may act (§26.4)

- **A preview's token is sealed** with `IGLU_ENC_KEYS` for its person, tool and arguments, so Iglu
  stores nothing for a preview that nobody confirms. It lasts 10 minutes and works once: a repeat
  gets the first answer back. If what the preview said is no longer true, nothing is done and the
  assistant gets a new preview.
- **Iglu cannot see whether the person agreed.** `confirm` comes from the assistant. The two
  steps make the consequence visible in the conversation, and the policy field `ai.mcp` is what
  limits it.
- **Left out of every answer:** other people's names and addresses, file names, a job's command,
  parameters and environment, and the details of a refusal. `search` finds igloos, sites, jobs,
  data sources, projects, repositories, templates and help, and not people or groups.
- **`request_access`** can ask for a data source or a policy field. It never says who decides.
- **`job_log_tail` needs `features.file_download: on`** for the igloo, besides `ai.mcp_logs`. A
  log can print any file, so it would otherwise be a way around that setting. The igloo's agent
  masks the secrets it was given, and the server then masks what looks like a token or password.
- **The limit of 60 calls a minute** is `ai.mcp_calls_per_minute`, for each person and in each
  server's memory, as the other limits are (D-020). Refused calls are audited up to the
  same number a minute, so that a loop cannot fill the audit log.
- **Profile shows the newest 50 calls of 30 days**, read from the audit log. Nothing else keeps them.

## D-810: Branch protection profiles and when they are put on (§10.1)

- **A catalogue like locations:** `branch_protection_profiles`, read with `policies.read`, changed
  with `catalog.projects.manage`, with change approval, history, audit and bundles. The spec names
  four rules, and a profile holds those. At least one must be on.
- **A location names one profile** in `branch_protection_profile_id`, the field the spec already
  gives it. A profile that a location names cannot be deleted.
- **It is put on after the first commit.** GitHub and Azure DevOps both refuse a direct push to a
  branch that needs pull requests, and the person's igloo pushes the starter directly. A background
  task looks every 15 seconds for repositories whose starter is in. A repository without a
  starter has no branch to protect until someone pushes, so Iglu looks again less and less often:
  after a tenth of the time it has waited, from a minute up to a day.
- **The step has a state of its own** (`protect_step`, `protect_problem`), because the starter's step and
  problem would otherwise hide it. Skipped with a problem means the branch is open, and the
  project page says so with **Retry**.
- **The profile's id is copied to the project** when the repository is made. A profile changed
  before the first commit goes on as it then stands. Repositories that are already protected keep
  their rules: Iglu does not watch or repair them.
- **An approval is lost when the pull request changes**, on both providers. Otherwise a
  change could be added after its review. The spec does not say, so this is the safer choice.
- **Failed steps in a project's activity.** The list read a failed starter commit as done. Each
  entry now says whether it failed.

## D-811: The identities Iglu protects branches with (§10.1, §18)

- **GitHub: the App's private key**, from the Key Vault secret named in
  `source.github_app_key_ref`, or from the file in `IGLU_GITHUB_APP_KEY_FILE` for a firm without Key
  Vault. The app signs a token with its client ID, which GitHub recommends as the issuer, so there is no
  setting for the App ID. Each use asks for an installation token for one repository with
  `administration: write` and `contents: read`
  ([installation tokens](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app),
  checked 2026-12-22).
- **GitHub: a repository ruleset** ([rules](https://docs.github.com/en/rest/repos/rules)), found
  again by its name, "Iglu branch protection". Classic branch protection has no such name and one set of
  settings per branch, so Iglu could overwrite what an administrator set.
- **Azure DevOps: a Microsoft Entra service principal**, its client ID in
  `source.ado_identity_client_id` and its secret in Key Vault under
  `source.ado_identity_secret_ref`. Microsoft
  [recommends it over personal access tokens](https://learn.microsoft.com/en-us/azure/devops/integrate/get-started/authentication/service-principal-managed-identity),
  which belong to a person and expire.
- **Azure DevOps: [policy configurations](https://learn.microsoft.com/en-us/rest/api/azure/devops/policy/configurations)**,
  scoped to the one branch: minimum reviewers, and one status policy for each check. Microsoft
  documents no id for the status policy type, so Iglu looks it up by its name, "Status".
- **What Azure DevOps cannot do the same way.** It has no policy against force pushes; a branch with a
  required policy refuses every direct push, so a profile with that rule alone is refused for an
  Azure DevOps location. Its reviewer policy counts to one at least, so 0 approvals lets the
  author's own count. A build validation policy needs a pipeline that exists, so an
  administrator adds the code-quality pipeline by hand once it is there.
- **Not tested against the real services.** The requests follow the pages above and are tested against
  a local server that checks them. Mock mode has both providers.

## D-812: What goes to the configuration repository, and when (§13.4)

- **What:** every settings category and every kind of object except invitations, igloo
  configurations with presets, and projects, and without hand-added group members or starters'
  archives. The spec says "the YAML export"; those kinds are people's own work and details, and a
  git history cannot forget them (§21.1). Nightly backups still hold them.
- **When:** a background task looks every 30 seconds whether a change request was applied that no commit
  carries (`change_requests.git_commit`), and reads the repository every ten minutes in any case.
  Changes applied within one pass share a commit that names each. Iglu exports its configuration
  as it is now, so it could not say what each one alone changed.
- **One server at a time** holds the row in `config_git` while it talks to the repository. Another
  one passes it over. A push that finds a newer commit is made again on top of it.
- **An edit is never written over.** For each file Iglu keeps the hash both sides last agreed on.
  A file that still has it takes Iglu's change, and any other is drift. Files are compared as
  values, so layout and comments do not count. The spec asks only to show drift; overwriting it
  would lose a reviewed change that nobody has proposed yet.
- **Drift is settled with git or with an import.** There is no "overwrite the repository" button: a revert
  does that and keeps who did it.
- **Propose from git is an unsigned import.** Signing it with Iglu's key would say Iglu wrote it. It
  gets the warning and the extra confirmation the spec asks for on unsigned bundles, then four eyes.
  Iglu first commits what it has not committed yet, or the proposal would take that back.

## D-813: go-git for the configuration repository (§3, §13.4)

- **`github.com/go-git/go-git/v5` v5.19.5** is a library beyond §3's list. The server's image is distroless
  and has no git program, and the providers' own APIs would tie this to GitHub and Azure DevOps.
  Writing the protocol by hand is a pack parser more to maintain.
- **Only https, no redirects, no working tree.** Everything is in memory: the newest commit of one
  branch, up to 256 MB, counted before an object is unpacked. Links and submodules are passed over,
  so nothing in the repository becomes a path on the server.
- **Azure DevOps** needs a capability go-git supports for a fresh clone only
  ([its own example](https://github.com/go-git/go-git/blob/v5.19.5/_examples/azure_devops/main.go)). Iglu
  makes a fresh, shallow one each time.
- **Tested against git's own HTTP server**, which checks what Iglu wrote with `git fsck --strict`. It was
  not tried against the real GitHub or Azure DevOps. Mock mode has a repository in memory,
  where a colleague edits a group after Iglu's first commit.

## D-700: How storage encryption is checked, and what counts (§18)

- **The script runs as root where the disk is**, so Iglu never looks itself. iglu-hostd carries the same
  script inside its program (`storage_encryption_check`), and people run it by hand or from cron on hosts
  without one. Both send the same JSON.
- **Encrypted means every layer below is.** A ZFS dataset with native encryption and no open dataset
  under it, or a volume group, pool or file system whose every disk is an open LUKS device. A
  Proxmox Backup Server storage counts when it has a client-side key.
- **What cannot be looked at counts as not encrypted:** btrfs, Ceph, NFS and SMB. Ceph's own
  encryption is set per disk on other nodes and Proxmox reports it nowhere a node's script can trust.
- **A result counts for 7 days** (spec) and is listed for 30, so a host that was taken away leaves
  the card by itself.
- **iglu-hostd is asked every 24 hours**, on the schedule §5.7's table asks for
  (`storage.check_every_hours`). A node that does not answer is asked again ten minutes later.
- **One forced SSH command for both reports.** `import-scan-ssh.sh` also takes `storage-check`, and no
  other word, so a node needs one key. The key's line in `authorized_keys` names the node, and Iglu
  takes a check of that node only: one node cannot call another one encrypted.
- **The archive storage** (`saving.archive_storage`, §12.8) is on the card like the backup storage. An
  archive is an igloo's only copy, and whichever node the igloo was on writes it.

## D-701: How Iglu knows its own folders (§18)

- **A marker, as the spec asks.** Iglu writes 32 random hex digits to `.iglu-volume` in each folder,
  and a check reports what it read there. Paths alone prove little: a container and its host, or a
  server and its file server, name one folder differently.
- **The folders are** download staging, forensic bundles, configuration backups, the runtime store and the
  audit archive. The spec names the first two; the others hold the same kinds of data. Folders
  that are not set are left out, but for staging (D-702).
- **Published sites and uploaded starters are not among them.** They are sealed in the database, so
  §5.7's "site storage location" has nothing to name, and there is no such setting.
- **`IGLU_DOWNLOAD_STAGING_PATH` is a first value now** of the setting `storage.staging_path`, because
  §5.7 lists the staging location among the settings. An existing install keeps its folder: the
  value is taken over at the first start of this version.
- **The network drives' folder** is on the card and stops nothing: it holds mount points, and the
  files are on the firm's file servers.
- **The database** is judged by its connection only, since nothing on Iglu's side can see the
  disk it writes to. The guide asks for an encrypted one.

## D-702: What requiring encrypted storage does (§18, §31)

- **New igloos and moves wait** until a node with the igloo storage was found encrypted in the last 7
  days. An igloo already on another node keeps starting there: its data is on that disk in any
  case, and refusing would only lock its owner out. New igloos that wait are not ahead of it in the
  queue, since they can never have the room on its node.
- **A new igloo may be cloned on its template's node** and moved from there before its first start.
  The clone holds the template and nothing of a person.
- **Iglu does not start** (§31) when the igloo storage was found encrypted on no node, when the backup
  or archive storage was not on some node that has it, or when one of its own folders was not. For
  igloos one encrypted node is enough, since placement keeps them off the others. Every node makes
  backups and archives, so for those each must pass. A node that is off counts only when its last
  check found the storage open: it writes nothing there, and nobody can check it. Iglu asks the nodes once more before it gives up, or a
  server that was off for a week could not come back by itself.
- **`IGLU_ALLOW_INSECURE_DEV` starts it anyway** with a warning, like the other checks of §31. Mock mode
  does not stop either.
- **A setting that would keep Iglu from starting is refused**, in the page, in an import and in a
  rollback: turning the requirement on while something is open, or pointing a folder at a place
  nobody checked. What was already missing does not block unrelated changes.
- **No staging folder counts as a problem** while encryption is required, since direct downloads
  then pass through the system's temporary folder. The folder a running Iglu still uses after the setting
  changed is judged too, until the restart.
- **The setting needs a second person** (four eyes), and so does the staging folder, because turning either
  around weakens where data rests.

## D-703: Who an igloo is shared with, and for how long (§12.14)

- **Policies let nobody share until one says so**, as for every other way data moves. `share_max_days` has
  no default in the spec: 0 or nothing means the usual 7 days.
- **Everyone is not a group two people have in common.** Otherwise `same_group` would mean `any_user`.
- **A share holds to the rules of today.** The owner's policies, the group in common, barriers and
  suspensions are read again at every request, so nobody has to clean up after a change.
- **The refusal does not say why**: "You cannot share this igloo with that person" is the same for a
  suspended account, another group and a barrier. The search leaves such people out.
- **Sharing again with the same person starts the share anew.** Two shares with one person would have
  two dates, and stopping one would seem not to work.
- **The owner sees when each person last opened a file**, not which one. The audit log has the paths.
- **Opening a share starts a saved igloo once for each time the page is loaded**, or a visitor's open tab would
  bring back an igloo its owner has just saved.

## D-704: What the viewer never shows (§12.14)

- **More than the spec's list:** all of `.git` and any `x.git`, where it names `.git/config`. Hooks and
  stored credentials there can hold tokens too.
- **`SHARE_DENY_GLOBS` starts with the names common tools keep credentials under.** The spec gives no value.
  An empty start would share `id_rsa` on the first day. Letter case is ignored, and a hidden folder hides what
  is in it.
- **`[` and `\` are refused in a pattern.** One that cannot be read would have to hide everything.
- **A hidden name is answered as one that does not exist.** The listing leaves it out.
- **The server filters, not the agent.** A change of the list then holds at once for every igloo.
- **The agent has endpoints of its own for the view**, where the spec names `GET /files` and `GET /file`. Those
  show the home folder to other callers, and an agent from before this change would answer them for a share.
- **Links are not followed at all**, or a hidden file would have a second name. Only a program in the igloo
  could swap one in between the check and the read, and that program can copy the file too.
- **Commits come from a folder with a `.git` folder of its own.** Without one git would look further up, and
  answer from a repository that holds the home's dotfiles. A linked worktree therefore shows none.
- **Names decide, contents do not.** Looking for secrets in every file someone opens would be slow, and
  would seem to promise more than it can keep. The guide says so.
- **Colours stop at 200,000 characters.** A longer file is shown plain, since every coloured word is an
  element of the page.

## D-705: Support access (§20)

- **Reading files needs `igloos.support_access`**, for owners within the role's reach, a reason and a recent
  sign-in. It is the same viewer, with the same hidden names, as a share.
- **The workspace always waits for a second admin**, also where change approval is off, because §20 asks for
  one. The time runs from the approval. There is no emergency way round it: quarantine and the forensic viewer
  are for that.
- **"Requires `admin`" means the role for the whole organisation.** Someone who administers one group cannot
  become everyone's colleague.
- **"Flagged `security_investigation` by `security`"** needs `forensics.export` on top of
  `igloos.support_access`. The `security` role has the first and not the second in §4.1's table, and security
  has a viewer of its own for igloos in quarantine.
- **A security investigation of a workspace is refused when the owner can read change requests**, or could
  switch on a role that can. They would find it among them. Their files can still be looked at.
- **Owners do not see other people's sessions in their igloos**, in their live view or in the console. The
  console cannot say who is investigating, so it leaves out every visitor. A notice tells them of the rest.
- **Support staff get no downloads and none of the owner's ports.** They come to look and repair. The rest
  of the workspace is the owner's, since code-server has no read-only mode.
- **Open windows are checked every 30 seconds**, and close when the time is up, the role is gone or a barrier
  came between.
- **Only opening a file, a list of commits or a workspace counts as an attempt across a barrier.** A page left open asks
  again every 30 seconds and would otherwise tell compliance of an attempt each time.
- **Commands typed there are recorded under the name of the support staff** since D-936, which gives them an editor and a
  terminal of their own. JupyterLab and RStudio still run as the owner; the audit log says who had them open.

## D-814: Which repositories may set igloos up, and what counts as the file (§11.1)

- **Trust is a list of names, empty at first.** `source.trusted_repo_patterns` holds globs over the
  full name, and `source.repo_config` in the person's policy has to be `trusted_only`. Whoever
  writes to such a repository runs commands in other people's igloos, so nothing is trusted by
  default. The spec's global `repo_config` switch is that same entry's firm-wide value and
  [ceiling](admin/policies.md#ceilings): a ceiling of `off` turns it off for everyone.
- **The file is read with the person's own access**, at the branch, tag or commit they chose. Only the
  first repository in the dialog counts: two files could not both decide the size.
- **Only a branch or a tag counts as the repository's own.** GitHub also finds a fork's commits and
  pull requests through the repository, and their writers were never trusted. A branch whose name looks
  like a commit (`deadbeef`) is therefore not trusted either.
- **For an untrusted repository the API gives the file's name and nothing of what it says.**
- **The digest ties the three readings together.** The dialog sends back the SHA-256 it was given, Create
  reads the file again and refuses with `repo_config_changed` when they differ, and the agent
  refuses a step when the clone's file has another. A branch that moves between the dialog and the
  clone therefore fails the first step and says why, and **Retry setup** takes the new file.
- **`devcontainer.json`:** a `postCreateCommand` that is a text is a shell line by
  [the format's own rules](https://containers.dev/implementors/json_reference/#lifecycle-scripts),
  so it runs as `/bin/sh -c`. An object of commands runs one after another, since a setup is a list of
  steps. `.iglu.yml` takes lists only.
- **`runtimes: { python: "3.12" }`** means the newest 3.12 release the person may install.

## D-815: How a repository's requests meet the dialog's defaults (§6, §11.1)

- **A list adds to the person's own default, and anything else takes its place.** A repository that
  needs one egress set should not take away those the person always has.
- **Unticking the box undoes the suggestion** and leaves what the person changed since. The chip goes from
  a value as soon as it is no longer the suggested one.
- **What the person may not have is left out before it reaches the form**, so Create never fails for
  it. The request form opens with their present value and what the file asks for.
- **A file with mistakes asks for nothing.** Using half of one could start an igloo in a way nobody
  wrote down.

## D-816: How setup steps run (§11.1, §23.3)

- **The igloo is `running` while its steps run.** The spec names the failed state
  `running (setup failed)`, so the steps come after `running`, and the person can open the igloo
  meanwhile. No new igloo status exists: the state is in `igloo_setup`.
- **A step runs as a job does**, as a systemd unit with the same memory limit (90% of the igloo's), log
  masking and report of its end. It does not count as one of the person's jobs.
- **A step that is not heard of for ten minutes has failed**, and so has one whose igloo stopped. Iglu asks
  for a step again with the same id until the agent answers, and the agent runs an id once.
- **Output is for the owner.** It can hold data, as a job's log can. Others who may see the igloo see
  the commands and how they went. The last 32 KB of each step is kept for 30 days.
- **A reset sets the setup back, and cloning the repository again runs it again.** The reset removes the
  clone, and there is nothing to run the steps in before.
- **The repository's variables reach `dev`'s shells, steps and jobs, and not root's.** A variable such as
  `LD_PRELOAD` can change what a program loads.
- **A repository may not set the shell's history variables.** Command audit (D-632) reads the history, so
  `HISTSIZE=0` in one file would stop recording for everyone who works on the repository.
- **The repository's extensions are not saved to the person's own list** by settings sync.

## D-817: A server may open at least 20 database connections (§3)

- **The pool's limit is 20, or the number of processors when that is higher.** The library's own default is
  four on a small server. Each background pass (reconcile, jobs, metering, repository setup) holds one
  connection for its lock and takes others for its work, so four passes that began together waited for
  each other and the server never became ready.
- **A lower `pool_max_conns` in the URL is raised to 20**, and a higher one is kept. Postgres allows 100
  connections by default.

## D-818: Which pull requests open in an igloo, and how they are checked out (§11.2)

- **The igloo keeps its pull request in `pr_ref_json`**, a column that has been there since the first
  igloos, so this needs no migration. Next to the spec's five fields it holds what the card shows
  and what the clean-up needs: title, address, newest known commit, state, when it closed.
- **Iglu asks the provider as the igloo's owner**, for the list, for opening one and for every later look.
  Nobody learns of a pull request they could not open at the provider.
- **It is checked out on a branch of its own, `pr-12`**, so the igloo can also hold the repository's branches.
  GitHub gives `refs/pull/12/head`; Azure DevOps gives the source branch. When the branch is in the
  same repository, a push from `pr-12` goes to it.
- **Pull requests from forks are off by default and stay limited when on.** Their settings file and setup
  steps are never used, because D-814 trusts a repository's own branches only. GitHub serves a fork's
  commits through the main repository. Azure DevOps does not, so there Iglu clones the fork, if the
  person may.
- **Fetching and updating run no git hooks.** A repository can point git at hooks in its own files, and an
  update would then run the pull request's new one, with the reviewer's token at hand, before they
  looked at it.
- **`defaults.pr_size` only makes the igloo smaller.** Each part is the lower of the person's usual size
  and the policy's value, 2 cores and 4 GB when nobody set it. The person can change it in the dialog
  within their policy.
- **One repository per igloo.** Create refuses `repos` next to `pr`.

## D-819: What happens to the igloo when its pull request closes (§11.2)

- **Each closing stops the igloo once.** An owner who starts it again keeps it running until it is
  deleted. Opening the pull request again clears the clock.
- **Work that is on no remote keeps the igloo, and so does not knowing.** The agent looks at every
  repository in the work folder, at commits on every branch and at stashes, and Iglu notes the answer
  each time the igloo stops. The owner is told once, and can delete the igloo in the usual way, by
  typing its name. That is the spec's explicit confirmation.
- **Merged is final** at both providers, so Iglu stops asking about a merged one. A closed one is asked about again before
  the deletion, and a provider that does not answer puts the deletion off.
- **The last look is under the igloo's own lock.** The igloo stays when its owner chose **Keep**, or the pull
  request was opened again, a moment earlier.
- **Losing access says nothing about the pull request.** An igloo whose owner can no longer read the
  repository is left alone while its pull request was open when last seen. One already known to be
  closed is still cleaned up.
- **A copy of the igloo is a normal one**: a restored backup, or a move to a newer template.
- **Keep needs room under `igloos.max_igloos`** and changes the kind from `pr` to `normal`. The badge goes too.

## D-820: "Update to latest" (§11.2)

- **Only the owner may do it**, since Iglu fetches with the owner's own access. Admins with
  `igloos.control` may still stop the igloo or keep it.
- **It lists what would be lost and does nothing until the person agrees.** The agent checks again just
  before the reset, so work saved between the question and the update is safe. An agreed update deletes
  changed files and unpushed commits of the pull request's branch. Other branches and stashes stay,
  so they alone do not make it ask.
- **Setup steps do not run again.** They may have changed what the person set up since; **Retry setup** and
  the terminal are there for that.

## D-821: Webhooks only say where to look (§11.2, §28)

- **An event names a pull request, and Iglu looks it up itself.** Its state in the payload is not used. An
  event that is forged, old or sent twice costs one lookup.
- **GitHub signs with HMAC-SHA256, Azure DevOps sends a user name and password**
  ([GitHub](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries),
  [Azure DevOps](https://learn.microsoft.com/en-us/azure/devops/service-hooks/services/webhooks)).
  The user name is always `iglu`. Both secrets are in Key Vault, and Iglu keeps a value it read for one
  minute. Without a secret the address answers 404.
- **The Azure DevOps organisation is left out of the match**, because events carry it only inside addresses that
  come in several forms. A project and repository of the same name in another organisation is then
  looked up for nothing.
- **Answer first, look after.** Iglu answers 202 and looks the pull request up in the background, four at a time and for two
  minutes at most. What it misses, the look every ten minutes finds.

## D-822: What the archive holds (§12.8)

- **An archive is one vzdump of the stopped disk**, made with the API's `vzdump` call, mode `stop`,
  compression `zstd` ([Proxmox VE API](https://pve.proxmox.com/pve-docs/api-viewer/)), with `remove=0`, so the
  token needs no right to prune. It leaves out the agent's credentials, as igloo backups do, so a resumed
  igloo enrols again.
- **Save points and scheduled backups do not survive it.** vzdump copies the current disk only, and backups are
  filed under a container id that no longer has a container. The owner is told three days before (or for as
  long as **Archive after**, when that is shorter), and the audit record lists the save points that went.
- **What must be kept is not archived**: igloos with forensic snapshots, with a snapshot made in
  Proxmox, or on legal hold, and one whose backup another igloo is about to be restored from. Practice
  igloos go after a day anyway.
- **The container id stays reserved while an archive exists.** A Proxmox Backup Server groups backups by id, so
  another igloo with that id would share the group.
- **After a resume, `base` is the disk as it was resumed.** The first one went with the old container.
- **Sites are kept but do not wake an archived igloo.** The visitor would wait minutes for a page, and
  anyone who can open a site could undo the archiving.

## D-823: A failure never loses an archived igloo (§12.8)

- **The backup is recorded before the container goes.** Until then a failure leaves the igloo saved. From then
  on (`archived_at` is set) the backup is the igloo, and every failure, a restart of Iglu in between
  included, leaves it `archived` with the reason on its card. When the database fails at that moment, the backup
  stays, and what the record says then decides.
- **A container is removed only when its archive was just seen on the storage**, and never while the igloo is on
  legal hold or the container has a forensic snapshot. That holds for the container of an earlier, failed
  resume too: the next resume then fails and names the administrator, where it would otherwise clear it away.
- **The archive is deleted only after the resumed igloo has run.** A worker removes it then, so a failed resume can
  be tried again.
- **One igloo at a time, and a failed one waits a day**, so that a full storage is not asked for the same
  again every minute. A backup or restore may take four hours.
- **Failures of this unattended work go to the admins**, once a day for each igloo. The owner can do nothing
  about them, and their igloo is as it was.
- **Resuming goes through the provisioner**, as a restored backup does, so it is placed, admitted and queued like
  a new igloo. It takes its old address when nobody else has it, and needs no template.
- **An archive on one node's own storage resumes on that node only.** With that node gone or full, the resume
  waits and says so.
- **A resumed igloo's backups start at its resume.** Its container has a new number, and Proxmox files backups by
  number, so an older one there is an earlier igloo's and may hold somebody else's files.

## D-824: When an archive is deleted (§12.8)

- **Never less than three days after the last warning.** The spec's warnings are 14 and 3 days before. A policy
  that shortens the retention, or a server that was down, would otherwise delete an igloo whose owner
  heard nothing.
- **The warnings start again after a legal hold, and after a resume that failed or waited in vain.** Someone who
  tries on the last day gets three more.
- **An igloo whose lifetime is over, or whose template is blocked past its grace period, cannot resume**, as when
  it is saved. Its card and its warnings say so and name the administrator, where they would
  otherwise tell its owner to resume it.

## D-825: Legal hold on igloos and "legal hold defaults" (§12.8, §13)

- **A hold stops the archiving as well as the deletion**, because archiving deletes save points.
- **"Legal hold defaults" is a list of groups** (`saving.legal_hold_groups`) whose members' new igloos start on
  hold. A policy field would have shown it to the people it covers: everyone can read their own
  entitlements, and only admins may see the hold.
- **The record of such a hold is Iglu's own**, without the owner as actor. An owner who tries to delete a held
  igloo is still told why, as before: a refusal without a reason would be reported as a fault.
- **It covers igloos made from then on.** Existing ones are put on hold one by one, each with a reason.

## D-826: Rights on the archive storage (§12.8, §31)

- **The token gets `Datastore.Allocate` on the archive storage**, in a role of its own. Proxmox checks
  `VM.Backup` on the guest for its backups, and an archived igloo has no guest; without one it asks for this
  privilege to list, restore or delete the backup. It covers every backup on that storage, so
  the guide asks for one that holds archives only. Changing the storage's configuration needs the privilege on
  `/storage` itself, which the token does not get.
- **`archive_storage` may be the backup storage.** Iglu tells archives apart by the volume id it recorded and by a note
  with the igloo's id. The guide advises against it, for the reason above.
- **When the setting changes, old archives stay where they are** and resume from there: the volume id names
  the storage.
- **`POST /api/mock/igloo-age` exists in mock mode only.** It makes the caller's own igloo older and runs the
  worker, because the feature is otherwise two weeks of waiting.

## D-900: One of several Iglu servers leads (§15.3)

- **The leader holds a Postgres advisory lock on a connection of its own.** Postgres ends that session
  after 15 silent seconds (`idle_session_timeout`), and the leader itself gives up after 10, so two never lead at
  once. A lease row would have needed clocks that agree. There is no second system to run, such as
  etcd: without Postgres no Iglu server can do anything anyway.
- **Work that must happen once is the leader's**, and every other server lists it as standing by. What is each
  server's own, such as its egress usage and its certificates, runs on all of them. The older advisory locks of
  single workers stay: they cost nothing, and they hold while the lead changes hands.
- **What a server alone knows is a row it writes every five seconds** (`server_instances`): that it runs, its
  workers, its open workspaces and data connections, its refusals. The table is unlogged, like those for the
  console and the limits: after a crash of Postgres it is right again in seconds, and it costs the standby
  nothing.
- **An emergency stop names the server that carries it out** (`ops_stops.server_id`). When that one goes silent,
  another goes on within ten seconds. One that names no server, because `iglu-admin` began it or it is from
  before this version, is taken over by a server that starts, as every unfinished stop was before.
- **`/readyz` fails on a database that is a replica**, where nothing can be saved, and says so. The load
  balancer asks `/readyz?check=database`: the whole of `/readyz` also fails while Proxmox is down, and would
  take every server out at once.
- **Iglu does not promote Postgres.** The guide describes Patroni and leaves the choice open: a wrong promotion
  loses data, and the firm's database team has its own way.

## D-901: What the servers tell each other goes through Postgres (§15.3, §19.5)

- **Notifications are hints, and the periodic checks stay.** Triggers announce what ends somebody's access or
  changes a site; every server then runs the check it would have run at its next pass. A lost notification
  costs up to a minute, never a missed revocation. Settings are read again before anything is worked out
  from them.
- **One server samples the cluster for every live console**, as §15.3 asks for the Proxmox pollers. A server
  that does not lead asks through `live_relay` only while a console is open on it.
- **Console lines are copied to the database only while more than one server runs**, and the newest of each source
  are kept. Alone, a server shows those it has in memory, as before.
- **The servers do not talk to each other directly.** That would need another listener, certificates and
  firewall rules, and Postgres is there.

## D-902: Limits that hold across servers (§15.3, §31; amends D-020 and D-025)

- **Counted together in the database:** starting a sign-in (20 a minute per address), tool calls of AI assistants,
  and what D-020 left out: downloads and approval decisions, 60 a minute per person each. §15.3
  names no numbers for the last two. 60 is above what a person does by hand and stops a script.
- **The 300 requests a minute per address stay in memory, divided by the servers that run**, as §15.3 says. With a
  load balancer that keeps a client on one server, that client gets one share only: 150 a minute with two.
- **The limits per hosted site, per igloo and per workspace connection count on each server.** They protect that
  server's own memory and bandwidth.

## D-903: One address for igloos, moved by keepalived (§15.3, §7)

- **Igloos keep the single `network.iglu_internal_ip`.** It is baked into templates and into every firewall,
  so a second address would have meant rebuilding them all.
- **`network.iglu_server_ips` lists the servers' own addresses**, from which they connect to agents. Igloo firewalls
  let exactly these in. A server whose address is missing from the list does not start: no igloo would answer
  it, and that would look like every igloo being broken.
- **Agents ask Iglu which addresses to take calls from** (`GET /internal/servers`). An agent is started
  with the shared address alone, and a list pushed to it could not come from a server it does not know yet.
  It asks when an unknown address calls, at most every ten seconds, and every five minutes, so a server that was
  removed is forgotten. The answer needs no token: the agent of a drill's copy has none that works, and an igloo
  sees these addresses anyway. It comes over HTTPS with Iglu's internal CA, so another igloo cannot give it.
- **A session key for a local editor works from the server that sent it** (`from=` in the key's line) and no
  longer from one address in the SSH server's configuration, which would have needed a restart for each new
  server (amends D-804).
- **Shared folders are compared, not assumed.** Each server reports the marker of D-701 for the four folders the
  servers must share. A folder that is not shared fails a worker that names it, before somebody's download is
  missing on the other server.
- **When a server starts, an igloo that another one is busy with is left alone.** Its container may be
  missing for a good reason.

## D-904: Restore drills (§15.3)

- **The three backups are restored one after the other.** Large disks take hours, and a drill must not slow down
  the cluster.
- **The "drill network" is a firewall around each drill container on the igloos' bridge**, which lets it reach
  Iglu's internal address and nothing else, in a resource pool of its own. A bridge apart would need Iglu's
  address on it too, since the template has that address built in and the check is that the agent enrols. Mount points, devices and further network cards are removed first, and a
  container that still has one is not started.
- **The restored igloo cannot act for the original.** Backups leave out the agent's credentials, and the drill
  gives it one that lists the work folder and nothing else.
- **A drill is told apart from a fault of its surroundings.** One cut short by a stopping server is tried again,
  three times at most. A backup that was deleted since is dropped and does not count as failed.
- **Results are rows** (`restore_drill_samples`) where the spec has `sample_json`, because a container that a stopped server
  left behind has to be found again.
- **The Backups page shows targets next to measurements.** `dr.rpo_hours` (24) is compared with the igloo that has gone
  longest without a new backup, and `dr.rto_hours` (8) with the slowest restore of the last drill.

## D-905: Disaster recovery at a second site (§15.3)

- **`iglu-admin dr` does the steps and `docs/dr-runbook.md` gives their order.** `dr check` says what is missing, `dr bundle`
  finds the newest sound configuration bundle, `dr point` moves the settings to the new cluster, and
  `dr restore` brings igloos back. Nothing decides by itself that a site is lost.
- **An igloo comes back as if from the archive**, with its newest backup as the archive. Placement, admission, sizes, the
  firewall and the audit log are then the same as on any other day. It keeps its container id, since Proxmox Backup
  Server files backups by it. A recovery never deletes a backup.
- **An igloo comes back only from its own backup.** Container ids are used again, so a backup counts from the moment
  the igloo got its id (`igloos.vmid_at`, which replaces `resumed_at` of D-822 to D-826), on the Backups page and in Save
  points too. When the database is older than a backup, that moment is not enough: the provisioner also reads
  whose container came out of the backup, and does not start another igloo's.
- **A backup that failed its verify job is passed over** for the one before it.
- **Order:** priority groups (`capacity.priority_groups`) first, then the most recently used. Igloos that ran start again;
  saved ones wait until their owner resumes them. After seven days in the queue an igloo waits for its owner too.
  `--first N` brings back a few, for a rehearsal.
- **`dr point` and `dr restore` refuse while an Iglu server runs**, and `dr point` warns when the cluster already
  has igloos. Two sites that both think they are the live one would fight over the same people's work.
- **`dr point` changes only where things are**: the settings of the category "Cluster, backup & DR" and the archive storage. It
  refuses any that needs a second person's approval, and records each change in the audit log like the web page
  does. It checks that the cluster and its storages answer before it stores anything.
- **Encryption checks of the lost site are forgotten**, because a storage with the same name here may be open. Where encrypted
  storage is required, Iglu does not start at the second site until its own checks are in.
- **The bundle is a second way, for when the database is lost too.** It is imported on the web page as always, with its approvals.
  Backups cannot be given back to their owners from it: it holds no igloos.
- **`Datastore.Allocate` on the second site's backup storage** is needed to restore a backup whose container is gone, as in
  D-826. The runbook grants it for the recovery and takes it away afterwards.
- **Not tried against a real Proxmox or Proxmox Backup Server.** The guide asks for a rehearsal, which is also the only
  honest measurement of the recovery time.

## D-906: Signed programs for igloos and nodes (§15.4)

- **One Ed25519 key, made by the firm, compiled in.** `make build RELEASE_KEY=<file>` puts the public
  half into every program and signs `iglu-agent`, `iglu-hostd` and the editor extensions. There is
  no central release of Iglu that could hold a key for everybody. A program built without a key
  takes no update.
- **The signature covers the name, version, platform and checksum**, so an old or other program
  cannot be passed off as the new one, and a program takes only versions newer than its own. Undoing
  a bad agent means signing a newer one.
- **The agent builds the download address itself** from the checksum and Iglu's internal address,
  instead of taking "the new binary's URL" from the call. A call can then never send it elsewhere.
- **Windows agents come with row 21.** The platform is part of the signature already.

## D-907: The staged agent rollout (§15.4)

- **Stages count igloos, rounded up**, so a small firm has a canary too. A stage lasts
  `upgrades.rollout_stage_hours` from when its first igloo has a working new agent. At most ten
  igloos update at the same time.
- **An admin starts it.** Upgrading the servers and touching every igloo are two decisions.
- **It pauses when more than 2% of the igloos it reached have no working new agent**, and raises the
  alert `agent-rollout-paused`. "Health check" is the agent's own status, asked over the network: the
  new version answers 2 minutes after it was put in place.
- **The replaced program is the way back.** 90 seconds after an update it looks whether the new one
  answers, and puts itself back if not, because nobody can reach an igloo without a working agent. A
  systemd timer that stays enabled until then starts it, so an igloo that stops earlier is looked
  after when it starts again. `iglu-hostd` does the same.
- **At 100% it stays active** until the next rollout, so igloos that were stopped or restored get the
  agent when they run.
- **Nothing is sent while servers run different versions**, because the one that goes back would
  find igloos with a newer agent than it offers.
- **Editor extensions travel in the same call** and are signed for the same release (amends D-442).

## D-908: iglu-hostd updates in maintenance, after the servers (§15.4)

- The leading server sends the new `iglu-hostd` to a node in maintenance, once per maintenance: a
  failure, or one that was sent and does not run, is for a person to look at. So a server has to work with the `iglu-hostd` of the release
  before. The old advice, nodes first, is gone.
- A cluster of one node cannot be drained, so its `iglu-hostd` is updated by hand.

## D-909: Release channels and feature flags (§15.4)

- **The channel is a policy field**, `upgrades.release_channel`, so groups get it as they get
  everything else. Where policies disagree, preview wins.
- **A flag names a policy field and can only take it away.** It holds the field at its off value for a
  channel and gives nobody a feature that their policies do not. A flag counts as one more rule in the
  explanation of where a value comes from.
- **Features that exist already are on for both channels.** The next new feature can start with
  preview only by one line in `internal/entitlements/flags.go`.
- Flags are not in the configuration export and need no second admin: they belong to one
  installation and a release, and switching one off must be quick.

## D-910: `iglu-admin upgrade` (§15.4)

- **It runs on each server, from the new release.** Only that one knows its own migrations and notes,
  and a tool that reaches into every server over the network would need root on all of them.
  `iglu-server` itself never replaces its program.
- **Expand and contract is a rule with a test.** A migration that drops, renames or tightens
  something carries `-- contract: vX.Y.Z`, the first release that no longer used it. A test fails
  without it. An older server starts on a newer database unless an applied migration names a release
  newer than itself, and `run` and `rollback` refuse where that would happen. Going back therefore
  never restores a database.
- **`.previous` is always the release that worked last.** An upgrade that was cut off, or that could not
  go back, has to be undone with `rollback` before the next `run`, which would otherwise keep the broken
  one. `rollback` can be run again wherever it or the upgrade stopped.
- **Backups before the first server of a release:** the running server writes the configuration
  bundle, since only it has the settings and keys loaded, and `iglu-admin` runs `pg_basebackup` or
  the firm's own command.
- **Ready means `/readyz` passes for 2 minutes in a row, within 5.** Checks that failed before the
  upgrade do not count, or a broken Proxmox would send every upgrade back. The same rule holds with
  one server and with several.
- **A server that leaves says so first:** with others running, `/readyz` fails for 20 seconds before
  it stops, so the load balancer drains it. Sockets that Iglu serves itself close with "service
  restart"; editor and terminal streams that it only passes on are cut, which editors treat as a lost
  connection and open again.
- **The maintenance banner** is the status page's: planned maintenance now shows in the app from 15
  minutes before. With several servers nobody is told, because nothing stops.

## D-911: An agent enrols again after its disk went back (§12.3, §12.8)

- Every start replaces an igloo's tokens, so a save point from before the last start held tokens that
  Iglu no longer had. Containers had this fault too.
- The agent asks for new ones when it boots, and when Iglu calls with a token it does not know. It
  is told no more than that.
- Iglu answers only for an igloo it has just taken back itself, from that igloo's own network address and
  card, with the template's key and the certificate it enrolled with. The permission ends when the
  start has given it new tokens.
- The agent notes the network card it enrolled with. A copy of a virtual machine has another card and drops the first
  one's certificate and tokens.
- The agent's protocol number stays 1, because no release has shipped with it.

## D-912: What a virtual machine igloo is (§12.18, §12.7)

- **The template decides the kind**, and all versions of a template are of one kind. An igloo cannot turn
  into the other kind. The dialog asks for the kind first and shows its templates.
- **One lifecycle.** The Proxmox client finds out what a guest is, so create, start, Finish, archive,
  drain and drill are the same code for both. Only what Proxmox sets differently differs.
- **`workspace.vm_sizes` replaces the container's ceilings part by part.** A part left out keeps the
  container's. Sizes above the new ceiling come down when a person changes the kind.
- **The address is set through cloud-init and checked once**, by asking the guest agent at the first boot.
  From then on the firewall holds it to that address.
- **cloud-init does not upgrade packages at the first start.** The monthly rebuild patches templates,
  and an upgrade would add minutes and need the internet.
- **`features.docker` has no effect in a virtual machine.** It switches nesting on the hypervisor, which is
  the node's risk. Docker in a machine with a kernel of its own is not.
- **"Supports virtual machines" is a label** (`no-vms`), because Proxmox tells it only to tokens that
  may audit the node, and nearly every node supports them.

## D-913: Saving running programs (§12.18)

- `saving.vm_ram_snapshots` is off by default, because the saved memory holds secrets that Iglu
  otherwise keeps on tmpfs. It applies to Finish and to every stop by Iglu that saves.
- The save point is taken while the programs run, then the machine shuts down cleanly. If it fails, the
  igloo is saved like a container. So a person never loses files because the memory could not be saved.
- Resume goes back to that save point only if it is still the newest one, the size is the same and no
  blocked runtime has to be replaced. Otherwise the igloo starts afresh from the same disk.
- Proxmox starts a machine that goes back to such a save point, so on a stopped igloo Iglu shuts it down
  again. What forbids a start, such as a freeze, forbids this too.
- Forensic save points never hold the memory: security would have to read a person's secrets.
- Backups and archives do not hold it, because Proxmox leaves snapshots out of both.

## D-914: Draining moves running virtual machines (§15.3)

- Iglu tries a live migration first and falls back to stop, move and start. Proxmox refuses the first when
  the disk is on local storage with save points. Owners get the same notice in both cases, with words that fit.
- The Proxmox role now has `VM.Migrate`. The script had left it out, so that draining failed for containers
  too on a cluster set up with it.

## D-915: No network drives and no file viewer in virtual machines yet (§8.5, §15.2)

- *Replaced by D-943: SMB drives work now.* `iglu-hostd` mounts a drive on the node and binds it into a container, which a virtual machine cannot use.
  virtiofs needs an administrator per folder, cannot be read-only there, and stops live migration and
  memory snapshots. Mounting inside the machine would show its owner the service account's password. Iglu
  refuses with a reason ([#406](https://github.com/mchrisgm/iglu-code/issues/406)).
- The viewer for a stopped igloo's files does not open a virtual machine's disk. Its file system was written by the
  igloo's owner, and mounting it would hand that to the node's kernel. The forensic save point has
  the files.

## D-916: Virtual machine templates are built from the Iglu host with Packer (§12.7)

- **`iglu-admin template build`** runs Packer with the `hashicorp/proxmox` plugin, both with pinned versions. A
  build script on a node, as for containers, would need Packer and the internet on a hypervisor.
- **A token of its own.** Builds type on a console and upload an installer. Iglu's own token cannot,
  and the server never reads the build token.
- **From Debian's network installer**, with the checksum in the repository and the preseed file
  checked by its digest. A cloud image would be quicker, but its contents are decided elsewhere.
- **No passwords.** The build signs in with an SSH key made for it, which the last step removes together
  with the host keys, the machine id and cloud-init's traces.
- **`linux-vm` has what `python-data` has**, from the same `provision.sh`. A graphics card template
  comes with §12.17 and Windows with its own row.
- **The scan runs inside the build machine.** The nightly one opens the disks of templates on the
  node, read-only through `qemu-nbd`, never those of igloos.
- **Tried in QEMU, without Proxmox** (2026-12-23): the installer with `preseed.cfg`, `setup.sh`, `seal.sh`, and a
  clone on a larger disk with a cloud-init drive like Proxmox's. The clone got its name, address, DNS server, disk
  size and machine id, let nobody in over SSH, and its agent asked for its first tokens. Left to try: `packer build` on a real
  Proxmox, the downloads in `provision.sh`, and the clock, which needs KVM.

## D-917: Copying, handing over and importing virtual machines (§25, §12.18)

- **A running virtual machine is copied without a snapshot.** Proxmox mirrors the disk of a running one and has
  the guest agent hold its file systems still at the end (`clone_disk` in `PVE/QemuServer.pm`, `BlockJob.pm`,
  read 2026-12-23). A container needs a snapshot for that (D-707).
- **Its save points can be copied where the storage can.** Iglu asks Proxmox (`GET …/feature?feature=copy`) and
  shows the ones that it cannot copy as such. LVM-thin and Ceph can, ZFS cannot. For a container Proxmox copies the
  mounted snapshot, so there it does not matter.
- **Save points with memory are deleted when an igloo changes hands**, after one of the disk alone is taken.
  The memory has the owner's secrets, tokens and open sessions in it, and Proxmox cannot take it out of a
  snapshot. They go before the igloo changes hands, so that a failure never leaves them with the new owner.
- **An imported virtual machine may have only what is on a list**, where an imported container may have all but
  what is on one. A restored configuration can pass options to QEMU itself, attach a disk or a device of the node,
  or run a script there. Its drives must be volumes of its own number.

## D-918: What an igloo with a graphics card asks for (§12.17, §6)

- **The three policy fields are also the igloo's settings**: `gpu.mode`, one model in `gpu.models`, and a count in
  `gpu.max_per_igloo`. The policy says the most. An igloo starts at none and asks, so a policy that allows cards
  gives nobody one unasked. The dialog shows one control for the three.
- **A slice is a model of its own**, named like `A100-PCIE-40GB 3g.20gb`. Policies, prices, free places and quotas then
  work for each size without a field more. `gpu.models` takes `*`, so that `A100*` covers a card and its slices.
- **A shared card has a price of its own**, as `Tesla T4 (shared)`, because a place on it is not a card. In a
  pooled quota, a place or a slice counts as one GPU.
- **All cards of an igloo are on one node and of one model.** Nothing on the card's side needs that for shared
  ones, but no spec text asks for a mixture, and the count means little with one.

## D-919: An igloo holds its card only while it runs (§12.17, §12.9)

- The card is given in the same transaction and under the same locks as the place on a node, at each start. The
  database takes it back whenever an igloo's status becomes stopped, saved or archived, so no step can forget to. A
  quarantined igloo keeps it until it is stopped.
- **Each start asks the policy of now**, as the settings of a stopped or waiting igloo were last checked when it
  ran. A policy that no longer allows the card of a running igloo ends it as `gpu.max_running_hours` does: the owner
  has 30 minutes. Settings that only restrict take effect at once, but here programs would be lost.
- **A restart keeps the card, unless the settings ask for another.** Then the igloo stops and starts as any other,
  and waits if none is free. A drain does the same when no other node has a free card: the node has to empty.
- Who waits for a card queues behind others who wait for the same kind, not behind or before anyone else. So a
  popular card does not hold up igloos without one.
- `gpu.max_running_hours` counts from the start that gave the card. The owner hears of it 30 minutes before.

## D-920: iglu-hostd finds the cards and puts them in (§12.17, §8.5)

- Proxmox lets only `root@pam` pass a node's device to a container (`devN`), so this is `iglu-hostd`'s work, as bind
  mounts are. It finds the cards in sysfs and with `nvidia-smi`. Iglu asks every minute, and again after
  each change.
- **Virtual machines get their card through a Proxmox resource mapping**, which `iglu-hostd` makes. With the card's
  address in its configuration, a virtual machine could no longer be cloned or restored with an API token
  (`check_mapping_access` in `PVE/QemuServer.pm`, read 2026-12-23). With a mapping that takes `Mapping.Use`, which
  `IGLU_GPU=1 scripts/create-proxmox-role.sh` grants.
- **It does not take a driver off a card.** A card for virtual machines must be bound to `vfio-pci` by the
  node's own configuration. Unbinding a driver in use can hang the node. Iglu says when a card is not bound as
  its use needs.
- **MIG slices are made again after each restart of a node**, because the card forgets them (NVIDIA's MIG guide).
  All slices of a card have one size: admins choose a size, not a layout.
- **A node whose `iglu-hostd` does not answer gives out no cards** until it does, since nothing could put one into an
  igloo. Those that igloos hold stay theirs.
- Before each start `iglu-hostd` sets exactly the cards the igloo holds and removes any other, since a copy or a
  restored backup brings along what the original had.

## D-921: Fair use of a shared card (§12.17)

- The card cannot limit one container's memory. So Iglu reads each minute on the node what each container holds
  (`nvidia-smi` names the processes, their cgroup the container). Its share is the card's memory divided by
  `gpu.shared_per_card`, 4 unless changed.
- An igloo over its share is told, and saved and stopped if it still is 10 minutes later. Ending only the
  program that uses most was the other choice. It would lose work without a save point, and the owner might not see why.
- Time on the card is not limited: the card shares it out in turns, and NVIDIA offers no setting for a container.

## D-922: GPU templates and the driver (§12.17, §12.7)

- **A container template names the driver it was built for**, and its igloos go only to nodes with exactly that
  version, since NVIDIA's libraries refuse any other. The version comes from the build's manifest.
- **NVIDIA's packages come from their repository for Debian**, all pinned to one version, and the repository is
  removed afterwards. Its key is in a package whose checksum is in `provision.sh`. NVIDIA's `.run` installer is not
  meant for package updates or scans, and Debian's own packages are too old for CUDA 13.
- **CUDA and cuDNN come with PyTorch's wheels.** A second copy from the CUDA toolkit would add several gigabytes and
  could differ in version. Who needs `nvcc` installs it.
- **Driver 580 or newer, and cards from 2018 on (Turing).** CUDA 13 and NVIDIA's open kernel modules both start there.
- **`gpu-vm` brings a pinned driver of its own**, from NVIDIA's branch with the longest support, with modules that DKMS
  builds for each new kernel. It starts by UEFI, as Proxmox advises for graphics cards, without Secure Boot,
  because nobody signs those modules.
- **Tried** (2026-12-23) in Debian 12: both sets of packages, the modules built for Debian's kernel, PyTorch with its CUDA
  runtime and cuDNN loading without a card, and `apt` working afterwards. Debian was also installed by UEFI
  in QEMU with `preseed.cfg`. There was no NVIDIA card to try anything on.

## D-923: A virtual machine with a card stops to move (§12.17, §12.18, §15.3)

- Proxmox refuses to migrate it while it runs and to save its memory, because the card's own memory cannot be copied.
  A drain stops, moves and starts it. **Save running programs** does nothing for it.

## D-924: What Iglu knows of a card's use (§12.17, §17, §19)

- The agent asks `nvidia-smi` in the igloo: every 5 seconds while someone looks at the live console, and once a
  minute for usage, graphs, the metric and the rule that finds idle cards.
- **On a shared card the figure is the whole card's.** NVIDIA counts time for the card. So on a shared card,
  one busy igloo hides an idle one.
- **A slice has no such figure**, only the use of its memory. That tells whether a program has it open: NVIDIA's MIG user guide
  shows 11 to 44 MiB on empty slices and 153 MiB and more for its smallest example, so below 100 MiB nobody does. The agent then
  says 0, and the rule finds a slice that nobody opened for its whole window. One minute with a program in it, and Iglu does not
  know.
- **What is left of [#409](https://github.com/mchrisgm/iglu-code/issues/409)** is a program that keeps a slice open and does nothing, where only `gpu.max_running_hours`
  helps. NVIDIA's DCGM measures it (`DCGM_FI_PROF_GR_ENGINE_ACTIVE`, or `dcgmi dmon -e 1001`), as root on the node. That needs a card that can be split to
  build against.

## D-925: What a Windows igloo is (§12.18, §12.15)

- **It has one app, `desktop`**, which its template names; a Linux template may not name it. The person chooses no apps,
  languages or image for it.
- **Two policy settings must both allow it**: the kind `vm_windows` in `workspace.kinds`, and the template in
  `workspace.windows_templates`. A Windows template in `igloos.allowed_templates` gives nobody anything, so that a firm cannot hand
  out Windows, with its licences, by a list that was written for Linux.
- **The agent is the same program** built for Windows, with the same enrolment, pinned certificate and signed updates. The
  parts that only Linux can do are in files of their own, and it answers 404 for them.
- It gets 20 minutes to enrol and five times as long to answer as a container, because Windows starts slowly.
- **"Start here" is a page in the template with a shortcut to it on the desktop** (#321), opened in Edge. A shortcut to Learn would
  need Iglu's own web address, which an igloo often cannot reach, and a second sign-in in there. So reading it does not count
  as taking the tutorial, which Learn offers next to it.

## D-926: What Windows igloos do not have yet (§12.18)

- (Being taken back since D-1010, one feature after the other.) Terminal, Docker, jobs, hosting, tunnels, a local editor, settings sync, dotfiles, the runtimes catalogue, repository pins
  and setup steps, git hooks (code quality and secret scanning), logs in the console, team templates and graphics cards are for Linux
  igloos ([#414](https://github.com/mchrisgm/iglu-code/issues/414)). The spec names none of them for Windows.
- **The server turns them off** in `entitlements.ForKind`, whatever the policies say, and the web app hides them. A setting that is shown and does
  nothing would mislead whoever relies on it.
- **Also without effect**: secrets as files, sign-in files for registries, and `locked` package settings, which the agent writes
  once and does not check again. There are no ODBC drivers for Oracle and SQLite, and the template has no VS Code extensions.
- **The list of allowed extensions does apply**, through VS Code's own policy `AllowedExtensions`.
- **The minimum SQL dialect and "read" on a drive cannot be enforced there.** Windows' ODBC and SMB leave that to the
  server, so the account decides. The guide says to use accounts that may only read.

## D-927: The desktop's password and who may reach it (§12.18, §31)

- Iglu makes 130 random bits at each start and resume, seals them with the keyring and gives them to the agent over its pinned
  connection. **Proxmox's `cipassword` is not used**: Proxmox keeps it readable in the machine's configuration.
- The password is stored before the agent has it, so a lost answer is healed by giving a new one. The agent keeps it in memory only.
- **The agent answers with the certificate that Windows shows for its desktop, and `guacd` accepts no other.** When Windows
  renews it, or refuses the password, Iglu gives a new one and the page connects again.
- The firewall lets only Iglu's address reach TCP 3389.
- **Windows activates through one address**: `windows.activation_server` opens TCP 1688 to the firm's Key Management
  Service, and the agent tells Windows to ask there. Without it no igloo could be activated, since the proxy passes HTTPS only and
  activation by a domain or Entra needs an igloo that has joined it. Changing it needs a second person.

## D-928: guacd (§12.18)

- It runs next to Iglu, as Iglu's user, with a read-only disk and no capabilities, and **listens on loopback only**. Its
  protocol has no encryption or sign-in. The image is pinned by digest (1.6.0).
- Iglu speaks the Guacamole protocol itself (`internal/guac`). Of what the browser sends it passes on only keys, mouse, size, text,
  and files that the policy allows, so a page cannot give `guacd` new parameters. The WebSocket's origin is checked too.
- In the browser runs Apache's `guacamole-common-js` 1.6.0. Apache does not publish it to npm. The package there comes from somebody else, so
  it was compared, module by module, with the file in Apache's own image `guacamole/guacamole:1.6.0`: the only difference is
  one `export` line. It is pinned by its checksum in `package-lock.json`.
- Sound comes out. Microphone and printing are off, as the spec asks for printing.

## D-929: Clipboard and files on a desktop (§12.18, §16, §20)

- Text goes out with `features.file_download` **on** and in with `features.file_upload` **on**. **approval** counts as off, because no
  approver could see what is on a clipboard. Files need both.
- Files pass through a drive that is made for one connection, holds 4 GB and is emptied when it ends. What goes to the browser meets the
  checks and the audit of a direct download. Files going in are not audited, as with uploads in the other apps.
- What a desktop may do is fixed when it opens, and the page is told. When the policy changes, the desktop closes and opens again with
  the new rules.
- Support staff see and use the desktop, but their clipboard and files stay out of it.
- A desktop also closes when its igloo stops, is quarantined or changes hands, and when its owner signs out.

## D-930: Recorded desktops (§12.18, §12.13, §21)

- **Command audit asks for a recording too.** Windows has no terminal of ours to record, so a policy or data source that requires command
  audit requires the recording there. The person may also turn it on.
- **No recording, no desktop.** `guacd` goes on when it cannot write the file. So Iglu waits for the file before it shows
  anything, watches it grow and closes the desktop when it stops.
- **Keys are not recorded**, though `guacd` could: they hold passwords.
- Recordings are files in the folder shared with `guacd`, kept `privacy.retention_recordings_days`. Only command auditors play
  them. Each list and each recording played is audited first, with the reason.
- **An export of someone's data** needs one yes from a command auditor for commands and recordings together. A recording that shows
  another person's session is listed and left out. An export holds up to 1 GB of them.
- **A forensic bundle has none**, as they can be larger than all the rest. A legal hold keeps them, and they are played here.
- With several servers the folder must be on storage they share, and they compare it as they do the others.

## D-931: Data in a Windows igloo (§12.18, §8)

- **A Windows administrator can read stored credentials**, so sources that sign in with a service account are refused in an igloo with
  `features.sudo` on, as the spec asks. The dialog says so.
- **They are refused for good once the igloo had an administrator** (`igloos.had_admin`), and in copies, restores and imports of
  its disk: what was installed then may still read passwords. The simplest rule, also after a reset, is a new igloo.
- **A drive of which only some folders are allowed is refused with a service account.** Windows signs the session in to the
  server, and `\\server\share` then opens as far as the account's rights go. On Linux only the folders are bound.
- ODBC sources are entries in the registry whose names start with `IGLU_`, so that a person's own are left alone. Tokens and passwords
  are never in them: `iglu-data` and the environment of the session hold those, in memory.
- **SMB drives are connected by the agent in the person's session**, with letters from Z back to G. NFS is refused: a Windows client
  would only tell the server a user number, which anybody can choose.
- **For Linux igloos one thing changed**: the broker no longer gives an igloo the password of a network drive. The node mounts drives
  there, so nothing in the igloo had a use for it.

## D-932: The Windows template (§12.7, §12.18)

- Built by Packer from **the firm's own installer image**. Iglu cannot pass Windows on, and the build accepts Microsoft's terms in the
  firm's name. Windows Setup's answers fit English images only (`shortcut:` in the answer file).
- Packer reaches Windows by WinRM over TLS with a certificate that Windows made itself, which nobody checks. The guide therefore
  asks for a build bridge of your own. The Administrator's password is random and for that build. The enrolment key goes over that
  connection, not on the CD, which stays on the storage for as long as the build runs.
- **cloudbase-init does two things**: the igloo's name and its address, from Proxmox's cloud-init drive. Its other plugins are off,
  among them those that make users and run scripts. The agent makes the user `iglu`, since the password must
  come from Iglu at every start, and it grows drive C:.
- **Windows' own automatic updates are off.** The agent installs security updates in Iglu's maintenance window, as on Linux.
- Python is 3.14, as python.org publishes no more Windows installers for 3.12. MariaDB's ODBC driver is 3.2.8, the last whose
  Windows file is public. All downloads are pinned by SHA-256.
- **Trivy reads the programs in the image, and knows nothing of Windows' own holes.** The monthly rebuild covers those.
- `scripts/scan-template.sh` opens a disk's largest partition. It opened the first, which is the boot partition of any
  template that starts by UEFI, `gpu-vm` among them, so that their nightly scan found nothing.
- **Tried for real** (2026-12-23), on Windows Server 2025 in `.github/workflows/windows.yml`: what the template installs, its scan, the
  agent with its user, settings, drives and updates, and an igloo taking its name from a drive like Proxmox's. Desktops were tried with
  the real `guacd` against an RDP server on Linux. Windows Setup, the build's steps, Sysprep and first starts followed two days later, in virtual machines and not on a
  real Proxmox (D-1022, [#415](https://github.com/mchrisgm/iglu-code/issues/415)).
- That workflow takes about 11 minutes and is not among the checks a pull request must pass, because it depends on downloads from
  many places. It runs when what it tries changes.

## D-933: Counting Windows licences (§12.18)

- `windows.licensing_model` is a note for the firm. `windows.licences` is a number of igloos, whatever they are licensed by, because that is
  the only thing Iglu can count. More Windows igloos than that give admins a warning and stop nobody. 0 warns from the first.

## D-934: Sessions, roles and who may be in one (§12.19, §5.9)

- **One session for each igloo**, with at most 10 guests, because each can have an editor and a terminal running there. It is deleted when it
  ends; the audit log is the history.
- **What a guest may do is worked out each time they do something**: the role they were invited in, held to the owner's policies and the igloo's own setting
  as they are now. So a policy that changes works at once, and a guest goes back to what they had when it changes back.
- **`collab.audience: same_group` leaves out *Everyone***, as sharing does (D-703).
- **A barrier counts between guests too.** The spec says barriers apply. Two guests in one igloo see what the other does, so the second is
  refused, or kept out when the barrier comes later.
- **What a guest has open is checked again** whenever a session changes and every 30 seconds. Someone who is removed, or whose igloo is cut off,
  loses their open connections at once, or within those 30 seconds when only a policy changed.
- **A guest with nothing open for 10 minutes is away.** They may come back until their time is over. A session that nobody is left in ends.
- **`collab.require_tutorials` is a policy field**, like the ones for sites and team templates (§29.3).
- **Everything is off until a policy says otherwise**, as the spec's default for `collaboration` is `off`.
- **A person's first two sign-ins may cross.** The browser test of this row signed the same new person in twice at one moment, and one was
  refused. The second now uses what the first made.

## D-935: The collaboration server and the shared editor (§12.19)

Checked on 2026-12-23 against the published packages, and tried with real editors.

- **Versions**: the Open VSX extension `typefox.open-collaboration-tools` 0.4.1, pinned by SHA-256 in `provision.sh`, and the npm package
  `open-collaboration-server` 0.3.1, pinned by `deploy/collab/package-lock.json`. The two work together.
- **Iglu builds the server's image itself.** The project's published image is from June 2024. `start.mjs` refuses to start without a key: the
  server would otherwise take one that anybody can read in its source.
- **Nobody signs in there.** Iglu signs a pass for each person with `IGLU_COLLAB_KEY`, which the server checks. It is an environment variable
  and no Key Vault name, because the server reads the same file and has no way into Key Vault.
- **The extension trusts everyone in a session alike**, so Iglu changes it at the template build (`deploy/template/collab/patch.mjs`). Each
  editor asks `guard.js` before it acts on a message. The role is part of the signed pass, and the server says who sent a message. So a guest
  who watches cannot change files whatever their own editor does, paths outside the work folder and hidden names are
  refused, and nobody types into the owner's terminal. `patch.mjs` fails the build when the extension is not the one it knows.
- **Nobody passes a code around.** `room.js` opens the room in the owner's editor while someone is invited, and joins it in a guest's. With
  two windows open, the owner's newest one is shared.
- **Messages between editors are encrypted by the extension.** The server sees who is in a session and no files. It keeps nothing.
- **Igloos of older template versions have no shared editor.** Their guests' VS Code stays empty. A new template version brings it.

## D-936: A guest's own editor and terminal (§12.19, §12.13, §20)

- **Each guest gets a code-server of their own inside the igloo.** The owner's has no users: whoever is in it has the owner's terminal, files
  and extensions. The guest's holds nothing but what the owner's editor sends it.
- **It is locked in.** `iglu-agent guest-editor` gives up everything before it starts code-server: it becomes a user that owns nothing, with
  Landlock and `no_new_privs`, and keeps its own folder and one port on the loopback. Landlock can limit TCP since Linux 6.7, which Proxmox VE has
  since 8.2. On an older kernel the editor does not start.
- **`shortcut:` Landlock does not limit UDP or name lookups**, so a guest's editor could look names up at the igloo's resolver. It has nothing of the igloo to tell.
- **A guest's terminal is a ttyd of their own**, as the igloo's user `dev`, with `IGLU_SESSION_USER` set to their id. A person can change a variable, so
  command audit does not go by it. The agent finds the terminal's systemd unit in the process's cgroup, which only root can change. The hook that
  says which terminal it was runs as `dev` all the same, so someone who means to can put a command under another name. The command audit guide says so.
- **Support staff get the same two**, without the locks, because their access is to the whole workspace (§20). What they type is now recorded
  under their own name. This settles what D-705 left open, but for JupyterLab and RStudio, which run once, as the owner.
- **The agent runs these, and stops them** when Iglu says the person is out. When it cannot stop one, it goes on trying and says so.

## D-937: How editors reach the collaboration server (§12.19, §7)

- **Through Iglu's egress proxy and nothing else.** A relay in the agent, on the loopback, takes each editor's connection, puts that person's pass
  in and goes out through the proxy. No editor sees a pass, its own included.
- **The proxy lets an igloo reach `collab.server_url` only while someone is invited into it.** That address may be on Iglu's own host, which the
  proxy refuses for everything else. The setting therefore needs a second approver. Link-local and multicast addresses stay refused.
- **Never in the network mode `none`.** The spec opens nothing there, so VS Code is not offered to guests of such an igloo.

## D-938: JupyterLab for guests (§12.19)

- **There is one JupyterLab, and it runs as the owner.** Jupyter Server has no roles of its own, so Iglu's workspace proxy decides by what each
  request is. It has a list of what guests may read and do, and refuses the rest.
- **Someone who watches gets every message of a shared document and changes nothing.** The proxy reads the messages of
  `jupyter-collaboration` and drops those that change it. That is why the template pins 5.0.4: its messages are the ones Iglu knows.
- **Running a cell needs `collab.pair_terminal`.** The spec asks for that switch for terminals. A notebook cell runs any command, as the
  owner, and nobody records it, so without this the switch would be easy to pass by.
- **Guests who may not run code are told that there are no kernels.** JupyterLab then asks once for each notebook, and they choose **No Kernel**.
- **Jupyter's own terminals are closed to guests and to support staff.** They would run as the owner. Both have a terminal of their own.
- **No uploads by guests**: they bring in no files that the owner's own rules did not let in. Hidden names are left out of folders.
- **Guests are named by a header** that only the proxy can set, so cursors carry the right names.
- **Guests who may not run code put no results into a notebook.** `jupyter-collaboration` shares a cell's results and its `trusted` mark like
  its text, so a guest could send a trusted cell with a script, and JupyterLab ran it in the owner's page, which can do all the owner can
  (tried with JupyterLab 4.7.0). The proxy cannot judge a change, because it depends on the notebook. So the file that `iglu-agent` puts next to
  JupyterLab (`internal/agent/jupyter/iglu_jupyter.py`) applies it to a copy first. It refuses new results, trust in existing ones, and the
  notebook's settings, which hold widgets. Moving, copying and removing results works. Others get only what the copy took in. So nothing
  waits hidden for a later change.
- **Where that guard is missing, such guests do not get in.** JupyterLab answers the proxy's header with the same one. The guard starts with
  `jupyter-server-ydoc` 3.0 only, and the template pins the packages below it that it was tried with. `make test-web` runs its tests with those.
- **Forks and undoing on the server also need `collab.pair_terminal`**: they change a notebook past the guard. JupyterLab itself undoes in the browser.
- **A file that changes on the disk brings no trusted results either.** When an open notebook's file changed, JupyterLab showed the new results
  of a trusted cell before it saw that the cell is no longer trusted. Anyone who can write the file, such as a guest in VS Code, or a `git pull`, could use
  that. Such a cell is now put in anew, for owners too.
- **Guests follow no symbolic links** in JupyterLab, which would open what the owner did not share.
- **Two faults found on the way** kept JupyterLab from working for owners: Jupyter's cross-site check looks for a cookie that Iglu's proxy
  takes away, and it compares the `Origin` with a host it does not know. Iglu's own check of the origin takes their place. RStudio may have a fault
  of the same kind (D-433); no real RStudio was tried.

## D-939: Files, RStudio and the desktop (§12.19)

- **RStudio is replaced by the read-only file viewer** of shares (D-703). Open-source RStudio serves one person, and a second browser takes the
  session away from the first. The viewer is offered to every guest, as **Look at the files**.
- **A guest joins the owner's connection in `guacd`**, by its id
  ([the protocol](https://guacamole.apache.org/doc/1.6.0/gug/guacamole-protocol.html#joining-an-existing-connection)). So they see what the owner sees, and
  nothing while the owner has it closed.
- **`guacd` keeps a desktop until its last viewer leaves.** Iglu ends the guests' views when the owner's ends, and tells `guacd` so, because it
  takes 15 seconds to notice by itself.
- **Guests who pair use the keyboard and the mouse only with `collab.pair_terminal`**: a keyboard opens a command prompt. Clipboard and
  files stay out of every guest's reach.
- **A slow viewer slows the picture for all**, because `guacd` waits for each. The guide says so.
- **With several servers each has its own `guacd`** (`shortcut:` in `internal/desktop/desktop.go`). A guest gets in when one of their tries reaches the
  owner's server.

## D-940: What people see, and mock mode (§12.19, §19.5, §30)

- **The banner is a small script that the workspace proxy adds to every app's page**, for owner and guests, as RStudio and the terminal have no place of their own for it. An app's
  own content policy stays: the script comes from the same address as the app.
- **Guests have a page of their own** at `/sessions/<id>`, with **Join session**, the apps and **Leave session**. The notice leads there and not
  into an app, so that joining is something they do.
- **The live console lists guests among an igloo's sessions.** Whoever holds `igloos.control` for the owner can take one out. The strip at the
  top has no count of its own for them.
- **Mock mode has a fake collaboration server** with one shared file for each igloo. It checks the same signed passes as the real one, and lets
  someone who watches only read. Ines Ito, Karl Kaya and Lola Lee are there to try it with.

## D-941: Invitations outside the owner's groups (§13.5)

- **They go out at once, unless the mapping of collaboration invites says that the ticket decides.** The spec names this kind in its
  list of tickets and asks for no approval in Iglu. So there is no page to approve them on, and the mapping does not offer *Either*.
- **An approval lasts a week**, for the role and the length it was asked for. The igloo may have stopped by the time the ticket is decided.
- **Giving such a guest more than the ticket approved needs a new ticket.**

## D-942: One page of code-server may be framed (§20)

- The spec asks for `frame-ancestors 'none'` on every workspace page. code-server frames one page of its own, for extensions that run in the browser, and
  waits for it before it asks an extension for files. Forbidding that left browser extensions switched off, and a guest's list of
  files empty for ever.
- **That one path answers with `frame-ancestors 'self'`.** Only the same igloo's editor can frame it. Every other page keeps `'none'`.

## D-943: Network drives in Linux virtual machines (§8.5, §12.18, [#406](https://github.com/mchrisgm/iglu-code/issues/406))

Replaces the first point of D-915. Windows igloos are under D-931.

- **The machine's agent mounts the drive** with the same options as `iglu-hostd` and with a sign-in it gets from the broker for the purpose
  `mount`, which programs of the person cannot ask for. A folder of the node, shared by virtiofs, would end live migration and saved memory.
- **A service account's drive is refused where the person has, or once had, administrator rights** (`features.sudo`), because root in the machine
  reads what the agent mounted with. A person's own sign-in has no such rule. Docker does not count: its setting does nothing in a virtual
  machine. Iglu cannot tell which virtual machines had such rights before this release, so it takes it that all of them did.
- **SMB only.** An NFS server believes what a machine says about who is asking. A container's node says it truthfully; a machine's owner need not.
- **Drives come and go while the igloo runs.** What was detached, or is outside its hours, is unmounted, and the agent looks every five minutes
  for a mount that fell off. A changed password of a service account arrives when the igloo next starts, or the drive is attached again (`shortcut:` in
  `internal/agent/drives.go`).
- **The firewall opens port 445 of that server** for this igloo alone. A DFS link to another server is not followed.
- **Older VM templates lack `cifs-utils`.** The Data section then says that the drive could not be mounted, until the template is built again.
- Tried against a simulated `mount`: the build environment's kernel has no SMB client.

## D-944: Findings of the P2 audit that changed a rule

Each has a test.

- **A legal hold keeps jobs** (§15.2, §23, adds to D-627). A person whose igloo is on hold cannot delete a job, as its runs would go with it.
- **An erasure waits for a hold on somebody else's igloo** (§21.1) when it would delete recordings or commands of this person in it. The
  person's check names that igloo.
- **Trust in a repository is asked again before each setup step** (§11.1). A reset had run the steps that were kept, also after an
  administrator took the repository off the list.
- **An offer to transfer an igloo needs the owner's right to give it at the moment it is accepted** (§25.2). An offer that an admin made stands.
- **A team template ends when its igloo is quarantined** (§12.16, §15.2), if it still waits for approval.
- **A new owner is warned from the start before their igloo's archive goes** (§12.8, §25.2).
- **Access to a GPU that is taken away twice is announced twice** (§12.17).
- **An igloo that goes back to an older disk joins the agent rollout again** (§15.4).
- **Units in an igloo do not say that support staff opened them** (§20). The owner can still see that an editor or a terminal
  runs. The support form tells staff so before a security investigation, and names the way that leaves nothing to see.

## D-945: Two notices that were missing (§22)

- **Restored from a backup** goes to the igloo's owner, because what changed since the backup is gone.
- **What's new** goes to each person once per release, the first time they open Iglu after it. Sending it to everybody at the upgrade would
  write to people who never come back, and would need their entitlements worked out all at once.
- **A notice's link is checked where the notice is made.** Notices about hosted sites linked to `/`, which the table refuses, so none was ever
  stored, and the error only reached the log. Tests now send such notices for real.

## D-946: Large dialogs load when first opened (§29)

The first script had grown from 179 kB at the P1 close to 226 kB (gzip). New igloo, Duplicate, Save as team template and three pages have
scripts of their own now, and it is 185 kB. The dialog appears a moment after the first click on it.

Small modules that several pages share travel in one file (`codeSplitting` in `web/vite.config.ts`, 50 kB gzip). Left to itself, the bundler
gave each its own file once the dialogs were split: the live console asked for 31 and Profile for 25, and every file counts towards the 300
requests a minute that one address may make (§31, D-020). Now no page asks for more than 9, and a check in `web/e2e/profile.spec.ts` keeps it low.

## D-947: What the first test run on `main` after row 22 showed (§12.15, §12.19, §24.1, §29.3)

- **An app session whose igloo stopped keeps its row until it expires** (`ended_at`). It is audited as before and never opens the igloo again,
  but the workspace host still knows whose tab it is, so it can say that the igloo stopped. The row was deleted before, and the tab then said
  "Nothing to open here" as soon as the cookie was checked again. Without the row the host must not say more, as it would tell strangers which igloos exist.
- **Templates keep ports 40000 to 41999 from outgoing connections** (`net.ipv4.ip_local_reserved_ports`). They lie in the range that Linux
  takes such ports from. Igloos of older templates try again, as they did.
- **JupyterLab gets 15 seconds to stop** (`TimeoutStopSec`), then systemd ends it. Told to stop while it saves a shared notebook, it finishes the save
  and can then wait for ever for an idle thread of AnyIO, a library it uses (one stop in several hundred). With systemd's own 90 seconds, an igloo or a changed setting
  waited that long.
- **A tutorial sends its saves one after the other**, each with every answer so far, because the server keeps the last one.
- **The Go tests may take 30 minutes and a CI job 40** (20 and 25 before). On a slow CI machine `internal/api` needed 19 minutes and 56 seconds.

## D-948: Findings of the full audit that changed a rule

The whole repository was audited after the P2 close. These are the must-fix findings that changed what Iglu does. Each has a test that
failed first.

- **People do not unlink their own Microsoft account** (§4, §5.9, amends D-032). Whoever had linked GitHub as well could drop Microsoft and,
  with it, their side of an information barrier and the check that ends a leaver's access. The same holds for a GitHub account whose teams
  give a side. An admin with `users.merge` unlinks either for somebody else, on the person's page under Admin → Users, and never the
  last way in of one of the last admins. The person still ends the Azure DevOps push link themselves; it
  also goes with the Microsoft account it pushes as.
- **GitHub's access token is on the account's row, sealed** (§4, amends D-034; migration 00916). GitHub ends the old token as soon as anybody
  refreshes, so with two servers each kept a token that the other had ended. Microsoft's tokens stay in memory, since a refresh does not
  end them. Every use asks whether the account is still linked. An unlink, a sign-in, a disabled account and `rotate-keys` empty it.
  While servers of the release before still run beside new ones, theirs can end the token on the row. The next refresh, within 15 minutes, replaces it.
- **Evidence stays whole** (§15.2). Nothing deletes, archives, rolls back or restores over an igloo that is cut off or on legal hold, also when the
  hold comes while the action waits. A hold on an igloo that is already being deleted is refused, because it would keep nothing. A cut igloo loses no save
  point to pruning or **Finish** either, gets no secrets, not even for a moment, and nothing goes live from it on a hosted site.
- **A restore in place takes as long as the copy does** (§15.3), and an igloo whose restore failed offers its backups again.
- **The nightly job keeps whom a manual erasure would refuse** (§21.1): both ask the same question.
- **A restriction never opens a list where empty means all** (§5.3): `source.repo_allow_patterns` and the file types of `features.download_approval`. Two restrictions that share nothing
  leave a pattern that matches nothing. Where one pattern lies within the other, the narrower stays.
- **An import shows its approver every value** (§13.4), before and after, except sensitive ones. The name of a file must be the slug inside it. When the
  import would do anything else at approval than the request shows, it goes stale. **Import requests that waited before the upgrade go stale too**, as they show no values.
- **A repeated refusal of the egress proxy is audited once a minute** (§7.5, amends D-155). The connection log still counts each one.
- **What an igloo prints is bounded** (§8.4, §19.4, §31), because its owner may be root in it: 64 KB for a line of measurements, 1 MB for a program that
  `iglu-hostd` runs in a container, 256 MB for the node's own. The unit has `MemoryMax=4G`.
- **Settings reach an igloo whatever dev made of `~/.gradle`** (§12.4). Gradle's script is only logged when it cannot be written, and sudo is settled first.
- **A site's start command follows the rule for jobs** (§24.2), in Iglu and in the agent. `env` starts it, so nothing in it means anything to systemd, whose
  prefix `+` would run it as root. An igloo starts although its agent refuses a site.
- **A site is locked only while its change is written** (§24.2, §24.6). The igloo has 15 minutes to hand over a folder, before the lock, and the
  site is checked again after it. Files of a publish that fails are dropped, or at the latest with the next version. All reads under the lock use its transaction, because
  some 20 changes at once had used up the pool while each waited for one more connection.
- **Audit details are kept as Postgres writes them** (§21): a NUL becomes the replacement character, and a number is hashed the way `jsonb` returns it. Before, the first lost the
  event and the second made the chain read as broken.

## D-949: Second part of the full audit: what changed a rule

The should-fix findings of the audit (D-948 has the first part). Each has a test that failed first. These changed what Iglu does.

- **No approver gains from what they approve** (§4.1, §13.1). Iglu compares the approver's rights before and after the change, in the change's own
  transaction, instead of knowing each kind of change that can give somebody more.
- **What counts as use of a session** (§4.1). A read that a page makes by itself does not: the web app marks it when nobody has touched the page for a minute, and
  an event stream or socket that connects again is no use either. Work in an editor or a desktop, and following a link or changing something in a hosted site, counts, at most once a
  minute. Before, an open tab kept a session alive for its whole lifetime.
- **Signing in again renews the session** (§4.1, amends D-045). The person's cookie changes and the old one is nobody's, but what they have open stays open:
  editors, desktops, sites and data passwords kept for the session. `sessions.was` (migration 00921) holds the last 20 keys that the session had, only for a
  server that has one in an open connection; a cookie is never looked up there. Somebody else signing in in the same browser still ends all of it.
- **Work kept across a sign-in is saved against the version it was made from** (§13.1), so it cannot undo what somebody else saved meanwhile.
- **An edit that makes a running igloo bigger is refused when there is no room** (§5.8, §12.9), in the team's pool or the cluster, because the new size counts from the edit on. A
  stopped one may be made bigger, and waits for room at its start. A bigger disk is always checked.
- **A move has the time of a restore** (§15.3), four hours, and an igloo in error is followed to the node Proxmox has it on. A drain and **Recover all** pass over an igloo
  that cannot go, and a failed recovery is tried again after ten minutes.
- **Patch installs run beside the reconcile pass** (§12.22), so a slow one delays nobody else.
- **Only a site's own page may change it** (§24.4). A request that another site's page sent is refused, as for workspaces.
- **Grants for one data source add up** (§8.4): the widest mode counts, and grants with the same sign-in open the folders of each.
- **A stop holds its igloos' cut until it is restored itself** (§15.1; migration 00918). Restoring one stop, or releasing a quarantine, leaves an igloo cut that something else holds.
- **A legal hold on an owner's igloo keeps all their igloos that have jobs** (§12.8, §23), because the history of those jobs goes with the igloo.
- **"Save points" and "Reset" work, and start as on** (§5.4, §12.6; migration 00919). Nothing had read them, so nobody can have meant an "off" that was stored: the migration
  drops it. A policy that wants them off sets them again.
- **Taking back a suspension by hand leaves the provider's in place** (§4). Whom Microsoft refuses comes back by signing in with Microsoft.
- **The streams of an igloo's logs and statistics end with the reader's right to them** (§5.2, §19.5), asked again each minute and when access changes.
- **A bundle's object is matched by its name first, then by its slug** (§13.4), because two names can share a slug and get a number.
- **A barrier's stops are kept although the change is undone** (§5.9): they are written after the rollback. Looking at a change request is no attempt.
- **One person's download requests are bounded** (§16.2): 20 that wait, with files of five times the largest request, and three copies at once on a server.
- **A site's audience may name somebody who is gone** (§24.3, keeps D-334 for what the policies refuse). A suspended person or a deleted group lets nobody in, and no longer makes the
  site private for the others. They stay named, since a person can come back.
- **A site its owner paused comes back paused** from a suspension (§24.6; migration 00920).
- **A merged account stays until the person it was merged into goes** (§21.1), so that the audit log keeps the name. An erasure takes both.
- **A second repository waits until the first one's branch is protected** (§10.1, amends D-810), or its protection's profile is gone, as the project keeps one record.

## D-950: Last part of the full audit: what changed a rule

The nice-to-have findings of the audit (D-948 and D-949 have the others). These changed what Iglu does.

- **`catalog.ai.manage` opens the AI providers** (§4.1, §12.11). The specification names the right for them, but the pages asked for
  `settings.manage`, and nothing used it. A role that has only `settings.manage` no longer changes them.
- **Nobody takes away a role that they hold through an Iglu group** (§4.1), as it was for Entra groups already.
- **An import that was rejected or withdrawn can be proposed again**, and is deleted 30 days after its dry run like any other that was not applied (§13.4, §21.1).
- **The register of crossings lists what waits first and stops at 500** (§5.9). The CSV has every one.
- **Iglu looks past two minutes without an answer from Proxmox while a task runs** (§6), because the task goes on while the web service or
  another node restarts. Iglu had left such an igloo in error although its action worked.
- **A deleted template's container stays while an igloo waits to be made from it** (§12.9).
- **A page keeps what it shows when a refresh gets no answer**, and tries again after five seconds (§29). A refusal still replaces it. Live figures connect again
  for as long as the page is open, once they have worked.
- **Two similar pieces stay apart**: the change of a file pattern (downloads) and of a CA bundle (packages). They are lists of different packages, and
  sharing the code would take more lines than it saves.

## D-951: How Iglu knows the company sign-in (§35.1)

- **The database answers it**: the SQL function `company_provider()` (migration 00922) reads `identity.company_provider`, and every rule that named Microsoft asks it,
  in SQL or through `identity.Service.Company`. A copy in the server's memory could give another answer than the queries for a moment after a change.
- **A session carries the answer** it was read with (`identity.Session.Company`), so no handler compares providers itself. `Session.Admin()` is that or the break-glass account.
- **The setting offers only `microsoft` for now.** OIDC becomes a choice with the guarded switch (§35.4), because a plain change would take every admin's
  rights away. The tests of this part store `oidc` in the database themselves.
- **A role given to a group counts only for the kind of group the company sign-in has**: `entra_group` with Microsoft, `oidc_group` with OIDC. The others stay stored.
- **What another provider's directory says is ignored** (§35.1): department, cost centre and manager have one source.
- **A test counts the queries that name Microsoft**, so that a new one asks for the company sign-in unless it is about Entra groups.

## D-952: Sign-in with any OpenID Connect provider (§34)

- **An account is the pair of issuer and `sub`** (§34.1; migration 00923). `identities.subject` holds both with a space between them, which no issuer has, and the column `issuer` is
  read back from it by the database. So the key of the table, sessions, groups and the refresh stay as they were.
- **The provider's settings are read at each use**, and nothing needs a restart. The discovery document counts for 24 hours. A failure to read it counts for ten seconds, and the
  addresses known until then stay in use.
- **Signatures**: RS, ES and PS with 256, 384 or 512 bits, and EdDSA. Never HS or `none`, whatever the discovery document offers. A redirect to another host is refused,
  and Iglu reads at most 1 MB of any answer.
- **The client's secret goes in the header** (`client_secret_basic`), or in the form where the provider lists methods without that one.
- **The userinfo address is asked only when a claim that Iglu is set to read is not in the ID token**, and must answer about the same `sub`. An e-mail address from the ID token
  is not made verified by it.
- **Groups**: at sign-in a missing claim means no groups. At the 15-minute check it means that the provider did not say, and the stored ones stay (§34.2).
- **What people read never repeats the provider's words**, but for the error codes of the standards. The page names the provider and a request ID, with which IT finds the
  reason in the log.
- **`/readyz` asks for the provider's keys only while `oidc` is a sign-in provider**, so a provider somebody is still setting up cannot turn Iglu red.
- **A fresh sign-in has its own `state`** (§34.4), so the callback knows that it must bring an `auth_time` from the step-up window. Without one nobody is signed in, and the
  session they had goes on. The time a token was issued never counts.
- **Step-up goes to the company sign-in**: the address is `/auth/login/company?fresh=true`, which amends D-047's `/auth/login/microsoft`.

## D-953: Test sign-in, and moving to another provider (§34.5, §34.6)

- **The test comes back to the same callback address**, since that is the one the provider knows, with a `state` that holds only in the session of the admin who began it. It makes no
  account and no session. Iglu uses the refresh token once and forgets it. Only the last report is kept, without a token.
- **A test counts for the settings it ran with**: a hash of the issuer, client ID, scopes and claims. The name on the button is not in it, and neither is the client's secret: a
  wrong one makes every sign-in fail, and a hash of a secret does not belong in the database.
- **What must pass is the sign-in itself.** A missing refresh token, `auth_time` or group is a warning with what to do about it, because a firm may use the provider for people
  who need none of them. The company sign-in will need more (§35.4).
- **Values from the environment need no test** at the first start (§35.5): no admin exists yet who could make one.
- **The test needs `settings.manage`, but no step-up and no second approver**: it changes nothing, and the admin signs in for it anyway.
- **Another issuer asks for a confirmation while accounts of the last one are in use.** Confirming disables those in the same transaction and ends their sessions. Nobody is
  suspended for it: whoever has another account keeps it, and somebody with none links or is invited again. Their computers signed in with the `iglu` command are signed out.
- **Emptying the issuer asks nothing**, and disables nothing: nobody can sign in with the provider then, and setting the same issuer again brings everybody back.
- **An account of the issuer before gives way** when the person links their account at the new one.

## D-954: Groups and roles from another company sign-in, and providers to link only (§35.2, §35.3)

- **`oidc_group` is stored as the provider sends it**, up to 256 characters, and compared letter for letter. Groups that come by SCIM get their own identity in Iglu later (§36.3).
- **An assignment for a group of the other provider can be made before it counts.** It is marked **Not in use** and gives nothing, so a firm prepares its roles before the switch and
  keeps the old ones after it. The same goes for links of groups: people stay members through them, but no role comes that way.
- **An account of a link-only provider is no way in** (migration 00924: `login_providers()`). Whoever has nothing else is suspended, as somebody with no account at all is.
  The company sign-in always counts as a way in and always has its button, whatever the two settings say, so an environment file with only `COMPANY_PROVIDER` works.
- **Taking a provider off the page names who loses their only way in and asks.** Confirming suspends them and ends their sessions, as when a provider refuses somebody. So whoever can sign in
  again, there or elsewhere, is let in by doing it.

## D-955: The guarded change of the company sign-in (§35.4)

- **The preview is the change itself, run in a transaction that is rolled back.** So the list of people, roles and admins comes from the same queries that decide afterwards, and
  the conditions are checked again when the change takes effect, also after an approval days later.
- **Conditions**: people can sign in with the provider; the admin's own account there is linked, and is the one the last passed test was made with; that test showed `auth_time` and a refresh token that
  works; at least `MIN_ADMINS` people hold the admin role afterwards; and the admin can still change settings. A preview shows all of them at once. SCIM will count in place of the refresh token (§36).
- **It ends the Microsoft and OpenID Connect sessions of everybody who held a role before or holds one after.** Their GitHub sessions never carry a role and go on, as does the break-glass account's.
  Everybody else stays signed in, and nobody is suspended by it.
- **It is changed alone among the rules it depends on**: the admin account rule cannot change in the same request, since the preview could not tell which of the two takes rights away.
- **While OIDC is the company sign-in, only the break-glass account can set another issuer.** It disables every account at the old one, so no admin would be left to approve anything.
- **The way back asks for nothing** (`iglu-admin company-provider`): whoever has a shell on the host can read the database anyway. It works in both directions, puts the provider on the sign-in page, is
  audited as `identity.company_change`, and tells everybody who manages roles before or after it, as a critical notice.

## D-956: A new installation without Entra (§35.5)

- **`oidc:<sub>` on the emergency list is compared letter for letter**, because the standard says that a `sub` is. Microsoft sign-in names stay free in upper and lower case. An entry counts only while its
  provider is the company sign-in, and `sub` belongs to the issuer that is set.
- **`ROLE_MAP` tells groups apart by the prefix `oidc:`.** Without it an entry is an Entra group's object ID as before.
- **Setup asks for a refresh token as well as a passed test** when OIDC is the company sign-in: without one Iglu learns of nobody who left. Its first admin gets in without a test, because there is nobody yet who
  could run one.
- **"Company account" is what people read** where a rule is about the company sign-in, and the provider's own name where they have to act there. The texts of invitations change with §36.4, which gives them their claims.

## D-957: The SCIM endpoint and its tokens (§36.1, §36.2)

- **A handler of Iglu's own, no library**: the part of RFC 7643 and 7644 that providers use is two resources and one PATCH grammar, and what differs between providers is exactly what a library hides.
  It answers in the standard's own form, so its routes are in `api/openapi.yaml` for the route check but not generated from it.
- **Every address needs the token**, `ServiceProviderConfig`, `ResourceTypes` and `Schemas` too. A refused token gets 401 without a reason, and the reason is in the server's log. With SCIM off, or no issuer set,
  everything answers 404. Cookies count for nothing there.
- **What Iglu does not keep is dropped without a word**, passwords included. Refusing an unknown attribute would stop a provider at its first person. The content type is not checked, because Okta and
  others send `application/json`.
- **The browser makes the token and sends its SHA-256.** So a token waits for a second approver like any other change, and neither that approver, nor the stored change, nor the server's log ever holds it.
- **A token belongs to an issuer.** At most two are good at a time, for at most 365 days. A revoked one stays as a record, so that the audit log can be read.
- **1,200 requests a minute per address**, where the rest of Iglu allows 300: a provider pushes a whole firm one person at a time. A body is at most 1 MB, as everywhere, which is about 10,000 members.
- **A push that says what Iglu knows already writes nothing and is not audited.** Some providers send everybody every night.
- **`PUT` without `externalId` or `active` keeps both.** The standard lets a server do either, and a provider that leaves `active` out would otherwise bring somebody back who was switched off.

## D-958: Whose record it is (§36.3)

- **The first match binds for good.** `external_id` is the `sub` of an account at this issuer and binds as soon as both are there. `user_name` binds only while the person signs in or links, because
  then the provider vouches for the name at that moment; matching stored names could give somebody a name's last owner.
- **An account whose record was deleted takes a new one** at the next sign-in. Someone deleted and sent again with the same `externalId` gets the old record back, with its account.
- **Test sign-in shows the record it would find, and binds nothing.** That is how an admin sees that **Match people by** is wrong before anybody depends on it.
- **A record's department, title, cost centre and kind of worker win over the claims** where the record has them. The manager is kept, and used from row 5 on with the leavers and invitations.
- **`scim_people` and `scim_groups` are the directory and nothing more.** Nobody gets an account, a notice or a role by being in it, so a firm can send too many people without harm.
- **The erasure of a person deletes their record.** The provider sends it again if it still has them, which the guide says.

## D-959: Groups from the directory (§36.5)

- **A group is its record's ID in Iglu**, stored as an `oidc_group` like any other. So a rename keeps roles and links, and a new group of the old name has none. It can only be chosen from the
  list, never typed, while groups come from SCIM.
- **`identity.oidc_groups_source` is changed as the company sign-in is** (D-955): tried first in a transaction that is rolled back, refused with too few admins afterwards or when the admin would lose
  their own right to change settings. It is changed alone. A role for a directory group can be given before, so that a firm prepares the change.
- **Going back to `claim` leaves everybody without groups of the provider until their next check**, within 15 minutes, because what the tokens will say is not known. The trial counts them as none.
- **Off means off**: with SCIM switched off, nothing it sent before gives a group or a department.
- **A job runs every minute** and puts right what no request does: accounts that came later, a changed setting, records past `identity.scim_deleted_record_days`, and the two warnings.
- **One lock for everything that writes the directory.** Two requests that change the same group would otherwise overwrite each other's members. Providers send one request at a time to one application in practice.
- **Another issuer empties the directory** and ends its tokens in the same transaction, after the confirmation that D-953 asks for, because the IDs of two providers have nothing to do with each other.

## D-960: What was checked, and the simulated provider (§36.8, §41.1)

- **Okta's published requests are test cases**, word for word, and so are the steps that JumpCloud describes. JumpCloud publishes no request bodies, so those follow the RFC. Neither was tried with a real tenant.
- **The simulated provider needs a real token**, made by an admin and pasted on its page. The demo then shows the same steps as a firm's own provider, and the endpoint has no way in for demo mode.
- **The list of refusals holds the last ten kinds**, counted, in words that never repeat what was sent. Requests without a good token count as one kind and are noted once a minute, because anybody can send them.
- **Silence warns and does nothing else.** A provider with no changes over a long weekend looks the same as one that is broken.

## D-961: Leavers by SCIM (§36.4)

- **`suspended_reason` tells the three apart**: a person, a sign-in provider, or the directory. Each lifts only its own. An admin who reinstates somebody whom the directory has as gone takes their own
  suspension away, and Iglu says who still keeps the person out.
- **The request that says so does all of it**: it suspends, ends the sessions and wakes the workers that stop jobs and igloos, in one transaction. A crash leaves either everything or nothing done.
- **A leaver of a provider that is not the company sign-in loses that account only**, as D-951 has it for the 15-minute check. They are suspended if no other account of theirs has a button.
- **Signing in with another account does not get around it.** Every sign-in asks the directory about the person, not only about the account.
- **With SCIM off, only a sign-in with that provider lifts a suspension by the directory.** The provider then vouches for the person itself. A GitHub sign-in proves nothing about it.
- **Records of suspended people are kept past `identity.scim_deleted_record_days`**, because the record is what keeps them out.
- **"SCIM reports a person as active" stops the deletion of igloos and personal secrets only.** The erasure of a person that a privacy officer orders goes ahead as before.
- **`identity.scim_mass_alert` tells and never holds back**, as the specification says. It counts what the directory suspended in the last ten minutes, and one notice covers one such wave.

## D-962: Only people of the directory (§36.6)

- **`identity.scim_required` ends the sessions of everybody else within a minute**, `iglu` command sign-ins included, and does not suspend them: they are not leavers, only unknown. The break-glass
  account is outside it.
- **It cannot shut out whoever turns it on**: Iglu refuses it unless the directory has an active record of that admin, and refuses to turn SCIM off or set another issuer while it is on.

## D-963: Invitations without Entra (§36.6)

- **The strongest thing known decides.** An invitation tied to a record is claimed by the account of that record and nothing else. Without one, the addresses of the record of whoever signs in count, and
  only then an address that the token marks as verified. Never the sign-in name, which some providers let people edit.
- **Only addresses in `identity.allowed_email_domains` count**, as for Microsoft and GitHub. An empty list means that nobody is matched by address.
- **A lookup at a provider that is not the company sign-in any more counts as none**, so those invitations are looked up again and can be claimed at the new one.

## D-964: In place of a refresh token, and rules that name only the manager (§34.3, §36.7)

- **SCIM counts when it is on, has a token, has heard from the provider within `identity.scim_silent_hours`, and has the admin who makes the switch as active.** A directory that was never sent would make Iglu
  believe that it hears of leavers.
- **Afterwards SCIM cannot be turned off unless the last Test sign-in shows a refresh token that works.** The two conditions are one rule, seen from both sides.
- **The manager warning lists what would have nobody to act**: download approval whose only approver is `line_manager`, data access that needs the owner and the manager, and scheduled reviews by
  managers. It is a warning and stops nothing, because managers who are known already stay known.

## D-965: HashiCorp Vault and OpenBao as the secrets store (§37)

- **One adapter of our own, without a client library.** Iglu makes three calls: sign in, renew, read. They are the same in both products, and were tried against OpenBao 2.7.4 and Vault 2.2.3 on
  24 December 2026. The test in the repository answers with what OpenBao said.
- **A token is renewed when a secret is read in the last third of its life.** One that nobody uses lapses, and the next read signs in again. So an idle Iglu holds no live token, and no
  worker is needed. Near its longest life, when a renewal gives less than half of what a sign-in does, Iglu signs in anew.
- **A refused secret ID is tried again after 5 minutes, or as soon as its file changes**, because both products lock a role for 15 minutes after five refusals. A store that does not answer is
  asked again after 5 seconds, so that many igloos starting at once do not each wait for it.
- **A read the store refuses leads to one new sign-in**, in case the token was taken back, but not when the token is less than a minute old: then the policy refuses, and a new token changes nothing.
- **A redirect is not followed**, because the token would go to the other address.
- **An entry without text in the field `value` counts as missing**, and the log says why. Guessing another field could hand an igloo the wrong value.
- **The name in the API and in bundles stays `keyvault_secret_name`**, and the mapping kind stays `key_vault`, so that scripts and old bundles keep working. Only the words on the screens change.
- **Its requests are counted as the external system `vault`**, beside `keyvault`, and either one failing shows as **Data access** on the status page.

## D-966: What "no Microsoft" means (§38)

- **It is one fact, worked out at the start**: Microsoft sign-in lacks its tenant, its client or its secret. No setting turns it on or off, because Azure DevOps and Entra tokens
  cannot work without those three, whatever a setting says.
- **The pages leave out what cannot work, and the server still takes it.** An Azure DevOps location or a source with `entra_token` can be saved and imported, so that a bundle of a firm with
  Microsoft goes in whole, and works once Microsoft is set up. Until then nobody is offered it, and attaching such a source is refused with the reason.
- **People see the sources they are allowed but cannot use**, marked, in place of a source that is missing without a word.
- **Microsoft's hosts leave the defaults of the egress proxy** at the same time. An igloo with access to an allowlist could otherwise send data to any Azure DevOps organisation that the firm
  does not have.
- **`/readyz` checks only the providers that are set up**, so a firm without Entra has no check that fails for ever.

## D-967: Trying Iglu without Microsoft (§41.1)

- **`IGLU_DEMO=oidc` moves the demo's people to the simulated OpenID Connect provider**, in place of a second set of made-up people. The same names stand in the guide and the tests.
- **The browser tests start a second server for it**, on a database of its own, after the main run. One server cannot be a firm with Microsoft and one without.
- **A demo makes its own database when it is missing.** Before, `make demo-fresh` worked only after somebody had made it by hand.

## D-968: Tests against a real authentik and OpenBao (§41.2)

- **`make test-idp` is a Go test behind the build tag `idp`**, so `go test ./...` never needs the containers. The test sets both products up through their own APIs, as the guide for authentik
  says, and signs in as a browser would.
- **TLS ends in the test**, in front of Iglu, authentik and OpenBao, as the firm's reverse proxy does. Iglu takes no plain address for any of them, and the test does not
  weaken that.
- **The 15-minute check is not waited for**: the test puts the time of the last check back by 16 minutes, and the real job, which runs every minute, does the rest.
- **It runs every night and on pull requests that touch sign-in, SCIM or secrets**, but is not a check that `main` requires, because it depends on two registries of images.
- **The versions are pinned.** authentik changed the claim `email_verified` and its base URL within a year, so a new version is a change to try, not one to receive.

## D-969: Guides for each provider (§32)

- **Only authentik was tried.** The guides for Okta, PingOne, JumpCloud, OneLogin and Keycloak follow their documentation of December 2026, say so at the top, and send the admin to **Test
  sign-in** before anybody else can use the button.
- **They say what differs and leave the rest to the main guide**: three providers need a longer lifetime for refresh tokens, PingOne ends them with the session unless told otherwise, OneLogin
  refuses the scope `offline_access`, authentik signs with the client secret unless it is given a key, and Okta, JumpCloud and OneLogin need a second application for SCIM.
- **OneLogin gets a template to paste**, because its own one uses the names of SCIM 1.0.

## D-970: What the audit of the tier found (§34 to §37)

Two readers who had not written it read the code of the whole tier. What they found is fixed, each with a test:

- **Another client ID has everybody sign in again**, after a confirmation. A refresh token belongs to the client it was given to, and the provider refuses it to another with `invalid_grant`, which
  means a leaver to Iglu (§34.3): the 15-minute check would have suspended the whole firm. The admin who changes it stays signed in, since a wrong client ID would otherwise lock everybody out.
  The old tokens are kept and asked with after a day, not dropped: without one, nobody would ever notice that somebody left who has an SSH key or signs in with GitHub.
- **Groups follow a new source at once.** D-959 said that nobody keeps the directory's groups when they come from the claims again. Only the trial did that; the change itself left them until each
  person's next check, or for ever where a provider sends no groups claim.
- **The break-glass account can change where groups come from.** The trial counted it as somebody whose roles come from a group. It can also send `identity.scim_required` again unchanged, as an import of settings does.
- **An OpenID Connect provider that the firm has left refuses nobody.** Reinstating somebody by hand left them suspended for an account at the last issuer, and no sign-in could lift that. Signing in
  with another account still does not reinstate them, because the last provider may have refused them for having left: a person has to decide it.
- **A secrets store that hangs is remembered from when it failed**, not from before the ten seconds that the failure took (D-965).
- **The directory's lock comes first** in every transaction that changes it together with accounts or settings, so that a change of provider and a push cannot wait for each other.

One finding did not hold: the job of every minute looks up managers one by one, and takes 45 ms for 2,000 people.

## D-971: A change and its audit event are saved together (§21)

Closes the gap that D-108 left (issue #113): a crash between a change and its event lost the event.

- **One transaction around the operation, not one per service.** `guard` runs an operation that changes only Iglu's database, governed or named in `recordedTogether`, in the transaction that
  change approval already uses (`store.WithTx`, D-201). The 250 calls of `record` stay as they are. **Rejected: passing the event into each service method**, which would have changed as many
  signatures and tests.
- **A handler that also asks a provider, or keeps something in memory**, calls `together` itself for the part that is a change: freezes, status posts, projects, sign-in and sign-out, linking,
  erasure, download decisions, and invitations, where each person is looked up first. No transaction waits for GitHub or Microsoft.
- **The SCIM directory hears of a sign-in after its commit** (`TellDirectory`), because its lock comes before any account's (D-970).
- **Events are written last**, just before the commit. Every event takes the one lock of the chain, so a change that kept it and then waited for a row could block, and deadlock with, everybody else's.
- **If the event cannot be written, the change is undone** and the person sees an error, also at sign-in: §21 says that everything is audited. Only the break-glass account still
  gets in, since it is there for when something is broken; its event is then in the server's log.
- **A refusal is still an answer**: what a refused attempt records (`barrier.blocked`) is kept, and a name that is taken is still a 409 although it ends the transaction.
- **A notice that cannot be saved undoes only itself.** `notify.Send` has its own savepoint.
- **Refresh tokens are saved apart** (`store.Apart`): the provider has replaced the old one by then, whatever becomes of the change.
- **Not covered**: work outside the database (a repository at the provider, exports, an igloo's files, a connection test) and the timed jobs. Their events are written right after. Igloo
  lifecycle actions and SCIM already wrote theirs in their own transaction.

## D-972: Another client ID suspends nobody at Microsoft or GitHub either (§4, §34.3)

D-970 settled this for OpenID Connect, where the change is made while Iglu runs. The client IDs for Microsoft and GitHub count from the next start, and nobody could say what the two answer to a
token of another application (issue #434). So Iglu does not find out:

- **Each account remembers the client ID its refresh token was given to.** With another one now, the 15-minute check does not ask the provider. It ends what rests on the account and leaves the
  person a day to sign in, as for OpenID Connect.
- **Compared at the check, not at the start.** That needs no memory of the client ID before, and works when servers restart one after the other.
- **Another GitHub App ends only sessions that began with GitHub**, unless GitHub were the company sign-in. Signing in with Microsoft again would not bring a new GitHub token.
- **Accounts from before this version** get their client ID at their next check, 15 minutes after the upgrade. So a client ID is not to be changed together with the upgrade.

## D-973: Iglu tries whether Proxmox enforces an igloo's firewall (§7, §12.1)

Found with the first run on a real Proxmox (issue #415): its firewall is off for the whole cluster until somebody turns it on. Iglu wrote every igloo's rules, Proxmox accepted them, and none had an effect.

- **Tried from Iglu's side at each start**, on a port that the rules drop. A dropped connection gets no answer; a refusal comes from the igloo itself. This also notices a stopped firewall service or a
  bridge that goes around it. **Rejected: reading the cluster's option**, which shows only what is configured, and needs `Sys.Audit` on `/`, which the token does not have by default.
- **After the agent has answered**, in the one place every start goes through, so the way to the igloo is known to be open and silence means the firewall. It costs a start up to a second.
- **For up to 30 seconds**, because Proxmox applies new rules only every 10 seconds. The igloo's setup goes on only after that.
- **An igloo that is not guarded is stopped and in error**, not only reported: §7 says that igloos cannot reach each other. Once the firewall is on, its owner starts it again. One that was new is made again, and one that was just put back from a
  backup is put back again. The copies for restore drills and team templates are tried too, and then removed.
- **Iglu does not turn the firewall on.** That closes the nodes for whoever is not allowed yet, which only their administrator can know. The guide has the rules.
- **Limits**: Windows hides its closed ports, so it always looks guarded. An igloo that runs already is not tried again until it next starts.

## D-974: The igloo gateway's rules on a node whose firewall is on (§7.2)

The same run showed that `deploy/igloo-gateway.nft` had only ever been right on a router or with Proxmox's firewall off.

- **Proxmox's firewall shows bridged traffic to the node's other rules too**, so the gateway dropped what goes between Iglu and igloos on the bridge. `iglu_infra` now holds Iglu's address there in every
  set-up. **Rejected: accepting everything that stays on the bridge**, which would also have let igloos talk to each other wherever one of their own firewalls failed.
- **The bridge that Proxmox puts in front of each igloo answers as the gateway**, because Linux answers for any of its addresses on any interface. What an igloo sent there was routed without its own
  firewall. The node no longer answers there, and drops what comes that way.
- **That bridge's connections are tracked in a zone of their own**, or its passage settles that the source address stays as it is, and services would not see `network.egress_snat_ip`. Proxmox's guide
  has the same rule for its own address translation.

## D-975: Iglu on a real Proxmox every night, and what that found (§12, §15.3)

`make test-proxmox` installs Proxmox VE with nobody at the keyboard in a virtual machine, sets it up as the guides say, and takes a template and an igloo through their life: built, made, opened, put back to a save point, stopped, started, backed up, restored
and deleted, with its network tried in between. CI runs it at night and on pull requests that touch what talks to a node, on GitHub's own runners, which have KVM (issue #415). It takes 25 minutes.

- **Proxmox's own unattended installer, with a pinned image.** **Rejected: Debian with Proxmox's packages**, which is another kernel and another set-up than the guides ask for, and a node that is always on, which costs money and keeps what the last run left.
- **Real parts elsewhere too**: `iglu-hostd`, the gateway and the resolver on the node, authentik for sign-in, and Iglu with the token that `scripts/create-proxmox-role.sh` makes. A run as `root@pam` would have shown none of what follows.
- **The token may audit the nodes** (role `IgluNodes`). Proxmox leaves the size of a node out for whoever may not, so each igloo waited for a node with room. An igloo that waits for that now says so. The right also shows the configuration of every guest on
  the nodes, which the threat model now lists.
- **The token may list the backup jobs, and has `Datastore.Allocate` on the backup storage.** Proxmox asks for both, so no job was ever made. The latter covers every backup there: the guide asks for a storage of Iglu's own. This amends D-245, and D-905, whose runbook gave that right for a recovery only.
- **A template keeps no network card.** Proxmox refuses to copy one on a bridge that the token may not use, and the build has a bridge of its own. **Rejected: that bridge for the token**, which could then put igloos on a network with a way to the internet around Iglu.
- **A task that ends with warnings is done**, as in Proxmox's own interface. It warns at each start of a container without nesting. **Not when it deletes a guest**: there a warning means that a disk stayed, with somebody's work on it.
- **A stop of a container that is off is done**, with no task to wait for. Proxmox refuses it, and its list of guests, which Iglu goes by, is up to 10 seconds old: an igloo that was deleted right after its stop ended in error.
- **No nesting, as §12.2 says**, though Proxmox suggests it for Debian 12: it shows the host's `/proc` and `/sys` to the container. So units that shut themselves in (`PrivateTmp`, `ProtectSystem` and their kin) do not start in an igloo without docker. Templates
  mask `systemd-logind`, the one that people noticed: each login waited for it. `unattended-upgrades`, which asks for it every second, runs its service only at the stop. The guide says how to start a program of one's own.
- **Not covered**: several nodes, moving igloos, virtual machines and Windows, graphics cards, Proxmox Backup Server.

## D-976: Two people in one igloo, on a real Proxmox (§12.18, §12.19)

The check of D-975 lets a second person join the igloo and edit the file that its owner has open, each in VS Code in a browser, with the collaboration server beside Iglu (issue #417). It amends D-936.

- **An admin switches Landlock on, node by node.** Proxmox's kernel has Landlock and leaves it out of `CONFIG_LSM`, so no guest's editor ever started on a real node. Linux documents `lsm=` on the kernel's command line for this. The guide has it, and the installer
  of `iglu-hostd` says when it is off. **Rejected: Iglu changing the command line itself**, because a node must restart for it, and that line decides whether the node starts at all.
- **Without Landlock a guest still gets no editor**, and reads that an admin must act, instead of "Your editor is starting" for ever. **Rejected: starting it as another user only**, which leaves it every file in the igloo that is open to all, and every port. A mount namespace of its own is not to be had in a container without nesting.
- **Linux virtual machines get Debian's kernel 6.12.** Debian 12 starts with 6.1, whose Landlock knows no ports. Debian's security team keeps `linux-image-6.12-amd64` for Debian 12. NVIDIA's modules are built for it too; both were tried in a container, no virtual machine was.
- **The check restarts the node once it is set up**, which Landlock needs, and which shows that what the guides ask for outlives a restart.
- **Not covered**: JupyterLab, terminals and Windows desktops with guests.

## D-977: A home is a third company sign-in, with one person in it (§44.1)

Chris asked for Iglu for one person on a home server: no login, everything on, a setup wizard at the first start (docs/spec-home.md).

- **`identity.company_provider` = `home`, one identity of that provider, and the built-in roles that together hold every permission.** Everything that asks for a user, a group or a permission works as at a company, so no check had to learn about homes.
  **Rejected: a switch that skips `authorize()`**, which one forgotten place would turn into a hole at a company too.
- **Only the first start sets it.** Admin → Settings does not offer it and an import refuses it. A server whose settings and installation disagree does not start, so a home cannot become a company with nobody in it, nor a company a home with a passcode.
- **Nobody else can be invited, given a role or signed in.** The API refuses it, and the break-glass account does not exist here: `iglu-admin home passcode` is the way back in. Several people at home need accounts, which is what the company mode is for.
- **Rules that need a second person are off**: approval by a second admin, two admins at least, and signing in again before something sensitive, because there is nothing to sign in with. Changing the passcode asks for the present one.

## D-978: The passcode (§44.2)

Chris chose "Each device enters a passcode once" over no question at all, which would have given every device and guest in the network a shell on the server.

- **At least 6 characters, without the easiest ones, and 30 wrong ones an hour from all addresses together.** Six digits then take about two years on average. A limit per address alone is worth little against somebody with many devices. When the 30 are used up, devices that are
  known still get in, so nobody can lock the owner out of their own.
- **bcrypt, as for the break-glass account.** With a passcode this short, the hash helps little against whoever has the database; what the database holds is sealed with the encryption keys.
- **Private networks only**, unless the owner allows others in Home settings. The shared range 100.64.0.0/10 counts as private, since Tailscale and its like use it, and so does the server's own IPv6 network, because homes give every device a public IPv6 address. Of a request that a proxy forwards,
  every address it names has to be near: a tunnel to the internet, such as Cloudflare's, runs on the server itself and would make every visitor look local.
- **The cookie is `Secure` only over HTTPS**, since a home without a certificate would otherwise have no session. Over HTTPS it is the strict one that a company has. HTTPS at home is §48.
- **Rejected: passkeys**, which browsers allow only over HTTPS and for a name, and most homes have neither.

## D-979: The first start runs in the server, and its answers stand behind the environment (§45)

- **It appears on an unused database without `IGLU_BASE_URL`.** §3 has Iglu refuse to start without configuration, and it still does wherever there is any. An installation that its environment configures never serves the first start, whatever happens to its database's contents.
- **The answers are saved as the variables that a company would set**, sealed with the encryption keys, and read behind the real ones. The same code checks both, so there is one list of what can be wrong. **Rejected: a file on the server**, which a container may not be able to write, and which a backup
  of the database would leave out.
- **The encryption keys are made in `enc-keys` in the data folder.** They cannot be in the database that they protect. Iglu never makes new ones for a database that is in use: they would open nothing in it.
- **Everything is tried with the code that starts the server** before anything is saved, in one transaction, and the server then goes on in the same process. There is no half-finished installation, and no restart to explain.
- **Who may use it:** private networks, an address that belongs to a home (against DNS rebinding), once, and `IGLU_SETUP_CODE` where one is set. The code is optional, because whoever starts Iglu by hand opens the browser right after; the installer (§56) always sets one.
- **Companies get the same first start**, for the values that used to need the environment file. The eight steps in the app stay as they are.

## D-980: The features are one policy that follows the catalogues (§46)

- **A switch is a set of policy fields, and Iglu keeps one policy, "Home", with those of every feature that is on.** What is off is refused by the same checks as at a company, and changes reach running igloos the same way. **Rejected: a setting for each feature**, a second list of rules beside the policies.
- **A test fails when a policy field is in neither a feature nor the fixed part**, so a new feature cannot be forgotten at home.
- **The lists in the policy equal the catalogues, compared every 15 seconds.** The owner may use all that is there. Sizes follow the largest node.
- **VS Code and the terminal have no switch**: without them an igloo has no use. A feature that waits for something, such as a graphics card, is on and says what it waits for.
- **Without "Internet access", igloos still reach the public package registries.** Otherwise the switch would mean that nothing can be installed.

## D-981: Proxmox and GitHub without an administrator (§45.3)

- **Proxmox makes its own certificate authority**, which no computer trusts. Iglu shows the fingerprint and the names in the certificate. Once the owner says that it is their server, Iglu trusts that Proxmox's own authority, which it reads over the connection it now trusts, so a certificate that Proxmox renews needs no question; or that certificate alone, if there is no such authority. **Rejected: a switch that skips the check**, with which anybody in the network could take
  the token. The secret is sent only after the certificate is trusted.
- **GitHub with a fine-grained personal access token**, because a GitHub App needs an address that GitHub can send people back to, and a home has none. GitHub's form opens with the permissions filled in, through the URL parameters that its documentation lists: contents, pull requests, administration (for new repositories) and
  workflows to write, statuses and metadata to read. GitHub offers no permission for checks on such tokens, so the list of pull requests may leave out how their checks went.
- **The token is the owner's GitHub sign-in** in Iglu's tables, sealed like the others. Cloning, pushing and new repositories then need nothing new. It does not renew itself; Iglu says so when GitHub refuses it.
- **Another Proxmox server is used from the next start**, which Iglu does by itself: too much holds on to the connection to change it while it runs. Igloos keep running meanwhile.

## D-982: What a home does not show (§44.3)

- **Pages for several people are left out of the navigation and refuse nothing by themselves.** The rules are in the API and the "Home" policy; hiding only keeps the app readable.
- **Help sections and tutorials say who they are for**: a `for` comment in the user guide, and `home` in the conditions of a tutorial. **Rejected: a second guide**, which would fall behind the first.
- **"Forget this device" stands in for "Sign out"**, beside the list of devices, since signing out is not what somebody at home does each day.
- **The browser tests of the first start get a server and a database each**, because it happens once per database. They run with `npm --prefix web run e2e:home`, apart from the others.

## D-983: An assistant runs a home as its owner (§46.1, §52)

- **The feature "AI assistants" gives `ai.mcp: full`**, and admin access is offered when an assistant connects. The owner still ticks it, and a key starts without it, as at a company (D-995).
- **Admin access does not rest at home.** It rests at a company until the person signs in again, and a device at home is asked for the passcode once.
- **An assistant gets no passcode, Proxmox secret or GitHub token.** These operations are for the owner, like SSH keys and data credentials at a company: a secret that an assistant is told goes to the service behind it.
- **Iglu names the address that the assistant used.** A home is reached by a name, by an IP address or through a VPN, and an assistant refuses a server that calls itself something else. At a company it is always `IGLU_BASE_URL`.

## D-984: A port for each app and site at home (§47)

- **A port is an origin of its own**, so the rules of D-142 hold without DNS. It is given at the first use, under a lock, and is a row of `home_ports`. Ports that nobody had go first, then the one that was given longest ago, so an old bookmark rarely opens something else.
- **The browser forgets what the place before stored** on the port, through `Clear-Site-Data`, which browsers follow only over HTTPS. Without HTTPS they keep no service worker either, the one thing that could answer for the next place.
- **Cookies are shared by all ports of a host.** Iglu's own are taken out of every request to an igloo and out of every answer from one, and each port's cookie has the port in its name. What stays: over plain HTTP a page can write a
  cookie with the name of Iglu's for a narrower path, which browsers send first, and so sign the browser out. It learns nothing by that, and over HTTPS the prefix `__Host-` allows no such path.
- **What else reaches the whole host** is taken out of answers too: `Clear-Site-Data`, which would end every cookie of the host, and `Strict-Transport-Security`, which would end plain HTTP for every program on it.
- **Links use the address of the request** and not `IGLU_BASE_URL`, because a home is reached by a name, by its address and through a VPN. What runs without a request, such as a notice, uses the address of the first start.
- **100 ports, and at most 1000.** Iglu listens on all of them from the start: opening one when it is needed would fail later, when somebody waits for it. Ports that another program has are left out and logged. **Rejected: one port with paths**, where every app would share one origin.

## D-985: HTTPS with an authority of one's own (§48)

- **Iglu makes the authority, with the code of the one for its agents** (D-121). **Rejected: Let's Encrypt**, which needs a domain; and a certificate without an authority, which iPhones do not let anybody trust and which every new address would need again.
- **Critical name constraints** limit it to `.local`, `.lan`, `.home`, `.home.arpa`, `.internal`, `.localhost`, private addresses and the hosts that the owner opened Iglu at. A device that does not understand them refuses the certificate. The key is sealed in `installation.https_key_enc`.
- **Certificates are made when a browser asks**, for the name it wants or the address it came to. They last a year, which Apple's limit allows, are renewed a month before, and are kept in memory only. The authority lasts ten years. A new private address needs nothing new on any device.
- **The same port answers both.** The first byte of a connection tells TLS from HTTP. A second port would need another bookmark, another rule in a firewall and another origin.
- **HTTPS only is a choice, and only over HTTPS.** Plain requests then get 403 `https_only`, except for the pages, which hold nothing, the certificate and the health checks. Other devices, assistants and the `iglu` command are signed out, since their cookies and keys may have travelled in the clear.
- **No `Strict-Transport-Security` at home.** The owner could not go back to plain HTTP, and other programs on the same host would lose it too.
- **The certificate is downloaded over plain HTTP**, because the device cannot check it yet. That trusts the network for that moment, as the passcode did before.
- **HTTP/1.1 only**, since Iglu's listener hands Go's server connections that are decrypted already. In a home network that is no loss.

## D-986: A backup is one encrypted file, put back beside and swapped in (§49)

- **Iglu writes the tables itself**, with `COPY` from one snapshot. **Rejected: `pg_dump`**, which the image does not have, which must be as new as the server, and whose file is a program that a restore would have to run. Here the file is data: only tables and columns that the schema has are filled.
- **Encrypted with [age](https://age-encryption.org/v1) and a passphrase**, through its Go library (BSD-3-Clause). The format says at the first bytes whether the passphrase is right, notices every changed or missing byte, and has a tool of its own, so nobody depends on Iglu to open their backup.
- **What it leaves out** means nothing on another server: sessions, tickets, rate limits, and unlogged tables, whose content may be in no backup (§8.6). The sign-ins of AI assistants and of the `iglu` command are in it, because other rows name them, and the restore ends them: one of them may have been signed out since, for a laptop that was stolen.
- **The values of a company's environment are in the file**, those that mean the same elsewhere. The spec had the restore ask for them. They are secrets as the keys are, a person who has lost a server may not have them, and the file is made for exactly that. Files and ports are left out, and so are `iglu-hostd` and the secrets store, which need files: with their variables alone the restored Iglu would refuse to start.
- **Beside, then in place.** The old schema is built in the same database with the backup's own migrations, filled, checked and brought up to date. Only then does it take the place of the empty one, in one transaction that first makes sure that nobody has set Iglu up meanwhile. A backup that does not fit changes nothing. The price is the rights of other database users on the old schema, which have to be given again.
- **Two steps in the browser.** The first 2 MB say whose backup it is. The whole file is sent only after a yes. Nothing is kept on the server between the two.
- **Every day instead of at night.** A home server may be off at 3 a.m., so a backup is due when the last one is a day old. A failure is tried again every 15 minutes and told once.
- **The passphrase is kept sealed**, because the daily backup needs it. Whoever has the server has the database anyway. Changing it takes the passcode.
- **The owner's own save makes the folder, the daily backup never does.** A disk that is not mounted looks like a missing folder, and Iglu would fill the wrong one.
- **Igloos that Proxmox lost come back by what `iglu-admin dr restore` uses.** A home on a new Proxmox server is the recovery site of one person. Only igloos that no node has are offered, and nothing starts without the owner.
- **A company gets `iglu-admin backup` and no button**, because one click would carry every secret of the firm away.

## D-987: One script takes a Proxmox server to the setup assistant (§56)

- **It does what the admin guides say, with their own scripts and files**: `create-proxmox-role.sh`, `install-hostd.sh`, `build-template.sh`, the gateway's rules and the resolver's. A home is then set up as a company is, and one fault is mended in one place.
- **Iglu runs in a container on the server it manages**, with its database. **Rejected: on Proxmox itself**, where a fault in Iglu would be root on the whole server. **Rejected: Docker inside a container**, one more layer that somebody at home would have to look after.
- **It builds Iglu from the copy that it came with**, in a container that is deleted afterwards. There is no release to download yet. This takes a few minutes, and what runs is what the person can read. `bin/` is used instead when somebody has built it already.
- **Igloos get a bridge of their own with fixed addresses**, 10.77.0.0/22, and the script stops when something there uses them. Making up others would have to reach every rule and guide.
- **Proxmox's firewall is turned on, letting in what came in before.** Iglu needs it on, for the rules of each igloo. A stricter default would lock some people out of their own server. The script shows the rules that somebody wrote while it was off, for the server or for guests, because they begin to work.
- **Nightly backups go to a storage that the owner has**, and Proxmox knows no right to one's own backups alone. So Iglu can read and delete all that are on it. The script says so before it asks, and takes another with `--backup-storage`. **Rejected: no backups until the owner picks a storage**, which most would find out when they need one.
- **The gateway's rules are a systemd unit of their own.** `/etc/nftables.conf` begins by dropping everybody's rules, and people at home have rules of their own. The unit lets igloos go out through Iglu only, and lets nothing from the igloos' bridge but Iglu reach the server. It turns forwarding on for two interfaces, not for
  the server, and while the server's own forwarding is off, it forwards for nobody else.
- **State is a file for each thing in `/etc/iglu/home`.** A second run goes on, or updates. The token, the setup code and the database's password are only there and in the container.
- **The template is made last, and again when the Iglu it trusts is another one**, as after a restore, or when the agent changed. The person answers the assistant meanwhile, so a template may be registered before the first start is finished.
- **The certificates between Iglu and `iglu-hostd` last ten years.** Both ends are on one server, in files that only root reads, and nobody at home would renew them. The guide for a company keeps 825 days.
- **`--uninstall` never deletes an igloo.** While there are any, their network and its gateway stay, because without the gateway they would reach the home network. Iglu's own backups stay too.
- **A cluster is refused.** The network, the gateway and `iglu-hostd` would have to be on each node, and the guide for a company has that.
- **Tried on a real Proxmox VE** by `make test-proxmox-home`, every night and for each change of the scripts: the script, the assistant in a browser, an igloo that opens in VS Code, what that igloo reaches, a second run, and that nothing is left afterwards.

## D-990: An assistant with the access of its person (§26.4, extension §50 to §55)

Asked for on 25 December 2026, in [spec-assistants.md](spec-assistants.md). It replaces "never file contents, never a command" of §26.4 and D-809 for people at `ai.mcp: full`, and nothing for the others.

- **A level of the policy field there is, not a second field.** `full` includes `actions`, so one value says how far an assistant goes. The default stays `off`: with a company sign-in an admin gives it to a group.
- **The person's rights, minus what would outlive the connection.** Every operation is open unless it is on a list with a reason: signing in, linking accounts, SSH keys, approving devices, keys and tokens. **Rejected: a list of what is open**, which each new page would have to remember.
- **Admin roles by a right of their own** that the person ticks. Without it the session has no roles, as that of the `iglu` command.
- **Files and commands need `features.file_download: on`.** D-809 holds this for job logs for the same reason: what an assistant reads leaves the igloo. A firm that approves downloads has not approved these.

## D-991: Iglu signs assistants in itself (extension §51)

Iglu is the OAuth 2.1 authorization server for `/mcp`. The MCP specification of 28 July 2026 asks for protected resource metadata (RFC 9728), PKCE and the `resource` parameter (RFC 8707). **Rejected: the firm's own provider**, which would need an app registration for each assistant, does not exist at home, and knows nothing of Iglu's policies.

- **The tokens are rows of `cli_tokens`**, which have hashes, rotation, the end at suspension and the list in Profile. A connection stores how its person signed in and when, for the admin rules.
- **Registration keeps nothing.** The client ID is the registration itself, sealed with Iglu's key. So the open endpoint has no table to fill, and a client that comes back after a year is still known. **Rejected: client ID metadata documents**, which the specification prefers: see §55. An assistant uses registration where a server does not offer them.
- **A code is a row**, because it works once.
- **Tokens for `/mcp` open `/mcp` only**, and those of the `iglu` command do not open it.

## D-992: Working in an igloo through the agent (extension §53)

- **Commands run as jobs do**: a systemd unit of their own as the dev user, with a time and a memory limit, a log and a stop. They are a second set of runs beside the jobs, which the agent keeps to itself: Iglu has no row for them. **Rejected: the SSH gateway**, which needs a key and may be off.
- **Iglu asks for the output until the command ends or the wait is over.** An assistant's own time limit is about a minute, so longer ones are read again.
- **A file is written by the agent inside the dev user's home**, through a handle that cannot leave it, only into a folder that belongs to the dev user, and as theirs. A link is refused instead of followed or replaced.

## D-993: One tool for the rest of Iglu (extension §53)

The API has over 600 operations, and an assistant reads the description of each tool before it starts. So `find_operations`, `describe_operation` and `call_operation` work on `api/openapi.yaml`, which the server has anyway, and send the request through the server's own routes as the person.

- **Every change with it takes two calls.** The tool cannot know what each one means, and the preview shows the operation, its address and its content.
- **Only JSON and text.** A file to download is for the browser, and the answer says so.
- **What shows the content of other people's igloos or an igloo's files is left out**, as the rule on downloads would not hold there.

## D-994: What an assistant can leave behind in an igloo (extension §53)

- **An assistant can come back to a command for a day.** Its output is a file of the dev user beside the logs of jobs, and goes when those do.
- **`write_file` and `edit_file` refuse text that has `[masked]` in it.** That is what an assistant sees in place of a secret, so writing it back would replace the secret with the word.

## D-995: The pages for assistants (extension §54)

- **A key starts without admin access ticked, a sign-in with it.** A key lies in a file for months. A person who just signed in for one assistant sees the tick before they connect.
- **Setup is shown for Claude Code, Codex and VS Code**, whose commands and files are documented, and for any other assistant the address alone. `iglu login --mcp` prints the setup of assistants that start a program.
- **A newcomer's welcome waits** while `/connect` or `/device` is open. Its tour leads to another page, and the program that asked would wait in vain.

## D-996: Assistants in Windows igloos (extension §53)

- **Commands are for the PowerShell that every Windows has** (5.1), as jobs are. PowerShell 7 is not part of every template. An igloo's `workspace_kind` and the tool's description tell the assistant which shell it writes for.
- **Iglu adds to the line what makes it answer as bash does**: output in UTF-8, and the exit code of the last program, for which PowerShell itself always has 1. A program that wrote to an output taken by `2>&1` counts as failed in PowerShell 5.1 whatever its code, and
  assistants write `2>&1` often, so its own code decides. The record of commands (§12.13) has the line without the addition.
- **A path may be written in Windows' way or in Iglu's**, and answers have Windows' way, which the commands need.
- **A file that Windows keeps from being replaced is refused in the system's own words**, such as a program that has it open. A full disk is now told in the same way in both kinds of igloo.

## D-1010: Locked package settings and the agent's log in Windows igloos (§9.3, §12.18, §19.5)

Chris asked for the twelve features that only Linux igloos had ([#414](https://github.com/mchrisgm/iglu-code/issues/414)). This and the decisions after it take D-926 back, piece by piece.

- **The same lock, on the files that Windows' versions of the tools read**, as their documentation gives them: pip, uv, npm, conda and NuGet. Those are the tools whose settings for the machine Iglu writes there. A lock for any other tool would leave it with no registry at all.
- **The files are read-only, not another user's.** What a person's folder holds is theirs in Windows, whatever its access list says, so an access list would add little. The agent looks every five minutes, and at each sign-in to the desktop.
  The lock stays advisory, as on Linux (the egress proxy is what holds).
- **NuGet reads `Program Files (x86)\NuGet\Config` for the whole machine**, so its file goes there. Iglu had written one that nothing read.
- **The agent's log is its log file**, since a service in Windows has no journal. It starts again when the agent does and the file is over 10 MB, and what came before is not read. **Rejected: Windows' event log**, which would need a
  source of its own, and another format to read. Other programs of Windows keep their logs in the Event Viewer.

## D-1011: Secrets as files in Windows igloos (§9.3, §12.10, §12.18)

- **Windows' own Encrypting File System (EFS) stands in for tmpfs**, which Windows lacks. The files are in `C:\ProgramData\Iglu\run`, readable by the igloo's user alone. Their key is locked with the user's password, which Iglu changes at each
  start and never writes to the igloo's disk, so neither a save point nor a backup opens them. On a real Windows Server 2025 the disk held no readable text and the system's own account was refused. Files are made encrypted and checked before anything is written to them.
  **Rejected:** a RAM disk, which needs a driver from a third party in the kernel; Credential Manager, which programs do not read as files; and plain files that the agent removes at the end, which are on every save point made in between.
- **A new password comes with a new key**, made by Windows' `cipher /k`, because Windows cannot always open an old key once the password was set by somebody else. The files are written anew each time. Desktops that are open go on reading them.
- **The paging file is encrypted**, since what programs hold in memory may pass through it. It is a switch of Windows, set in the template.
- **Registry sign-ins use the same files, names and content as on Linux**, so what an admin sees in a profile's preview is true for both. Tools find them by the variables they document (`NETRC`, `NPM_CONFIG_USERCONFIG`), by a link for NuGet, and by `MAVEN_ARGS=-gs …` for
  Maven, because where Maven keeps its own settings depends on who installed it. Cargo reads `config.toml` in every folder above a project, so its file is in `C:\Users`, where only administrators write.
- **Maven, cargo, go and R are locked too**, now that their registries arrive.

## D-1012: What a Windows template comes with (§12.7, §12.18, §12.20, §8.6)

- **VS Code installs the extensions itself**, from the folder `bootstrap\extensions` in its program folder, when somebody first opens it. Tried on Windows Server 2025 with the version in the template. **Rejected:** installing them for one user in the
  template, because the igloo's user is made with the igloo; and an extensions folder for the whole machine, which VS Code offers only as a command-line option.
- **Their names are in `C:\Program Files\Iglu\extensions`**, which the agent adds to the firm's allowed extensions, as on Linux.
  A newer Iglu brings no newer extension to an igloo that exists: that comes with the next template.
- **The agent's local socket is a named pipe for editors**, because Node.js opens no socket files in Windows. Only the igloo's user, administrators and the system may open it, and only from the igloo itself. The socket file stays for `iglu-data` and git.
- **Oracle's driver is an option (`--with oracle`)**, as it is in only one of the Linux flavours: it is large, and the firm takes on Oracle's licence for it. Its data sources go by the TNS name that the agent writes already, and each gets an ODBC name in Windows, where Excel looks for one.
- **SQLite's driver is the one everybody uses, by Christian Werner.** Its site has no HTTPS, so its SHA-256 in `setup.ps1` is what vouches for it. **Rejected:** building it ourselves, which would add a C compiler to the template's build.
- **Installer images in every language.** Windows Setup translates the English names of accounts and groups in an answer file
  ([Microsoft's documentation](https://learn.microsoft.com/windows-hardware/customize/desktop/unattend/microsoft-windows-shell-setup-useraccounts-localaccounts-localaccount-group)). Where the administrator has another name, the build renames the account, found by its number, because Packer signs in as `Administrator`.
  The system's own account goes by its number as well. Only the parts were tried, on an English Windows Server; Setup in another language was not ([#415](https://github.com/mchrisgm/iglu-code/issues/415)).

## D-1013: PowerShell in the browser, and the recording of its commands (§12.13, §12.15, §12.18)

- **The same ttyd as in Linux igloos, in its author's build for Windows.** It takes connections from its own page only (`--check-origin`), because a website that somebody opens on the desktop could otherwise
  type into it. **Rejected:** a terminal of our own over ConPTY, which would bring a second page to look after; and OpenSSH behind a web client, for the same reason.
- **The agent signs the igloo's user in once more, without a desktop**, with the password that it gets at each start, and keeps that sign-in until the igloo stops. So the terminal has the user's drives, variables and encrypted files while nobody has the desktop
  open, and later jobs will have them too. The sign-in is one more of their "sessions" in the agent, number 0, which Windows never gives to a desktop. An administrator has their full rights in it at once, as over Windows' own SSH: there is no screen to ask them on. When their rights change, Iglu signs them in anew and what ran with the old ones ends.
- **What runs there is looked after by a second process of the agent** (`iglu-agent unit`), as systemd does on Linux. The terminal goes on while the agent restarts or updates itself, and a new agent takes the sign-in over from that process. Ending it ends everything the program
  started, by a job object of Windows. An update moves a program aside that still runs, and removes it later.
- **The hook is one line in PowerShell's profile for everybody**, for Windows PowerShell and for PowerShell 7. It wraps `PSConsoleHostReadLine`, which
  [PowerShell calls for each line](https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.core/about/about_psconsolehostreadline), and sends what bash's hook sends, through a named pipe. The template allows local scripts (`RemoteSigned`), as Windows Server does by itself and Windows 11 does not.
  **Rejected:** PowerShell's own script block logging, which records every line of every module but neither folder nor exit code, and keeps secrets in Windows' event log on the igloo's disk.
- **Asking for either record of a Windows igloo is asking for both.** A policy that wants the desktop recorded would be got round in the terminal, and the other way round. So one setting shows in the dialog, and the notice names both. This amends D-926 and the part of §12.18 in which the recording of the
  screen stands in for commands: it still does for all but PowerShell.
- **The owner alone gets the terminal.** Guests and support staff would type under the owner's name, since they have no account of their own in Windows. They keep the desktop, whose recording says who was there. A command typed on the desktop is marked so.

## D-1014: Jobs, hosted sites and tunnels in Windows igloos (§23, §24, §12.18)

- **A job or a site's program is a unit of the agent's second process** (D-1013): it runs as the igloo's user in the sign-in that needs no desktop, goes on while the agent restarts, and belongs to a
  [job object](https://learn.microsoft.com/en-us/windows/win32/procthread/job-objects) with its memory limit. So ending it ends all it started. The process keeps the time limit and writes down how the program ended, for the agent that asks next.
  **Rejected:** Task Scheduler and Windows services, which keep variables or passwords on the disk and tell little about how a program ended.
- **Ending is at once.** Windows has nothing like SIGTERM that works for every program. A job that is cancelled or runs out of time has no 10 seconds to tidy up, as it has in Linux.
- **Frozen, for a quarantine, means that every thread in the job object is [suspended](https://learn.microsoft.com/en-us/windows/win32/api/processthreadsapi/nf-processthreadsapi-suspendthread).** Windows documents no way to freeze a whole job object.
- **Port 3389 can be neither hosted nor tunnelled, in any igloo.** The recording and the clipboard and file rules of the desktop are in Iglu's own connection to it, which either way would go round.
- **Folders are kept as in Linux igloos**, `/home/dev/work/…`, and the agent in Windows puts them where they are. People may write them as they like: a path inside the work folder with either kind of slash, or the full one of Windows. The pages now show paths inside the
  work folder for every igloo, as the notebook picker did.
- **Names of a hosted folder's files that could be [short names](https://learn.microsoft.com/en-us/windows/win32/fileio/naming-a-file#short-vs-long-names) answer 404 in Windows**, because `.git` is `GIT~1` there as well, and hidden files stay hidden.

## D-1015: An editor over SSH, settings sync and dotfiles in Windows igloos (§26, §12.18)

- **The agent's program is the SSH server** (`iglu-agent ssh`), with Go's `x/crypto/ssh`. It runs as the igloo's user in the sign-in that needs no desktop (D-1013), so what people start has their drives and
  encrypted files. **Rejected:** Windows' own OpenSSH, which was tried in both ways. As a service it signs a person in with a key and no password, and then
  [Windows gives them neither network drives nor encrypted files](https://learn.microsoft.com/en-us/windows-server/administration/openssh/openssh-server-configuration). Started as the user, it opened no terminal on Windows Server 2025, and
  gave every command the variables from when it had started.
- **It takes what the Linux igloo's server takes**: Ed25519 keys from Iglu, each for one minute and from one address, no passwords, and no forwarding. The gateway did not change. It runs with the rights of the
  user, who can therefore read the host key. That opens nothing: the key says only which igloo answers, Iglu gets it anew over the agent's own TLS for each connection, and the igloo is the user's.
- **Terminals are Windows' [pseudo consoles](https://learn.microsoft.com/en-us/windows/console/creating-a-pseudoconsole-session)** with PowerShell in them, whose hook records commands as on the desktop. Commands go to `cmd.exe`, as with Windows' own server, because VS Code and `scp` expect that.
- **File transfers use Windows' own `sftp-server.exe`.** Windows Server has it, and the template adds it to Windows 11. The service that comes with it is switched off.
- **Settings sync writes the files of the VS Code on the desktop** and asks its command line about extensions. Extensions come from Microsoft's marketplace through Iglu's proxy. VS Code in Windows can use another one only as [Microsoft's private marketplace](https://code.visualstudio.com/docs/enterprise/extensions), which needs a service of the firm's own and signed-in GitHub accounts.
- **For dotfiles a PowerShell script with the same name goes first**, since most `install.sh` files expect Linux or macOS. Without one, Git's Bash runs what the person chose. A script's programs end with it, where on Linux they may go on: it is a unit with an end (D-1014).

## D-1016: Language versions, pins and setup steps in Windows igloos (§12.22, §11.1, §12.18)

- **One row in the catalogue has both builds of a version**, for Linux and for Windows. Policies name versions, not builds, and a status, an end of life or a block means the version. Each build has its own
  hash, signature check, scan and publication, so one that is added to a published version waits for an approval of its own.
  **Rejected:** a row for each build, which would have an admin block 3.12.7 twice, and leave igloos on it when they forget the second.
- **Builds come from where the Linux ones do**, except R's: Posit builds none for Windows, so CRAN's installer it is, from `cloud.r-project.org`. **Rust is the GNU build**, which brings its linker. The other needs
  Visual Studio's, whose licence is the firm's to settle.
- **mise switches the same languages as on Linux**, through its shims, and is in the template with its variables set for the machine. Its downloads are off.
- **The wrappers for R, .NET and Rust are hard links to the agent's own program**, which sees by which name it was started. A `.cmd` file would not do: programs that start `Rscript` or `dotnet` look for an `.exe`, and
  batch files change some arguments on the way. The link starts the real program in a job object, so stopping one stops the other. Ctrl+C is left to the program, because R stops its calculation alone.
- **R's installer runs into the version's folder** without questions, and its uninstaller takes it away again. Everything else is unpacked with Windows' own `tar`. The builds of Python have pip as a module only, so the agent makes `pip.exe` for the folder.
- **What a person runs cannot change a version.** The folders are writable for the system and administrators only, and the agent starts nothing in a folder that others write to, because Python would load modules from there.
- **A template from before this has no `/runtimes/apply`.** Building an igloo with a chosen version then fails with that reason, rather than giving people an igloo without what they chose. For pins Iglu logs it and goes on, as before.
- **Setup steps are units like jobs** (D-1014), run as the igloo's user. A single line of `devcontainer.json` is for a POSIX shell, so Git's Bash runs it.

## D-1017: Rust's programs in Linux igloos (§12.22)

- **What was wrong.** An igloo with Rust had no `cargo` and no `rustc` on its PATH. mise links a Rust version
  (`mise link`), but `mise reshim` then looks for its programs in the user's own `~/.cargo/bin`, where rustup puts
  them, and makes no shims. The check in D-421 missed it, because the machine it ran on had a `~/.cargo`.
- **Wrappers, as for R and .NET (D-430).** The agent writes one for `cargo`, `rustc`, `rustdoc`, `rustfmt`,
  `clippy-driver`, `rust-analyzer` and cargo's `clippy` and `fmt`. Each puts its version's folder first on PATH, because
  cargo starts the `rustc` it finds there, also while it builds a dependency in a folder that pins nothing.
- **Pins go the same way.** Iglu sends the version chosen for a repository as a selection, no longer as a
  `.mise.local.toml`. One that an earlier version wrote for Rust stays and does no harm.
- Tried with the real Rust 1.101.0: the agent installed it, and a crate with a dependency built, ran, and passed
  `cargo clippy`, for a user without `~/.cargo`.

## D-1018: Checks at commit and push in Windows igloos (§12.21, §12.12, §12.18)

- **The same dispatcher runs in both.** Git for Windows brings a shell for hooks, so the script of the Linux template does its work there unchanged, with the folders in three variables that the
  script already read. **Rejected:** a second one in PowerShell or Go, which would have to be kept the same as the first.
- **The template brings the tools**, in the versions of the Linux template: pre-commit, pre-commit-hooks, ruff and nbstripout with a Python of their own that `uv` installs, gitleaks, jq, and Prettier with a Node.js of its own.
  They are last on the PATH, after what a person or a repository chose.
- **`prettier.exe` is a hard link to the agent's program**, as the wrappers of D-1016 are. npm would make a `prettier.cmd`, and `cmd.exe` reads a file named `a&b.js`, which pre-commit hands to it, as a command of its own.
  A repository from outside the firm could then run something at a commit.
- **Files keep the line ends of the repository** (`core.autocrlf` is `input` for the machine). With the `true` that Git's installer sets, a clone has Windows' line ends, and `prettier --check` fails every file that Linux igloos and the CI pass.
  A person can change it for themselves, and a repository for its files in `.gitattributes`.
- **A repository on another drive gets a copy of the firm's config in its `.git` folder** for the check. pre-commit makes the path of its config relative to the repository, which Windows cannot do from one drive to another, so commits on a network drive would have stopped.
- **The rules that hold a person's own secrets are an encrypted file**, as their secrets are (D-1011).
- **Iglu's extension names the firm's files by their Linux paths**, and Prettier's extension fills in no variables. The template's build writes the paths of Windows into the copy that it ships.
- **An igloo from an older template goes on without the checks**, as Windows igloos did, and Iglu does not report it each time. The hooks advise people. The hard controls are on the git host.

## D-1019: Graphics cards and team templates in Windows igloos (§12.17, §12.16, §12.18)

**Graphics cards**

- **A Windows igloo gets a whole card**, as Linux virtual machines do. Shared cards and slices belong to containers: a card that virtual machines share needs NVIDIA's vGPU software, which has a licence and a licence server of its own.
- **The driver waits in Windows' driver store.** NVIDIA's installer refuses a machine without a card, and the machine that builds the template has none. Windows installs a driver from its store by itself once it finds the card.
- **Only the driver for professional cards** (Tesla, RTX PRO, Quadro). Each of NVIDIA's lists of cards takes 2 GB of every igloo. Firms with GeForce cards install that driver with `--programs`.

**Team templates**

- **The account goes, and a new one comes.** The next igloo's user is another account to Windows, with keys of its own for what programs encrypt. Iglu takes the folder and the registry of the old one away and keeps
  a list of places in which package managers, R and Office have programs, packages and add-ins. **Rejected:** a list of what to remove, as for Linux. Every program in Windows keeps its sign-ins and recent files
  somewhere else in `AppData` and the registry, so such a list would always miss some.
- **Of the registry only the user's `Path` stays**, because programs that people install for themselves are found by it.
- **Documents, the desktop and Downloads always go**, also when the author keeps the work folder. The dialog says so.
- **What stays belongs to the administrators**, with all rights for the igloo's user, who is the one member of Remote Desktop Users. So the first start of an igloo need not change the owner of each file.
- **Sysprep runs again.** Without it every igloo of the template would have the same security identifier, keys of the machine, certificate of the remote desktop and number for the activation server.
  The template brings what this needs, in the folder `publish`, so an igloo of an older template is refused with that reason.
  Whether it worked shows in `Sysprep_succeeded.tag`, which it makes at its very end. When a step had failed halfway, it still ended with 0 and in one of the rehearsals had set the state that Iglu looked at before.
- **The agent writes over the free space.** Proxmox copies the disk of a virtual machine block by block, so the second copy, which leaves deleted files behind in a container, does not do so here. Zeros take no room on a storage with
  discard. It does so right after the account is gone, and again at the end. Once was not enough: one rehearsal of two found 60 KB of a deleted document on the template's disk, in a place that Windows had given to a file of its own in the meantime and not filled.
  Pieces that got into such places before, while the igloo was in use, stay: 16 to 64 KB of 280 MB of deleted documents in 5 of 12 rehearsals, in the unused ends of files that Windows makes larger than it needs. The paging file needs nothing: its key goes at each restart.
- **Windows' event logs become new files.** Sysprep clears them, but a log that is cleared keeps in its file what the first 64 KB held, and Windows notes there the commands that people start PowerShell with. A rehearsal with
  Windows Server 2022 found them on the template's disk. The agent ends the process of the event log service, which has one of its own, takes the files away and starts the service again: 1 to 35 seconds.
  It does so before it writes the zeros, so that they reach the old files, and once more after them. A log that finds the disk full keeps that error, and Sysprep's step for the logs then fails (`0x70`) although there is room again. **Rejected:** stopping the service, because the
  network list service of Windows Server 2022 needs it and did not stop; keeping it off while the disk is full, after which that version starts it only when Windows restarts (error 4201); and giving each log another file, which 28 of 392 logs did not take, among them that of PowerShell.
- **Windows 11 gives back the space that it keeps for updates first.** Zeros do not reach these [6 to 7 GB](https://learn.microsoft.com/en-us/windows-hardware/manufacture/desktop/dism-storage-reserve?view=windows-11), and a rehearsal found
  more than 60 MB of deleted documents there. The space stays free in the template and its igloos, where Iglu installs the updates and shows how full the disk is. Windows refuses while an update is under way. Then the igloo is refused too, with that reason. Windows Server keeps no such space.
- **The copy lists its own programs, with syft, and the node compares the list with known vulnerabilities.** `iglu-hostd` would otherwise have to mount a disk that a person wrote, with a driver for NTFS in the kernel of the node.
  Trivy inside the copy does not do, because it wants a list from the internet as soon as it meets a program in Java, and the copy reaches Iglu alone. The list is taken from Windows igloos only. An author who is an administrator could falsify it, as they could prepare the
  igloo in other ways: [the guide](admin/team-templates.md#what-is-removed) says whom to give both rights.
- **Linux virtual machine igloos still cannot become team templates.** Nobody asked for it, and their agent does not write over free space.

## D-1020: A Windows 11 igloo enrols once Windows' first start is over (§12.18)

- **The agent waits until Windows turns `defaultuser0` off.** During its first start Windows 11 has the screen for an account of its own of that name, and refuses the desktop of everybody else. In the rehearsals it had the screen for five minutes,
  while the igloo had enrolled long before, so the first desktop of its owner failed. Iglu opens no desktop before the igloo has enrolled, so the agent enrols later instead: 10 to 12 minutes after the start there. Windows Server has no such account.
- **After ten minutes it stops waiting**, so that a Windows that never turns the account off still gets its igloo. Iglu gives a Windows igloo 20 minutes to enrol.
- **Rejected:** `OOBEComplete` and `OOBEInProgress`, which Windows has for this. The function says no until somebody has signed in to a desktop, and the registry value is 0 from the start.

## D-1021: A Windows template's build waits for the restart that Windows does by itself (§12.7, §12.18)

- **Windows may restart twice after a monthly update.** It answers after the restart that Packer asked for, finishes the update, and restarts once more by itself one to two minutes later. The next step of the build then lost its connection, and Packer gave up
  ([a run of the build steps without the change](https://github.com/mchrisgm/iglu-code/actions/runs/51945522286)). Windows Server 2022, Windows Server 2025 and Windows 11 all did this with the updates of December 2026.
- **Packer's own `check_registry` waits for it.** After a restart, [`windows-restart`](https://developer.hashicorp.com/packer/docs/provisioners/windows-restart) then looks whether Windows still has parts of an update to install, and goes on once it has none. In the same run the build of
  Windows Server 2025 waited two minutes more, passed the second restart and finished, and igloos started from its template.
- **Rejected:** a fixed pause, which is too short on a slow node and too long on others.

## D-1022: Windows was rehearsed in virtual machines without Proxmox (§12.18)

- **What ran** (25 and 26 December 2026): Microsoft's evaluation images of Windows Server 2022, Windows Server 2025 and Windows 11 Enterprise, in QEMU and KVM on GitHub's runners, with the firmware, the devices and the exact processor
  settings that Proxmox gives a Windows machine. Each went the whole way: Windows Setup with Iglu's answers, the steps of `windows.pkr.hcl`, Microsoft's updates, Sysprep, an igloo with files opened over its desktop, a duplicate of it, a team template, and a colleague's igloo from that.
  Packer itself ran the steps of one build for each of the three; in the others a program ran the same commands. After each template its disk was searched for what the author had typed and deleted.
- **What it found** is repaired: igloos that could not read their key (#469), copies that could not enrol (#472), questions during the setup of Windows 11 (#473), deleted documents in unused space (#473, #474), first desktops that Windows 11 refused (#475),
  commands in cleared event logs (#476, #478, #479), and updates that restart Windows twice (#477).
- **Windows Server 2022 can freeze on newer AMD processors.** With Proxmox's own processor settings it went the whole way on five kinds of Intel and AMD processor. It froze all three times on AMD's EPYC 9V45 (Zen 5), and once on the EPYC 9V74 (Zen 4), with the clock on its lock screen standing still.
  Windows Server 2025 and Windows 11 ran on both. The cause can be Server 2022 or the virtual machine around it, so a node with such a processor needs a try first. With settings close to Proxmox's but not the same it froze more often.
  Three other machines, two with Windows 11 and one with Server 2025, stopped in the middle of a build on processors where others like them ran.
- **First starts that stop.** 20 of 892 first starts of a clone stayed black after the restart that Windows does by itself: 19 of 748 from a template and 1 of 144 from a team template, also when QEMU itself was started anew for that restart.
  Windows had shown nothing yet, and in some the machine's firmware had not set up its screen. Each of these disks started at the next try. Virtual machines inside virtual machines may be the cause, so nobody knows whether a real node has it.
  Iglu shows an error after 20 minutes, and the owner chooses **Retry**.
- **What it cannot show** is Proxmox's own part: its builder for Packer, its storages and clones, Finish and Resume, moving an igloo, a graphics card. Installers in other languages and activation with a volume licence have not been tried either ([#415](https://github.com/mchrisgm/iglu-code/issues/415)).
- **The program for the rehearsal is not in the repository.** It takes one to three hours for each Windows and fails now and then for reasons of its runner, so it cannot be a check. `.github/workflows/windows.yml` runs what fits there.

## D-1023: What made the checks fail now and then (§3, §30)

Of 174 runs of `ci.yml` between 22 and 26 December 2026, 29 failed. Some had found real faults of Iglu; these had not:

- **Every commit on `main` keeps its run.** The next push used to cancel it, and `checks` then showed a failure: 19 of 50 commits were red for that reason alone. Pushes to a pull request still replace each other's runs.
- **Each Go test copies a database that has every migration.** Running the 200 migrations took most of the time of a test that needs a database, and `internal/api` alone came within 13 seconds of its limit of 30 minutes. It now takes 6 on GitHub, where the mean was 20. `storetest` makes the template once for each set of migrations.
  Tests of the migrations and of the first start ask for `NewEmptyDatabase`. **Rejected:** one database for several tests, because they would see each other's rows.
- **Desktop and phone browser tests run in a job each**, with a server and a database that the other does not touch. `IGLU_E2E_SIZE` chooses the size; without it both share one server, as before.
  The server now stops with `SIGTERM`. One that is killed counts for another 15 seconds, and the next one on the same database then allows each client half of its 300 requests a minute.
- **The browser tests' teams have ten times the cores of the demo.** All tests shared the 16 cores of the Developers (§30), first come, first served, so one igloo that was slow to stop kept every later one waiting. `pools.setup.ts` raises the limit as an admin does.
  Mock mode itself keeps 40 and 16, which a Go test checks.
- **The Windows workflow answers on every pull request.** It had `paths` filters, so its check could not be required: GitHub waits for ever for one that never starts. Now a first job looks at what the change touches, and `windows` reports the result, or that nothing for Windows changed.
- **A failed browser test shows the server's log**, but for answered reads, and the server logs a cookie that no session belongs to (`auth.session_ended`). A test met such a cookie once, and the log could not say whether the browser had sent one.
- **Rejected:** trying a failed test again by itself. At least 8 of the 29 failures were faults of Iglu that a second try would have hidden.
