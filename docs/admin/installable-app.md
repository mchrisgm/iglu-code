# The installable app

Iglu can be installed as an app from Chrome or Edge (spec §29.4). People open Iglu and
choose **Install** in the address bar or the browser menu. It then has its own window and
taskbar or dock icon, and opens at the dashboard.

## What the browser keeps

A service worker keeps only the app shell: the built scripts and styles, the font, the
icons and the offline page. Each release has its own copy, and older copies are deleted
once the new one takes over. The worker never stores API answers, pages with someone's
data, sign-in traffic, or anything from workspaces or hosted sites. Workspaces and sites
are on other origins, and path-mode workspaces under `/w/` are skipped too.

- **Offline**: opening Iglu without a connection to the server shows "You're offline.
  Iglu needs the firm network" with a **Try again** button.
- **New release**: open pages check for a new release when they load and every 30
  minutes. When there is one, they show "A new version of Iglu is available" with
  **Reload**. **Later** hides it until the next page load.
- **Sign-out**: signing out deletes the cached shell and removes the worker, as well as
  ending the session.

There are no push notifications. Notifications stay in the app (§22).

## Requirements

Browsers only install apps and run service workers over HTTPS, or on `localhost`.
Iglu's main origin is HTTPS in every deployment (`IGLU_BASE_URL`). Firms that switch
service workers off by browser policy keep the normal web app, without install or the
offline page.
