# Iglu user guide

This guide is what the help panel (the **?** in the top bar) shows. Each section names the
pages it is about in a `routes` comment, so the panel opens at the section for the page you
are on. A `for` comment marks one that only a company or only a home sees. Keep sections short and in plain words: they are read in a narrow panel.

Dates and times show in your firm's display time zone. One within a week of now shows how
far off it is ("in 3 hours"); point at it for the full date and time.

## Your dashboard
<!-- routes: / -->

**Quick start** opens New igloo already filled in: **Python notebook** for data work, **Code
workspace** for writing code. Your answer to "What will you mostly do?" decides which comes first,
and, if your firm has not set one, whether your igloos open in JupyterLab or VS Code. **Open a PR to
review** is there if you may [open pull requests in igloos](#pull-requests).

The Dashboard lists your igloos. An igloo is your own workspace: a small computer with your
tools, your repositories and the data you may use.

- Cards are sorted under **Running**, **Saved**, **Archived** and **Quarantined**. Above them,
  Iglu says what waits for you: approvals to decide and your next access review. **This month
  so far** is what your igloos have cost, and a notice says when your team's budget runs low.
- A card shows its sites, the data attached to it, when it would stop for being idle, and a red
  dot with the count when its template has critical or high vulnerabilities.
- **More** holds **Patch now**, **Refresh secrets**, **Duplicate**, **Transfer**, **Export**,
  **Save as team template**, **Reset** (back to how the igloo was first set up, after you confirm) and **Delete**.
- **New igloo** makes one. Pick a template, give it a name, and choose its size within
  what your access allows. If you may use both a **container** and a **virtual machine**, choose
  under **Kind**: a container suits most work, and a virtual machine is for Docker, kernel modules and
  programs that should go on after a break. A [Windows virtual machine](#a-windows-igloo) is for programs that need Windows. It can start from repositories you clone, a blank workspace, or
  a new project (with a new repository named by your firm's rules, or repositories you
  already have), which it makes first and then carries on with. For a repository you can
  also give a ref (a commit, a tag, or for example `refs/pull/12/head`) to check out; a
  large clone shows how far it has got.
- **GPU**, in the same dialog, offers the graphics cards you may use with the template you picked, and how many
  are free. The igloo has its card while it runs. **Finish** when you are done, so that the next person can have
  it. If none is free, your igloo waits its turn. On a shared card, keep to your share of its memory: Iglu warns
  you if you use more, and saves and stops the igloo 10 minutes later.
- **Open** takes you into a running igloo in your browser: VS Code, JupyterLab, RStudio or
  the terminal, as your access allows, or the desktop of a Windows igloo.
- **Finish** saves your files and installed tools and stops the igloo, so it costs nothing
  while you are away. **Resume** brings it back exactly as you left it. Running programs stop, unless
  the igloo is a virtual machine and its card says **Saved with programs running**.
- An igloo you leave saved for a while, two weeks unless your firm chose otherwise, may move to the
  **archive**. You are told three days before. Its files are kept, but not its save points and backups,
  and **Resume** then takes a few minutes. Its card says when the archive is deleted, and you are
  warned 14 days and 3 days before that. After that its files are gone.
- A badge on each card says what the igloo is doing. A **Practice** badge marks a practice
  igloo from a tutorial: it is deleted a day after it was made. A **PR #12** badge marks an igloo
  for a [pull request](#pull-requests) and links to it.

### A copy of an igloo

**Duplicate**, under **More** on an igloo's card, makes a second igloo with the same files. If your
access asks for an approval, say why you need the copy; you get a notice when someone has decided,
and a yes is good for one copy within a week.

1. Choose what to copy: the igloo as it is now, or one of its save points.
2. A running igloo is copied while it runs. Its pages wait until the copy is made. Tick **Stop** if a database
   or a build is busy in it: a copy of a stopped igloo is always clean.
3. Look at the settings. They start as those of the original, within what your access allows now.
4. Pick the data the copy needs. It starts without any.

The copy has everything in the home folder, and secrets of its own. It has no shares or hosted
sites, and its jobs, if you copy them, are off until you turn them on.

### An igloo as a template for your team

If you set up an igloo that colleagues could start from, you can save it as a **team template**, where your
access allows it.

1. Take passwords and keys out of your scripts and notebooks. Iglu can't find those.
2. Stop or save the igloo, then choose **Save as team template** under **More**.
3. Give it a name, choose the group it belongs to and any others that may use it, and say what is in it.
4. Tick **Keep the work folder** only if your files should go along. They are removed otherwise.

Iglu works on a copy, so your igloo stays as it is. From the copy it removes your keys, sign-ins, history, dotfiles and editor
settings. An owner of each group then looks at it, and you get a notice when they have decided. To
publish a newer version later, do the same and choose the template under **Save it as**.

### Giving an igloo to someone else

**Transfer**, under **More** on an igloo's card, offers the igloo to a colleague. If your access does not let
you, an admin can do it for you.

1. Look at the work that is not pushed yet, if Iglu lists any. It goes along, and you can't get at it afterwards.
2. Find your colleague and read what changes for them: repositories they can't open, settings they may not
   have, and the data, jobs and sites that don't go along.
3. Add a message if you like, and choose **Offer igloo**.

They have 7 days to accept. Until then the igloo is yours and you can withdraw the offer from your Dashboard.
Everything on its disk goes along, so take out what they should not have, such as keys in your home folder.

When someone offers you an igloo, it shows on your Dashboard and under **Approvals**. Choose **Answer** to
read the message and the same list, then **Accept igloo** or **Decline**. If you accept, Iglu saves and stops
it first, which can take a few minutes. Then it is yours: attach your own data sources, choose your secrets
and start it.

## An igloo's page
<!-- routes: /igloos/* -->

While your igloo is running, **Clone a repository** on its page copies another repository
into it, with your own access.

Each igloo has its own page with tabs: its live use of CPU, memory and disk, its apps,
settings, save points and backups, attached data, hosted sites and its events.
Deleting an igloo deletes its save points and backups too.

- **Save points** are named copies of the igloo you can go back to.
- **Data** attaches the data sources you may use. Iglu connects for you, so no password goes
  in your code.
- **Hosting** shares a dashboard or app from the igloo with exactly the people you choose.
- **Downloads** takes files out of the igloo, if your access allows it.

To share something you run in the igloo:

1. Start your app, then open **Hosting**. Iglu lists what is running: choose **Name it** beside
   your app, or **Host a folder** for files.
2. Give it a short name. That becomes its web address.
3. Under **Who can open it**, choose the people or groups. Nobody else can tell that it exists.
   For a private site of an igloo in a project, tick **Include project collaborators** to let them open it too.
4. **Host it**, then copy the address from the site's page. It works on the firm's network
   only.

To let a colleague read your files, choose **Share…** under **Sharing** on the igloo's page, if your
firm allows it. Find the person by name, choose for how many days, and add a message if you like.

- They can read the files in your work folder and its last commits, while the igloo runs. They
  cannot change, run or download anything.
- `.git` folders, `.env` files, and names your firm keeps back, such as keys and password files, are
  not shown. A password inside another file is, so look before you share.
- The list shows when each person last opened a file. **Stop sharing** ends it at once.

To let colleagues watch you work, or work in the igloo with you, choose **Invite to session** under **Working together**
while it runs, if your firm allows it. Choose who, for how long, and what they may do:

- **Watch**: they see your files, notebooks and what you do in VS Code. They change nothing.
- **Pair**: they edit with you. If your firm allows it, they also get a terminal of their own and can run notebook cells.

They get a notice with a link, and use your apps under their own names. Every app shows who is there. VS Code and a Windows
desktop show them something only while you have them open too. You can change what someone may do, take them out or end the
session at any time. What they changed stays in your igloo. They can take nothing out of it, but what they see they can copy
by hand, and in a terminal they can read every file.

Your firm's support staff can look at an igloo to help its owner, for two hours at most. You get a
notice with who it is and why.

VS Code and JupyterLab in your igloo have an **Iglu** panel with the same things: your data
sources with ready snippets and **Test connection**, the ports your apps listen on, your
sites, your required tutorials and Help. Anything that changes something, such as naming a
port or asking for data, opens this site so you confirm it here.

## A Windows igloo
<!-- routes: -->

A Windows igloo is a computer with Windows in your firm's data centre, for programs that run nowhere else. **Open** shows
its desktop in a browser tab. You are signed in already.

- **Your work** belongs in your user folder, `C:\Users\iglu`, with your repositories in `work`. **Start here** on the
  desktop explains the rest.
- **Copy and paste** works for text. If your browser does not allow it, use **Clipboard** above the desktop.
- **Files** go in when you drop them on the tab or choose **Files** above the desktop. They arrive on the drive
  **Iglu**. To take one out, copy it to the folder `Download` there. The drive is emptied when you close the desktop.
- **Your data** is in Excel under **Get Data → From Other Sources → From ODBC**, by names that start with `IGLU_`. Network
  drives have letters. Attach both on the igloo's page.
- Closing the tab leaves your programs running. **Finish** saves the igloo and stops Windows, so save your documents first.

If your firm allows a terminal, **Open** offers one as well: PowerShell in a browser tab, in your folder `work`. A program with a
window opens only on the desktop.

If copying or files do not work, your firm does not allow them.

Jobs and hosted sites work as in any other igloo. For a script, choose `powershell` as the program and give it the arguments `-File` and
the script's name. Folders are inside `C:\Users\iglu\work`.

## Jobs
<!-- routes: /jobs -->

A job runs a command or a notebook in one of your igloos without your browser open: when you ask, or
on a schedule. Make one on the igloo's **Jobs** tab. **My jobs** lists the jobs of all your igloos,
the soonest first.

1. Choose **New job** and give it a name.
2. Choose **A command** and fill in the program and each of its arguments, or **A notebook** and its
   parameters. The command is not a shell line, so quotes and `$` stay as you type them. For a pipe
   or a redirect, put the lines in a script and run that.
3. To repeat it, tick **Run it on a schedule** and pick a preset, or write your own cron line. Iglu
   shows the next five times before you save.
4. Choose how long it may run, what the igloo does afterwards, and when you hear about it.

- A saved igloo starts for its job. With **Return the igloo to how it was**, it is saved again
  when its last job ends, unless you used it meanwhile.
- If Iglu could not start a run on time, it starts late, once, within the time your firm sets
  (normally an hour). Later than that, the run is listed as skipped, with the reason.
- Open a job to see its runs, how each one went, its log and the files it made. The log stays in
  the igloo, so start the igloo to read it.
- Don't put passwords in arguments or variables. The igloo's own secrets are there for the job.
- **Finish** asks what to do while jobs run: keep the igloo running until they end, or stop them.

A job can reach only what its igloo can: the same network, data and secrets.

## What your igloos cost
<!-- routes: /usage -->

**Usage** in the top bar shows what your igloos used and cost, this month and in the six months
before, for each igloo and each part of the price.

- A running igloo is charged for its cores and memory. A saved one is charged only for what it
  stores, so **Finish** when you are done for the day.
- The new-igloo dialog estimates the cost of a month at the size you choose. It is an estimate:
  the real figure follows the hours the igloo runs.
- If your firm allows it, you choose there which of your teams pays (**Billed to**). You can change
  it later under **Edit settings**, while the igloo is saved or stopped.
- If you own a group, **My teams** shows what is billed to it and to the groups below it. The
  group's **Budget** tab shows how much of the month's money is left, and **Ask for a top-up**
  there asks finance for more.

When a team's budget is used up, your firm may stop new starts until the next month. Iglu then
says so when you press Start or Resume. Your files are safe meanwhile, and a running igloo carries
on unless your firm has chosen to save those too.

## A site's page
<!-- routes: /sites/* -->

A site is an app or a folder from one of your igloos, under a web address of its own. Its page
shows the address, who may open it, who did, and the latest requests.

- **Pause** takes it offline without giving up its name, and **Resume** brings it back.
- **Publish** copies a folder's current files. The copy stays online while your igloo sleeps,
  and you can go back to an earlier version. If your downloads need approval, the button says
  **Ask to publish…**: give a reason, and the copy goes online once an approver agrees.
- **Revoke** ends it for good.

A site that runs from your igloo needs the igloo to be running.

## Repos
<!-- routes: /repos -->

**Repos** lists what you may clone, with a tab for **Azure DevOps** and one for **GitHub**.

- Search by name, or show only the ones you can push to.
- **Branches** shows a repository's branches.
- **Open in new igloo** starts the New igloo dialog with that repository (and branch) chosen.
- **Clone into…** clones it into one of your running igloos.
- If a tab says to sign in, link that account on your profile. **Refresh** asks the providers
  again; otherwise the list is kept for five minutes.
- **Trusted repo config** marks a repository whose own setup file Iglu uses.
- **Pull requests** shows the open ones, with their branches and checks.

### Pull requests

To try out a pull request, find it under **Pull requests** and choose **Open PR in igloo**. The New
igloo dialog opens with the pull request fixed and a smaller size than usual, which you can change.
The igloo starts with its branch checked out as `pr-12` (for number 12). If the branch is in the same
repository and you may push to it, `git push` adds your commits to the pull request.

These igloos have a limit of their own, so they take no place among your other igloos.

- When someone adds commits, the card says so. **Update to latest** brings them in. If the igloo holds
  work of yours that is not pushed, Iglu lists it and asks before it throws any away.
- When the pull request is merged or closed, Iglu saves and stops the igloo, sends you a notice, and
  deletes the igloo a day later (your firm may have set another time). The card says when.
- **Keep** makes it a normal igloo, if you have room for one more.
- An igloo with work that is not pushed is never deleted this way. Keep it, or delete it yourself.

Pull requests from another repository (a fork) are listed, and your firm decides whether they can be
opened. Read such code before you run it.

### A repository's own setup

A team can put a file named `.iglu.yml` at the root of its repository, so that everyone's igloo
starts the same way. When your firm trusts the repository, the New igloo dialog fills itself in from the
file and marks each choice "Settings suggested by this repo". You can change any of them, or untick
**Use this repository's .iglu.yml**. Open **Runs … setup steps** to read the commands first: they
run in your igloo, with your access.

```yaml
version: 1
template: python-data
size: { cores: 2, memory_mb: 4096, disk_gb: 20 }
runtimes: { python: "3.12" }
extensions: [ms-python.python]
env: { APP_ENV: dev }            # never a secret
setup:
  - name: Install dependencies
    run: ["uv", "sync"]          # a program and its arguments, not a shell line
    timeout_minutes: 15
sites:
  - { label: Dashboard, port: 8501, start: ["streamlit", "run", "app.py", "--server.port", "8501"] }
jobs:
  - name: Nightly refresh
    run: ["python", "scripts/refresh.py"]
```

The file can also ask for egress sets (`network`), package profiles (`packages`), data sources
(`data`), AI providers (`ai_providers`) and secrets by name (`secrets`). **Export settings** on an
igloo's page writes such a file from an igloo you like.

- The dialog follows the steps after the clone, and the igloo's page keeps them under **Setup** with
  what each one printed, for 30 days. You can open the igloo while they run.
- If a step fails, the igloo runs on without the rest. Read its output, put it right, commit the
  change if it is in `.iglu.yml`, pull it into the igloo, and choose **Retry setup**.
- Suggested sites are on the **Hosting** tab and suggested jobs on the **Jobs** tab. Nothing is
  shared or scheduled until you add it.
- What your policies do not allow is listed as "Requested by repo, not available to you", with a way
  to ask for it.

A repository without the file but with a `.devcontainer/devcontainer.json` works too: Iglu takes its
extensions, `postCreateCommand` and `forwardPorts`, and says which other keys it ignores.

In a Windows igloo the steps run in Windows. A command that starts a program, such as `uv` or `npm`, works in both kinds of igloo, and a shell script on Linux alone.

## Team templates
<!-- routes: /team-templates -->
<!-- for: company -->

**Team templates** lists the templates that colleagues made for your groups, and how far your own are. To
start from one, choose **New igloo** and look under **Team templates** in the dialog. If it says that you can't make
igloos from it now, its version is blocked or your access lacks the official template it is based on.

If you own a group, you look after its templates here. Before you **Approve** one, look at who made it, what was
removed, which packages are new and what the scan found. Then you can **Edit** it, **Deprecate** or **Block** a version, or
**Delete** it. Igloos made from it stay.

## Shared with me
<!-- routes: /shared /shared/* /sessions/* -->
<!-- for: company -->

**Shared with me** lists what other people let you see, with who owns each.

- **Igloos** are work folders you may read. Open one to browse its files, or choose **Commits** for
  the last 20 commits of a repository in it. You cannot change, run or download anything, and the
  owner can see when you last opened a file. A file over 2 MB shows only its beginning, and one
  that is not text shows only its size and date.
- If the igloo is saved, its owner must start it first. Some firms let your visit start it, which
  takes a minute or two.
- **Sites** are apps and folders others host. Search finds them too.
- **Sessions** are igloos you are invited into right now. **Join** one to open the owner's apps under your own name, and
  **Leave session** when you are done; you can come back until your time ends. If a notebook asks for a kernel and you may not run code,
  choose **No Kernel**.

A share ends on the day its owner chose, or when they stop it.

## Projects
<!-- routes: /projects /projects/* -->

A project keeps the repositories, igloos and sites of one piece of work together, and says who
works on it.

- **New project** can make a new repository for you, named by your firm's rules and with
  starter files, or use repositories you already have.
- **Guided samples.** Choose **Analyst sample** or **Developer sample** as the starter to learn by
  doing: open the new repository in an igloo and follow its README. It is the "Run a sample" step
  of Getting started.
- **New repository**, on the project's page, makes another repository for a project that
  exists, with the same choices. Finish any setup that is still waiting first: that of a
  main branch your firm protects waits for the repository's first commit.
- **Branch protection.** Your firm may protect the main branch of new repositories. It starts
  after the first commit, and from then on changes go in by pull request if the firm asks for that.
  The project page says so, and warns when the branch could not be protected.
- **Collaborators** see the project and can make igloos for it. Each repository still decides
  for itself who may open it, so ask its owner if a colleague cannot.
- **Edit** changes the project's name, description or group. Its address and its repositories
  keep the names they have.
- **Change owner** gives the project to someone else. You stay as a collaborator.
- **Archive project** takes it off your list. Its repositories and igloos stay as they are.

## Downloads
<!-- routes: /downloads -->

Files leave an igloo only where your access allows it. Where they need approval:

1. Open the igloo's **Downloads** tab, choose up to 20 files and say why you need them.
2. Iglu checks them for passwords, for data your firm looks for, and for file types that may
   not leave. If something is found, it tells you what.
3. Someone at your firm looks at the request. You get a notice when they have decided.
4. Download the files from this page. The link works for a short time and a set number of
   times, and only while you are signed in.

Ask for the smallest set of files that does the job: it is quicker to approve.

**The whole work folder.** To take everything, start the igloo, choose **More → Export** on its card and say
why. Leave `node_modules`, `.venv` and `__pycache__` ticked unless someone needs them. Iglu packs the folder into
one `.tar.zst` file and shows here how far it has got. Files that may not leave are left out, and this page
names them. An approver then looks at the list of files. The archive can be downloaded once. To unpack
it, use `tar --zstd -xf <file>`.

## My approvals
<!-- routes: /approvals -->
<!-- for: company -->

**Approvals** appears at the top when something waits for you: a request for more access, for
a data source, to take files out of an igloo or duplicate one, to share a [team template](#team-templates), a change to your firm's settings, or two people
asking to work across an information barrier. An igloo that someone [offers you](#giving-an-igloo-to-someone-else)
is there too. The oldest is first. Open one to decide it.

## Approving downloads
<!-- routes: /approvals/downloads /approvals/downloads/* -->
<!-- for: company -->

People ask to take files out of their igloos, or to [duplicate one](#a-copy-of-an-igloo). Open a
request to see the files, the reason, what the checks found and a preview, then **Approve** or **Reject**. Say why when you
reject. Think about where the files are going as well as what is in them. You cannot decide
your own request, and some need two people.

## Learn
<!-- routes: /learn /learn/* -->

Learn lists the tutorials offered to you. Each one walks you through Iglu itself in a panel
beside the real page, and moves on when you actually do each step. Your place is saved, so
you can pause, close the browser and come back.

Some tutorials offer a **practice igloo**: a small igloo with no network and fictional
market data, so you never learn on your real work. It counts against none of your limits.

The first few times you open a feature, a small **New to this?** note offers its tutorial.
Close it and that feature stops asking; turn the notes off altogether under Profile →
Learning. What's new on the Dashboard has **Show me** where a new feature has a tutorial.

**In your igloo** lists the tutorials that run inside your editors: the **Get started in
your igloo** walkthrough in VS Code (Help → Welcome), and the notebooks or R Markdown files
in the `tutorials` folder of JupyterLab and RStudio. That folder is written afresh each time
the igloo starts, so save a copy in `work` to change one. Steps tick on Learn as you do them
in the editor.

## Your profile
<!-- routes: /profile -->

Your profile shows who Iglu knows you as, the accounts you have linked, your groups and,
for each setting, what you may choose and why. A lock means a setting is beyond your access.
Linking or unlinking an account asks you to sign in again when your last sign-in is not recent.

To ask for something that is locked:

1. Choose **Request access** beside the lock, here or in the new-igloo dialog.
2. Say why you need it and for how many days.
3. The people who can grant it get your request. You are told when they decide, and can see it
   under **Your access requests**, or withdraw it there.

What you are given ends by itself on its last day. For a data source, ask in the igloo's
**Data** tab or the new-igloo dialog; its owner decides.

**Command line** lists the computers signed in with the `iglu` command, with a button to sign
each one out.

**AI assistants** connects [your AI assistant](#your-ai-assistant) to Iglu, and shows what it did for
you.

**SSH keys** lets [your own editor or terminal](#your-own-editor-or-terminal) into your igloos.

**Editor settings** and **Dotfiles** bring [your own setup](#your-editor-settings-and-dotfiles) into
each new igloo.

## The iglu command
<!-- routes: /device -->

`iglu` runs on your own computer and brings an igloo's ports and your sites to it. It works
where your profile has **Local forwarding** on.

1. Download it from the link under **Profile → Command line**, unpack it, and put it in a folder
   on your `PATH`.
2. Run `iglu login` with your Iglu address, such as `iglu login https://iglu.firm.example`.
3. Your browser opens and shows a code. Check that it is the one in your terminal, then choose
   **Approve sign-in**. Refuse a code you did not ask for: someone else may be trying to sign
   in as you.

| Command | What it does |
|---|---|
| `iglu ls` | Lists your igloos and their sites |
| `iglu start my-igloo` | Starts an igloo and waits until it runs |
| `iglu forward my-igloo 8501` | Opens port 8501 of the igloo at `http://localhost:8501`. Add `:9000` for another port here |
| `iglu up` | Opens each of your sites at its name, such as `http://myriskapp.localhost:7700` |
| `iglu open myriskapp` | Opens the site's own address in your browser |
| `iglu hosts` | Prints lines for your hosts file, for programs that do not know `.localhost` names |
| `iglu login --mcp` | Signs in so that [your AI assistant](#your-ai-assistant) can use Iglu too |
| `iglu logout` | Signs this computer out |

`forward` and `up` run until you press Ctrl+C, and connect again by themselves when the network
comes back. Only programs on your computer can use what they open. While one is running, your
igloo counts as in use only when something passes through.

## Your AI assistant
<!-- routes: /connect -->

You can connect an AI assistant, such as Claude Code, Codex or VS Code's agents, to Iglu. It then
works there as you: it can make an igloo, write and run code in it, publish a site and share your
work, without you opening Iglu. Your profile says how much of that your policies allow, under
**AI assistants**.

**What the assistant reads goes to the AI service it uses.** That can include your files and the
output of commands. Iglu masks passwords and tokens it recognises, not every one there can be.

1. Open **Profile → AI assistants** and choose your assistant. Iglu shows the line or the settings
   it needs, with this Iglu's address in them.
2. Your browser opens Iglu and says which assistant asks. Continue only if you started this yourself.
   The name is the assistant's own word.
3. Untick what it should not do. **Make, change and delete igloos** covers code, sites and sharing. If
   you are an admin, **Use your admin access** is a tick of its own.
4. Choose **Connect**, and go back to your assistant.

Then ask for what you want: "make me a small Python igloo, write a page that shows today's date, and
publish it for my team". Before a change that reaches other people or is hard to undo, Iglu gives the
assistant a preview to show you. Read it before you agree. If your assistant asks you before it uses
a tool, keep that on for the tools that change something.

A connection lasts 30 days. **Disconnect** on your profile ends one at once, and **What they did**
lists the calls of the last 30 days. If an assistant says that admin access rests, choose **Confirm
admin access** beside it, which can ask you to sign in again.

**For an assistant without a browser**, such as one on a server, choose **Make a key** and put the key
in its settings. Iglu shows it once. Whoever has it can use Iglu as you, so give it only the rights it
needs and disconnect it when it is no longer used.

**For one that starts a program instead**, such as Claude Desktop, [install the `iglu`
command](#the-iglu-command) and run `iglu login --mcp` with your Iglu address, even if the computer is
signed in already. The command prints what to add to the assistant's settings file. Quit Claude
Desktop and open it again after that: closing its window leaves it running.

An assistant can never sign in for you, add SSH keys, or make keys and approve other assistants. In an
igloo whose files may not be downloaded freely it can read no files and run no commands.

## Your own editor or terminal

Your own VS Code or terminal can work in a running igloo over SSH. It works where your
profile has **Local editor** on, and it needs **File upload** and **File download** on too.

1. Open the igloo's settings and turn on **Local editor**.
2. On your computer, run `ssh-keygen -t ed25519` if you have no key yet.
3. Under **Profile → SSH keys**, choose **Add key** and paste the file that ends in `.pub`.
   Never paste the other file: it is the secret half, and Iglu does not need it.
4. Copy the lines under **Connect** to the two files they name.
5. Run `ssh iglu-my-igloo`, or in VS Code choose **Remote-SSH: Connect to Host** and pick the
   igloo.

In a Windows igloo you get PowerShell, in `C:\Users\iglu`. VS Code asks which system the igloo has: choose **Windows**.

`scp` and `sftp` work with the same name. `ssh -L 8501:localhost:8501 iglu-my-igloo` opens a
port of the igloo on your computer, for the ports your policy allows.

If VS Code connects but cannot open a window, its server is on a port that your policy does not
allow. Add this to your VS Code settings, with your igloo's name and ports from
**Profile → Site ports**:

```json
"remote.SSH.serverPickPortsFromRange": { "iglu-my-igloo": "8000-8999" }
```

When Iglu refuses a connection, the line above `Permission denied` that starts with `Iglu:` says
why. A key opens your igloos until it expires, one year at most. If you lose a computer,
remove its key: its connections close within seconds.

## Your editor settings and dotfiles

Where your profile has **Settings sync** on, Iglu saves your VS Code settings, keyboard shortcuts,
snippets and list of extensions from your igloos: every 30 minutes while one runs, and when you
finish work. Your next new igloo starts with them. The igloos you already have keep the settings
they have.

**Profile → Editor settings** shows what is saved. Iglu keeps the last five versions:

- To go back, pick an earlier version and choose **Start new igloos with this version**.
- To remove everything, choose **Clear synced settings**.

An igloo may not allow every extension. Its page says under **Events** which ones were skipped by
policy. Keep passwords and tokens out of your settings: they go into every igloo you make.

Where your profile has **Dotfiles** on, you can also have your shell set up:

1. Under **Profile → Dotfiles**, choose **Choose a repository** and pick one you can clone.
2. Name its script, or leave `install.sh`.

Each igloo you make from then on clones it to `~/.dotfiles` and runs the script as you, for five
minutes at most. Without that script, it links `.bashrc`, `.gitconfig`, `.vimrc` and `.tmux.conf`
from the repository. A Windows igloo runs the script of the same name that ends in `.ps1`, if you have one, and otherwise yours in Git's
Bash. The igloo's **Events** show what the script printed. If it failed, fix it and
run `~/.dotfiles/install.sh` again in the terminal.

## My data
<!-- routes: /my-data -->

My data shows what Iglu holds about you, what is recorded on your igloos, and how long each
thing is kept. You can download it, except the commands typed in your terminals: ask for those
as below. For anything else, such as having it corrected or removed, ask whoever handles privacy
at your firm.

### When your commands are recorded

Your firm can have the commands typed in an igloo's terminals recorded. You always see it: the
new-igloo dialog says so and which policy asks for it, and so do the igloo's page, the status bar
of VS Code and JupyterLab, and a line at the top of each new terminal.

- Recorded are the command, the time, the folder and whether it worked. What it printed is not,
  nor what you type into another program.
- Passwords and tokens are hidden where Iglu recognises them. It does not recognise all of them,
  so give your igloo its **Secrets** when you make it, and keep them out of your commands.
- Only command auditors can read them, and each time they have to give a reason, which goes in the
  audit log. Admins cannot read them.

In a Windows igloo that is what you type in PowerShell, and the **desktop** is recorded too: everything on the screen, but
not your key presses. The dialog and a line above the desktop say so. The same people can play a recording, under
the same rules.

### When Iglu notices something unusual

Iglu looks for things that are out of the ordinary, such as an igloo that seems to be mining,
far more data than you usually move, or a sign-in from somewhere new. It then alerts your
security team, who may ask you about it. For some things, such as a GPU nobody uses, it tells you
first and says what happens next. An igloo that contacts a mining pool is cut off at once: its page
says it is under review.

## Report a problem
<!-- routes: -->
<!-- for: company -->

Choose **Report a problem** on your igloo's page, at the end of this help, or from search. Say what you did,
what you expected and what happened instead.

Iglu gathers some diagnostics and shows them to you first: the igloo's status, settings and events,
the last lines its agent logged, the connections it refused lately, and your browser. They hold no file contents,
secrets or commands. Only what you see there is sent, once you choose **Send report**.

Helpdesk gets it, or your firm's ticketing tool if Iglu is connected to one. Your reports are at the end
of **Requests**, with their ticket, and you get a notice when one is closed.

## Requests and reviews
<!-- routes: /requests /reviews /mock/tickets /mock/scim -->
<!-- for: company -->

**Requests** holds what people in your groups have asked for, for you to approve or refuse, and
your own requests for data and problem reports. A request that your firm decides in its ticketing tool shows
its ticket, and cannot be decided here. In the demo the ticketing tools are simulated: a ticket opens a page
of Iglu's, where you can decide it as anyone. The firm's identity provider has such a page too, for admins who
try out SCIM.
**Reviews** holds the access reviews you owe: confirm who should keep their access, and
remove the rest.

## Notifications
<!-- routes: /notifications -->

Iglu tells you here when something needs you or has changed: a decision on your request, an
igloo about to reach its lifetime, a template update. Choose which kinds you hear about at
the bottom of the page.

## Home settings
<!-- routes: /home-settings /home-settings/* -->
<!-- for: home -->

What you set for your own Iglu, a page for each thing:

- **Features** switches off what you don't use. A change reaches your running igloos within a
  minute. Nothing you made is deleted, so switching a feature on again brings it back.
- **Passcode & devices** changes your passcode, lists the browsers that entered it, and forgets
  the ones you no longer use. A browser that was not used for 180 days is forgotten by itself.
  Forgot the passcode? Run `iglu-admin home passcode` on the server to set a new one.
- **Proxmox** is the server your igloos run on. Iglu tries the address and the token before it
  saves them, then starts again, which takes a few seconds.
- **GitHub** takes a token from GitHub, so that igloos can clone and push your repositories. A
  token ends on its last day; choose **Use another token** when it does.
- **Secure connection** sets up HTTPS with a certificate that Iglu makes, and says how each of
  your devices comes to trust it.
- **Backups** puts everything that Iglu knows into one file, encrypted with a passphrase of yours: as a
  download, or every day into a folder of the server. **Restore from a backup** on the first page of
  a new Iglu brings it back. The files in your igloos are not in it. When Proxmox has lost igloos, this
  page lists them and brings back those that Proxmox has a backup of.
- **Advanced** lists everything else that can be set or looked up, such as templates, network
  drives, package registries and the audit log.

## Administration
<!-- routes: /admin/* -->

The admin pages are where groups, policies, roles, catalogues and settings are kept. What
you see depends on your admin permissions. Every change is audited, and some need a second
person to approve them before they take effect.

## Search
<!-- routes: /search -->

Press **Ctrl+K** (or **Cmd+K** on a Mac), or the Search box at the top, to find your
igloos, projects and their repositories, sites, data sources, people, help and, if you
are an admin, settings and the things you manage. Results only ever include what you are allowed to see. Use the arrow
keys and **Enter** to open a result or run an action such as **New igloo**. Before you
type, your pinned and recent results are listed. **Show all results** opens the search
page, where you can filter by kind and pin up to 20 results.

Search also finds the repositories you can clone, once Iglu has read your list from GitHub or
Azure DevOps in the last few minutes (opening New igloo does that). Choosing one opens New igloo
with it filled in.

## Keyboard shortcuts
<!-- routes: -->

- **Ctrl+K** (or **Cmd+K** on a Mac) searches Iglu and runs actions.
- **?** opens this help.
- **Esc** closes a dialog or panel.
- **Tab** and **Shift+Tab** move between controls; every action works from the keyboard.
