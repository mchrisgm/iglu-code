# Policy reference

<!-- Generated from internal/registry by `make generate`. Do not edit. -->

Every field a policy can set, by category. A person's value starts from the default,
then the global setting; the **grant** policies of all their groups replace it, combined
as "Several grants" says. Each **restrict** policy then acts as a ceiling, as "A restrict"
says. A user override and temporary grants come after, and the global ceiling last.

Hard fields are enforced outside the igloo; a person can get around advisory ones.
Ranges, units and more are in the [settings reference](settings-reference.md), and how to
write policies in [Policies](admin/policies.md).

## General

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `learning.required_tutorials` | Required tutorials. Tutorials a person must finish, each due a number of days after their first sign-in. Every group's list adds up; for a tutorial named twice, the earliest due date applies. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `learning.recert_days` | Retake tutorials every. How often required tutorials must be taken again. 0 means never; otherwise the shortest period applies. | int | `0` | the lowest | lowers it to the restrict's value | hard |
| `learning.practice_igloos` | Practice igloos. Whether tutorials may start a short-lived practice igloo that does not count against the person's quota. | bool | `true` | on when any grant turns it on | off turns it off | hard |
| `learning.nudges` | Learning nudges. Whether Iglu suggests a short tutorial when a person first meets a feature. | bool | `true` | on when any grant turns it on | off turns it off | hard |
| `learning.samples` | Guided samples. Whether the guided analyst and developer samples are offered as repository templates and on the getting-started checklist. | bool | `true` | on when any grant turns it on | off turns it off | hard |

