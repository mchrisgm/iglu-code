# Iglu spec: AI assistants that work like their person

An extension of the build prompt, §26.4 above all. Sections 34 to 43 are in
[spec-without-entra.md](spec-without-entra.md). Asked for on 25 December 2026:

> I should be able to point an LLM via MCP to an Iglu server and it can set up, use, code in and
> distribute the igloos, just like a user. With a company sign-in the MCP should have the same access
> as the person prompting the LLM, and in home mode access to everything.

§26.4 gave an assistant thirteen tools through the `iglu` command on the person's computer. None of
them read a file or ran a command. This part replaces that limit for people whose policies say
`ai.mcp: full`. What §26.4 says of `read` and `actions` stays.

## 50. The server's own MCP address

- `<base URL>/mcp` speaks the Model Context Protocol over Streamable HTTP. An assistant needs only
  that address. `iglu mcp` stays, and offers the same tools.
- It is stateless, so any Iglu server behind the load balancer answers. It serves protocol revision
  2026-07-28 and the older ones that assistants still speak.
- It takes bearer tokens only, never the session cookie. A request with an `Origin` other than Iglu's
  own gets 403.
- Without a token it answers 401 and names its metadata, which is how an assistant finds the sign-in.

## 51. Connecting an assistant

### 51.1 Sign-in in the browser

- Iglu is the OAuth 2.1 authorization server for its own address: metadata under `/.well-known/`,
  registration, authorization code with PKCE (S256), refresh tokens that work once, and revocation.
- The browser opens `/connect`. The person signs in to Iglu as usual, then sees the assistant's name,
  where the answer goes and what it may do. Every right that their policies allow is ticked, and they
  can untick each. Nothing is given before they press Connect.
- The name is the assistant's own word, and the page says so. An assistant on the person's computer
  is named as such.
- Redirect addresses are compared exactly, apart from the port of a loopback address. They are HTTPS
  or loopback.
- An access token lasts 12 hours and a connection 30 days. A refresh token used twice ends it.
- The break-glass account cannot connect one.

### 51.2 A key

For an assistant that has no browser sign-in, or that refuses plain HTTP at home: a key, made in
Profile, shown once, and sent as a bearer token. It has a name, the same rights to tick and an end of
at most 365 days.

### 51.3 Ending it

Profile lists every connection with its rights, its address and when it was last used, and
disconnects each. Suspension and "sign out everywhere" end them all.

## 52. What it may do

- **The policy field `ai.mcp` gets `full`**: everything the person may do. The default stays `off`.
  Home mode starts at `full`.
- **Rights of a connection**: `mcp` (what `read` and `actions` allow), `mcp:work` (make, change and
  delete igloos, work in them, and share and publish), and `mcp:admin` (the person's admin roles).
  An assistant may do what both its rights and the policies allow. Policies are read on every call.
- **It is the person.** Each call runs the code of the web app as that person, so entitlements,
  quotas, information barriers, approvals, freezes and rate limits hold as they do in the browser.
- **Admin rights need the person.** They count with `mcp:admin` only. An admin change needs a recent
  sign-in, as in the browser: when it is too long ago, the assistant is told so, and the person
  confirms in Profile. After the lifetime of an admin session the admin rights rest until then.
- **Never open to an assistant**: signing in and out, linking accounts, SSH keys, approving devices
  and assistants, and making keys or tokens. These would outlive the connection.
- **Audited** as `mcp.call` with the tool, its masked arguments and the result. What a call changes is
  audited as ever, with `client: mcp`.

## 53. The tools at `full`

- The tools of §26.4. Those that end nobody's work and reach nobody else act at once.
- `igloo_options` and `create_igloo`.
- `list_files`, `read_file`, `write_file` and `edit_file` in the dev user's home.
- `run_command` runs a shell line as the dev user in the work folder and waits for its end, for a time.
  `command_output` reads one that goes on, and `stop_command` ends it. A command has at most an hour;
  longer work is a job.
- `find_operations`, `describe_operation` and `call_operation` reach every other operation of Iglu's
  API that the person may use: sites, sharing, transfer, templates, projects, jobs, admin and the rest.
- **A change that is hard to take back or that reaches others takes two calls**, the first of which
  shows what would happen: `finish_igloo`, `request_access` and every change with `call_operation`.
- **Files and commands need `features.file_download: on`** in the igloo. What an assistant reads goes to
  its AI service, so it is a download that nobody approved.
- Output has the igloo's secrets and token shapes masked. With command audit on, a command is recorded
  as one typed in a terminal is.
- They count as use of the igloo, so it does not stop as idle meanwhile.
- Linux igloos only.

## 54. Pages

- `/connect`: asking, connected, refused, and what to do when the policies say no or the request is
  not one Iglu can answer.
- Profile, "AI assistants": the address with setup for common assistants, connections, keys, and what
  assistants did.

## 55. Left out

- **Client ID metadata documents.** Iglu would fetch an address that an unknown caller names, and many
  installations have no way out to the internet. Registration does the same without a request.
- **Files over 128 KB and binary files.** `run_command` moves them inside the igloo.
- **Files and commands in Windows igloos.** An assistant can make one, start and stop it and run saved
  jobs in it.
