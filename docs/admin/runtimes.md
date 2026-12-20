# Languages and runtimes

Igloos install language and tool versions from Iglu's own **runtime store**, side by
side, and switch between them with mise (spec §12.22). Which versions exist is the
**runtime catalogue**, in Admin → Settings → Languages, tools & code quality →
Runtimes; which ones a person's igloos may use is the policy field `runtimes.allowed`,
with `runtimes.defaults` picked first and `runtimes.auto_patch` for patch releases.

This page grows as the feature does. Today the catalogue, its API, the statuses below
and importing with checksum and signature checks and a scan are there; checking
upstream for new versions, the admin page and installing in igloos
follow (STATUS row 20).

## The catalogue

Each row is one version of a language (Python, Node.js, Java, Go, R, .NET, Rust) or a
tool (ruff, prettier, pre-commit, uv, Quarto, and the database CLIs `psql`, `sqlcmd`
and `mariadb`): its artifact in the store, the artifact's SHA-256 as checked against
upstream's published checksum, whether upstream's signature checked out, the
end-of-life date, notes, and how many igloos have it installed.

`GET /api/admin/runtimes` lists it for anyone with `policies.read`, so policy editors
can see what `runtimes.allowed` chooses from.

## Statuses

| Status | Meaning |
|---|---|
| `current` | Offered to igloos; the version to prefer. |
| `supported` | Offered to igloos. |
| `deprecated` | Still installed where it is, with a warning and its end-of-life date. |
| `blocked` | Not offered; igloos that have it get `runtimes.block_grace_days` (default 14), counted from when it was first blocked, before they switch to the nearest allowed version. |

A version arrives in the catalogue unpublished and is offered to no igloo. Marking it
`current` or `supported` **publishes** it. Publishing needs the import's scan, with no
fixable finding at or above `templates.vuln_block_severity` (`VULN_BLOCK_SEVERITY`,
default critical), the threshold that also deprecates template versions; otherwise
the change is refused with `not_scanned` or `vulnerable`. Admins with `settings.manage` change a
status with `PUT /api/admin/runtimes/{lang}/{version}/status`, with a recent sign-in;
publishing is audited as `runtime.publish`, blocking as `runtime.block` and anything
else as `runtime.status`.

Publishing and blocking will need a second approver once change approval (spec §13.1)
is in place; until then they apply at once.

## Importing a version

An import brings one artifact into the runtime store. Admins with `settings.manage`
send `POST /api/admin/runtimes/import` with the language or tool, the version, the
artifact's HTTPS address and upstream's published SHA-256 (and, if known, the
end-of-life date and notes), with a recent sign-in. Iglu then:

1. refuses an address that is not HTTPS on port 443, carries a user name or password,
   or names a host outside `runtimes.download_hosts`. Each redirect is checked the same
   way, and there may be at most five;
2. downloads the artifact, up to 2 GB and 30 minutes, into a temporary file in the
   store folder, hashing it as it arrives;
3. throws the file away if its SHA-256 is not the published one, or if upstream signs
   its releases and the signature does not check out (both audited as a failed
   `runtime.import`), and otherwise names it by its checksum in the store folder,
   readable by Iglu only;
4. unpacks it into a scratch folder beside it in the store and scans it with the Iglu
   host's Trivy (`trivy rootfs --format json --scanners vuln`), keeping the same
   summary a template scan keeps: findings by severity, how many have a fix, and the
   worst twenty. A failed scan adds nothing; the artifact stays in the store, so
   importing again only scans it again;
5. adds the version to the catalogue **unpublished**, with its scan, audited as
   `runtime.import`.

Trivy must be installed on the Iglu host and on `PATH`, with its vulnerability
database reachable (or mirrored with Trivy's own `--db-repository` settings). The scan
has 15 minutes.

### Signatures

Three upstreams sign their releases with OpenPGP, and an import of their versions
needs `signature_url` as well:

| Language | What to give as `signature_url` | What Iglu checks |
|---|---|---|
| Node.js | the release's `SHASUMS256.txt.asc` | the list's signature, and that it lists the artifact's file name with the given SHA-256 |
| Java (Temurin) | the artifact's `.sig` (the `signature_link` in Adoptium's API) | a detached signature over the artifact |
| Rust | the artifact's `.asc` | a detached signature over the artifact |

The signature is checked against upstream's release keys, which ship with Iglu in
`internal/runtimes/keys`: Node.js's `keys.list` from
[nodejs/release-keys](https://github.com/nodejs/release-keys), Rust's
`rust-key.gpg.ascii` and Adoptium's key from its "verify binaries" guide. A test pins
their fingerprints. A release signed by a key that has since expired, or by a releaser
added after this Iglu version, fails the check; update Iglu to pick up new keys. The
other languages and the tools publish checksums only, so their rows show
`signature_ok: false`.

Importing a version again replaces its artifact while it is unpublished. A published
version keeps the artifact it was published with: import a new version instead.

The download runs inside the request, so a reverse proxy in front of Iglu needs a
timeout long enough for large artifacts.

### Settings

| Setting | Default | Meaning |
|---|---|---|
| `runtimes.store_dir` (`RUNTIME_STORE_DIR`) | empty | The folder that holds the runtime store. Put it on encrypted storage. Nothing can be imported while it is empty. |
| `runtimes.download_hosts` | the upstream hosts of the seven languages and the tools | The only hosts imports download from, redirects included. Add the firm's Artifactory to import through it. Changing the list is a four-eyes change. |

## Mock mode

`make demo` fills the catalogue with Python 3.13.1, 3.12.8 (current), 3.12.7
(blocked), 3.11.11 (deprecated), Node 22.12.0 and 20.18.1, ruff 0.8.4, and an
unpublished Python 3.14.0. The checksums are made up.

Imports work with nothing external: every download answers with the text
`iglu mock runtime <the address>`, so the checksum to give is that text's SHA-256
(`printf 'iglu mock runtime %s' "$URL" | sha256sum`). For Node.js, Java and Rust give
the address with `.asc` added as `signature_url`: the mock signs it with a key it makes
at start, which stands in for every upstream's keys. Mock scans find nothing; the
seeded versions carry made-up scans, with the blocked Python 3.12.7's critical
OpenSSL finding. The store is
`iglu-mock-runtimes` in the system's temporary folder unless `runtimes.store_dir`
names another.