## Igloos & resources

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `igloos.max_igloos` | Igloos per person. How many igloos a person may have, running and saved together. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `igloos.max_running_igloos` | Running igloos per person. How many of a person's igloos may run at the same time. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `igloos.max_pr_igloos` | Pull request igloos per person. How many igloos a person may have for reviewing pull requests, on top of their other igloos. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `igloos.cores` | Cores per igloo. The most CPU cores one igloo may have. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `igloos.memory_mb` | Memory per igloo. The most memory one igloo may have. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `igloos.disk_gb` | Disk per igloo. The largest disk one igloo may have. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `igloos.max_lifetime_days` | Igloo lifetime. How long an igloo may run after it is made. A day before the end its owner is warned; at the end Iglu saves it and stops it, and it cannot start again. 0 means no limit. | int | `30` | the highest | lowers it to the restrict's value | hard |
| `igloos.idle_stop_minutes` | Stop when idle after. How long an igloo may sit unused before Iglu stops it. 0 means it is never stopped for being idle. | int | `60` | the highest | lowers it to the restrict's value | hard |
| `igloos.naming_rule` | Igloo naming rules. The naming rules new igloo names follow, by rule ID. A name must follow one of them; the first names new igloos. None means any valid name. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `igloos.allowed_templates` | Templates. The templates igloos may be made from, by template ID. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `features.terminal` | Terminal. Whether the terminal is shown in the editor. | bool | `false` | on when any grant turns it on | off turns it off | advisory |
| `features.extensions` | Editor extensions. Which editor extensions may be installed: none, those on the allowlist, or any from the marketplace. | enum: none, allowlist, marketplace | `"none"` | the most permissive | lowers it to the restrict's level | advisory |
| `features.extension_allowlist` | Extension allowlist. The extensions that may be installed in allowlist mode, by extension ID such as ms-python.python. | list | `[]` | everything any grant lists | keeps only what the restrict lists | advisory |
| `features.sudo` | Administrator rights in the igloo. Whether the person may run commands as root (sudo) inside their igloo. In a Windows igloo it rules out data sources that sign in with a shared account, for good. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `features.docker` | Docker. Whether containers may run inside the igloo (nesting on the hypervisor). | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `features.snapshots` | Save points. Whether the person may take save points of their igloo and go back to them. How many they may keep is a setting of its own. | bool | `true` | on when any grant turns it on | off turns it off | hard |
| `features.reset` | Reset. Whether the person may reset their igloo to its template. | bool | `true` | on when any grant turns it on | off turns it off | hard |
| `sharing.share_view` | Share files read only. Whether a person may let others see the files in their igloo's work folder, without changing or downloading them. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `sharing.share_scope` | Share with. Who an igloo's files may be shared with: people in a group the person is in (Everyone does not count), or anyone who uses Iglu. | enum: same_group, any_user | `"same_group"` | the most permissive | lowers it to the restrict's level | hard |
| `sharing.share_max_days` | Longest share. The most days a share of an igloo's files may last. 0 leaves it at the usual 7 days. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `sync.settings_sync` | Settings sync. Whether editor settings follow the person from igloo to igloo. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `sync.dotfiles` | Dotfiles. Whether the person's dotfiles repository is applied to new igloos. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `sync.local_ide` | Local editor. Whether a desktop editor may connect to the igloo through Iglu's SSH gateway. It needs file upload and download on, since it would bypass them. | enum: off, ssh_gateway | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `workspace.apps` | Workspace apps. The apps an igloo may run. | list: vscode, jupyterlab, rstudio, terminal, desktop | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `workspace.kinds` | Igloo kinds. What an igloo may be: a Linux container, a Linux virtual machine or a Windows virtual machine. | list: lxc, vm_linux, vm_windows | `["lxc"]` | everything any grant lists | keeps only what the restrict lists | hard |
| `workspace.windows_templates` | Windows templates. The Windows templates igloos may be made from, by template ID. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `gpu.mode` | GPU. How an igloo may use a GPU: not at all, a shared GPU, a MIG slice of one, or a whole GPU. | enum: none, shared, mig, dedicated | `"none"` | the most permissive | lowers it to the restrict's level | hard |
| `gpu.models` | GPU models. The GPU models an igloo may have, as Admin → Cluster names them; * stands for any text. A slice has its card's name and its size, such as A100-PCIE-40GB 3g.20gb, so A100* allows both. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `gpu.max_per_igloo` | GPUs per igloo. How many GPUs, or slices of one, an igloo may have. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `gpu.max_running_hours` | GPU hours per run. How long an igloo with a GPU may run before Iglu saves and stops it, so GPUs are not held idle. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `collab.collaboration` | Live collaboration. Whether others may join an igloo live: not at all, to watch, or to edit alongside the owner. | enum: off, watch, pair | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `collab.audience` | Collaborate with. Who may be invited: people in a group the owner is in, or anyone who uses Iglu. | enum: same_group, any_user | `"same_group"` | the most permissive | lowers it to the restrict's level | hard |
| `collab.pair_terminal` | Guest terminals. Whether people pairing in an igloo may open terminals there. Their commands are recorded under their own names. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `collab.max_minutes` | Longest session. How long one collaboration session may last. | int | `240` | the highest | lowers it to the restrict's value | hard |
| `collab.require_tutorials` | Tutorials before collaborating. Tutorial IDs a person must have passed before they may invite others into an igloo. Every group's list adds up. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `workspace.default_app` | Default app. The app an igloo opens first, when it is one of the allowed apps. A suggestion: the person's own choice wins. | enum: vscode, jupyterlab, rstudio, terminal, desktop | `"vscode"` | the nearest group's | no effect: it is a suggestion | advisory |
| `workspace.vm_sizes` | Virtual machine sizes. The largest virtual machine an igloo may be, apart from the container limits, since virtual machines need more memory. A part left out keeps the container's limit. | object | `{}` | part by part, each by its own rule | part by part, each by its own rule | hard |
| `workspace.vm_sizes.cores` | Cores per virtual machine. | int |  | the highest | lowers it to the restrict's value | hard |
| `workspace.vm_sizes.memory_mb` | Memory per virtual machine. | int |  | the highest | lowers it to the restrict's value | hard |
| `workspace.vm_sizes.disk_gb` | Disk per virtual machine. | int |  | the highest | lowers it to the restrict's value | hard |
| `defaults.dialog` | Pre-selected dialog values. Values the new-igloo dialog starts with, such as the size or the apps. A suggestion: the person can change them, and a value beyond what they are allowed is not offered. | object | `{}` | part by part, each by its own rule | part by part, each by its own rule | advisory |
| `defaults.dialog.igloos.cores` | Cores per igloo. The most CPU cores one igloo may have. | int | `0` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.igloos.memory_mb` | Memory per igloo. The most memory one igloo may have. | int | `0` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.igloos.disk_gb` | Disk per igloo. The largest disk one igloo may have. | int | `0` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.igloos.max_lifetime_days` | Igloo lifetime. How long an igloo may run after it is made. A day before the end its owner is warned; at the end Iglu saves it and stops it, and it cannot start again. 0 means no limit. | int | `30` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.igloos.idle_stop_minutes` | Stop when idle after. How long an igloo may sit unused before Iglu stops it. 0 means it is never stopped for being idle. | int | `60` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.igloos.allowed_templates` | Templates. The templates igloos may be made from, by template ID. | list | `[]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.network.network_mode` | Network access. What an igloo may reach outside Iglu: nothing, only the allowed egress sets and domains, or the open internet. | enum: none, allowlist, open | `"none"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.network.egress_sets` | Egress sets. The named sets of destinations an igloo may reach in allowlist mode, by egress set ID. | list | `[]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.network.extra_domains` | Extra domains. Further domains an igloo may reach in allowlist mode. | list | `[]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.features.terminal` | Terminal. Whether the terminal is shown in the editor. | bool | `false` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.features.extensions` | Editor extensions. Which editor extensions may be installed: none, those on the allowlist, or any from the marketplace. | enum: none, allowlist, marketplace | `"none"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.features.extension_allowlist` | Extension allowlist. The extensions that may be installed in allowlist mode, by extension ID such as ms-python.python. | list | `[]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.features.sudo` | Administrator rights in the igloo. Whether the person may run commands as root (sudo) inside their igloo. In a Windows igloo it rules out data sources that sign in with a shared account, for good. | bool | `false` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.features.docker` | Docker. Whether containers may run inside the igloo (nesting on the hypervisor). | bool | `false` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.features.snapshots` | Save points. Whether the person may take save points of their igloo and go back to them. How many they may keep is a setting of its own. | bool | `true` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.features.reset` | Reset. Whether the person may reset their igloo to its template. | bool | `true` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.features.file_upload` | File upload. Whether files may be uploaded into an igloo from the browser. | enum: off, on | `"off"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.features.file_download` | File download. Whether files may be downloaded from an igloo: never, after approval, or freely. | enum: off, approval, on | `"off"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.audit.command_audit` | Command audit. Whether the commands typed in an igloo's terminals are recorded, and what a Windows igloo's desktop shows. A requirement: the strictest value among a person's policies applies. | enum: off, commands | `"off"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.audit.session_recording` | Desktop session recording. Whether Windows desktop sessions, and the commands typed in Windows igloos, are recorded. A requirement: the strictest value among a person's policies applies. | enum: off, on | `"off"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.hygiene.secret_scanning` | Secret scanning. Whether commits are checked for secrets before they leave the igloo: not at all, with a warning, or blocked. A requirement: the strictest value applies. | enum: off, warn, block | `"off"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.sync.local_ide` | Local editor. Whether a desktop editor may connect to the igloo through Iglu's SSH gateway. It needs file upload and download on, since it would bypass them. | enum: off, ssh_gateway | `"off"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.packages.package_profiles` | Package profiles. The registry profiles an igloo may use for its package managers, by profile ID. | list | `[]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.workspace.apps` | Workspace apps. The apps an igloo may run. | list: vscode, jupyterlab, rstudio, terminal, desktop | `[]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.workspace.kinds` | Igloo kinds. What an igloo may be: a Linux container, a Linux virtual machine or a Windows virtual machine. | list: lxc, vm_linux, vm_windows | `["lxc"]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.workspace.windows_templates` | Windows templates. The Windows templates igloos may be made from, by template ID. | list | `[]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.gpu.mode` | GPU. How an igloo may use a GPU: not at all, a shared GPU, a MIG slice of one, or a whole GPU. | enum: none, shared, mig, dedicated | `"none"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.gpu.models` | GPU models. The GPU models an igloo may have, as Admin → Cluster names them; * stands for any text. A slice has its card's name and its size, such as A100-PCIE-40GB 3g.20gb, so A100* allows both. | list | `[]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.gpu.max_per_igloo` | GPUs per igloo. How many GPUs, or slices of one, an igloo may have. | int | `0` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.collab.collaboration` | Live collaboration. Whether others may join an igloo live: not at all, to watch, or to edit alongside the owner. | enum: off, watch, pair | `"off"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.saving.autosave_interval_hours` | Autosave every. How often a running igloo is saved automatically. 0 turns it off. | int | `0` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.saving.vm_ram_snapshots` | Save running programs. Whether saving a virtual machine igloo keeps its memory, so programs are still running when it resumes. | bool | `false` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.jobs.jobs` | Jobs. Whether a person may run jobs from their igloos: never, on demand, or on demand and on a schedule. | enum: off, run_now, scheduled | `"off"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.hosting.max_exposure` | Widest audience. Who a site may be shown to at most: only its owner, people who use Iglu, or the whole firm. | enum: private, iglu_users, firm | `"private"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.hosting.audience` | Audience picker. Who the owner may pick as a site's audience: people in their groups, named groups, or anyone who uses Iglu. | enum: same_group, groups, any_user | `"same_group"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.hosting.keep_awake` | Keep awake. Whether an igloo with a site may skip its idle stop: never, while the site is shared, or always (which needs a budget). | enum: off, while_shared, always_on | `"off"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.hosting.wake_on_request` | Wake on request. Whether a visit to a sleeping live site starts its igloo, if capacity and budget allow. | bool | `false` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.ai.ai_providers` | AI providers. The AI assistants an igloo may reach, by provider ID from the catalogue. Empty means none. | list | `[]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.secrets.secret_names` | Secrets. The secrets from the firm's secrets store that an igloo may receive, by name or glob. | list | `[]` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.workspace.default_app` | Default app. The app an igloo opens first, when it is one of the allowed apps. A suggestion: the person's own choice wins. | enum: vscode, jupyterlab, rstudio, terminal, desktop | `"vscode"` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.workspace.vm_sizes` | Virtual machine sizes. The largest virtual machine an igloo may be, apart from the container limits, since virtual machines need more memory. A part left out keeps the container's limit. | object | `{}` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.dialog.runtimes.allowed` | Language versions. The versions of each language an igloo may use, as versions or patterns such as 3.12.*. | object | `{}` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.pr_size` | Size of pull request igloos. The size the dialog starts with for an igloo that reviews a pull request, where it is smaller than the person's usual size. A part left out is as usual. A suggestion: the person can change it within what they are allowed. | object | `{"igloos.cores":2,"igloos.memory_mb":4096}` | part by part, each by its own rule | part by part, each by its own rule | advisory |
| `defaults.pr_size.igloos.cores` | Cores per igloo. The most CPU cores one igloo may have. | int | `0` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.pr_size.igloos.memory_mb` | Memory per igloo. The most memory one igloo may have. | int | `0` | the nearest group's | no effect: it is a suggestion | advisory |
| `defaults.pr_size.igloos.disk_gb` | Disk per igloo. The largest disk one igloo may have. | int | `0` | the nearest group's | no effect: it is a suggestion | advisory |

