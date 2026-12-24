# Break-glass account

When the company sign-in is down, or every admin is locked out, the break-glass account
lets someone with shell access to the Iglu host get in as an admin. (When the company sign-in
itself was changed by mistake, `iglu-admin company-provider` [changes it
back](sign-in-oidc.md#when-nobody-can-sign-in-as-an-admin).) It is off by
default, can only be switched on from the host with `iglu-admin`, and every step is
audited and sent to all admins as a critical notice (spec §4, §31).

## Set it up once

On the Iglu host, with the server's `IGLU_DATABASE_URL` and `IGLU_ENC_KEYS`:

```sh
iglu-admin breakglass setup
```

It prints an `otpauth://` address and the key behind it. Add it to an authenticator app
kept with your other emergency credentials (a hardware token or a shared vault), then
check the current code it prints matches the app. The key is stored encrypted with
`IGLU_ENC_KEYS` and is never shown again. Running `setup` again makes a new key,
switches the account off and ends its sessions.

## Use it

```sh
iglu-admin breakglass enable --minutes 60
```

`--minutes` is from 1 to 240 (default 60). The command prints a one-time password and
the sign-in address, `<IGLU_BASE_URL>/break-glass`. Open it, enter the password and the
6-digit code from the authenticator, and you are signed in as **Break-glass admin**
with the admin role:

- A red bar across every page says you are using the break-glass account.
- The password works once. Each code works once. To sign in again, run `enable` again.
- The session ends when the window does, however much of it is left.
- The session cannot link other sign-in accounts.
- Nobody can suspend the account. If it was suspended before Iglu refused that, `enable`
  reinstates it.

Switch it off as soon as you are done:

```sh
iglu-admin breakglass disable
```

This also ends its sessions.

## What gets recorded

| Step | Audit action | Notice to admins |
|---|---|---|
| `setup` | `break_glass.setup` | |
| `enable` | `break_glass.enable` (with the host and when it ends) | yes |
| `disable` | `break_glass.disable` | |
| Sign-in | `auth.break_glass` (`success`, or `denied` for a wrong password or code) | yes, on success |

The notices go to everyone who can manage roles, as the critical kind "The break-glass
account switched on or used", which cannot be turned off.
