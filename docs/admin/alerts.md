# Alerts

Iglu checks a set of anomaly rules every minute and raises an alert when one fires (spec §17):
an igloo that looks like it is mining, someone moving far more data than usual, a sign-in from
somewhere new. **Admin → Alerts** lists them with what was measured, and lets you deal with them.

![The Alerts page](../screenshots/alerts-desktop.png)

Reading alerts and rules needs `alerts.read`; handling them and changing rules needs
`alerts.manage`. The roles `admin` and `security` have both. Someone whose role covers a group or
cost centre sees the alerts about its people only. You never see an alert about yourself, and
none about a person an [information barrier](barriers.md) keeps you from. The audit log is the
exception: whoever may read it sees that an alert was raised, about anyone.

## Dealing with an alert

The list shows the alerts that are not closed yet, newest first. Filter it by status, severity,
rule or **Given to me**. An alert shows the reading next to the rule's limit and the person's
usual, a chart of the time it looked at, and what was recorded: hosts, data sources, folders,
address ranges. It never shows a typed command. For those, see [Command audit](command-audit.md).

- **Acknowledge** says you are looking at it.
- **Give to someone** hands it to a person who may manage it; they are told.
- **Quarantine** cuts the igloo off, as on [Operations](operations.md). It needs
  `igloos.quarantine`.
- **Resolve** closes it and needs a note on what you found.
- **Mark as a false positive** closes it as a false alarm. After two in 90 days about people of the
  same group, the rule offers to exempt that group. Nothing changes until you save it.

An alert that fires again within the rule's cooldown is counted on the same alert. After you
close one, the same thing raises no new alert until the cooldown has passed. Another igloo of the
same person is not the same thing: it gets its own alert, and what the rule does is done to it too.

Closing an alert also calls off what the rule still had to do, such as a stop that waits. What is
under way when you close it is finished.

Alerts also show in the [live console](live-console.md), in search, on the igloo's timeline once
its owner was told, and in a quarantined igloo's [evidence bundle](operations.md).

## The rules