## Templates

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `templates.publish_team` | Publish team templates. Whether a person may publish an igloo as a template for their team: never, with an owner's approval, or straight away. | enum: off, owner_approval, auto | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `templates.max_team_templates` | Team templates. How many team templates a person may publish. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `templates.naming_rule` | Team template naming rules. The naming rules team template names follow, by rule ID. A name must follow one of them. None means any valid name. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `templates.require_tutorials` | Tutorials before publishing. Tutorial IDs a person must have passed before they may publish a team template. Every group's list adds up. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |

## Saving & archive

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `features.duplicate` | Duplicate igloos. Whether an igloo may be copied: never, by admins only, or by its owner after approval. | enum: off, admin_only, approval | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `features.transfer` | Transfer igloos. Whether an igloo's owner may hand it to another person: never, by asking an admin, or by themselves. The other person always has to accept, and admins can always transfer. | enum: off, admin_only, approval | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `features.export` | Export igloos. Whether an igloo may be exported as an archive: never, by admins only, or by its owner after approval. | enum: off, admin_only, approval | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `saving.autosave_interval_hours` | Autosave every. How often a running igloo is saved automatically. 0 turns it off. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `saving.save_points_max` | Named save points. How many named save points an igloo may keep, besides the rolling autosaves. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `saving.archive_after_days` | Archive after. How long a saved igloo waits before it is moved to cold storage. 0 means it never is. | int | `14` | the highest | lowers it to the restrict's value | hard |
| `saving.archive_retention_days` | Keep archives for. How long an archived igloo is kept before it is deleted. 0 means it is kept for ever. | int | `90` | the highest | lowers it to the restrict's value | hard |
| `saving.vm_ram_snapshots` | Save running programs. Whether saving a virtual machine igloo keeps its memory, so programs are still running when it resumes. | bool | `false` | on when any grant turns it on | off turns it off | hard |

