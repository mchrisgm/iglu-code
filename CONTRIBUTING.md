# Contributing to Iglu

Iglu is built from one specification, `Iglu-build-prompt.md`, tier by tier, and its
extension [docs/spec-without-entra.md](docs/spec-without-entra.md). Read
[STATUS.md](STATUS.md) first: it shows the current tier, what is in review and what
comes next. By taking part you agree to the [Code of Conduct](CODE_OF_CONDUCT.md).
Security problems go through [SECURITY.md](SECURITY.md), never a public issue.

## Ground rules

- The specification is the source of truth. A change never drops or weakens a feature,
  a security control or a test in it.
- Where the specification is silent, take the simplest secure option and record it in
  [docs/DECISIONS.md](docs/DECISIONS.md).
- No dependency beyond those the specification lists, unless DECISIONS.md says why.
- Never guess an external API. Check the official documentation, or stub it behind
  mock mode and record the decision.

## Setting up

You need Go (the version in `go.mod`; an older Go fetches it for you) and
[golangci-lint](https://golangci-lint.run/docs/welcome/install/) at the version pinned
in the `Makefile`, and Docker with Compose (`make test` starts Postgres with it).

```sh
make lint test audit   # exactly what CI runs
make build             # static binaries in ./bin
make test-idp          # after work on sign-in, SCIM or secrets: a real authentik and OpenBao
make test-proxmox      # after work on what talks to a node: a real Proxmox VE. CI runs it too, as few machines can
```

## Branches and commits

- One feature is one branch and one pull request. `main` only receives merged PRs.
- Branch names: `feat/<tier>-<section>-<slug>` (for example
  `feat/p1-8.5-network-drives`), or `fix/…`, `docs/…`, `chore/…`.
- [Conventional Commits](https://www.conventionalcommits.org/): `type(scope): summary`
  in the imperative, 72 characters or fewer. Types are feat, fix, test, refactor, perf,
  docs, build, ci and chore. The scope is the Go package or UI area.
- The body says why the change is needed and ends with `Spec: §x.y`.
- Commits are small, and each one builds and passes the tests.
- Never commit secrets, `.env` files or built binaries.

## Pull requests

The [pull request template](.github/pull_request_template.md) lists the sections every
PR needs. A PR is ready when:

- `make lint test audit` is green;
- new behaviour has a test that was written first and seen to fail;
- the feature works end to end in mock mode, with its mock and tests in the same PR;
- every box under "Spec coverage" is ticked, or the gap has an issue and a STATUS.md
  entry;
- the docs it affects are updated, including STATUS.md and CHANGELOG.md;
- no `TODO` lacks an issue link, and every shortcut has a `shortcut:` comment that
  names its limit.

PRs are squash-merged and the branch is deleted afterwards.

## Licence

Contributions are accepted under the repository's [licence](LICENSE).
