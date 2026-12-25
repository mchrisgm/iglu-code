# Metrics

Iglu publishes its metrics at `GET /metrics` on its main address, in the Prometheus
text format, for the firm's monitoring to scrape.

## Who can read them

Nobody, until you set at least one of these in Iglu's environment and restart it:

| Variable | What it does |
|---|---|
| `METRICS_TOKEN` | A caller that sends `Authorization: Bearer <token>` is let in. At least 32 characters; make one with `openssl rand -hex 32`. |
| `METRICS_ALLOW_CIDRS` | Callers from these address ranges are let in without a token: comma-separated, such as `10.0.5.12/32,10.0.6.0/24`. |

Either is enough: a caller inside an allowed range needs no token, and a caller with
the token may come from anywhere that can reach Iglu. With neither set, `/metrics`
answers 404. A caller that is not let in gets 401.

Behind a reverse proxy, Iglu sees the caller's real address only when the proxy is
listed in `system.trusted_proxy_cidrs`. Otherwise every caller appears to be the
proxy, so do not put the proxy's own address in `METRICS_ALLOW_CIDRS`.

In mock mode (`make demo`), with neither variable set, the machine Iglu runs on can
read `http://localhost:8787/metrics`.

## Prometheus

```yaml
scrape_configs:
  - job_name: iglu
    scheme: https
    authorization:
      credentials_file: /etc/prometheus/iglu-metrics-token
    static_configs:
      - targets: ["iglu.firm.example"]
```

Each address is limited to 300 requests a minute, like any other client.

## Dashboard and alerts

For what the server writes to its log, see [Logs](logs.md).


Iglu ships both, ready to load:

- `deploy/grafana/iglu-dashboard.json`: a Grafana dashboard with capacity,
  provisioning and the queue, egress, errors from external systems, sign-ins, hosted
  sites, downloads, backups, compute nodes and the background workers. Import it (Dashboards, New, Import) and pick your Prometheus
  data source; the Instance list chooses one Iglu server or all of them.
- `deploy/prometheus/alerts.yml`: alert rules, added to Prometheus with
  `rule_files: [/etc/prometheus/iglu-alerts.yml]`. They assume the scrape job is named
  `iglu`, as above.

| Alert | Fires when |
|---|---|
| `IgluDown` | Prometheus cannot scrape Iglu for 2 minutes. |
| `IgluNotReady` | A readiness check has failed for 5 minutes. The alert names the check. |
| `IgluGroupQuotaNearlyFull` | A group has used 90% or more of a pooled limit for an hour. Iglu also tells the group's owners in the app. |
| `IgluNoLeader` | For 2 minutes, none of the Iglu servers has done the work that is done once ([High availability](high-availability.md)). |
| `IgluQueueStuck` | Igloos are queued and none has left the queue in 15 minutes, on any server. |
| `IgluProxmoxErrors` | More than 5% of requests to Proxmox fail for 10 minutes. |
| `IgluWorkerStale` | A background worker has not finished a pass in over an hour (25 hours for the daily site access summary). |
| `IgluDiskCeiling` | Cluster storage for igloos is over 85% full for 15 minutes. |

The capacity panels and `IgluDiskCeiling` read `iglu_capacity_committed_ratio` (how
much of each admission limit igloos have committed: `cpu`, `memory`, `disk`, and
`igloos` when a global running cap is set) and `iglu_host_usage_ratio` (how much of
the cluster's CPU, memory and igloo storage is in use, from the last minute's sample).
Until the capacity sampler has read Proxmox once they have no series.

To check the rules after changing them:

```sh
promtool check rules deploy/prometheus/alerts.yml
promtool test rules deploy/prometheus/alerts_test.yml
```

## What is published

No metric names a person or an igloo, so the number of series stays small. Reports
per person are in Iglu itself.