## Network & egress

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `network.network_mode` | Network access. What an igloo may reach outside Iglu: nothing, only the allowed egress sets and domains, or the open internet. | enum: none, allowlist, open | `"none"` | the most permissive | lowers it to the restrict's level | hard |
| `network.egress_sets` | Egress sets. The named sets of destinations an igloo may reach in allowlist mode, by egress set ID. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `network.extra_domains` | Extra domains. Further domains an igloo may reach in allowlist mode. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |

## Data access

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `data.data_access` | Data access rules. Which data sources a person may attach, how, and under what conditions. Each rule names its sources with a selector such as slug:trades-uat or env:uat&class:internal; a restricted source is matched only by its slug. Rules are kept apart: any rule whose conditions an igloo meets may be used. Read access is enforced for drives, storage and service accounts; for a person's own or Entra sign-in to a database it is advisory, since the database's permissions decide. | list | `[]` | every grant's rules, kept apart | its rules are ceilings on the grants' rules they match | hard |
| `data.data_access_restrict` | Data access limits. Ceilings for every grant rule whose sources match, set only in restrict policies: the widest mode, a stricter approval, and conditions added to each rule. | list | `[]` | every grant's rules, kept apart | its rules are ceilings on the grants' rules they match | hard |
| `data.download_from_drives` | Download from drives. Whether files on attached network drives may be downloaded, under the same download rules as the igloo. | bool | `false` | on when any grant turns it on | off turns it off | hard |

