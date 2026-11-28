# ADR 0003: Shared chat history across accounts

**Status:** Accepted
**Date:** 2026-11-28
**Owner:** -

## Context

Freebuff stores chat history locally under `<configDir>/projects/<project>/chats/<chatId>/`.
Because `configDir` is per-profile (`FREEBUFF_CONFIG_DIR`), the same user's chats are split
across profiles. The Rust `freebuff-auth` lets you switch profiles, but each profile sees only
its own history.

A user wants one shared `/history` and `--continue` that works across all their accounts on
the same machine. Riset (2026-11-28) shows this is feasible and relatively safe: history is
purely local files (JSON/text), contains no credentials, and Freebuff's `/history` and
`--continue` only read local files, never fetch the server for those operations.

There are caveats: `traceSessionId` can correlate accounts server-side if carried across,
BYOK chats can't resume on another account, and server behavior for cross-account resume is
not open source. These are mitigated by making the feature opt-in with explicit warnings.

## Decision

Shared history is **opt-in** via `freebuff-auth history enable`.

Two modes:

1. **Link mode (preferred).** Replace each profile's `projects/` and the live `projects/` with
   a directory junction (Windows, no admin required) or symlink (Unix) pointing to a single
   shared store under `<auth home>/shared/projects/`. Freebuff writes directly to the shared
   store, so history is visible to all accounts in real time. `message-history.json` (a file,
   not a directory) can't be symlinked easily on Windows, so it uses merge on switch/run.

2. **Sync mode (fallback).** For filesystems that don't support links (FAT, some network shares):
   two-way merge per `chatId` before `run`/`switch` and after `freebuff` exits. For the same
   `chatId`, the winner is the file with the newer `run-state.json`/`chat-messages.json` mtime,
   and a loser that holds messages the winner lacks becomes a **fork chat** in the store
   (Freebuff's id format, fresh trace), indexed in `shared/conflicts.json`. A loser that is
   only an older prefix of the winner lost nothing and is not kept.

Link mode falls back to sync mode automatically when the platform cannot create the link
(EPERM/ENOTSUP on Unix, ERROR_PRIVILEGE_NOT_HELD/ERROR_NOT_SUPPORTED on Windows). The fallback is
recorded as `fallback:sync` in `shared/.migration.json` and reported by `history enable` as
`Shared history is on (sync mode; links unavailable)`. Both modes serialise the shared-store
merge with an exclusive lock (`shared/.lock`), because parallel `run -a` sessions merge into the
same store.

**Allowlist (not denylist):** only `projects/` and `message-history.json` are shared.
`credentials.json`, `device-key.json`, `settings.json`, `analytics-id.json`, and the Freebuff
binary stay per-account. `internal/history` must not import `internal/tokenstore` (enforced by
architecture lint).

**Profile directories:** `profiles/<key>/` keeps per-account files (credentials, device key,
settings, analytics id). `projects/` in each profile and the live dir become links into
`shared/projects/`.

**New settings:** `config.json` gains `{"history":{"mode":"link"|"sync"|"off"}}`. The registry
`accounts.json` stays v1.

**Operations:**
- `history enable`: reject if a `freebuff` process is running (or `--force`); backup all
  `projects/` to `backups/history-<ts>.tar.gz`; move contents of all profile and live `projects/`
  into `shared/projects/` (rename if same volume, copy-verify-delete otherwise; conflicts handled
  like sync mode); replace each `projects/` with a link; write `config.json`. Idempotent and
  resumable; each step is logged for `doctor`.
- `history disable`: remove links, then copy the shared store back to every profile (default) or
  only the active profile (`--keep-only-active`).
- New profiles (`login`/`add`/`import`): if mode ≠ off, create the link before Freebuff runs.
- `history status`: show mode, chat count, per-profile link state.
- `history doctor`: detect broken links or profiles whose `projects/` reverted to a real dir;
  warn on chats whose `run-state.json.inference.source != "codebuff"` (BYOK); warn on basename
  project collisions.
- `history export`: archive without `log.jsonl` (which contains `userId`/`fingerprintId`).

**Mitigations for risks:**
- Account correlation: feature is opt-in with explicit warning; offer `history share --fresh-trace`
  (separate concern) to strip `traceSessionId` from `run-state.json` when opening a chat from
  another account.
- Server rejects cross-account resume: verify in manual test T16; if rejected, fall back to
  "share read-only" (history shows in `/history`, resume creates a new chat from
  `chat-messages.json`).
- BYOK chats: reported by `doctor`, documented.
- Freebuff layout changes: only depend on `projects/` as an opaque directory; merge by chat
  folder name; `doctor` detects if a link is replaced by a real dir.
- Junction + antivirus/OneDrive: use paths under `%USERPROFILE%\.config`, not synced folders.

## Consequences

- Shared history is opt-in and reversible; `history disable` restores per-profile directories.
- Sync mode never links: every profile holds a real copy that is merged in before a run and out
  after it, so a platform without links still shares history (at the cost of copies).
- A chat changed in two places keeps the newest version in place and turns the other one into a
  fork chat that shows up in `/history`, so no conversation is silently dropped. Older prefixes
  (another session just moved the chat on) are not conflicts. `history doctor --fix` migrates
  copies parked under `shared/conflicts/` by development builds into fork chats.
- Re-running `history enable` in the same mode with every profile linked is a no-op; it does not
  rewrite the store, the backups or `.migration.json`.
- The shared store lives under the auth home, not under any profile, so it outlives individual
  profiles and is easy to back up.
- `message-history.json` uses merge (not link) on Windows because file symlinks require special
  rights; merge is union with ordered dedup, capped at the Freebuff limit (verify the limit in
  T0; observed: 1000).
- `history enable` on real data must preserve the count of unique chat IDs (49 on this machine),
  with backups available.
- `history disable` must restore checksums unchanged.
- Manual test T16 verifies: enable on a copy of two real profiles, create a chat in A, switch to
  B, `freebuff-auth run -- --continue <id>`, send one prompt, confirm no error and credits
  recorded in B.
