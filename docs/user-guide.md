# Iglu user guide

This guide is what the help panel (the **?** in the top bar) shows. Each section names the
pages it is about in a `routes` comment, so the panel opens at the section for the page you
are on. Keep sections short and in plain words: they are read in a narrow panel.

## Your dashboard
<!-- routes: / -->

The Dashboard lists your igloos. An igloo is your own workspace: a small computer with your
tools, your repositories and the data you may use.

- **New igloo** makes one. Pick a template, give it a name, and choose its size within
  what your access allows. It can start from repositories you clone, a blank workspace, or
  a new project (with a new repository named by your firm's rules, or repositories you
  already have), which it makes first and then carries on with. For a repository you can
  also give a ref (a commit, a tag, or for example `refs/pull/12/head`) to check out; a
  large clone shows how far it has got.
- **Open** takes you into a running igloo in your browser: VS Code, JupyterLab, RStudio or
  the terminal, as your access allows.
- **Finish** saves your files and installed tools and stops the igloo, so it costs nothing
  while you are away. **Resume** brings it back exactly as you left it.
- A badge on each card says what the igloo is doing. A **Practice** badge marks a practice
  igloo from a tutorial: it is deleted a day after it was made.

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

VS Code and JupyterLab in your igloo have an **Iglu** panel with the same things: your data
sources with ready snippets and **Test connection**, the ports your apps listen on, your
sites, your required tutorials and Help. Anything that changes something, such as naming a
port or asking for data, opens this site so you confirm it here.

## Learn
<!-- routes: /learn -->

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
for each setting, what you may choose and why. A lock means a setting is beyond your access:
**Request access** asks the people who can grant it.

## Requests and reviews
<!-- routes: /requests /reviews -->

**Requests** holds what people in your groups have asked for, for you to approve or refuse.
**Reviews** holds the access reviews you owe: confirm who should keep their access, and
remove the rest.

## Notifications
<!-- routes: /notifications -->

Iglu tells you here when something needs you or has changed: a decision on your request, an
igloo about to reach its lifetime, a template update. Choose which kinds you hear about at
the bottom of the page.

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

## Keyboard shortcuts
<!-- routes: -->

- **Ctrl+K** (or **Cmd+K** on a Mac) searches Iglu and runs actions.
- **?** opens this help.
- **Esc** closes a dialog or panel.
- **Tab** and **Shift+Tab** move between controls; every action works from the keyboard.
