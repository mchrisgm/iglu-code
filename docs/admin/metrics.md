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

## What is published

No metric names a person or an igloo, so the number of series stays small. Reports
per person are in Iglu itself.

| Metric | Type | Meaning |
|---|---|---|
| `iglu_igloos{status}` | gauge | Igloos in each status. Every status is always present, at 0 when empty. |
| `iglu_igloos_by_template{template,version}` | gauge | Igloos made from each template version. |
| `iglu_agent_versions{version}` | gauge | Igloos running each agent version. |
| `iglu_queue_length` | gauge | Igloos waiting to be provisioned. |
| `iglu_worker_last_run_timestamp{worker}` | gauge | When each background worker last finished a pass without error, in Unix seconds; 0 if it never has. `time() - iglu_worker_last_run_timestamp` is how stale it is. |
| `go_*`, `process_*` | | The Go runtime and the server process: memory, goroutines, CPU, open files. |

The gauges are read from the database when Prometheus asks. If the database cannot
be read, the scrape fails rather than report zeros.

More metrics arrive with the features they measure; this table lists what the
running version publishes.
