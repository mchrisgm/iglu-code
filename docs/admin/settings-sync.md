# Settings sync and dotfiles

Two features bring a person's own setup into each new igloo. **Settings sync** carries their VS
Code settings, keyboard shortcuts, snippets and list of extensions. **Dotfiles** clones a
repository of theirs and runs its script. Both are off until a policy turns them on.

How people use them is in the [user guide](../user-guide.md#your-editor-settings-and-dotfiles).

## Turn them on

1. Set **Settings sync** (`sync.settings_sync`) or **Dotfiles** (`sync.dotfiles`) to on in the
   policy of the people who may use them.
2. For dotfiles, let the same policy use a git provider (`source.providers`).
3. Build and publish a new [template version](templates.md). An igloo from an older one works
   as before, and its events say that its template is too old.

## Settings sync

Iglu saves a running igloo's editor settings every 30 minutes, and once more when the igloo
stops or its owner finishes work. It keeps `settings.json`, `keybindings.json`, up to 50 snippet
files and the names of the extensions the person added, 1 MB together. Other files, and the
extensions that the template brings, are left out.

A save makes a new version only when that igloo's settings changed since Iglu last looked, so
an old igloo that wakes up does not replace what the person set up elsewhere. The newest version
wins and versions are never merged. Iglu keeps five for each person.

A new igloo gets the newest version before its editor first starts. A **Reset** brings it back
too. Igloos that exist keep the settings they have.

### Extensions

Each extension is checked against the new igloo's own
[extension policy](editor-integrations.md#which-extensions-may-be-installed), then installed from
the gallery that the igloo uses: your Open VSX mirror when its package profile has one. The igloo's
events list what was installed and what was "skipped by policy". A skipped extension stays on the
person's list, for igloos that allow it.

### What people cannot change

Iglu writes these to code-server's machine settings, which win over a person's own:

| Setting | Value |
|---|---|
| `telemetry.telemetryLevel` | `off` |
| `http.proxy` | The egress proxy, in igloos that use one |
| `extensions.allowed` | The igloo's extension policy |

The gallery is not a VS Code setting. It comes from code-server's environment, which a person's
settings cannot reach either.

### Who can see them

People see their versions under **Profile → Editor settings**. They can go back to an earlier
one or clear them all. Downloading a file needs **File download** (`features.file_download`) at
`on`. Iglu has no page that shows an admin somebody else's settings.

People do put tokens in `settings.json`, so Iglu encrypts the files in its database with
[`IGLU_ENC_KEYS`](encryption-keys.md). The settings also reach every igloo the person makes, so a
secret in them does too. [Secrets](secrets.md) are the place for those.

## Dotfiles

The person picks a repository they can clone and, if they like, a script in it. The default is
`install.sh`. In each igloo made after that, and in one that is reset or moves to a newer
template, Iglu:

1. clones the repository to `~/.dotfiles`, with the person's own access and through the igloo's
   egress rules;
2. runs the script in that folder, for 5 minutes at most. If the script is not there, it links
   `.bashrc`, `.gitconfig`, `.vimrc` and `.tmux.conf` into the home folder instead. A file that
   was there, such as the template's `.bashrc`, is kept as `.bashrc.before-dotfiles`.

The script runs as `dev`, the igloo's normal user, with the rights the person has in their own
terminal and no more. It cannot change what root owns, such as `/etc/gitconfig` with its hooks,
or the package registry settings. Where a policy gives **Administrator rights in the igloo**
(`features.sudo`), the script can use `sudo`, as the person can.

The igloo's events show the end of what the script printed, with the igloo's injected secrets
masked. A script that fails is reported to its owner and is not run again. The igloo works
without it.

## Windows igloos

Both work in [Windows igloos](windows-igloos.md) whose template is new enough. The settings are those of VS Code on the desktop, so what a
person sets in a Linux igloo comes along, and the other way round.

- **Extensions** come from Microsoft's marketplace (`marketplace.visualstudio.com` and `*.vsassets.io`), and not from your Open VSX mirror. The igloo's
  [egress](network.md) has to allow both. One that only Open VSX has stays on the person's list.
- **A script for Windows goes first.** With `install.sh` chosen and an `install.ps1` beside it, a Windows igloo runs `install.ps1` in PowerShell. Without
  one, `install.sh` runs in the Bash that comes with Git for Windows. Scripts that end in `.cmd` or `.bat` work too.
- `~/.dotfiles` is `C:\Users\iglu\.dotfiles`.
- Programs that the script starts and leaves running end with it.

## When something does not arrive

An igloo never waits for either feature: it starts first, and the rest follows within about 15
seconds. Iglu tries five times, a little later each time, then says in the igloo's events what
did not work.

| Event on the igloo page | What to do |
|---|---|
| "the igloo's template is older than this feature" | Publish a new template version, and move the igloo to it |
| "Skipped by policy" | Allow the extension in the igloo's policy, if the person should have it |
| "Couldn't install" with a gallery error | Check the Open VSX mirror, and that the igloo may reach it |
| "Couldn't save editor settings" | The person has more than 50 snippets, or more than 1 MB of settings |
| "the repository was not cloned" | The person lost access to it, or the igloo may not reach the git host |

An emergency stop and a quarantine do not save the settings first, because they must not wait for
the igloo. While an igloo is under an emergency stop, its settings are not saved and no dotfiles or
extensions go into it. Lifting the stop lets both carry on.

The [audit log](../audit-events.md) has `settings_sync.restore`, `settings_sync.clear`,
`dotfiles.set` and `dotfiles.clear`.