## Packages

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `packages.package_profiles` | Package profiles. The registry profiles an igloo may use for its package managers, by profile ID. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `packages.package_config_locked` | Lock package settings. Whether the package manager settings Iglu writes are locked against change by the person. | bool | `false` | on when any grant turns it on | off turns it off | advisory |
| `packages.allow_public_registries` | Public registries. Whether public package registries such as PyPI and npm may be reached directly, in open network mode too. | bool | `false` | on when any grant turns it on | off turns it off | hard |

## Projects & repositories

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `projects.enabled` | Projects. Whether a person may make projects. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `projects.max_projects` | Projects per person. How many projects a person may own. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `projects.create_repos` | Create repositories. Whether a person may create repositories from a project. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `projects.repo_locations` | Repository locations. Where new repositories may be created, by location ID. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `projects.repo_templates` | Repository templates. The templates new repositories may start from, by template ID. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `projects.naming_rules` | Naming rules. The naming rules new repositories follow, by rule ID. The first is the default, and the person may choose among the rest. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `projects.allowed_visibility` | Repository visibility. The widest visibility a new repository may have: private, or internal to the organisation. | enum: private, internal | `"private"` | the most permissive | lowers it to the restrict's level | hard |
| `projects.collaborators` | Project collaborators. Whether a person may add collaborators to their projects. | bool | `false` | on when any grant turns it on | off turns it off | hard |

