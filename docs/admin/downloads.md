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
The form offers owners, managers, groups, roles and people by name and the DLP patterns from
the library; a part left at *Not set* is left to the person's other policies and the default.
`group:<id>` asks the group's members, added by hand or through a linked provider's group or
GitHub team. A request is refused at once when the rules name fewer people than the
approvals it needs.

## Set it up

Set **Admin → Settings → Encryption & storage → Download staging folder**
(`storage.staging_path`, first set by `IGLU_DOWNLOAD_STAGING_PATH`) to a folder on an
[encrypted volume](storage-encryption.md#encrypt-what-iglu-keeps), readable only by Iglu, and
restart Iglu. Requested files wait there for a decision; Iglu deletes them after the last use of
the link, when the link expires, when the request expires
(**Admin → Settings → Files & downloads → Download requests wait**, 72 hours by default),
7 days after a rejection, and when the requester is suspended. Without it, requests are
refused.

Staged files live on the server instance that staged them, so with several instances the
staging folder must be on storage they all share. [Exports](exports.md#the-approval) of whole work
folders wait there too, so give it room for them.

## How a request goes

1. The owner opens the igloo's **Downloads** tab (or the card's Downloads link), browses
   the work folder, chooses up to 20 files and says why.
2. The igloo's agent sends the files to the staging store. Iglu records each file's size,
   SHA-256 and type from its content.
3. Iglu checks them: allowed and blocked types (also inside archives, up to three deep), size,
   and the scan, which runs gitleaks' rules and the chosen DLP patterns on text, also
   inside archives and office files. A blocked
   file refuses the whole request. Findings are kept with the matched text masked.
4. Small clean requests under the self-approval size approve themselves. Otherwise the
   approvers get a notice and see the request under **Approvals**, with the files, hashes,
   reason, findings and a safe preview drawn by Iglu (text, the first rows of a CSV or the
   first XLSX sheet, an image thumbnail, a PDF's page count). They approve or reject; a
   rejection needs a comment. Someone holding `downloads.approve_any` (helpdesk does) may
   decide any request of the people in their scope. Nobody approves their own request, and with two approvals
   needed, two different people must agree.
5. The requester downloads from **Downloads** while the link lasts, signed in as
   themselves. Each use is audited (`download.file`).

Every step is in the audit log: `download.request`, `download.blocked`,
`download.approve`, `download.reject`, `download.cancel`, `download.file`.

The same people decide when someone asks to [duplicate an igloo](copies.md) or to [export its
work folder](exports.md#the-work-folder).

One person cannot fill the staging store, which everybody's downloads, exports and sites
share. At most 20 of their requests wait at a time, and Iglu keeps at most 5 times the
largest request their rules allow (20 files of `max_file_mb` each: 5 GB by default).
Files count until they are downloaded, their link ends, or 7 days after a rejection.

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

## Publishing a site

Publishing a snapshot site takes files out of an igloo, so it follows the same level. With
downloads off, nothing new can be published. At `approval`, **Ask to publish…** copies the
folder and sends it to the same approvers, who see every file, what the scan found, the name
of the site and who can open it.

- Approving puts exactly those files online at once. Nobody gets a download link.
- The blocked types, the largest file and the largest request apply, and archives are
  opened. `allowed_extensions` does not: a page is made of files no one would list there.
- A request to publish never approves itself, however small it is.
- Asking again replaces the request that waits.
- If downloads are switched off, or the site is suspended or ended, before the approval,
  nothing is published. If the copy fails for another reason, Iglu tries again until the
  link time of a normal download would have passed.
- Letting more people open a site later needs no new approval: the owner's hosting settings
  limit who can see it.

## With downloads on

`on` asks nobody, but the blocked types, the largest file and the scan still apply. The
scan then only warns. Iglu checks what JupyterLab, RStudio and VS Code send the browser on
its way through, refuses a blocked type or a file that is too large, and records every
file that is saved (`download.direct`). VS Code's own **Download** menu item stays off at
every level, because it sends files over a connection Iglu cannot check: people use the
igloo's **Downloads** tab, which approves at once.

## What the checks cannot see

- What Iglu cannot look inside is refused rather than let through: archives with a
  password, archives nested more than three deep or unpacking to more than 1 GB, and
  kinds other than zip, tar, gzip and bzip2.
- The scan reads text, including the text of Word, Excel, PowerPoint and OpenDocument
  files. It does not read text in PDFs or images.
- Copying from the browser cannot be stopped: someone who can see text in an igloo can
  copy it. Treat the clipboard as a soft limit and rely on policy, training and the
  command audit.
