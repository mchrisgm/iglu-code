# Command audit

Iglu can record the commands people type in their igloos' terminals (spec §12.13). It is off
until a policy asks for it. The start and end of every workspace session are always in the
audit log, whether command audit is on or not (see [Sessions](#sessions)).

In a [Windows igloo](windows-igloos.md) the same policy records what is typed in PowerShell, and the desktop's screen too
([Recording](windows-igloos.md#recording)). This page is about commands, and [Reading](#reading-commands) about both.

## Before you turn it on

**It is a deterrent and an aid to an investigation. It does not prove what was or was not run.**
The recording happens inside the igloo, by a hook in the shell, and the person working there can
get around it:

- by starting a shell that does not read the hook, such as `bash --norc` or `sh`, and in Windows `cmd.exe` or `powershell -NoProfile`;
- by switching the shell's history off, which the hook relies on;
- by running commands from a script, a notebook, an editor task, a [job](jobs.md), or as an
  argument of `ssh`. Only what is typed at a bash, zsh or PowerShell prompt is recorded, also over the
  [SSH gateway](local-editor.md), and never what is typed into another program, such as a database
  client;
- by reporting a command as if it came from another terminal. A [guest](collaboration.md) with a terminal could have one recorded under
  somebody else's name that way.

Someone with administrator rights in the igloo (`features.sudo`) can also remove the hook. The
agent puts it back within 10 seconds, but could be stopped the same way. For what an igloo can reach, rely on the
[network rules](network.md): they are enforced outside it.

**Recorded commands are personal data about how someone works.** Review it with HR and legal,
and with a works council where you have one, before you turn it on. Settle in writing why you
record, for whom, how long you keep it and who may read it. Tell people before it starts. Iglu
shows them a notice wherever they work, but that does not replace telling them.
[Privacy](../privacy.md) lists what is stored and has a [template for an impact
assessment](../privacy.md#dpia-template).

## Turning it on

Set **Command audit** (`audit.command_audit`) to `commands` in a [policy](policies.md). It is a
requirement: if any of a person's policies asks for it, it is on in all their igloos. A
[data source](data-sources.md) can also ask for it, and then attaches only to igloos where it is on.

Running igloos pick the change up without a restart. A terminal that is already open is recorded
once it is closed and opened again. When it is switched off, recording stops at once.

The person sees it:

- in the new-igloo dialog, with the group and the policy that ask for it and how long commands
  are kept;
- on the igloo's page, and in **My data**;
- in the status bar of VS Code and JupyterLab, all the time;
- as a line at the top of every new terminal, which is also how RStudio and the terminal app
  show it: neither has a status bar that Iglu can add to.

## What is recorded

For each command: the line as typed, when it started, the folder, the terminal and the exit code, and who typed it: the owner, or
a [guest](collaboration.md) or a member of [support staff](sharing.md#support-access) in a terminal of their own. The agent
sees whose terminal it is by the process it belongs to, which the person in it cannot change.
Lines that start with a space are recorded too, and stay out of the shell's own history as the
person asked. The igloo's agent sends them every 10 seconds, or sooner after 50 commands.

Secrets are hidden before a line leaves the igloo, and once more when Iglu stores it:

1. the values of the igloo's own [secrets](secrets.md), and well-known kinds of tokens and keys;
2. what the rules in the setting **Hide in recorded commands** (`audit.command_redaction`)
   find.

The rules Iglu starts with cover `password=`, `token=` and similar names, options such as
`--password`, passwords in a URL, and `Authorization` headers. A rule is a regular expression in
[Go's syntax](https://pkg.go.dev/regexp/syntax). It hides what its group named `value` matches, or
all it matches when it has no such group:

```
(?i)acct-(?P<value>\d{6,})
```

A new rule applies to commands recorded from then on. It does not change those already stored.
No list of rules catches everything: a password given to a command in a way no rule knows is
stored as typed.

### Gaps

- While Iglu cannot be reached, the agent keeps the last 5,000 commands. If it has to drop some, it
  says how many, and the audit log holds that as `igloo.commands_lost`.
- Iglu takes 10,000 commands an hour from one igloo, so that nobody can fill the database from
  inside. Over that they wait in the igloo as above, and the server log says so as
  `command_audit.too_many`.
- When an igloo stops, its agent first sends what it holds. If Iglu does not take it, the agent
  reports the number lost the next time it runs.
- If the igloo or its agent crashes, what was not sent yet is lost, usually the last 10 seconds.

## Reading commands

**Admin → Command audit** is for people with the permission `command_audit.read`, which only the
built-in role `command_auditor` holds. Admins do not have it, and
[an admin cannot give themselves the role](roles.md).

1. Under **What**, choose commands or recordings of Windows desktops.
2. Choose a person, an igloo or both, and the period. Igloos that have been deleted are listed
   for as long as their commands or recordings are kept.
3. Say why, in 10 to 500 characters.
4. **Read commands** or **List recordings** shows them, newest first. A recording plays on the page.

Each page you load is one `command_audit.read` event in the [audit log](audit.md), with your reason,
what you asked for and how many commands you got. For recordings the list is one
`session_recording.list` event, and each one you play a `session_recording.read` with the same reason. All of them are
written first. If one cannot be written, you get nothing.

Two other places can hold commands:

- **An export of someone's personal data** has them only when a command auditor agreed to it.
  The privacy officer asks from the export dialog, and the request waits at the top of the
  Command audit page ([Privacy and records](privacy.md)). An answer comes as a notification.
- **A forensic bundle** has them only when the person who exports it is a command auditor too
  ([Operations](operations.md)).

Both are audited as reads. Each holds the newest 50 MB of commands, about 270,000, and says when
older ones were left out. The auditor's yes to an export covers the person's recorded desktops too, up to 1 GB. A forensic
bundle has no recordings: play them here. A legal hold keeps them.

The export that people make of their own data in **My data** never holds commands. It also does not
list who read theirs, since a reason may name an investigation, and tells them to ask the privacy
officer.

## How long they are kept

`privacy.retention_command_events_days`, 180 days unless you change it, counted from when Iglu
received the command. The clock inside an igloo is not used for this, because its owner may be
able to change it. A [legal hold](privacy.md) on an igloo keeps its commands and all of its
owner's. Erasing a person deletes theirs.

## Sessions

Every workspace session is in the audit log, for everyone and always: `igloo.app.session_start`
when an app is opened and `igloo.app.session_end` when it ends, with the igloo, the app, the
address and browser it came from, how long it lasted and why it ended. The [audit log](audit.md)
has its own permission and its own retention.
