# Which versions work together

Iglu's servers, the agent in each igloo and `iglu-hostd` on each node are upgraded at different
moments (spec §15.4). This page says which versions work together meanwhile.

## The database

The current release and the one before run on the same database. A release only adds to it. What a
release stops using is taken away in a later one, and that migration carries a line that names the
oldest release that still works afterwards, such as `-- contract: v1.6.0`. `iglu-admin upgrade
check` shows it, and refuses to upgrade while a server older than that runs.

An older server starts on a newer database as long as none of the applied migrations names a
release newer than itself. That is why going back needs no restored database.

## Agents

The agent's protocol number says what it can do. It is raised when Iglu starts to need something
older agents do not have, and Iglu works with the current number and the one before.

| Protocol | What it brought | Without it |
|---|---|---|
| 0 | Agents from before protocols were numbered | |
| 1 | The agent replaces itself with a newer one, and installs the editor extensions that came with it | The igloo keeps its agent and extensions until it moves to a newer template version |
| 1 | A copy of the igloo's disk connects as an igloo of its own | The igloo can't be duplicated or exported whole, until it moves to a newer template version |
| 1 | The agent cleans a copy of the igloo for a team template | The igloo can't be saved as a team template, until it moves to a newer template version |
| 1 | Folders such as `node_modules` are left out of an exported work folder | The export has them |
| 1 | The agent says how busy the igloo's graphics card is | The live console and the igloo's page show no use of the card, and an idle one is not noticed |
| 1 | The agent asks for new credentials after its igloo went back to a save point | The igloo does not start after going back to a save point from before its last start |
| 1 | Guests and support staff get an editor and a terminal of their own | Guests can't open VS Code, JupyterLab or a terminal there. Support staff use the owner's, and what they type is recorded as the owner's |
| 1 | The agent of a Windows igloo hands out its log, and looks at locked package settings again | The live console and problem reports say that the log could not be read. Locked settings are written once and not looked at again |
| 1 | A Windows igloo has secrets as files, sign-ins for package registries, and the registries of Maven, Gradle, cargo and R | Those are missing in the igloo. Secrets that are variables arrive |
| 1 | The agent of a Windows igloo answers Iglu's extension in VS Code, and makes an ODBC data source for Oracle | The extension says that the igloo's agent does not answer. An Oracle source has no ODBC name there |
| 1 | A Windows igloo has PowerShell in the browser, and records the commands typed in PowerShell | The igloo has its desktop alone, whose screen is recorded. No typed commands arrive |
| 1 | A Windows igloo takes an editor over SSH, and has settings sync and dotfiles | Iglu refuses the connection and says to move the igloo to the newest template. The igloo's events say that its template is older than settings sync and dotfiles |
| 1 | A Windows igloo runs jobs, hosted sites and tunnels | A job there fails, and its run says to move the igloo to the template's newest version. Sites do not come online, and tunnels do not open |
| 1 | A Windows igloo installs language versions, follows the versions a repository pins, and runs setup steps | A new igloo with a chosen version is not made, and Iglu says that the template must be built again. Pins are not followed. The first setup step fails and says that the template is too old |
| 1 | A Windows igloo checks commits and pushes with the firm's code-quality and secret-scanning rules | Commits there are not checked. The policy's settings have no effect until the template is built again |
| 1 | The copy of a Windows igloo becomes a team template. This needs files that the template brings | Publishing stops, and says that an admin must build the Windows template again |
| 1 | An AI assistant works with files and commands in a Windows igloo | The assistant is told that the igloo's agent is too old for that. It can run saved jobs |
| 1 | The programs of Rust are on PATH, and the agent runs the version of Rust a repository pins | No `cargo` or `rustc` in a terminal. In an igloo with a repository that pins Rust, no repository gets the versions it pins |

Iglu needs protocol 0 or newer today. An igloo whose agent is older than Iglu works with is marked
**Too old** in **Admin → Upgrades**, and features that need a newer agent stay off in it.

A server also works with a newer agent, as happens when the server goes back and the igloos have
the new agent already.

## iglu-hostd

Iglu works with the `iglu-hostd` of its own release and of the release before, because a node gets
the new one while it is in maintenance, after the servers. A newer `iglu-hostd` works with an older
server. The one before looks for a disk of a container in the team template of a Windows igloo, so the template waits for its
owners with a note that it could not be scanned.

## The iglu command

The command people install on their computers warns when it is one minor version behind the server.
It refuses to work when it is older than the server allows, and says where to get the new one
([Command line](admin/command-line.md)).
