# ADR 0004: Parallel run model with `run --account`

**Status:** Accepted
**Date:** 2026-11-28
**Owner:** -
**Plan:** `docs/exec-plans/active/2026-11-28_go-rewrite-and-shared-history.md`, design D1, tasks T6b/T8

## Context

The Rust version could only use one account at a time per device, because the
account was applied by rewriting the live Freebuff config dir
(`~/.config/manicode`) and the active account in `accounts.json`. Two terminals
wanting different accounts raced on that shared state: the last writer won, and
the other session silently continued with the wrong credentials.

Freebuff itself supports several instances at once (it "never takes a sibling
session"), and each instance reads its own `FREEBUFF_CONFIG_DIR`. The blocker was
only freebuff-auth's global state.

## Decision

1. Add `freebuff-auth run [-a|--account Q] [--force] [-- ARGS]`.
   - Without `-a` it behaves like the Rust `run`: resolve the active account and
     keep the live dir in sync.
   - With `-a` it **must not** touch `active`, `previous`, or the live dir. The
     child process gets `FREEBUFF_CONFIG_DIR=<profile dir>` and nothing else
     changes, so parallel runs cannot interfere.
2. Track sessions in `<home>/run/<pid>.json`
   `{account_key, pid, started_at, cwd, args_hash, chat_id?}`.
   - One record per pid, written before exec and removed afterwards.
   - Liveness is probed per OS: `OpenProcess` +
     `GetExitCodeProcess` on Windows, `signal 0` elsewhere. Stale records are
     cleaned by `sessions`, `status` and `doctor`.
3. `remove` refuses to forget an account with a live session (`--force`
   overrides). `switch` is always allowed: a running session keeps using its own
   profile dir, so switching only affects future runs.
4. When `--continue <id>` resumes a chat that another live session holds, the run
   is refused (both would rewrite the same `run-state.json`) unless `--force`.
5. `freebuff-switch --no-activate` picks an account and runs it through the same
   path without activating it, which is the picker-shaped version of `run -a`.

## Consequences

- Positive:
  - Several accounts can run at once, each isolated in its own profile dir.
  - No global state means no cross-terminal race.
  - `sessions` shows what is actually running, and destructive commands can
    consult it.
- Negative:
  - A record per pid means a crashed process leaves a file behind until the next
    liveness check; cleaning is deferred rather than immediate.
  - `run -a` deliberately does not refresh the live dir, so a later bare
    `freebuff` (not launched through freebuff-auth) may still see the previous
    account. `switch` remains the way to change the live account.
  - Resuming the same chat in two accounts is a real conflict; we refuse it
    rather than merge, because Freebuff owns that file format.

## Alternatives considered

- **Only `switch` + a lock:** rejected. It serialises accounts and still mutates
  global state.
- **Copy the profile into a temp dir per run:** rejected. It would duplicate
  chats and break the keychain item that is keyed by the absolute
  `credentials.json` path.
- **One record per account instead of per pid:** rejected. A single account can
  legitimately run in two terminals, so pid is the correct identity.
