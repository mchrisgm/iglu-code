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

The list grows as each feature records its events. A refused request (403, 404, 409)
changes nothing and records nothing, except a refused sign-in.

| Action | Target | When | Details |
|---|---|---|---|
| `auth.login` | user | Someone signs in (`success`), or a sign-in fails (`failure`) or is refused (`denied`: suspended, kept out by the provider, or a conditional access policy). A failed sign-in has no actor. | `reason` on a failure or refusal: `sign_in_failed`, `access_denied` or `policy` |
| `auth.logout` | user | Someone signs out. | |
| `identity.link` | user | Someone links another sign-in account. | `provider` |
| `identity.unlink` | user | Someone unlinks one. | `provider` |
| `user.suspend` | user | An admin suspends a person by hand. | |
| `user.reinstate` | user | An admin lets them back in. | |
| `user.sessions.revoke` | user | An admin signs a person out everywhere. | |
| `access.check` | user | An admin asks Check access about a person. | `permission`, `target_user_id`, `allowed` |
| `role.create`, `role.change`, `role.delete` | role | A custom role is made, changed or deleted. | `name`, `version` |
| `role.assignment.create`, `role.assignment.delete` | role_assignment | A role is given or taken away. | `role`, `principal_type`, `principal_id`, `scope`, `eligible` |
| `role.activate` | role_assignment | Someone switches on an eligible role. | `role`, `scope`, `until`, `reason` |
