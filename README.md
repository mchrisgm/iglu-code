# Iglu

A governed, self-hosted cloud workspace platform on Proxmox. Employees sign in with
Microsoft or GitHub, pick a repository, and get an isolated container ("igloo") with
an editor in the browser. IT controls who may do what through groups and policies, and
every action is audited.

Iglu is being built tier by tier from its specification. [STATUS.md](STATUS.md) shows
what exists today and what comes next.

## Development

You need Go (the version in `go.mod`; older Go toolchains fetch it automatically) and
[golangci-lint](https://golangci-lint.run/docs/welcome/install/) 2.16.0.

```sh
make lint test audit   # what CI runs
make build             # static binaries in ./bin
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md).
Report vulnerabilities privately, as [SECURITY.md](SECURITY.md) describes. Changes are
listed in [CHANGELOG.md](CHANGELOG.md).

## Decisions

Recorded in [docs/DECISIONS.md](docs/DECISIONS.md).

## Not implemented

Everything beyond the server skeleton. The order of work is in [STATUS.md](STATUS.md).

## Licence

[Apache-2.0](LICENSE).