| Rule | Fires when | Does |
|---|---|---|
| Possible crypto mining | An igloo uses over 90% of its CPU for 30 minutes, nobody uses it and no job runs | alert (high) |
| Mining pool access | An igloo asks for a host on the list of mining pools, let through or not | quarantine (critical) |
| Egress volume spike | A person's igloos move over 5 GB in 1 hour, or 10 times their usual | alert (high) |
| Denied-connection storm | The network refuses an igloo over 50 connections in 10 minutes | alert (medium) |
| Bulk data extraction | A person moves over 5 GB in 1 hour, or 3 times their usual, to and from a confidential or restricted data source | alert (high) |
| Data credential spike | An igloo asks for over 60 data source credentials in 10 minutes | alert (medium) |
| Site traffic spike | A hosted site gets over 10 times its usual requests in an hour, or over 5% of its answers are server errors | alert (medium) |
| GPU idle while allocated | An igloo uses under 5% of its GPUs for 1 hour | tells the owner, and saves and stops the igloo after 2 more hours (low) |
| Information barrier attempts | Barriers stop one person over 3 times in a day | alert (medium), to whoever manages barriers |
| Team quota pressure | A team uses over 90% of a pooled quota for 1 hour | tells the team's owners (low) |
| Backup coverage gap | An igloo that should be backed up has no good backup for 48 hours | alert (medium), to admins |
| Restore drill failed | A backup did not come back in the last [restore drill](backups.md#restore-drills), or there was none to restore | alert (high), to admins |
| Agent rollout paused | New [agents](upgrading.md#agents) did not work in more than 2% of the igloos they reached | alert (high), to admins |
| Credential broker spike | An igloo asks for over 30 Git credentials in 10 minutes | alert (medium) |
| Login anomalies | Over 5 failed sign-ins in 15 minutes, or a sign-in from a new country | alert (medium) |
| Download pressure | A person asks for over 10 downloads in 1 hour, or a file matches a restricted pattern | alert (high) |
| Repeated secret-scan blocks | Secret scanning stops over 3 commits of an igloo in a day | alert (low) |
| Suspicious command | A recorded command holds `xmrig`, `nc -e` or `base64 -d \| sh` | alert (high) |
| Out-of-hours activity | Someone who never works between 00:00 and 05:00 does. **Off** until you turn it on | alert (low) |

Things to know about them:

- **Usual** is what a person, or a site, moves in a busy hour: the 95th percentile of the last 14
  days (7 for sites), worked out once a day. It takes 3 days of use, and 7 for nights. Until
  then only the fixed limits count, and nights not at all.
- **GPU idle** measures the igloo's whole card. On a [shared card](gpu.md) the work of the others counts too, and
  a slice is found idle only when no program had it open for the whole time, because NVIDIA's tools do not say how busy one is.
- **Suspicious command** sees only igloos with [command audit](command-audit.md) on. A keyword
  must start a word, and one of several parts must also end one: `| sh` does not find
  `| sha256sum`. A single word finds longer ones too: `xmrig` finds `xmrigDaemon`.
- **Out-of-hours activity** records the hours people work. The night is in the time zone of the
  setting `system.display_tz`, the same for everyone. Settle it with HR before you turn it on, as
  you would command audit.
- **A sign-in from a new country** needs a country database in `GEOIP_DATABASE_FILE`. Without
  one, a sign-in from a new address range counts: a /16 for IPv4, a /32 for IPv6. The first
  sign-in of a person never fires.

## Changing a rule

**Admin → Alerts → Rules** opens each rule. You can change its limits, the time it looks at, the
severity, the cooldown, what it does and whom it watches, or turn it off. A rule that came with
Iglu cannot be deleted. What a rule measures is fixed; make a new rule to measure something else,
such as memory or how long a job has been running.

![A rule in the editor](../screenshots/alert-rule-desktop.png)

- **Only these groups** and **Leave out these groups** count the groups below them. A group a
  rule names cannot be deleted.
- **Besides raising an alert**, a rule can tell the owner, save and stop the igloo, quarantine it, or
  freeze the person so that they cannot start igloos. The page offers what fits what is measured.
- A rule acts at most once in each cooldown. If that fails, the alert says why, and someone has
  to look: Iglu tries again only when the rule fires after the cooldown.
- When a rule stops an igloo after a wait, as for an idle GPU, the stop is called off once the
  igloo is in use again, the rule is turned off or someone closes the alert. If the wait starts
  again, the owner is told again.
- An igloo that is saving or starting is stopped once that is over.

Rules go through [change approval](change-approval.md), keep their history and can be rolled back,
and are part of [configuration bundles](config-export.md) as `anomaly-rules/`.

## Who is told

| Alert | Told in Iglu |
|---|---|
| Any | The roles in **Who hears of alerts** (`notifications.alert_roles`), `security` unless you change it |
| High and critical, and backup gaps | Also the roles in **Who also hears of urgent alerts** (`notifications.urgent_alert_roles`), `admin` unless you change it |
| Barrier attempts | Whoever has `barriers.manage`, and not the roles above |
| Team quota pressure | The team's owners only |

The person an alert is about is told only if the rule does so, and never gets the alert itself.
A critical alert cannot be muted. When a barrier keeps everyone who would hear of an alert
from the person it is about, they are told that there is one, without a name.

## The webhook

Iglu can also send each new alert to one address outside: a SIEM such as Splunk, or a Teams workflow.
The audit log's file for a SIEM ([`AUDIT_LOG_FILE`](audit.md)) already has every alert, so a firm
that collects it does not need the webhook.

1. Set `IGLU_ALERT_WEBHOOK_SECRET` on the server to at least 32 random characters
   (`openssl rand -hex 32`) and restart it. Without it nothing is sent.
2. Set **Alert webhook** (`alerts.webhook_url`) under **Settings → Security & monitoring** to an
   HTTPS address, or `ALERT_WEBHOOK_URL` before the first start. **Send to the webhook from** sets
   the lowest severity it gets.

Each alert is one `POST` with a JSON body:

```json
{
  "type": "alert.raised",
  "id": "0f8c3f0e-7f0e-4a0c-9d57-3f1f7a1c2b11",
  "at": "2026-12-22T21:05:00Z",
  "rule_id": "egress-spike",
  "rule_name": "Egress volume spike",
  "severity": "high",
  "value": 6.4,
  "threshold": 5,
  "unit": "gb",
  "user_id": "6a1f0c52-0000-4000-8000-000000000001",
  "igloo_id": "3e0c1a52-0000-4000-8000-000000000001",
  "url": "https://iglu.example.com/admin/alerts/0f8c3f0e-7f0e-4a0c-9d57-3f1f7a1c2b11",
  "text": "High alert: Egress volume spike. https://iglu.example.com/admin/alerts/0f8c3f0e-7f0e-4a0c-9d57-3f1f7a1c2b11"
}
```

It holds IDs and no names, neither of a person nor of an igloo, a data source or a team, because
the other end may be a chat channel. The link shows what it is about to those who may see it.
`group_id` is there when the alert is about a team. A Teams workflow can post `text`.

**Check the signature** before you trust a message. The header is
`Iglu-Signature: t=<time>,v1=<signature>`, where the signature is the HMAC-SHA256 of the time, a
dot and the body as received, in hexadecimal:

```python
import hashlib, hmac, time

def from_iglu(header: str, body: bytes, secret: str) -> bool:
    parts = dict(p.split("=", 1) for p in header.split(","))
    want = hmac.new(secret.encode(), parts["t"].encode() + b"." + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(want, parts["v1"]) and abs(time.time() - int(parts["t"])) < 300
```

Any answer in the 200s counts as received. Otherwise Iglu tries again for about a day, waiting
longer each time, up to an hour. An alert can arrive twice; its `id` is the same both times.
Iglu does not follow redirects. Failed tries are in the server's [log](logs.md) as
`alerts.webhook_failed`.

## Privacy and keeping

Alerts are personal data: each says something about how one person worked. Closed alerts are
deleted a year after they last fired (`privacy.retention_alerts_days`); open ones stay. A person's
data export lists their closed alerts, and their data cannot be erased while one is open.
Sign-ins are kept for 90 days, as an address range and a country and not the address. The hours
people work are kept for 30 days, and only while the out-of-hours rule is on. [Privacy](../privacy.md) has the full list.

Each new alert, each thing a rule does and each step someone takes is in the
[audit log](../audit-events.md) as `alert.*`, and changes to rules as `anomaly_rule.*`.

## When something looks wrong

| What you see | Why |
|---|---|
| No alerts at all | The worker `anomaly-rules` on the live console's platform card says when it last ran. Its errors are in the log as `alerts.*` |
| "nobody holds a role that hears of this alert" in the log | No one has a role in **Who hears of alerts**. Give one to someone, or change the setting |
| Too many of one kind | Raise the limit, exempt the group, or turn the rule off. Lowering the severity only changes who is told |
| An igloo was quarantined by a rule | Release it on [Operations](operations.md), mark the alert as a false positive, and take **Quarantine the igloo** off the rule if it was wrong |
