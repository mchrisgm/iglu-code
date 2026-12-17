# Iglu

A governed, self-hosted cloud workspace platform on Proxmox. Employees sign in with
Microsoft or GitHub, pick a repository, and get an isolated container ("igloo") with
an editor in the browser. IT controls who may do what through groups and policies, and
every action is audited.

Iglu is being built tier by tier from its specification. [STATUS.md](STATUS.md) shows
what exists today and what comes next.

## Development

You need Go (the version in `go.mod`; older Go toolchains fetch it automatically),
[golangci-lint](https://golangci-lint.run/docs/welcome/install/) 2.16.0, and Docker
with Compose for the development Postgres. The web app in `web/` needs Node 22; `make`
installs its packages. The browser tests need Playwright's Chromium once:
`cd web && npx playwright install chromium`.

```sh
make lint test audit   # what CI runs; `test` starts Postgres for you
make build             # static binaries in ./bin
make generate          # after editing api/openapi.yaml, the registry, migrations/ or queries/
make demo              # Iglu in mock mode on http://localhost:8787/; needs nothing but Docker
make db-down           # stop Postgres and discard its data
```

To work on the web app, run `npm --prefix web run dev` and open the address it prints.
For now it shows the design system: the colour, type, spacing and motion tokens in
`web/src/styles/tokens.css` and the components in `web/src/components`. Every screen
is built from these only.

To run the server against the development database:

```sh
make db-up build
IGLU_DATABASE_URL='postgres://iglu:iglu@127.0.0.1:5432/iglu?sslmode=disable' ./bin/iglu-server
```

It applies its migrations on startup and listens on port 8787. Open
<http://localhost:8787/> for the web app, which is built into the binary. A plain
`go build` needs `make web-build` once first, because the build output is not committed. The tables are
described in [docs/data-model.md](docs/data-model.md).

```sh
curl localhost:8787/healthz   # {"status":"ok"}: the process is up
curl localhost:8787/readyz    # 200 or 503, with each dependency check by name
```

In mock mode (`make demo`) both sign-in providers are simulated. Until the sign-in
page lands you can sign in by hand: the "code" is a demo person's short name, listed
at `/api/mock/people?provider=microsoft`.

```sh
state=$(curl -s -c jar -o /dev/null -w '%{redirect_url}' localhost:8787/auth/login/microsoft | sed 's/.*state=//')
curl -s -b jar -c jar -o /dev/null "localhost:8787/auth/callback/microsoft?code=alice&state=$state"
curl -s -b jar localhost:8787/api/me   # Alice Adams
```

Every route is defined first in [api/openapi.yaml](api/openapi.yaml). After editing
it, run `make generate`; a test fails if the code and that file disagree.

### Environment

| Variable | Default | Description |
|---|---|---|
| `IGLU_DATABASE_URL` | none (required) | Postgres connection URL. Bootstrap only: it cannot be changed from the dashboard. |
| `IGLU_MOCK` | off | `1` simulates every external system (identity provider, Proxmox, source control and the rest). For demos and tests only, never with real users or data. |
| `IGLU_TEST_DATABASE_URL` | the compose database | Tests only. A Postgres server on which the tests may create and drop databases. |

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md).
Report vulnerabilities privately, as [SECURITY.md](SECURITY.md) describes. Changes are
listed in [CHANGELOG.md](CHANGELOG.md).

## Settings

Everything configurable is declared in one registry, `internal/registry`. The
generated [settings reference](docs/settings-reference.md) lists every setting with
its type, default and flags.

## Decisions

Recorded in [docs/DECISIONS.md](docs/DECISIONS.md).

## Not implemented

Everything beyond the server skeleton, its database layer and the health endpoints. The order of work is in [STATUS.md](STATUS.md).

## Licence

[Apache-2.0](LICENSE).
