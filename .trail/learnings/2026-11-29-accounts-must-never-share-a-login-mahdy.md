---
title: "Accounts must never share a login token; it is enforced when an account is registered, not just warned about"
author: Mahdy
date: 2026-11-29
branch: main
cost: { minutes: 128, tokens: 510044 }
id: l-67a70acb
scope: repo
status: active
src: agent
touches:
  - e2e/login_isolation_test.go
  - internal/cli/cmd_list.go
  - internal/cli/cmd_relogin.go
  - internal/registry/isolation.go
  - internal/registry/isolation_test.go
  - README.md
  - internal/cli/app.go
  - internal/cli/cmd_export.go
  - internal/cli/help.go
  - internal/registry/export.go
---

## Decided
- A Freebuff login token belongs to exactly one registered account. login, import and relogin refuse a login whose token another registered account holds (the same user re-registering is an update, not a clash).
- Detection stays too: list, credits --json (shares_login_with), doctor (logins) and the run banner flag accounts holding one token.
- login and relogin start from an empty profile: nothing is copied from the live profile, and any old credential item for that path is deleted first.

## Tried and ruled out
- Seeding a new login profile with the live credentials.json and token (the old SnapshotOriginal). On a real machine Freebuff's own login then did not replace the copied credential item in 11 folders, so several "accounts" signed in as one and spent one balance. Why Freebuff kept the copied item is not known.
- Blaming the shared fingerprintId: most profiles share one (it is Freebuff's per-device id) and clean logins with it still got distinct tokens.

## Watch out
- Old folders under profiles/ made before 0.1.6 can still hold another account's token; never re-register them without the guard.
- In Windows Credential Manager, items freebuff-auth wrote have an empty UserName; items Freebuff (Bun.secrets) wrote have UserName = the credentials.json path. That tells who wrote a token.
- A shared daily allowance per device is separate and server-side ("The accounts on this device share one daily allowance"); do not try to work around it.

In the code: internal/registry/isolation.go (LoginHeldBy, SharedLogins, NewLoginProfile, ResetLogin), internal/cli/cmd_list.go (sharedLoginError), internal/cli/cmd_relogin.go, e2e/login_isolation_test.go.
