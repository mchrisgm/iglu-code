# Logs

Iglu's server writes one JSON object per line to standard output, for the firm's log
collector to pick up (journald, Docker, or whatever runs it).

```json
{"ts":"2026-12-20T12:31:04.118Z","level":"WARN","msg":"igloo statistics unavailable","event":"igloo.statistics_unavailable","igloo_id":"0b9e2f4c-1d2a-4c3b-8e7f-123456789abc","error":"proxmox: 503","request_id":"5f0c9a1e2b7d4c3a9e8f7a6b5c4d3e2f","user_id":"7d1e4f2a-3b5c-4d6e-8f9a-0b1c2d3e4f5a"}
```

| Field | On | Meaning |
|---|---|---|
| `ts` | every line | When, in UTC. |
| `level` | every line | `INFO`, `WARN` or `ERROR`. |
| `msg` | every line | What happened, in words. The wording may change between versions. |
| `event` | every line | What happened, as a stable name such as `auth.sign_in_refused` or `provision.failed`. Filter and alert on this, not on `msg`. |
| `request_id` | lines written while serving a request | The same ID as the `X-Request-ID` response header, so a user's report can be matched to the log. |
| `user_id` | lines of a signed-in person's request, and events about a person | The person's Iglu ID. Names and emails are never logged. |
| `igloo_id` | lines of a request about one igloo, and events about an igloo | The igloo's ID. |

Other fields depend on the event, such as `error`, `provider`, `status` or
`duration_ms`. Every request gets one `http.request` line with its method, path (never
the query string, which can hold sign-in codes), status, duration and client address.

Iglu never logs secrets, tokens, cookies, passwords or request bodies. Who did what is
kept in the audit log ([Audit](audit.md)), not here.

The agent inside each igloo and `iglu-hostd` on each host log plain text to journald
on their own machines.
