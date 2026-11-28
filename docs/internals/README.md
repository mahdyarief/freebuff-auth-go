# freebuff-auth-go internals

## Modules

```text
cmd/freebuff-auth/          Main CLI binary (calls cli.Run)
cmd/freebuff-switch/        Switch command binary (same as above, drop-in)
internal/cli/               App, CommandSpec, dispatch, cmd_*.go, json_output
internal/registry/          accounts.json v1: Account/State/Profile, Manager, ReadProfile,
                             Register, ResolveIndex, SyncAccountToLive, lock
internal/fsx/               Atomic write (temp+fsync+rename), permissions 0600/0700,
                             link helpers (planned: junction Windows, symlink Unix)
internal/backup/            Timestamped backups, retention (planned)
internal/tokenstore/        Keychain per-OS + file fallback (planned)
internal/freebuff/          ReadProfile validation, binary lookup, Run (planned)
internal/history/           Shared history store, link/merge/migrate/doctor/export (planned)
internal/runs/              run/<pid>.json session tracking for `run -a` / `sessions`
internal/credits/           Freebucks balance client, tolerant parser, TTL cache (planned, ADR 0005)
internal/sandbox/           FREEBUFF_AUTH_SANDBOX guard
internal/testutil/fakeapi/  httptest server for the balance endpoint (planned)
internal/harness/           Architecture lint, secret scan, docs check (planned)
```

## Import direction

```
cli → {registry, runs, history, credits, freebuff, backup, sandbox}
registry → {freebuff, tokenstore, fsx, backup}
history → {fsx, backup, runs}
credits → fsx
runs → fsx
freebuff → tokenstore
```

`history` and `credits` **must not** import `tokenstore` or `registry`. This is enforced by the architecture lint
(harness, planned).

## Data layout (planned, shared history enabled)

```text
~/.config/freebuff-auth/
  accounts.json             (v1, compatible with Rust v0.2.0)
  config.json               ({"history":{"mode":"link"|"sync"|"off"},
                             "credits":{"in_list":true,"ttl_seconds":60}})
  cache/
    credits.json            ← balance snapshots per account uuid, no tokens (0600)
  shared/
    projects/<project>/chats/<chatId>/...   ← single source of truth
    message-history.json
  backups/
    history-<ts>.tar.gz
    credentials-<ts>.json
    registry-<ts>.json
  profiles/<key>/
    credentials.json        ← per account
    device-key.json         ← per account (never shared)
    settings.json           ← per account
    analytics-id.json       ← per account
    projects → junction/symlink to ../../shared/projects
~/.config/manicode/projects → junction/symlink to shared/projects (live dir)
```

Only `projects/` and `message-history.json` are shared. Credentials, device key,
settings, analytics id, and the Freebuff binary remain per account.

## Freebucks balance (planned, ADR 0005)

- Source: `GET {base}/api/v1/freebuff/session`, field `freebucks`.
  - `base` = `FREEBUFF_AUTH_API_URL`, then `NEXT_PUBLIC_CODEBUFF_APP_URL`, then
    `https://codebuff.com`.
  - Fallback `POST /api/v1/usage` (legacy credits) only on 404/405.
- Request headers: `Authorization: Bearer`, `x-fb-timezone`, `Accept`, `User-Agent`.
  No heartbeat, instance, multi-session, takeover, model or device-signature headers.
  GET only.
- Tokens come from `freebuff.ReadProfile` + `tokenstore`, read-only. They are never
  refreshed, printed, logged or cached.
- `list`:
  - Parallel fetch: max 4 concurrent, 4 s per account, 6 s total.
  - Cache TTL 60 s.
  - The **Bucks** column shows `42` | `42*` (stale) | `—` | `!auth` | `∞`.
  - `--no-credits` skips the network; `--refresh` ignores the TTL.
  - Failures never change the exit code.
- `credits [Q|--all] [--cached] [--json]`: total, daily pool
  (limit/spent/remaining/streak bonus/reset), wallet, monthly bonus, server note.
- Picker: cache only; `c` refreshes the selected row.
- Sandbox: a non-loopback `base` exits 70. Tests use `internal/testutil/fakeapi`.
- `daily.note` can report that several accounts on one device share one daily pool;
  show it as-is.

## Registry schema

`accounts.json` v1 is compatible with Rust v0.2.0. `config.json` is new and holds
settings like the shared history mode, so the registry can be rolled back to Rust
without migration.

## State machine (Manager.Edit)

All mutations go through `Manager.Edit(fn(*State) error)`, which:
1. Reads and locks `accounts.json`.
2. Applies the edit function.
3. Writes the new file atomically (temp, fsync, rename) under lock.
4. Unlocks.

Reads that don't mutate (e.g. `List`, `ReadProfile`) go through `Manager.List()` and
similar, which read under a shared lock where applicable.

## Concurrency

- Registry file is locked during writes (`internal/registry/lock_*.go`).
- Shared history link creation and migration should be guarded by a separate lock or
  process check so two `history enable` runs don't race.
- `freebuff` process check before `history enable` uses process enumeration
  (`github.com/sevlyar/go-daemon` or platform-specific).

## Testing rules

- Tests must not touch the real keychain or `~/.config`.
- Use `t.TempDir()`, `FREEBUFF_AUTH_HOME`, `FREEBUFF_CONFIG_DIR`,
  `FREEBUFF_AUTH_STORAGE=file`, and a fake `FREEBUFF_BIN` (a Go helper in `testdata`).
- Never print or log tokens. Fixtures must be synthetic.
- Never contact `codebuff.com` from tests; point `FREEBUFF_AUTH_API_URL` at `fakeapi`.
