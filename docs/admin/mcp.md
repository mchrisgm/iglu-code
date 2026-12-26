# Iglu for AI assistants

A person can connect their own AI assistant, such as Claude Code, Codex or VS Code's agents, to
Iglu. It works there as that person: it sees their igloos and, where you allow it, makes igloos,
writes and runs code in them, publishes sites and shares work. For assistants that people use inside
an igloo, see [AI assistants](ai-assistants.md).

The assistant speaks the [Model Context Protocol](https://modelcontextprotocol.io) and needs one
thing, the address `<your Iglu address>/mcp`. People find it, with the steps for each assistant,
under **Profile → AI assistants**. The [user guide](../user-guide.md#your-ai-assistant) explains it
to them.

**It is off until you turn it on for a group.** Whatever an assistant reads goes to the AI service it
uses. At `read` that is names, descriptions and statuses. At `full` it is also the files and the
output of commands in the person's igloos. Decide first whether that service may have it.

## What you allow

| Policy field | What it opens |
|---|---|
| **Iglu for AI assistants** (`ai.mcp`), `read` | `list_igloos`, `igloo_status`, `list_sites`, `list_jobs`, `list_data_sources`, `my_quota`, `search` and `list_tutorials` |
| The same field, `actions` | Also `start_igloo`, `finish_igloo`, `run_job` and `request_access` |
| The same field, `full` | Everything the person may do in Iglu, with the tools below |
| **Job logs for AI assistants** (`ai.mcp_logs`) | `job_log_tail`: the last 200 lines of one job run, with passwords and tokens masked. A log can hold anything a job prints, so below `full` this is separate |

At `full` an assistant also has:

- `igloo_options` and `create_igloo`.
- `list_files`, `read_file`, `write_file` and `edit_file`, in the home folder of the person's own
  igloos.
- `run_command`, `command_output` and `stop_command`. A command runs as `dev`, the igloo's normal
  user, and has at most an hour. Longer work is a job.
- `find_operations`, `describe_operation` and `call_operation`, for all the rest: sites, sharing,
  transfers, templates, projects, jobs and administration.

A change of policy counts from the next call.

## What still holds

- Each call goes through the same checks as the person's own click in the web app: policies, quotas,
  information barriers, approvals and freezes.
- **Admin roles need a right of their own.** The person ticks **Use your admin access** when they
  connect the assistant, or leaves it out. The roles count for as long as an admin session lasts
  after they signed in. Then they rest until the person chooses **Confirm admin access** on their
  profile. An admin change needs a recent sign-in, as it does in the browser.
- **Some things stay with the person**: signing in, linking accounts, adding SSH keys, approving
  computers and assistants, and making keys or tokens. An assistant that could do these would keep
  its access after you ended it.
- **Files and commands need free downloads.** Where the igloo's policy turns file downloads off or
  asks for approval (`features.file_download`), an assistant can read no file and run no command
  there. The same goes for job logs.
- **A preview comes first** for `finish_igloo`, `request_access` and every change made with
  `call_operation`. The first call changes nothing and says what would happen. The second needs the
  token of that preview, which works once, for 10 minutes, and only while the preview is still true.
- **Passwords and tokens are masked** in files, logs and the output of commands. Masking knows the
  igloo's own secrets and the usual shapes of tokens. It cannot know every password in a file.
- **60 calls a minute** for each person (`ai.mcp_calls_per_minute`), counted on each Iglu server.
- **In a Windows igloo** the commands are for Windows PowerShell 5.1, and the home folder is
  `C:\Users\iglu`. They run as the igloo's user, whether or not somebody has the desktop open, and
  `stop_command` ends one at once. A file that another program has open can be locked by Windows: the
  assistant is told so, and nothing changes.

An assistant can be talked into things by text it reads, such as a README that someone else wrote.
Iglu tells it to treat such text as data and to ask before it confirms, and an assistant can ignore
both. At `full` the worst it can do is what the person themselves could, so give `full` to people whom
you trust to watch over an assistant, and `actions` to the others.

## How an assistant connects

**By signing in.** The assistant opens a page of Iglu in the person's browser. They sign in as usual,
see the assistant's name and where the answer goes, untick what it should not do, and choose
**Connect**. The name is the assistant's own word: Iglu cannot check it, and the page says so. A
connection lasts 30 days.

**With a key.** For an assistant that cannot open a browser, such as one on a server, a person makes a
key under **Profile → AI assistants → Make a key**. It is shown once, has the same rights to tick, and
ends after at most 365 days.

**Through the `iglu` command.** `iglu login --mcp` and then `iglu mcp` offer the same tools, without
admin roles, to an assistant that starts a program on the person's computer instead of opening an
address.

An assistant has to reach Iglu over the network. One on the person's computer does whenever their
browser does. One that runs in its maker's cloud cannot reach an Iglu that is open only to your own
network.

The [reverse proxy](installing.md#behind-the-firms-reverse-proxy) needs nothing new. If yours passes
on only some paths, add `/mcp`, `/connect`, `/api/oauth/` and `/.well-known/`.

## Ending it

- The person disconnects an assistant on their profile. That counts from its next call.
- **Sign out everywhere**, suspending a person and disabling their account end all their connections
  and keys.
- Setting `ai.mcp` to `off` refuses every call at once, and the connections work again when you turn
  it back on.
- A renewal token that is used twice was copied. Iglu then ends that connection.

## What is recorded

| Audit event | When |
|---|---|
| `assistant.connect`, `assistant.refuse` | A person connected an assistant or refused it |
| `assistant.confirm_admin` | A person confirmed an assistant's admin access |
| `cli_token.issue`, `cli_token.revoke` | A connection or key began or ended |
| `mcp.call` | Every call, with the tool, its arguments with secrets masked, and the result |

What a call then does, such as `igloo.finish`, is recorded as always, with `client` set to `mcp`. With
[command audit](command-audit.md) on, a command of an assistant is recorded like one typed in a
terminal. The person sees the calls of the last 30 days on their profile.