| Metric | Type | Meaning |
|---|---|---|
| `iglu_igloos{status}` | gauge | Igloos in each status. Every status is always present, at 0 when empty. |
| `iglu_igloos_by_template{template,version}` | gauge | Igloos made from each template version. |
| `iglu_agent_versions{version}` | gauge | Igloos running each agent version. |
| `iglu_queue_length` | gauge | Igloos waiting to be provisioned. |
| `iglu_group_quota_used_ratio{group,resource}` | gauge | How much of each pooled limit a group uses (spec §5.8), from 0, and above 1 when over. Only groups with quotas get a series; `resource` is `running_cores`, `running_memory_gb`, `running_igloos`, `total_disk_gb`, `gpus` or `sites`. |
| `iglu_capacity_committed_ratio{resource}` | gauge | How much of each admission limit igloos have committed (spec §12.9): `cpu` and `memory` against size times the overcommit ratio, `disk` against the disk ceiling, `igloos` against the global running cap when set. |
| `iglu_host_usage_ratio{resource}` | gauge | How much of the cluster's `cpu`, `memory` and igloo storage (`disk`) is in use, from the capacity sampler's last minute. |
| `iglu_worker_last_run_timestamp{worker}` | gauge | When each background worker last finished a pass without error, in Unix seconds; 0 if it never has. Work that is done once has a series on the server that leads only. `time() - iglu_worker_last_run_timestamp` is how stale it is. |
| `iglu_ready{check}` | gauge | Each check of `/readyz` (`database`, `migrations`, `proxmox`, `entra`, `workers`, as configured): 1 passing, 0 failing. The cause is in the server log. |
| `iglu_leader` | gauge | 1 on the Iglu server that does the work that is done once, 0 on the others. |
| `iglu_change_requests{status}` | gauge | Configuration change requests in each status: `pending`, `approved`, `rejected`, `applied`, `expired`, `withdrawn`. |
| `iglu_drive_mounts{state}` | gauge | Network drives attached to running igloos: `mounted`, `pending` (it is mounted when the igloo next starts), or why it is not: `error`, `blocked`, `outside_hours`, `expired`. |
| `iglu_sites{exposure,state}` | gauge | Hosted sites that have not ended, by who may open them (`private`, `iglu_users`, `firm`) and state (`live`, `down`, `asleep` and so on). |
| `iglu_node_state{node,state}` | gauge | Each compute node's state: 1 for the one it is in (`active`, `draining`, `maintenance` or `offline`), 0 for the others. |
| `iglu_gpu_utilisation_ratio{model}` | gauge | How busy the graphics cards that running igloos hold are, 0 to 1, averaged by model, from the last minute. MIG slices of a model show 0 while no program has any of them open, and have no figure otherwise ([#409](https://github.com/mchrisgm/iglu-code/issues/409)). |
| `iglu_backup_age_seconds_max` | gauge | The longest any igloo whose policy asks for backups has gone without a new one, counted from when it was made until its first. Read from the backup storage every 10 minutes; no series before that, when no igloo should have backups, or on a server that does not lead. |
| `iglu_restore_drill_success` | gauge | 1 when the last [restore drill](backups.md#restore-drills) passed, 0 when it failed. No series before the first. |
| `iglu_ticket_queue_length` | gauge | Tickets that wait to reach ServiceNow or Jira (spec §13.5): those still to be made, and those whose last step failed. |
| `iglu_live_consoles` | gauge | Live operations consoles open on this Iglu server. Owners watching their own igloos are not counted. |
| `iglu_queue_wait_seconds` | histogram | How long igloos waited in the provisioning queue before a worker took them. |
| `iglu_provision_duration_seconds{step}` | histogram | How long each provisioning step took: `address`, `clone`, `configure`, `resize`, `firewall`, `start`, then `agent`, `settings` and `snapshot` once the igloo has checked in. |
| `iglu_egress_requests_total{decision,reason}` | counter | Requests the egress proxy allowed (`decision="allow"`, no reason) and denied (`decision="deny"`, with the reason code that [Igloo network](network.md) lists). |
| `iglu_egress_bytes_total{direction}` | counter | Bytes through the egress proxy: `out` from igloos to destinations, `in` back from them. |
| `iglu_reconcile_corrections_total{kind}` | counter | What the reconcile loop put right: `firewall`, `settings`, `agent_config`, `restart_needed`. |
| `iglu_reconcile_duration_seconds` | histogram | How long each reconcile pass over the running igloos took. |
| `iglu_external_request_duration_seconds{system,op}` | histogram | How long requests to external systems took: `entra`, `graph`, `github`, `ado`, `proxmox`, `oidc` (the firm's OpenID Connect provider), `scim` (what that provider [sends to Iglu](scim.md)), `keyvault` or `vault` (the secrets store: Azure Key Vault, or HashiCorp Vault and OpenBao), `agent` (igloos’ agents), `hostd` (the nodes’ `iglu-hostd`), `runtimes` (language downloads), `registry` (package registry tests), `sts` (keys for S3 data sources) and `ticketing` (ServiceNow and Jira). `op` is the HTTP method in lower case. |
| `iglu_external_errors_total{system}` | counter | Requests to those systems that got no answer or a 5xx answer. A 4xx is an answer and is not counted. |
| `iglu_logins_total{provider,outcome}` | counter | Sign-in attempts. `provider` is `microsoft`, `oidc`, `github`, `breakglass` or `unknown`; `outcome` is `success`, `denied` or `failure`. |
| `iglu_alerts_total{rule,severity}` | counter | [Alerts](alerts.md) raised, by the anomaly rule's id. One that is counted on an alert already open is not in it. |
| `iglu_data_credentials_issued_total{type,auth_mode}` | counter | Credentials the data broker gave igloos, by source type and auth mode (`service`, `user_password`, `entra_token`, `anonymous`). |
| `iglu_credential_issued_total{provider,mode}` | counter | Git credentials given to igloos. `provider` is `github` or `ado`; `mode` is `read`, or `write` when it may push. |
| `iglu_secrets_fetched_total` | counter | Secret values read from the secrets store, for igloos and data sources. |
| `iglu_downloads_total{outcome}` | counter | Download requests as they end: `auto_approved`, `approved`, `rejected`, `expired`, `blocked` when a file may not leave at all, or `failed` when an export of work could not be made; and `direct` for a file taken straight from an app while downloads are on. |
| `iglu_site_requests_total{exposure,code_class}` | counter | Requests passed on to hosted sites. `code_class` is the answer's class, such as `2xx` or `5xx`. |
| `iglu_search_latency_seconds` | histogram | How long global search took to answer. |
| `go_*`, `process_*` | | The Go runtime and the server process: memory, goroutines, CPU, open files. |

The gauges are read from the database when Prometheus asks. If the database cannot
be read, the scrape fails rather than report zeros. Counters and histograms count
from when this Iglu process started, as Prometheus expects; with more than one Iglu
instance, scrape each and sum them.
