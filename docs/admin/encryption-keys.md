# Encryption keys

Iglu encrypts the secrets it stores, such as the refresh tokens Microsoft and GitHub
issue at sign-in, with AES-256-GCM before they reach the database. The keys come from
`IGLU_ENC_KEYS` and never enter the database. The keys of disks are another matter:
[Encryption at rest](storage-encryption.md). The [key register](../../README.md#key-register) lists
every key Iglu works with.

## The format

`IGLU_ENC_KEYS` is a comma-separated list of `id:key` entries, **newest first**:

```sh
IGLU_ENC_KEYS="k2:<base64 key>,k1:<base64 key>"
```

An Iglu that was set up in the browser made its own key and keeps the same list in the file
`/var/lib/iglu/enc-keys` instead (or in the folder that `IGLU_DATA_DIR` names). Wherever this page changes
`IGLU_ENC_KEYS`, change that file.

- `id` is a short name you choose (letters, digits, `-`, `_`). Never reuse one.
- `key` is 32 random bytes in base64: `openssl rand -base64 32`.

Iglu encrypts with the first key and can read anything encrypted with any key in the
list. Each stored value records the `id` of its key.

Back the keys up apart from the database. A database backup without them cannot give
back the stored tokens, so people would have to sign in again, nor the internal CA's
key, so every template would need the new CA and a rebuild, nor the agent control
tokens, so Iglu could no longer reach the agent in any existing igloo. The names and
addresses in the audit log, people's stored secrets, their synced editor settings and published snapshots would be
lost for good.

## The backup encryption key

Igloo backups are encrypted by Proxmox before they leave the node, with the key of the
Proxmox Backup Server storage (`/etc/pve/priv/storage/<storage>.enc` on the cluster).
Iglu never sees it. Keep a copy outside the cluster, such as in the firm's vault or
printed in a safe: a cluster that is lost takes its own copy with it, and no backup can be
read without the key. See [Igloo backups](backups.md).

Keep the key of the archive storage in the same way. [An archive](archive.md) is its igloo's only
copy, so without the key the igloo is lost.

## Rotating a key

Rotate on your own schedule, and at once if a key may have leaked.

1. **Add the new key first in the list**, keeping the old ones, on every Iglu server,
   and restart them. New values now use the new key.

   ```sh
   IGLU_ENC_KEYS="k2:$(openssl rand -base64 32),k1:<the old key>"
   ```

2. **Seal what is already stored with the new key.** Run this on the host, with the
   same environment as the server. Iglu can stay up.

   ```sh
   iglu-admin rotate-keys
   ```

   It prints how many stored values it sealed again: sign-in tokens, the internal CA key,
   the tokens Iglu presents to igloo agents, the keys behind the audit log's personal data,
   personal secrets, synced editor settings, data credentials, uploaded starters, the key that signs configuration
   exports and the files of published sites. Run it a second time: it should answer
   `Nothing to do`.

3. **Remove the old key** from `IGLU_ENC_KEYS` on every server and restart them.

If a key leaked, rotating protects the stored values from that key, but treat the
tokens it protected as exposed too if the database could also have been read.

## When something goes wrong

| What you see | What it means | What to do |
|---|---|---|
| `Left 3 stored secrets unchanged, because no key in IGLU_ENC_KEYS opens what is stored` (exit code 1) | An old key was removed before step 2, or a stored value is damaged. Nothing was deleted. | Put the old key back after the newest and run `iglu-admin rotate-keys` again. If the key is lost, those people sign in again and the token is replaced. |
| `store: … migrations …` and "Start this version of iglu-server once" | The database has not been upgraded to this version yet. | Start the new `iglu-server` once, then run the command again. |
| `IGLU_ENC_KEYS: entry 2 (k1): the key must be 32 bytes in base64` (exit code 2) | The variable is malformed. The message names the entry, never the key. | Fix the entry. |

`iglu-admin` exits with 0 when the job is done, 1 when it failed and 2 when it was
called or configured wrongly, so a script can check it.
