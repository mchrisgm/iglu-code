# The iglu command

`iglu` is a program people run on their own computer. It opens a port of a running igloo, or a
hosted site, on that computer alone. Nothing listens on the network, and the igloo needs no
new way in: the command connects out to Iglu over HTTPS, on the address people already use.

How people use it is in the [user guide](../user-guide.md#the-iglu-command).

## Turn it on

1. Turn on **Local forwarding** (`hosting.local_forward`) in the policy of the people who may
   use it. It is off by default.
2. Leave **File download** on in the same policy. A tunnel carries any data the person likes,
   so where downloads are off or need approval, Iglu keeps tunnels off too.
3. Check the reverse proxy: it must pass WebSockets on `/api/tunnel` and leave idle ones open
   for at least a minute. The command sends a ping every 25 seconds.

The ports a tunnel may reach are the ones the policy lets the igloo host sites from
(`hosting.ports`). SSH, Iglu's own ports and the agent's are never among them. A site opens
through a tunnel whatever its exposure, because only its owner can open the tunnel.

`hosting.cli_local_port` is the port `iglu up` uses when the person names none: 7700.

## What Iglu checks

When a connection opens, Iglu checks the sign-in, that the igloo is the person's own, that it
runs and is not quarantined or stopped by an emergency stop, the port, and the policy. It
checks open tunnels again every 5 seconds, and their policy every 30. A tunnel that is no
longer allowed closes, and the command says why. If Iglu cannot make those checks for a
minute, it closes every tunnel.

One person can have 20 commands connected at once, and one Iglu server carries 1,000.

## Sign-ins

`iglu login` shows a code, and the person approves it in the browser. After that:

- The computer can list the person's igloos, start one, and open tunnels. It cannot do
  anything else, whatever the person's roles are, unless they also let
  [their AI assistant](#iglu-for-ai-assistants) use it.
- Its token lasts 12 hours and is renewed while the command is used, for 30 days at most. Then
  the computer has to be approved again.
- A sign-in ends sooner when the person signs the computer out under **Profile → Command
  line** or with `iglu logout`, when an admin signs the person out everywhere, and when their
  account is suspended or disabled. Its tunnels close within seconds.
- If a renewal token is used twice, someone copied it. Iglu then ends that sign-in, and the
  person has to approve a new one.

The sign-in is a file only its owner can read: `%AppData%\iglu\sign-in.json` on Windows,
`~/Library/Application Support/iglu/sign-in.json` on macOS and `~/.config/iglu/sign-in.json`
on Linux.

## Iglu for AI assistants

`iglu mcp` lets an AI assistant on a person's own computer work with their Iglu account. It
speaks the [Model Context Protocol](https://modelcontextprotocol.io) with the assistant, which
starts it. How people set it up is in the
[user guide](../user-guide.md#your-ai-assistant).

Whatever the tools return goes to the AI service that assistant uses: names, descriptions and
statuses of igloos, sites, jobs and data sources, and what a person searches for. Decide whether
that service may have it before you turn this on.

| Policy field | What it opens |
|---|---|
| **Iglu for AI tools on laptops** (`ai.mcp`), `read` | `list_igloos`, `igloo_status`, `list_sites`, `list_jobs`, `list_data_sources`, `my_quota`, `search` and `list_tutorials` |
| The same field, `actions` | Also `start_igloo`, `finish_igloo`, `run_job` and `request_access` |
| **Job logs for AI tools** (`ai.mcp_logs`) | Also `job_log_tail`: the last 200 lines of one job run, with passwords and tokens masked. A log can hold anything a job prints, so this is separate |

Both are off by default. A change of policy counts from the next call.

What the tools do is limited in these ways:

- A tool does what the person's own page in Iglu would let them do, under the same policies and
  information barriers. It never uses their admin roles.
- An action takes two calls. The first changes nothing and says what would happen, for example
  which repositories have commits that were not pushed. The second one needs the token of that
  preview, which works once, for 10 minutes, and only while the preview is still true.
- No tool returns a file, a file's name, a secret, a download, or data from a data source, and
  none runs a command in an igloo. Other people's names and a job's command and parameters are
  left out.
- `job_log_tail` is refused in an igloo whose file downloads are off or need approval.
- Each person's assistants may call the tools 60 times a minute (`ai.mcp_calls_per_minute`). The
  limit is counted on each Iglu server.

An assistant can be talked into things by text it reads, such as an igloo's description that
someone else wrote. Iglu tells it to treat that text as data and to ask before it confirms, and
an assistant can ignore both. What holds is the list above: the worst it can do is what the four
actions do, to that person's own igloos and requests.

A person allows it with `iglu login --mcp`, which adds a line to what they approve in the
browser. A computer signed in without it is refused. Signing the computer out under **Profile →
Command line** ends the assistant's access at once, and the same page lists its calls of the last
30 days.

Every call is in the audit log as `mcp.call`, with the tool, its arguments with secrets masked,
and the result. What an action then does, such as `igloo.finish`, is recorded as always, with
`client` set to `mcp`.

## See and close tunnels

The [live console](live-console.md) shows how many tunnels are open and, in an igloo's drawer,
who reaches what. **Close tunnel** needs `igloos.control`. The person's command is told, and
cannot open the same port or site again until they start the command afresh. To keep someone
out for good, turn off local forwarding for them or suspend them.

The audit log has `cli_token.create` and `cli_token.revoke` for sign-ins, and `tunnel.open`,
`tunnel.close` and `tunnel.kill` for tunnels, with the igloo, the port or site, and at the end
how long it was open and how many bytes went each way. A tunnel is one record per port or
site for each run of the command, however many connections go through it. What passes through
is not recorded. The gauge `iglu_tunnels_active` counts them.

## Versions

A server refuses a command older than it can work with, with a link to the current one. A
command one minor version behind works and says that it is old.

Pushing a tag such as `v0.1.0` to the repository makes a release: `.github/workflows/release.yml`
builds the command for Windows, macOS and Linux, on amd64 and arm64, and signs the list of
checksums. To check a download, get `checksums.txt` and `checksums.txt.sigstore.json` from the
same release, and run this with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/)
and the release's own tag:

```sh
cosign verify-blob \
  --certificate-identity 'https://github.com/mchrisgm/iglu-code/.github/workflows/release.yml@refs/tags/v0.1.0' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
  --bundle checksums.txt.sigstore.json checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

Windows and macOS warn about programs whose maker they do not know. That signature is not one
they read, so give people the command through your software centre, or sign it with the firm's
own certificate.
