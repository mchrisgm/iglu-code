# Ticketing: ServiceNow and Jira

Iglu can make a ticket in ServiceNow or Jira for each request and each problem report, keep the ticket up
to date, and take decisions from it. Admins set it up under **Admin → Integrations**, which needs
`integrations.manage`.

A request never waits for its ticket. When the tool is down, the request shows **Ticket pending** and Iglu goes on
trying.

## Connecting a tool

Choose **New connection**. The secret goes into the secrets store first; the form takes its name.

| Tool | How Iglu signs in | What the form needs |
|---|---|---|
| ServiceNow | OAuth client credentials, or an account and password | Client ID or account, and the secret or password |
| Jira Cloud | OAuth client credentials of a service account, or an account and API token | Client ID and the site's cloud ID, or the account's email address and its token |
| Jira Data Center | Personal access token, or an account and password | The token, or the account and its password |

**Test connection** signs in and says as whom. A changed secret is used within a minute. Connections and
mappings go through [change approval](change-approval.md), and are part of a
[configuration export](config-export.md#ticketing) with the names of their secrets only.

A connection cannot be deleted, because tickets point to it. Switch it off instead: requests are then decided in Iglu.

### ServiceNow

1. Make a user for Iglu that may read and write the tables you choose, and read `task`, `change_request` and
   `sysapproval_approver`. It also needs the right to add attachments, for problem reports.
2. For OAuth, make an OAuth entity for client credentials and give it that user as its **OAuth Application User**. The
   system property `glide.oauth.inbound.client.credential.grant_type.enabled` has to be `true`. This way of signing in
   exists since the Washington DC release.
3. The address is that of your instance, such as `https://firm.service-now.com`.

### Jira

1. Make an account for Iglu that may browse the project, create, edit, comment on and move issues, and add
   attachments.
2. With OAuth on Jira Cloud, the cloud ID of your site is at `https://<your site>.atlassian.net/_edge/tenant_info`.
3. If tickets decide, the account must be allowed to see people's email addresses. Jira Cloud lets people hide theirs. Iglu
   does not take an approval from someone whose address it cannot see, because it could be the person who asked.

## Which requests become tickets

Under **Which requests become tickets**, choose a kind of request: access, data access, downloads, transfers, change
requests, team templates, information barrier crossings, problem reports or collaboration invites. **Preview with a sample request** shows the ticket
that a made-up request would become, and sends nothing.

| Setting | What it means |
|---|---|
| **Create a ticket for each** | Open requests get their tickets too |
| **Table** or **Project key** | Where the ticket goes: a ServiceNow table such as `incident`, or a Jira project such as `OPS` |
| **Category** or **Issue type** | The value ServiceNow's category field stores, or the name of a Jira issue type |
| **Fields** | Each field of the tool, and a template for its value |
| **Decided in** | Iglu, the ticket, or either |
| **Closed state** or **Closed status** | What the ticket becomes when the request is over. Left empty, people close it |
| **Fields set when it is over** | For tools that want a close code or a resolution |

A template is text with names in braces:

| Name | What it becomes |
|---|---|
| `{request.type}`, `{request.summary}`, `{request.justification}`, `{request.id}` | The kind of request, what it asks for, the reason and its id |
| `{requester.name}`, `{requester.upn}` | Who asked |
| `{igloo.name}` | The igloo it is about, if there is one |
| `{source.name}`, `{source.classification}` | The data source and how it is classified, for data requests |
| `{link}` | Its page in Iglu |
| `{outcome}`, `{decided_by}`, `{comment}` | How it ended. Only for the fields set when it is over |

A field that takes an object gets it as JSON, such as `{"name": "High"}` for Jira's priority. Values are sent as plain
text: nothing in a request turns into formatting or a link in the ticket, apart from Iglu's own links.

**ServiceNow stores states as values, often numbers.** Look at the choice list of the table's `state` field and give the
value that your process closes with.

## Who decides

- **Iglu** (the default): people decide in Iglu, and the ticket gets a comment and is closed.
- **The ticket**: nobody can decide in Iglu. The request shows its ticket and leaves everybody's approvals.
  The person who asked can still withdraw, and whoever is offered an igloo can still decline it.
- **Either**: the first decision counts.

A **collaboration invite** becomes a ticket only when the guest is in none of the owner's groups. With **the ticket** the
invitation waits until it is approved, and the owner has a week to use it. Otherwise it goes out at once and the ticket is a
record, because nobody decides invitations in Iglu.

For the last two, say which states mean yes and which mean no. In ServiceNow, name the field that holds them too, usually
`approval`; a state matches by its value or by the words people see. In Jira it is the issue's status. Check these
against your own instance, since firms change them.

Your ticketing tool says who may approve. Iglu checks these rules on top and refuses the decision when one is broken:

- **Nobody decides their own request.** That holds for the person who asked, for both sides of a transfer, and for
  someone whom a role change is about. Iglu finds people by the email address or sign-in name that the tool shows. Someone
  it does not know who has the same name as the person who asked is refused as well.
- **Someone with an account in Iglu has to be active**, and on the same side of every [information barrier](barriers.md)
  as the person who asked.
- **An approval needs an approver.** In ServiceNow that is an approval record on the ticket, in Jira the person who moved the
  issue. A rejection counts without one.

A refused decision gets a comment on the ticket that says why, and shows on the request. Set the ticket back and have
someone else decide. One accepted approver is enough, also where Iglu itself would ask for two: put the
number of approvers into your process in the tool.

Changes to connections and mappings never get a ticket and are always decided in Iglu, so that a broken connection can
be repaired.

## Webhooks

Without a webhook Iglu looks at each ticket that can decide every 2 minutes. With one, it looks at once. Iglu believes nothing
that a webhook says: it only reads the ticket sooner. Every webhook needs a secret in the secrets store, named in the
connection.

- **Jira** sends to `https://<Iglu>/webhooks/jira`. Add a webhook for updated issues and give it the secret. Jira signs
  each message with it.
- **ServiceNow** sends to `https://<Iglu>/webhooks/servicenow`. Make a business rule on the table that calls an outbound REST
  message with the header `X-Iglu-Webhook-Secret` and the body `{"sys_id": "…"}` or `{"number": "…"}`. ServiceNow does not sign its messages,
  so the connection also has to list the addresses they come from.

## Change numbers for emergencies

With `change_requests.require_ticket_ref` on, an [emergency change](change-approval.md#emergency-changes) needs the number
of an open change in ServiceNow. Iglu looks it up in `change_request` in every connection that is on.

## Problem reports

People choose **Report a problem** on an igloo, in the help panel, in search or in their editor. Iglu gathers diagnostics
and shows them before anything is sent:

- the versions of Iglu and the browser;
- the igloo's status, settings and last 50 events;
- the last 200 lines of its agent's log, with secrets masked;
- the last 50 connections that the network proxy refused.

They hold no file contents, commands or output of scripts. Exactly that text is attached to the ticket. People can
report problems about their own igloos and about Iglu itself, and have at most 20 open reports.

Without a ticket for problem reports, helpdesk is notified and finds them under **Admin → Problem reports**. That page has
them all, for everyone whose role gives `igloos.support_access` over the person who reported. Closing a report there closes
its ticket, and a ticket that reaches the closed state closes its report, so choose the state that your team ends with,
such as Resolved.

Diagnostics are deleted after `privacy.retention_platform_logs_days`, and closed reports after
`privacy.retention_downloads_days`.

## When something fails

**Retry queue** on the same page lists the tickets that wait, with what the tool said. Iglu tries again after 30 seconds, then
after longer waits up to 10 minutes, and never gives up. **Try again now** does it at once. The queue names the kind of
request and nothing of what it asks for, since not every admin may read that. The metric
[`iglu_ticket_queue_length`](metrics.md) counts them.

| What you see | What to do |
|---|---|
| "The tool refused Iglu's sign-in" | Check the secret in the secrets store, and that the account or client is still active |
| "Iglu's account in the tool may not do this" | Give the account the right that the tool names |
| "The tool sent Iglu on to another address" | Put the address it ends at in the connection |
| "Jira offers no step to …" | The workflow has no move to that status from where the issue is. Choose a status that every step can reach, or leave the closed status empty |
| "The ticketing tool no longer has this ticket" | It was deleted, or Iglu's account may no longer see it. The request is decided in Iglu |
| "Iglu did not take this decision" | The rest of the line says which rule stopped it. See [Who decides](#who-decides) |

When a connection is switched off, the tickets it had still to make are forgotten and their requests are decided in Iglu.
Map the kind to another connection, and the open requests get their tickets there.

If Jira makes an issue but its answer never reaches Iglu, the next try makes a second one. ServiceNow records carry
Iglu's id, so this does not happen there.

## Trying it

In mock mode (`make demo`) a simulated ServiceNow and a simulated Jira are connected. Problem reports become incidents, data requests can be
decided in Iglu or on their ticket, and team templates get a Jira issue. The tickets are at `/mock/tickets`, where you
can approve, reject or close them as any of the demo people. They are gone when the server restarts, and their
requests are then decided in Iglu.
