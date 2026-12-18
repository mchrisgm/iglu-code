# Audit events

Every audited action is a row in `audit_events` (spec §21), in one hash chain. This
page lists the action names. They are stable: a name is never reused for something
else, and a renamed action keeps its old name working in filters.

## Rules

- A name is dotted, lower case: `<area>.<object>.<verb>` or `<area>.<verb>`, such as
  `igloo.create` or `policy.change.approve`.
- `outcome` is `success`, `failure` (it went wrong) or `denied` (Iglu refused).
- The actor's name, IP address and browser are sealed with the actor's own data key.
  `details_json` names people by user ID only and never holds tokens, secret values,
  prompts, command text or file contents.
- Events from one request are written in one transaction with the change they record.

## Actions

The list grows as each feature records its events. None does yet: the store and its
chain come first, and identity, roles, groups, policies, overrides, access requests and
settings start recording next.
