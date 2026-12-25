# Repository setup

A repository can say how its igloos should look, in a `.iglu.yml` at its root: the template, the
size, languages, data, setup commands, and the sites and jobs worth having. The New igloo dialog
fills itself in from that file, and Iglu runs the setup commands after the clone.

People find how to write one in the [user guide](../user-guide.md#a-repositorys-own-setup). The
format is in [`schemas/iglu-yml.json`](../../schemas/iglu-yml.json), which editors can check a file
against.

## Turn it on

Two settings have to agree, and both are off at first:

1. In the policy of the people who may use it, set **Repository settings files**
   (`source.repo_config`) to `trusted_only`.
2. In **Admin → Settings**, list the repositories you trust under **Trusted repositories**
   (`source.trusted_repo_patterns`), such as `firm/*` for GitHub or `firm/QuantResearch/*` for
   Azure DevOps. A `*` stands for one part of the name, so `firm/*` does not reach into Azure
   DevOps projects.

Igloos need a [template version](templates.md) built since this feature came. In an older one the
first step fails and says so.

**Choose the list with care.** Whoever can change a listed repository decides what runs in the igloos
other people make from it, with those people's own access inside the igloo. List repositories whose
main branch is [protected](projects.md) and whose writers you know. A person can also pick another
branch, and then that branch's file counts.

For any other repository the dialog says the file was "found but not trusted", and Iglu does
nothing with it. Iglu asks again before each setup step. When you take a repository off the list, an
igloo made from it before runs no more of its steps either, not even after a reset.

Only the file on a branch or a tag counts. A commit or a pull request can come from a fork, whose
owner needs no access to your repository.

## What a file can do

Everything in it is a request. A person gets what their policies allow and no more. The dialog
lists the rest as "Requested by repo, not available to you", with a **Request access** button for
settings that can be asked for. Data that needs approval still needs it.

| In the file | What happens |
|---|---|
| `template`, `size`, `network`, `packages`, `runtimes`, `ai_providers`, `secrets`, `data` | They become the dialog's defaults, marked "Settings suggested by this repo". Lists add to what the person has ticked |
| `extensions` | Installed after the clone, those the igloo's [extension policy](editor-integrations.md#which-extensions-may-be-installed) allows |
| `env` | Set in new terminals, setup steps and jobs, for `dev` and not for root. Iglu refuses `PATH`, proxy, Git and shell history variables and those that load other programs. Not for secrets: the file is readable to all who can read the repository |
| `setup` | Commands run once after the clone, in order, as `dev`, in the repository's folder |
| `sites` | Suggested on the igloo's Hosting tab. A site starts private, and only when the owner adds it |
| `jobs` | Suggested on the igloo's Jobs tab, with no schedule |

Only the first repository in the dialog counts. Mistakes are shown with their line, and the igloo is
then made without the file. Keys Iglu does not know are passed over with a warning.

### devcontainer.json

Where there is no `.iglu.yml`, Iglu reads `.devcontainer/devcontainer.json` under the same rules:
`customizations.vscode.extensions`, `postCreateCommand` and `forwardPorts`. The dialog lists every
other key as ignored. In particular, Iglu does not build or pull the image it names.

## Setup steps

Iglu never sends a command. It tells the igloo which step to run and the SHA-256 of the file it
showed the person, and the igloo reads the command from its clone. If the two files differ, the step
fails. When the file changes between reading and **Create igloo**, the dialog reads it again.

- A step has 15 minutes unless the file says otherwise, and 60 at most.
- It has the igloo's own network rules, and may use 90% of its memory.
- When a step fails, the later ones do not run. The igloo runs on, its card says "Running (setup
  failed)", and the owner gets a notice. **Retry setup** goes on from the step that failed, or from
  the first when the file has changed since.
- **Reset** takes away the clone and what the steps did. Once the owner clones the repository
  again, the steps run again.

Only the owner reads what a step printed, with injected secrets masked. Iglu keeps the last 32 KB
of each for 30 days. Admins see the steps and how they went, and the
[audit log](audit.md) records each setup and retry with the file's SHA-256
(`igloo.setup`, `igloo.setup_retry`).

### In Windows igloos

Setup steps run in [Windows igloos](windows-igloos.md) as the igloo's user, whether or not anybody has the desktop open. They start programs, `.cmd` and `.bat` files by
name, so `["python", "-m", "pip", "install", "-e", "."]` and `["npm", "ci"]` work in both kinds of igloo. `["./setup.sh"]` works on Linux only. For
a script of PowerShell write `["powershell", "-File", "setup.ps1"]`. A `postCreateCommand` in `devcontainer.json` that is one line runs in Git's Bash.
