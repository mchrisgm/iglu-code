# Capacity and admission

Iglu does not start more igloos than the cluster can hold (spec §12.9). Before a new
igloo is made, or a stopped or saved one starts, Iglu checks what igloos already have
against the cluster's limits. If the request does not fit, it waits in a queue and starts
on its own as room frees up, or gives up when its wait runs out. Team quotas
([groups](groups.md)) are checked in the same step, so one queue holds both kinds of
wait.

## The limits

Admin → Settings → **Capacity & queue**:

| Setting | Default | What it does |
|---|---|---|
| `capacity.cpu_overcommit` | 3 | Cores igloos may be given, as a multiple of the cluster's cores. Seeded from `CPU_OVERCOMMIT`. |
| `capacity.mem_overcommit` | 1 | Memory igloos may be given, as a multiple of the cluster's memory. |
| `capacity.disk_ceiling_pct` | 85 | Share of the igloo storage that igloo disks may take. |
| `capacity.max_running_igloos_global` | 0 | Running igloos across the whole cluster; 0 is no cap. |
| `capacity.n_plus_one` | off | Keep uncommitted the cores and memory the busiest node's running igloos have, so they could restart elsewhere if that node failed. A wait it causes says "keeping room for the busiest node's igloos". On a one-node cluster it admits nothing beyond what runs. |
| `capacity.priority_groups` | none | Groups whose members' requests go ahead of everyone else's. |

"Committed" means what running igloos have been given (cores and memory) and what every
igloo's disk takes, whatever it uses, plus what its save points take. Each node's
[iglu-hostd](iglu-hostd.md#actions) measures save points every 15 minutes on ZFS
storage; on other storage they are not counted. Iglu reads the cluster's nodes and storage every
minute and keeps the readings for 90 days (each minute for 7 days, then the highest of
each hour).

Once the cluster has been read, admission also places the igloo on one node, which must
have room within the same ratios on its own; see [Cluster](cluster.md#placement).

## The queue

Requests wait in the order they were made, with two exceptions:

- A request from a member of a priority group (or a group below one) goes ahead of
  ordinary requests.
- An admin with `ops.queue.manage` for its owner can **Move to front** any request, which
  puts it ahead of everything else.

The owner sees "Position N in the queue" on their dashboard with the reason, such as
"the cluster has 96 of 96 cores committed", and when the request gives up. An admin can
also **Take out** a request; its owner gets a notice. Both actions are audited
(`igloo.wait_promote`, `igloo.wait_cancel` with `by_admin`) and need a sign-in from the
last few minutes. They are not governed by change approval, because a queue entry lasts
minutes.

## The capacity page

Admin → **Capacity** needs `ops.live.view`. It shows:

- **Committed now**: cores, memory and disk committed against each limit, what is in use
  on the cluster, and the running igloos against the global cap.
- **Trend**: committed and in-use cores, memory, disk and running igloos over the last
  24 hours, 7 days or 30 days, each point the highest value in its stretch.
- **Forecast**: a notice when a resource's committed share, on its 7-day trend, reaches
  its limit within 14 days.
- **Queue**: every waiting request you can reach, in order, with its size and reason.
- **Biggest users now**: the 10 people (and, for an unscoped role, groups) with the most
  running cores.
- **Idle for over an hour**: running igloos nobody has used, longest first.

A role limited to some cost centres or groups sees the cluster's totals and trend but
only the people inside its reach in the lists.

## In the new-igloo dialog

As the person sets cores, memory and disk, the summary says whether the igloo would
start now. If it would wait, it says why and how many requests are ahead
(`GET /api/capacity/estimate`). The estimate runs the real check and changes nothing.

## Metrics

`iglu_capacity_committed_ratio{resource}` and `iglu_host_usage_ratio{resource}`; see
[metrics](metrics.md).