## Source control

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `source.providers` | Source providers. The source control providers a person may connect igloos to. | list: azure_devops, github | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `source.git_push` | Push to repositories. Whether igloos get credentials that can push, rather than only read. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `source.repo_allow_patterns` | Repositories. Which repositories may be cloned, as globs over org/project/repo. Empty means every repository the person can already see at the provider. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `source.pr_environments` | Pull request igloos. Whether igloos may be made for reviewing pull requests. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `source.repo_config` | Repository settings files. Whether a repository's .iglu.yml may shape its igloos: never, or only for trusted repositories. | enum: off, trusted_only | `"off"` | the most permissive | lowers it to the restrict's level | hard |

## AI assistants

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `ai.ai_providers` | AI providers. The AI assistants an igloo may reach, by provider ID from the catalogue. Empty means none. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `ai.mcp` | Iglu for AI assistants. What a person's own AI assistant may do in Iglu when they connect it: nothing (off), read names and statuses (read), also start and finish igloos and run saved jobs (actions), or all that the person may do (full), which includes making igloos, reading and changing their files and running commands in them. What it reads goes to the AI service the person uses. | enum: off, read, actions, full | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `ai.mcp_logs` | Job logs for AI assistants. Whether a person's AI assistant may read the last 200 lines of their jobs' logs, with secrets masked. With ai.mcp at full it always may. What it reads goes to the AI service the person uses. | bool | `false` | on when any grant turns it on | off turns it off | hard |

## Files & downloads

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `features.file_upload` | File upload. Whether files may be uploaded into an igloo from the browser. | enum: off, on | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `features.file_download` | File download. Whether files may be downloaded from an igloo: never, after approval, or freely. | enum: off, approval, on | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `features.download_approval` | Download approval. How downloads are approved when file download needs approval: who approves, how many, which files, and the scanning applied. | object | `{"allowed_extensions":[".csv",".xlsx",".png",".pdf",".txt",".md",".py",".ipynb"],"approvers":["group_owners"],"blocked_extensions":[".pem",".key",".pfx",".env",".kdbx",".sqlite",".db"],"dlp_patterns":[],"dlp_scan":"secrets","justification_required":true,"link_expiry_hours":24,"link_max_uses":1,"max_file_mb":50,"min_approvals":1,"notify_owner_on_download":false,"self_approve_below_kb":0}` | part by part, each by its own rule | part by part, each by its own rule | hard |
| `features.download_approval.approvers` | Approvers. | list |  | everything any grant lists | keeps only what the restrict lists | hard |
| `features.download_approval.min_approvals` | Approvals needed. | int |  | the strictest; lists add up | makes it stricter, never looser | hard |
| `features.download_approval.self_approve_below_kb` | Self-approve below. | int |  | the lowest | lowers it to the restrict's value | hard |
| `features.download_approval.max_file_mb` | Largest file. | int |  | the highest | lowers it to the restrict's value | hard |
| `features.download_approval.allowed_extensions` | Allowed file types. | list |  | everything any grant lists | keeps only what the restrict lists | hard |
| `features.download_approval.blocked_extensions` | Blocked file types. | list |  | the strictest; lists add up | makes it stricter, never looser | hard |
| `features.download_approval.dlp_scan` | Scan. | enum: off, secrets, secrets_and_patterns |  | the strictest; lists add up | makes it stricter, never looser | hard |
| `features.download_approval.dlp_patterns` | Scan patterns. | list |  | the strictest; lists add up | makes it stricter, never looser | hard |
| `features.download_approval.justification_required` | Reason required. | bool |  | the strictest; lists add up | makes it stricter, never looser | hard |
| `features.download_approval.link_expiry_hours` | Link lasts. | int |  | the highest | lowers it to the restrict's value | hard |
| `features.download_approval.link_max_uses` | Link uses. | int |  | the highest | lowers it to the restrict's value | hard |
| `features.download_approval.notify_owner_on_download` | Tell the owner. | bool |  | the strictest; lists add up | makes it stricter, never looser | hard |

