# Download approval

Policies decide whether files may leave an igloo (spec §16). The policy field
`features.file_download` is `off`, `approval` or `on`:

| Level | What happens |
|---|---|
| `off` | Nothing leaves, not even through a request. |
| `approval` | Files leave only through Iglu's Downloads panel, after an approver agrees. code-server's own download is switched off and its download endpoints are blocked. |
| `on` | The Downloads panel hands files over at once. Blocked types and the size limit still apply; the scan only warns. |

When it is `approval`, `features.download_approval` sets who approves and what is checked:
approvers (`group_owners`, `line_manager`, `role:<name>`, `group:<id>`, `user:<id or
sign-in name>`), approvals needed (1 or 2), self-approval below a size, the largest file,
allowed and blocked file types, the scan (`off`, `secrets`, `secrets_and_patterns`), the
DLP patterns to use, whether a reason is required, and how long and how often the link
works. See the [settings reference](../settings-reference.md) for each part's merge rule.
`group:<id>` asks the group's members, added by hand or through a linked Entra group or
GitHub team. A request is refused at once when the rules name fewer people than the
approvals it needs.

## Set it up

Set `IGLU_DOWNLOAD_STAGING_PATH` to a folder on an encrypted volume, readable only by
Iglu. Requested files wait there for a decision; Iglu deletes them after the last use of
the link, when the link expires, when the request expires
(**Admin → Settings → Files & downloads → Download requests wait**, 72 hours by default), and 7 days after a rejection. Without it,
requests are refused.

Staged files live on the server instance that staged them, so with several instances the
staging folder must be on storage they all share.

## How a request goes

1. The owner opens the igloo's **Downloads** tab (or the card's Downloads link), browses
   the work folder, chooses up to 20 files and says why.
2. The igloo's agent sends the files to the staging store. Iglu records each file's size,
   SHA-256 and type from its content.
3. Iglu checks them: allowed and blocked types (also inside zip and tar archives), size,
   and the scan, which runs gitleaks' rules and the chosen DLP patterns on text. A blocked
   file refuses the whole request. Findings are kept with the matched text masked.
4. Small clean requests under the self-approval size approve themselves. Otherwise the
   approvers get a notice and see the request under **Approvals**, with the files, hashes,
   reason, findings and a safe preview drawn by Iglu (text, the first rows of a CSV or the
   first XLSX sheet, an image thumbnail, a PDF's page count). They approve or reject; a
   rejection needs a comment. Nobody approves their own request, and with two approvals
   needed, two different people must agree.
5. The requester downloads from **Downloads** while the link lasts, signed in as
   themselves. Each use is audited (`download.file`).

Every step is in the audit log: `download.request`, `download.blocked`,
`download.approve`, `download.reject`, `download.file`.

## DLP pattern library

Admin → **Downloads** lists the firm's named patterns, such as ISINs or client ids, as
regular expressions in Go's RE2 syntax, which cannot be slowed down by a crafted input.
Changing one needs `catalog.dlp.manage`, goes through change approval when it is on,
keeps a history, and exports with the rest of the configuration. Policies name the
patterns to use in `dlp_patterns`.

## Report

The same page shows, for each group whose policies set approval, the requests of the last
90 days, how many were approved, rejected or expired, the approval rate, and the median
time to approve.

## Known limits

Tracked in [#299](https://github.com/mchrisgm/iglu-code/issues/299): role approvers are
firm-wide holders only; archives are opened one level deep; text inside office files is
not scanned; a PDF with compressed object streams shows 0 pages. Static snapshot sites
cannot be published from approval-level igloos yet
([#298](https://github.com/mchrisgm/iglu-code/issues/298)).
