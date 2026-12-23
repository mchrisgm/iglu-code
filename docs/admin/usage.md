# Usage, rates and budgets

Iglu measures what every igloo uses, prices it at your rates, and shows each person, team and
cost centre what it came to (spec §14). A team can have a monthly budget that warns, and that
stops new starts if you want it to.

## What is measured

Once a minute, one Iglu server records each igloo's size, state and real use. The minutes are
added up into hours:

| What | How it counts |
|---|---|
| Cores and memory | Core hours and GB hours while the igloo runs, both what it was given and what it used of it (from Proxmox) |
| Disk | GB hours for as long as the igloo has a container, also while it is saved |
| Save points and published site snapshots | GB hours. Save points are measured [on ZFS nodes](capacity.md) |
| Backups | GB hours of the igloo's backups in Proxmox |
| Archive | GB hours of an igloo's [archive](archive.md), instead of its disk |
| Internet traffic | GB in and out through the egress proxy, data sources that go through it included |
| Data sources | GB from the data gateway, shown but without a price of its own |
| AI services | Connections to each provider, and GB |
| Hosted sites | Requests and GB |
| Jobs | Hours that jobs ran |
| GPUs, Windows | GPU hours for each model, and hours of a Windows desktop |

A GB is 2^30 bytes. Practice igloos from tutorials are not counted, and an igloo
counts from when its container exists until it is deleted, archived or not. If every Iglu server is down for some minutes, nobody is charged for them.

Minutes are kept for 7 days. Hours are kept for `privacy.retention_usage_months` (25 unless
changed), also after the igloo is deleted.

## Who pays

An hour is billed to the igloo's **billing group** and its cost centre, as they were in the
hour's first minute. A change counts from the next hour, and past hours never move.

- The billing group is the group whose policy gives the owner the most cores
  ([more](groups.md#quotas)). Turn on **Settings → Usage & billing → Let people choose the
  billing group** (`usage.allow_billing_group_choice`) and people can pick any of their own
  teams in the new-igloo dialog, or later while the igloo is stopped or saved.
- The cost centre is the billing group's. Without one it is the owner's from Entra, and
  without that `usage.default_cost_centre`.

## Rates

**Admin → Usage & chargeback → Rates** lists every set of prices with the date it begins. You
need `rates.propose`; new rates go through [change approval](change-approval.md).

- Each hour is priced at the rates in force when it began, whenever the report is made. Rates
  that have begun are never changed or removed, so an old statement still adds up. To correct a
  price, add new rates; they begin at the next full hour at the earliest.
- **Charge running time for** what an igloo was given, or what it used of it. Given is the
  usual choice, because the cluster keeps that room free for the igloo.
- AI providers and GPU models are priced by name. One you leave out is free.
- A new currency has to begin on the first of a month, so no month mixes two.
- Before the first rates, usage is measured and shown without a cost.

The new-igloo dialog shows an estimate at the current rates: the chosen size for 8 hours a day
on 21 days (`usage.estimate_hours_per_day`, `usage.estimate_days`) and its disk for 30 days.

## Reports

**Admin → Usage & chargeback** needs `usage.read_all`, which the **finance** role has. A role
given for some cost centres or groups shows only those. The page groups by cost centre, group,
person, igloo, template or month; choose a line to look inside it.

- **CSV by month** has one row for each person, cost centre and month. **CSV by hour** has one
  for each igloo and hour.
- **Statement for** the month downloads a page to print, one part for each cost centre. Every
  line is rounded to the penny before it is added, so the printed lines add up to the total.

- A [team template](team-templates.md) is billed to its group for its disk, each version on its own. It has no person.

Group owners see the same figures for their groups and the groups below, and everyone sees
their own, under **Usage**. The API is `GET /api/usage?group_by=&from=&to=` with
`scope=mine`, `groups` or `all`. Exports and statements are audited.

![Usage by cost centre](../screenshots/admin-usage-desktop.png)

## Budgets

**Admin → Budgets** lists every team's budget for the month. Open a team to set one; you need
`budgets.manage`, and the change goes through change approval. A budget is a monthly amount in
the currency of the rates. It covers what is billed to the group **and to every group below it**.

Spending is added up every 5 minutes. When it passes an alert percentage (50, 80 and 100
unless you choose others), the group's owners and everyone with `budgets.manage` for it get a
notice, and an audit event is written.

At 100%, what happens depends on the person's policy:

| `budget.hard_budget_stop` | `usage.budget_stop_running` | Effect at 100% |
|---|---|---|
| off (default) | either | Notices only |
| on | off (default) | New igloos, starts, resumes, site wake-ups and jobs billed to the group are refused: "Your team's budget for December is used up. Ask your group owner." Running igloos carry on. |
| on | on | As above, and running igloos are saved and stopped |

An igloo accepted before the budget ran out is still built. The figures are a few minutes old,
so a team can go slightly over.

**Top-ups.** A group owner can ask for more money for this month, with a reason, on the group's
**Budget** tab. Someone with `budgets.manage` other than the person who asked approves or
rejects it. A top-up ends with its month.

Members see how much of the budget is used as a percentage. The amounts are for the group's
owners and for finance.

An igloo with a hosted site can be [always kept awake](hosting.md#keeping-an-igloo-awake) only
while a budget covers it.
Once that budget is used up and stops starts, the igloo goes back to its normal idle stop.

![A team's budget](../screenshots/group-budget-desktop.png)

## If figures look wrong

- **No cost, only hours:** no rates were in force then. Rates cannot reach back.
- **Used cores and memory are 0:** Proxmox did not answer. The server logs `usage.guests_failed`;
  what the igloo was given is still counted.
- **Nothing new since some time:** look at `iglu_worker_last_run_timestamp{worker="metering"}`
  and `{worker="budgets"}` in [Metrics](metrics.md).
- **A person's hours are under UNALLOCATED:** neither their billing group nor their Entra
  account has a cost centre.