## Hosting & web names

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `hosting.enabled` | Hosting. Whether a person may host sites from their igloos. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `hosting.site_types` | Site types. What may be hosted: a live port, a live folder, or a snapshot of a folder. | list: live_port, static_live, static_snapshot | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `hosting.managed_processes` | Managed site processes. Whether Iglu may keep a site's server process running for the person. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `hosting.max_exposure` | Widest audience. Who a site may be shown to at most: only its owner, people who use Iglu, or the whole firm. | enum: private, iglu_users, firm | `"private"` | the most permissive | lowers it to the restrict's level | hard |
| `hosting.audience` | Audience picker. Who the owner may pick as a site's audience: people in their groups, named groups, or anyone who uses Iglu. | enum: same_group, groups, any_user | `"same_group"` | the most permissive | lowers it to the restrict's level | hard |
| `hosting.audience_groups` | Audience groups. The groups that may be picked as an audience when the picker allows named groups, by group ID. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `hosting.max_sites` | Sites per person. How many sites a person may have. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `hosting.keep_awake` | Keep awake. Whether an igloo with a site may skip its idle stop: never, while the site is shared, or always (which needs a budget). | enum: off, while_shared, always_on | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `hosting.wake_on_request` | Wake on request. Whether a visit to a sleeping live site starts its igloo, if capacity and budget allow. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `hosting.naming_rule` | Site naming rules. The naming rules site names follow, by rule ID. A name must follow one of them. None means any free name. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `hosting.local_forward` | Local forwarding. Whether the iglu command-line tool may forward an igloo's ports to the person's computer. It needs file download on, since it would bypass it. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `hosting.ports` | Site ports. The ports a live site may use, as single ports or ranges such as 1024-65535. Iglu's own ports are always excluded. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `hosting.max_days` | Longest share. How long a site may stay shared with each audience before it must be renewed. 0, or an audience left out, means no end. | object | `{}` | part by part, each by its own rule | part by part, each by its own rule | hard |
| `hosting.max_days.private` | Only the owner. | int |  | the highest | lowers it to the restrict's value | hard |
| `hosting.max_days.iglu_users` | People who use Iglu. | int |  | the highest | lowers it to the restrict's value | hard |
| `hosting.max_days.firm` | The whole firm. | int |  | the highest | lowers it to the restrict's value | hard |
| `hosting.require_tutorials` | Tutorials before firm-wide sharing. Tutorial IDs a person must have passed before their sites may be shown to the whole firm. Every group's list adds up. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |

## Jobs

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `jobs.jobs` | Jobs. Whether a person may run jobs from their igloos: never, on demand, or on demand and on a schedule. | enum: off, run_now, scheduled | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `jobs.max_concurrent_jobs` | Jobs at once. How many jobs a person may have running at the same time. More wait their turn. 0 means none. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `jobs.max_job_runtime_hours` | Longest job. How long one job may run, at most. 0 means none may. | int | `0` | the highest | lowers it to the restrict's value | hard |
| `jobs.max_schedules` | Schedules. How many job schedules a person may keep switched on. | int | `0` | the highest | lowers it to the restrict's value | hard |

