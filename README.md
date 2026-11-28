# freebuff-auth-go

Go rewrite of [freebuff-auth](https://github.com/deactivated0/freebuff-auth): a multi-account manager for the official Freebuff CLI.

Unofficial community project. Not affiliated with or endorsed by Freebuff/Codebuff.

## Features

- **Several accounts, one device.** Register profiles with `login`, `add` or `import` and switch between them with `switch`/`rotate`.
- **Parallel runs.** `freebuff-auth run -a <account>` runs an account without touching global state, so two terminals can use two accounts at once.
- **Rename.** `freebuff-auth rename <account> <name>` gives a profile a friendly name (alias); the profile folder itself is never renamed.
- **Shared chat history (opt-in).** `history enable` makes `/history` and `--continue` see the same chats from every account.
- **Freebucks balance.** `credits` shows the full balance; `list` shows a Bucks column.

## Quick start

```bash
make build        # build both binaries into bin/
make verify       # vet + run every test
go vet ./... && go test ./...
```

`make verify-full` runs the smoke tests inside a sandbox; it never touches your real data.

## Commands

| Command | Purpose |
|---|---|
| `list [--active] [--no-credits] [--refresh]` | Table of accounts with running-session and Bucks columns |
| `add [dir] [--alias N]` | Register a profile directory (defaults to the live dir) |
| `login [--alias N]` | Register the live profile after `freebuff login` |
| `import DIR [--alias N]` | Copy and register an existing profile |
| `switch [Q] [--run] [--no-activate] [-- ARGS]` | Activate an account; without Q it is an interactive picker |
| `rotate [--run]` | Round-robin to the next account |
| `run [-a Q] [--force] [-- ARGS]` | Run Freebuff; `-a` leaves global state untouched |
| `sessions` | Freebuff processes launched by freebuff-auth |
| `rename Q NAME`, `rename Q --clear` | Set or clear the display name |
| `remove Q --yes [--force]` | Forget an account (profile kept; refused while running) |
| `credits [Q\|--all] [--refresh] [--cached]` | Freebucks detail |
| `history status\|enable\|disable\|sync\|doctor\|export` | Shared chat history |
| `backup list`, `backup restore FILE` | Registry backups |
| `current`, `status`, `paths`, `usage`, `help` | Information |

Global flags: `--json` (envelope `{ok,data}` / `{ok:false,error}`) and `--no-color`.

## Shared history and privacy

`history enable` moves every profile's `projects/` into
`~/.config/freebuff-auth/shared/` and replaces each with a link (symlink, or a
junction on Windows), then merges `message-history.json` (capped at 1000
entries). Only those two things are shared: `credentials.json`,
`device-key.json`, `settings.json` and `analytics-id.json` stay per account.

Because chats are shared, resuming another account's chat means the Freebuff
server sees that prompt under the current account. That is the trade-off you opt
into. To limit correlation, freebuff-auth strips `traceSessionId` from chats
owned by another account before a run, so the SDK starts a fresh trace.

`history disable` copies the shared chats back into every profile before turning
the feature off. `history export DIR` writes a copy without `log.jsonl`, which is
the only file that carries a user id.

## Freebucks balance

The balance comes from `GET /api/v1/freebuff/session` (`freebucks` field), the
same internal endpoint the Freebuff client uses. Only a plain GET is sent, with
no heartbeat, instance or device-signature headers. Tokens are read-only: never
refreshed, printed, logged or cached. Values are cached for 60 s in
`cache/credits.json` (no tokens) and shown as `42`, `42*` (cached), `—`, `!auth`
or `∞`.

Each `list` makes one request per account from your IP, which is a possible
correlation signal; that is why `--no-credits` and `config.json
{"credits":{"in_list":false}}` exist. The daily pool can be shared per device;
the server's note is printed as-is. See [ADR 0005](docs/adr/0005-freebucks-balance.md).

## Migrating from the Rust version

`accounts.json` keeps schema v1, so the registry stays compatible in both
directions; new settings live in `config.json`. Point the Go binary at the same
`~/.config/freebuff-auth` and your accounts are already there. Profile folders are
never renamed, because the keychain item is keyed by the absolute
`credentials.json` path.

## Development

See [AGENTS.md](AGENTS.md) for the build, test and safety rules, and
[docs/internals](docs/internals/README.md) for the module map. Design decisions
are recorded in [docs/adr](docs/adr).

## License

MIT. Derived from freebuff-auth (MIT, © 2026 Freebuff Auth contributors). See [LICENSE](LICENSE).