## Security & monitoring

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `audit.command_audit` | Command audit. Whether the commands typed in an igloo's terminals are recorded, and what a Windows igloo's desktop shows. A requirement: the strictest value among a person's policies applies. | enum: off, commands | `"off"` | the strictest; lists add up | makes it stricter, never looser | advisory |
| `audit.session_recording` | Desktop session recording. Whether Windows desktop sessions, and the commands typed in Windows igloos, are recorded. A requirement: the strictest value among a person's policies applies. | enum: off, on | `"off"` | the strictest; lists add up | makes it stricter, never looser | hard |
| `hygiene.secret_scanning` | Secret scanning. Whether commits are checked for secrets before they leave the igloo: not at all, with a warning, or blocked. A requirement: the strictest value applies. | enum: off, warn, block | `"off"` | the strictest; lists add up | makes it stricter, never looser | advisory |
| `secrets.secret_names` | Secrets. The secrets from the firm's secrets store that an igloo may receive, by name or glob. | list | `[]` | everything any grant lists | keeps only what the restrict lists | hard |
| `secrets.personal` | Personal secrets. Whether a person may keep secrets of their own for their igloos. | bool | `false` | on when any grant turns it on | off turns it off | hard |
| `secrets.max_personal` | Personal secrets per person. How many personal secrets a person may keep. 0 with personal secrets on means the usual 10. | int | `0` | the highest | lowers it to the restrict's value | hard |

## Usage & billing

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `budget.hard_budget_stop` | Stop at the budget. Whether going over a group's budget blocks new igloo starts for its members. | bool | `false` | on when any grant turns it on | off turns it off | hard |

## Cluster, backup & DR

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `upgrades.release_channel` | Release channel. Whether a person gets new features first (preview) or once they have proved themselves (stable). Admin → Upgrades says which features are on for each channel. | enum: stable, preview | `"stable"` | the most permissive | lowers it to the restrict's level | hard |
| `backup.schedule` | Igloo backups. How often a person's igloos are backed up: never, weekly or daily. | enum: off, weekly, daily | `"off"` | the most permissive | lowers it to the restrict's level | hard |
| `backup.retention` | Backups kept. How many daily, weekly and monthly backups of an igloo are kept. | object | `{}` | part by part, each by its own rule | part by part, each by its own rule | hard |
| `backup.retention.keep_daily` | Daily backups. | int |  | the highest | lowers it to the restrict's value | hard |
| `backup.retention.keep_weekly` | Weekly backups. | int |  | the highest | lowers it to the restrict's value | hard |
| `backup.retention.keep_monthly` | Monthly backups. | int |  | the highest | lowers it to the restrict's value | hard |

## Languages, tools & code quality

| Field | What it does | Type | Default | Several grants | A restrict | Control |
|---|---|---|---|---|---|---|
| `runtimes.allowed` | Language versions. The versions of each language an igloo may use, as versions or patterns such as 3.12.*. | object | `{}` | part by part, each by its own rule | part by part, each by its own rule | hard |
| `runtimes.defaults` | Default language versions. The version of each language picked first in the new-igloo dialog. A suggestion, within the allowed versions. | object | `{}` | the nearest group's | no effect: it is a suggestion | advisory |
| `runtimes.auto_patch` | Patch versions automatically. Whether igloos move to a language's newest patch release on their own. | bool | `true` | on when any grant turns it on | off turns it off | hard |
| `code_quality.profile` | Code-quality profile. The firm's lint and format profile that igloos use, by profile ID. Empty means the firm default. | string | `""` | the nearest group's | no effect: it is a suggestion | hard |
| `code_quality.mode` | Code-quality checks. What the firm's checks do on commit: nothing, warn, or block. A requirement: the strictest value applies. | enum: off, warn, enforce | `"off"` | the strictest; lists add up | makes it stricter, never looser | advisory |
