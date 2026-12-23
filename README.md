# freebuff-auth-go

[![npm](https://img.shields.io/npm/v/freebuff-auth?logo=npm&label=npm)](https://www.npmjs.com/package/freebuff-auth)
[![CI](https://github.com/mahdyarief/freebuff-auth-go/actions/workflows/ci.yml/badge.svg)](https://github.com/mahdyarief/freebuff-auth-go/actions/workflows/ci.yml)
[![license](https://img.shields.io/npm/l/freebuff-auth)](LICENSE)

freebuff-auth using Go: a multi-account manager for the official Freebuff CLI.

Keep several Freebuff accounts on one machine, run them side by side in
different terminals, see every account's Freebucks (and the hours they buy) at
a glance, and (if you want) share one chat history between them.

```bash
npm install -g freebuff-auth
```

```text
$ freebuff-auth list
freebuff-auth  3 accounts · history per account

     #  NAME      EMAIL              BUCKS  HOURS   RESETS  SESSION  ADDED
  ●  1  work      alice@example.com     42   8:24  16h 36m  running  2026-11-28
     2  personal  bob@example.com        0   0:00   1h 36m           2026-11-28
     3  —         carol@example.org  !auth                           2026-11-28

  ● active   Bucks = Freebucks you can spend now   Hours = Bucks ÷ 5, as Freebuff shows it   * cached

  › freebuff-auth run -a <name>  run any account, in parallel
  › freebuff-switch              pick and switch interactively
```

> Unofficial community project. Not affiliated with or endorsed by Freebuff/Codebuff.

## Contents

- [Features](#features)
- [Install](#install)
- [Quick start](#quick-start)
- [Everyday use](#everyday-use)
- [Command reference](#command-reference)
- [Gateway (local loopback; native by default)](#gateway-local-loopback-native-by-default)
- [Configuration](#configuration)
- [Scripting: JSON and exit codes](#scripting-json-and-exit-codes)
- [Where your data lives](#where-your-data-lives)
- [Shared history and privacy](#shared-history-and-privacy)
- [Freebucks balance](#freebucks-balance)
- [Migrating from the Rust version](#migrating-from-the-rust-version)
- [Troubleshooting](#troubleshooting)
- [Uninstall](#uninstall)
- [Development](#development)

## Features

- **Several accounts, one machine.** Each account lives in its own isolated
  Freebuff profile. Add them with `login`, `add` or `import`.
- **Parallel runs.** `freebuff-auth run -a <account>` starts Freebuff as that
  account without changing any global state, so two terminals can use two
  accounts at the same time.
- **Fast switching.** `freebuff-switch` opens an arrow-key picker; `switch`,
  `rotate` and `run` do the same from scripts.
- **Friendly names.** `rename <account> <name>` sets a display name. Profile
  folders are never renamed, so the OS keychain keeps working.
- **Freebucks at a glance.** `list` shows Bucks and the hours they buy;
  `credits` shows the daily pool, wallet and monthly bonus per account.
- **Shared chat history (opt-in).** `history enable` makes `/history` and
  `--continue` see the same chats from every account.
- **Safe by default.** A registry backup is taken before every change, tokens
  are never printed, logged or cached, and `--json` output is stable for scripts.

## Gateway (local loopback; native by default)

Quick start (native provider, loopback, keyless by default, port 8877):

```bash
freebuff-auth serve
```

Then point any OpenAI-compatible client at:

- Base URL: `http://127.0.0.1:8877/v1`
- Model: `freebuff-auto` (or an open model ID listed by `GET /v1/models`)

Pick another loopback port with `--port N`; the client uses the same port.
Keyless is the default (no local key file is created or read). Pass `--keyed`
to require a local API key (`--keyless` is kept as an alias for the default;
the two flags are mutually exclusive).

`freebuff-auth serve` is an optional local loopback OpenAI-compatible gateway
with JSON/SSE chat and a read-only `serve monitor`. Native Freebuff is the
default provider (`--native` is kept as a flag alias); it serves `freebuff-auto`
plus the open model IDs from the pinned account's read-only Freebuff catalog
(`GET /v1/models`; listing spends nothing, and neither `GET /health` nor
`GET /v1/models` activates a session). It reuses an existing authorized, active,
idle Freebuff session first. With none, the first chat may make one admission
attempt after a fresh balance read on the exclusive pinned account, and only
with local interactive operator confirmation of the Freebucks spend on the serve
terminal: no manual `run auto`, no silent spend, no headless approval, no forced
takeover, and the provider may still refuse. The user picks the model ID in the
chat client: an existing session's locked model must match, otherwise the
request is rejected before spend; with no session, an explicit valid selection
returns `409 session_start_required` and records `pending_model` in the monitor.
It never purchases, saves a prompt, spoofs client/device identity, bypasses ads,
restrictions or quota, or falls back to an external upstream.
The multiplier is shown only when the catalog provides a known value; unknown
pricing is not guessed. Whether the server supports third-party clients is
unknown. Pass `--external` to opt in to an external OpenAI-compatible upstream
configured with `FREEBUFF_GATEWAY_*`; external settings without `--external`
and mixed `--native --external` flags are refused with a hint. Both paths fail
closed and must not be used to bypass Freebuff Terms of Service. Local synthetic
checks (curl, OpenAI Python 3.71.0, OpenCode v2.5.1) and monitor checks passed;
a separate live Glyph Cluster test activated a session, but native chat
returned HTTP 410 `update_required`. Activation can still spend Freebucks. See
[docs/gateway.md](docs/gateway.md) for scope, usage, diagnostics, references and
limits.

## Models and one-shot prompts

The easiest path from a prompt to a reply, without opening a chat client.

**1. See what you can use.** `models` reads the account's live Freebuff catalog
and prints each model's ID, name and open/locked state:

```bash
freebuff-auth models            # open models on the active account
freebuff-auth models -a work    # a specific account
freebuff-auth models --all      # include locked models
```

```
  ID            MODEL                          ACCESS
  m-02244092cb  Glyph Cluster                  open
  m-61c26317cc  DeepSeek V4.1 Flash Efficient  open
  ...
```

**2. Ask with an ID.** Pass any `open` ID to `ask`. It sends one prompt, streams
the reply to the terminal and exits, starting one session if the account has
none:

```bash
freebuff-auth ask -a work --model m-02244092cb 'summarize this'
freebuff-auth ask --model m-61c26317cc 'say hai'    # active account
```

Leave out `--model` to use the account's active model, or use
`--json` for a single `{account, model, text}` object in scripts. Locked IDs are
rejected before any spend; run `models --all` to check a name against its ID.

The IDs are the same ones the gateway serves at `GET /v1/models`. They come from
the server catalog and can change when it refreshes, so read `models` instead of
hardcoding an ID.

## Install

### 1. Requirements

- **Node.js 18 or newer** (only to install; the tool itself is a native Go binary).
- **The official Freebuff CLI** on your `PATH`:

  ```bash
  npm install -g freebuff
  ```

  You can skip this step: `freebuff-auth setup` checks for Freebuff and offers
  to install it, and `login`/`run` ask the same when it is missing.

### 2. Install freebuff-auth from npm

```bash
npm install -g freebuff-auth
```

Check it, and let it make sure Freebuff is there too:

```text
$ freebuff-auth setup
✓ Ready
  freebuff-auth  0.1.3
  freebuff       0.2.38  /usr/local/bin/freebuff
  accounts       0
  → freebuff-auth login --alias work   add your first account
```

When Freebuff is missing, `setup` asks before running `npm install -g freebuff`
(`setup --yes` installs without asking, for scripts). In a script or CI
(no terminal), `login` and `run` never prompt or install by themselves; they
stop with the command to run. If `FREEBUFF_BIN` points at a file that is gone,
freebuff-auth says so instead of installing over your choice.

This installs two commands, `freebuff-auth` and `freebuff-switch`, on Windows,
macOS and Linux (x64 and arm64). The single
[`freebuff-auth`](https://www.npmjs.com/package/freebuff-auth) package carries
the prebuilt binary for every platform and runs the one for your machine: no
install script (so `--ignore-scripts` works), no dependencies, nothing
downloaded after install.

Try it once without installing: `npx freebuff-auth list`.

Using pnpm, Yarn or Bun instead:

```bash
pnpm add -g freebuff-auth
yarn global add freebuff-auth
bun add -g freebuff-auth
```

### 3. Update

```bash
freebuff-auth update            # install the newest release from npm
freebuff-auth update --check    # only say whether there is one
```

`update` runs `npm install -g freebuff-auth@<latest>` for you and confirms the
new version (`npm install -g freebuff-auth@latest` does the same by hand).

Once a day freebuff-auth asks the npm registry, in the background, whether a
newer release exists, and prints a one-line notice after the command when there
is one. The request is a plain anonymous GET of the package's version: no
account, token or machine data is sent. The notice is never printed with
`--json` or when output is not a terminal.

- **Install updates automatically:** `freebuff-auth update --auto on` installs a
  new release after a command finishes (turn it off with `--auto off`).
- **Turn the check off:** set `"update": {"check": false}` in `config.json`, or
  `FREEBUFF_AUTH_NO_UPDATE_CHECK=1`.

On Windows a running `.exe` cannot be replaced, so `update` first moves the old
binary to the temp folder and removes it on a later run. If npm fails, the old
binary is put back and keeps working.

Your accounts and settings live outside the package (see
[Where your data lives](#where-your-data-lives)), so updating never touches them.
Release notes are on [GitHub Releases](https://github.com/mahdyarief/freebuff-auth-go/releases).

### 4. Verify the package (optional)

Every npm release is built and published by GitHub Actions from a tagged commit,
with [npm provenance](https://docs.npmjs.com/generating-provenance-statements):

```bash
npm audit signatures
```

The npm page shows the "Provenance" badge with the exact commit and workflow run.

### Other ways to install

**Prebuilt archives:** download the archive for your platform from
[GitHub Releases](https://github.com/mahdyarief/freebuff-auth-go/releases), check
it against `checksums.txt`, and put `freebuff-auth` and `freebuff-switch` on
your `PATH`.

**From source (Go 1.24+):**

```bash
go install github.com/mahdyarief/freebuff-auth-go/cmd/freebuff-auth@latest
go install github.com/mahdyarief/freebuff-auth-go/cmd/freebuff-switch@latest
```

## Quick start

```bash
freebuff-auth login --alias work       # log in account #1 in its own profile
freebuff-auth login --alias personal   # log in account #2
freebuff-auth list                     # accounts, Bucks/hours, running sessions
freebuff-auth run -a work              # Freebuff as "work" in this terminal
freebuff-auth run -a personal          # …and as "personal" in another one
freebuff-auth run auto                 # idle account with 20+ Freebucks that resets soonest
freebuff-auth run auto 5               # …with a fresh balance strictly above 5
```

Already logged in with plain `freebuff`? Copy that profile in with
`freebuff-auth import ~/.config/manicode --alias main` (Windows:
`%USERPROFILE%\.config\manicode`). It is copied, so a later plain
`freebuff login` in that folder cannot change the account underneath.

`freebuff-auth usage` prints this walkthrough in the terminal.

## Everyday use

### Pick an account

```text
$ freebuff-switch
Switch account  3 accounts

    #  NAME      EMAIL              BUCKS  HOURS  STATUS
  › 1  work      alice@example.com     42   8:24  ● active
    2  personal  bob@example.com        0   0:00
    3  —         carol@example.org  !auth

  ↑↓ move · enter select · r rename · d remove · c refresh bucks · q quit
```

| Key | Action |
|---|---|
| `↑` `↓` (or `k` `j`), `1`–`9` | Move the cursor |
| `Enter` | Make the account active (add `--run` to start Freebuff right away) |
| `r` | Rename the account under the cursor |
| `d` | Remove it from freebuff-auth (asks first; the profile folder is kept) |
| `c` | Refresh its Freebucks balance |
| `q`, `Esc`, `Ctrl+C` | Quit without changing anything |

When stdin or stdout is not a terminal (or `FREEBUFF_AUTH_PICKER=line` is set),
the picker falls back to a numbered prompt. The picker never makes a network
request on its own: Bucks come from the local cache until you press `c`.

### Check Freebucks

```text
$ freebuff-auth credits --all
work  alice@example.com
  Spendable   42 Freebucks  ·  8:24 hours
  Daily pool  ███████░░░░░░░░░  42 of 100 left  (8:24 of 20:00 h)
  Resets      in 5h 12m (07:00)
  Streak      +5 today
  Wallet      0  (0:00 h)  monthly bonus 10

carol@example.org
  ✗ The server rejected this account's token (401/403).
  › freebuff-auth login  log this account in again (the old entry can then be removed)
```

### Run several accounts at once

`run -a <account>` points Freebuff at that account's profile through
`FREEBUFF_CONFIG_DIR` and leaves the active account alone. `sessions` lists what
is running, and `remove` refuses to forget an account that still has a session
unless you pass `--force`.

```bash
freebuff-auth run -a work -- --continue   # arguments after -- go to freebuff
freebuff-auth run auto --continue <chat-id>
freebuff-auth sessions
```

With shared history off, `run auto --continue <chat-id>` resumes that chat
only if the auto-picked account has it in its own profile. To resume a chat
that lives on a known account, use `run -a <account> --continue <chat-id>`.

`sessions` also says what each session is doing: `working` (a turn is running),
`idle` (waiting for your next prompt), or `unknown` (it cannot tell). Use
`sessions --idle` or `sessions --working` to show only one state; `unknown`
sessions are left out when you use either filter.

Detection is standalone. freebuff-auth reads Freebuff's own `log.jsonl` and the
OS process tree at query time. No other tool is needed, no extra process runs,
and sessions you started before this feature work too. A session shows
`unknown` when its last log activity is older than 15 minutes (stale), when the
log lines do not match the known turn markers, or on an OS without process
tree support that also uses a shared project dir and cannot be matched to one
log. Raw log content and email addresses are never echoed. With `--json`, each
session adds `state`, `last_activity_at`, `active_chat_id` and `state_reason`;
they are additions only, so older scripts keep working.

Before Freebuff starts, the banner shows the account's hours (from the cache, or
one quick request) and warns when it has less than an hour even on a 1x model,
pointing at the account with the most hours left. It never stops the run, and
`--no-credits` skips it:

```text
$ freebuff-auth run -a personal
› Freebuff as personal  bob@example.com
  profile  …/profiles/login-…
  hours    0:00 h left (0 Freebucks) · resets in 1h 36m
  binary   …/freebuff.exe
  args
  ! This account has less than an hour left, even on a 1x model; Freebuff will refuse to start a session.
  › freebuff-auth run -a work  8:24 h left (cached)
```

An hour on a pricier model costs more (a 3x model uses 3 hours of balance per
hour), so an account can show hours and still be refused for that model. If
several accounts show "The accounts on this device share one daily allowance",
the server pools their daily hours for this device; that is a Freebuff rule
freebuff-auth cannot change.

Plain `run` (no `-a`) uses the active account. `switch` and `rotate` change the
active account and also sync it into the live Freebuff dir, so plain `freebuff`
follows along.

## Command reference

`<query>` is an account number (`2`), alias (`work`), email or user id. Every
command accepts `-h`/`--help`, for example `freebuff-auth run --help`.

**Accounts**

| Command | What it does |
|---|---|
| `list` (`ls`) `[--active] [--no-credits] [--refresh]` | Accounts with Bucks and running sessions |
| `login [--alias NAME]` | Run `freebuff login` in a fresh, empty profile and register it |
| `relogin <query>` | Log an account in again in its own profile (keeps its chats); fixes accounts that share one login |
| `add [DIR] [--alias NAME]` | Register an existing profile (default: the live Freebuff dir) |
| `import DIR [--alias NAME]` | Copy a profile (login, settings, chats, prompt history) into freebuff-auth and register the copy |
| `export <query> DIR [--chats]` | Write an account as a Freebuff profile folder to `import` on another computer. The token is in its `credentials.json`, so treat the folder like a password. `--chats` adds chats and prompt history; device files stay behind |
| `rename <query> NAME`, `rename <query> --clear` | Set or clear the display name |
| `remove` (`rm`) `<query> --yes [--force]` | Forget an account; its files are kept |

**Switch and run**

| Command | What it does |
|---|---|
| `switch` (`use`) `[<query>] [--run] [--no-activate] [-- ARGS]` | Make an account active; without a query, open the picker |
| `rotate [--run]` | Activate the next account in the list |
| `run [auto [<threshold>] \| -a <query>] [--fork\|--force] [-- ARGS]` | Run Freebuff as the active account, or any account with `-a`. `auto` takes an optional nonnegative decimal threshold (default 20, quota-exempt counts); an explicit N requires a fresh known balance strictly above N |
| `sessions [--idle\|--working]` | Freebuff processes started by freebuff-auth, working or idle |
| `freebuff-switch [<query>] [--run] [--no-activate]` | Shortcut for `freebuff-auth switch` |

**Freebucks and shared history**

| Command | What it does |
|---|---|
| `credits [<query>\|--all] [--refresh] [--cached]` | Daily pool, wallet and monthly bonus |
| `history status` | Mode, shared chats, linked profiles |
| `history enable --yes`, `history disable --yes` | Turn shared history on or off |
| `history sync` | Merge every profile's chats into the shared store |
| `history doctor [--fix]` | Find (and repair) broken links or half-finished migrations |
| `history export DIR` | Copy the shared chats out, without `log.jsonl` |
| `history conflicts [--clear ID]` | Chats saved because another session overwrote them |

**Maintenance**

| Command | What it does |
|---|---|
| `current`, `status`, `paths <query>` | The active account; all accounts plus sessions; where files live |
| `monitor [--cwd DIR] [--terminal NAME]... [--check] [--compact] [--reserve \| --verify ID [--recover [--confirm-folded ID [--focus-once]]]] [--watch SECONDS] [--table]` | [Session monitoring, reservation and recovery](docs/monitor.md); `--check` exits 1 when not ready (requires `--cwd` and `--terminal`); `--watch` refreshes every N seconds (N >= 5) |
| `doctor [--no-network] [--fix]` | Check everything: Freebuff, the OS credential store (save, read, delete), every account's login and token (online: that the server accepts it), shared logins, interrupted relogins and leftover folders. `--fix` removes empty folders left by failed logins and settles interrupted relogins; folders that hold a login or chats are only reported |
| `backup list`, `backup restore FILE` | Registry backups (one is taken before every change) |
| `clean` | Prune old backups, keeping the newest five of each kind |
| `alias set\|clear\|list` | Low-level alias commands (`rename` is the friendly form) |
| `setup [--yes]` | Check that Freebuff is installed; offer to install it with npm |
| `update` (`upgrade`) `[--check] [--auto on\|off]` | Install the newest freebuff-auth from npm; turn auto-update on or off |
| `usage`, `help [<command>]`, `version` (`--version`, `-V`) | Walkthrough, help, version |

**Global options:** `--json` (machine-readable output), `--no-color`, `-h`/`--help`.

## Configuration

Settings live in `~/.config/freebuff-auth/config.json`. Every key is optional:

```json
{
  "history": { "mode": "off", "fresh_trace": true, "on_busy_chat": "refuse", "guard": true },
  "credits": { "in_list": true, "ttl_seconds": 60 },
  "update": { "check": true, "auto": false }
}
```

| Key | Default | Meaning |
|---|---|---|
| `history.mode` | `off` | `off`, `link` (one shared folder, linked into each profile) or `sync` (copies kept in step). Set it with `history enable/disable`. |
| `history.fresh_trace` | `true` | Strip `traceSessionId` from another account's chat before a run |
| `history.on_busy_chat` | `refuse` | A chat another session holds: `refuse`, `fork` (continue in a copy) or `force` |
| `history.guard` | `true` | Watch chats during a run and save overwritten versions as forks |
| `credits.in_list` | `true` | Show the Bucks column in `list` (set `false` to never fetch from `list`) |
| `credits.ttl_seconds` | `60` | How long a cached balance counts as fresh |
| `update.check` | `true` | Ask npm once a day whether a newer freebuff-auth exists |
| `update.auto` | `false` | Install a newer release after a command finishes (`update --auto on`) |

**Environment variables**

| Variable | Meaning |
|---|---|
| `FREEBUFF_AUTH_HOME` | freebuff-auth's own directory (default `~/.config/freebuff-auth`) |
| `FREEBUFF_CONFIG_DIR` | The live Freebuff profile (default `~/.config/manicode`) |
| `FREEBUFF_BIN` | Path to the `freebuff` binary (default: found on `PATH`) |
| `FREEBUFF_AUTH_API_URL` | Base URL for the balance API (default `https://codebuff.com`; `NEXT_PUBLIC_CODEBUFF_APP_URL` is also honoured) |
| `FREEBUFF_AUTH_PICKER=line` | Always use the numbered picker |
| `FREEBUFF_AUTH_NO_UPDATE_CHECK=1` | Never ask npm for a newer release |
| `FREEBUFF_AUTH_REGISTRY_URL` | npm registry for the update check (default `https://registry.npmjs.org`) |
| `NO_COLOR`, `FORCE_COLOR` | Turn colour off, or force it on when output is piped |

Colour is also off when output is not a terminal, when `TERM=dumb`, and with
`--json` or `--no-color`.

## Scripting: JSON and exit codes

With `--json`, a command prints one object: the result on stdout, or an error
envelope on stderr (with a non-zero exit code). Key order is not significant.

```bash
$ freebuff-auth --json current
{"data":{"account":{"key":"…","email":"alice@example.com","alias":"work",…}},"ok":true}

$ freebuff-auth --json switch nobody          # stderr, exit 3
{"error":{"code":"not_found","message":"no account matches: nobody"},"ok":false}
```

`error.code` is one of `usage`, `not_found`, `no_active`, `conflict`,
`network`, `refused` or `error`.

Human-readable text may change between versions; the JSON shape and exit codes
will not change within a major version.

| Exit code | Meaning |
|---|---|
| `0` | Success |
| `1` | General error |
| `2` | Usage error (unknown command or bad flag) |
| `3` | Not found (no such account, no active account) |
| `4` | Conflict (for example, the new name is already used by another account) |
| `5` | Network error (balance API unreachable) |
| `6` | Refused (a destructive command without `--yes`, or a running session without `--force`) |

## Where your data lives

```text
~/.config/freebuff-auth/          (FREEBUFF_AUTH_HOME)
├── accounts.json                 registry: accounts, active, previous (schema v1)
├── config.json                   settings above
├── profiles/<id>/                one Freebuff profile per account
├── shared/                       shared chats, only when history is enabled
├── cache/credits.json            cached balances (never tokens)
├── run/<pid>.json                running sessions
└── backups/                      registry/credentials/history backups
~/.config/manicode/               the live Freebuff profile (FREEBUFF_CONFIG_DIR)
```

Login tokens stay where Freebuff puts them: in the OS keychain, keyed by the
profile's `credentials.json` path. freebuff-auth reads them only to ask for a
balance; it never refreshes, copies, prints or logs them.

## Shared history and privacy

`history enable` moves every profile's `projects/` into
`~/.config/freebuff-auth/shared/` and replaces each with a link (a symlink, or a
junction on Windows), then merges `message-history.json` (capped at 1000
entries). Only those two things are shared: `credentials.json`,
`device-key.json`, `settings.json` and `analytics-id.json` stay per account.

Every account gets its own `device-key.json`: `login` and `import` generate one
as soon as the account is registered, and `run` fills in any profile that still
lacks one before launching Freebuff, so one account never presents another's
device. The key uses Freebuff's own format (raw Ed25519 public key and PKCS#8
private key, both unpadded base64url), which Freebuff keeps and registers rather
than replacing on first run. Only the original account (the one the live profile
belongs to) inherits the live profile's key, so switching does not mint a new
device for it. No other account ever adopts the live key, and neither
`device-key.json` nor `analytics-id.json` is copied into or out of the live
profile. An existing key is never replaced; delete
`profiles/<id>/device-key.json` to rotate one.

Because chats are shared, resuming another account's chat means the Freebuff
server sees that prompt under the current account. That is the trade-off you opt
into. To limit correlation, freebuff-auth strips `traceSessionId` from chats
owned by another account before a run, so the SDK starts a fresh trace.

`history disable` copies the shared chats back into every profile before turning
the feature off. `history export DIR` writes a copy without `log.jsonl`, which is
the only file that carries a user id.

If the filesystem cannot link (FAT, some network shares), or you ask for it with
`history enable --mode sync`, every profile keeps a real copy instead: the store
is merged in before a run and out after it, the newest version of a chat wins,
and a losing copy that has messages the newer one lacks is kept as a separate
chat (it shows up in `/history`, listed in `shared/conflicts.json`) instead of
being thrown away. Link mode falls back to this automatically and says so:
`Shared history is on (sync mode; links unavailable)`.

### Two sessions, one chat

Freebuff rewrites a chat's whole transcript on every save, so two sessions on
the same chat overwrite each other's turns. That can happen with shared history
(two accounts) or with one account in two terminals. freebuff-auth guards
against it in three ways:

- **At launch.** `run --continue <id>`, `run -- --continue <id>`, and a bare `--continue` (resolved to
  the chat Freebuff would pick), are refused when another session holds that
  chat:

  ```text
  ✗ chat 2026-11-28T10-41-07.123Z is already in use by another session (pid 4120);
    pass --fork to continue in a copy, or --force to share it anyway
  ```

  `--fork` continues in a copy of the chat; `--force` shares it anyway. Set the
  default with `history.on_busy_chat` (`refuse`, `fork` or `force`).
- **While running.** freebuff-auth watches the account's chats. If another
  session overwrites a chat (for example one you picked in `/history` inside the
  TUI), the overwritten version is saved as a new chat, never written back over
  the original.
- **After Freebuff exits**, you are told:

  ```text
  ! Chat "Refactor auth" was also written by another session.
    The version it overwrote is saved as chat 2026-11-29T08-12-44.901Z.
    › freebuff-auth run -a work -- --continue 2026-11-29T08-12-44.901Z
  ```

`freebuff-auth history conflicts` lists every saved fork (`--clear <id>` forgets
one; the chat itself stays in `/history`), `history status` and `history doctor`
mention them, and `list` shows `running ×2 (same chat)`. A plain `freebuff`
started without freebuff-auth is not watched, but a freebuff-auth session on the
same chat still saves what it loses. Turn the watcher off with
`"history": {"guard": false}`.

## Freebucks balance

The balance comes from `GET /api/v1/freebuff/session` (`freebucks` field), the
same endpoint the Freebuff client uses. Only a plain GET is sent, with no
heartbeat, instance or device-signature headers. Values are cached for 60 s in
`cache/credits.json` and shown as:

| Shown | Meaning |
|---|---|
| `42` | Freebucks you can spend now |
| `42*` | Last known value; the server could not be reached |
| `0` | Nothing left in the daily pool or wallet |
| `!auth` | The server rejected the token: log the account in again |
| `∞` | Quota exempt |
| `—` | Not fetched yet, or no balance in the response |

If that endpoint answers 404/405 (older or newer server), the balance falls back
to `POST /api/v1/usage`, which sends `{"fingerprintId":"cli-usage","authToken":…}`
in the request **body** and reports `remainingBalance`; the token never appears in
a URL or a log line. The fallback cannot see the daily pool or wallet, so those
cells show `n/a`. Pick an endpoint explicitly with `credits --source session`,
`--source usage` or `--source auto` (the default).

### Bucks and hours

Freebuff itself shows balances as **hours**: 1 hour = 5 Freebucks, which is an
hour on the cheapest metered model. The HOURS column and `credits` use the same
rule, as `hours:minutes`, rounded down (`15` Bucks → `3:00`, `1` Buck → `0:12`).
A pricier model uses balance faster: a "3x" model uses 3 hours of balance per
hour of session, so `3:00` of balance lasts one hour on it. Per-model prices
are set by the server and shown in Freebuff's model picker. In `--json`, both
`list` and `credits` add `"minutes"` (spendable balance in whole minutes, or
`null` when there is no usable number).

Each `list` makes one request per account from your IP, which is a possible
correlation signal; that is why `--no-credits` and `"credits": {"in_list": false}`
exist. The daily pool can be shared per device; the server's note is printed
as-is. See [ADR 0005](docs/adr/0005-freebucks-balance.md).

## Migrating from the Rust version

`accounts.json` keeps schema v1, so the registry stays compatible in both
directions; new settings live in `config.json`. The Go binary reads the same
`~/.config/freebuff-auth`, so your accounts are already there. Profile folders
are never renamed, because the keychain item is keyed by the absolute
`credentials.json` path.

## Troubleshooting

| Symptom | Fix |
|---|---|
| `Accounts #1, #2 use the same login` | Those profiles hold one token, so Freebuff signs them in as one account and they show one balance. Run `freebuff-auth relogin 2` (and so on) and sign in with that account's own email. Close that account's Freebuff session first. |
| `the Freebuff CLI is not installed` | `freebuff-auth setup` (or `npm install -g freebuff`), or point `FREEBUFF_BIN` at it |
| `FREEBUFF_BIN points at … which does not exist` | Fix the path, or unset `FREEBUFF_BIN` to use the one on `PATH` |
| `npm finished, but freebuff is still not on PATH` | Open a new terminal; check that `npm prefix -g` (its `bin` on macOS/Linux) is on `PATH` |
| Bucks shows `!auth` | The token expired or was revoked. Run `freebuff-auth login` for that account, then `remove` the old entry |
| Bucks shows `—` or `42*` | The API was unreachable. `freebuff-auth credits --refresh`, or check `doctor` |
| `remove` is refused | The account has a running session. Stop it, or pass `--force` |
| `/history` looks wrong after enabling sharing | `freebuff-auth history doctor --fix` |
| Something went wrong with the registry | `freebuff-auth backup list`, then `backup restore <file>` |
| `unused-profiles`: folders no account uses | `freebuff-auth doctor --fix --prune` deletes the ones whose chats all live in the shared store or another profile (each is copied to `backups/` first, and its credential item is removed). Folders holding a chat nothing else has stay and are listed by name, so you can delete each on purpose. To bring one back first: `freebuff-auth import profiles/<folder>` |
| Strange characters instead of colours | Use `--no-color` or set `NO_COLOR=1` |

`freebuff-auth doctor` checks everything at once; `--fix` repairs what it can and
`--prune` also drops the unused profile folders that lose nothing.

## Uninstall

```bash
freebuff-auth history disable --yes   # only if shared history is on: gives each profile its own copy back
npm uninstall -g freebuff-auth
```

Your accounts stay in `~/.config/freebuff-auth`; delete that folder only if you
no longer need those profiles. The live Freebuff profile (`~/.config/manicode`)
is never removed.

## Development

```bash
make build        # build both binaries into bin/
make verify       # vet + every test, inside the sandbox
make verify-full  # + harness, e2e, cross-OS vet, smoke, docs (never touches your real data)
```

Every test and smoke run goes through `scripts/sandbox.sh`, which points
`HOME`, `FREEBUFF_AUTH_HOME`, `FREEBUFF_CONFIG_DIR` and `FREEBUFF_BIN` at a
throwaway directory and the balance API at loopback.

See [docs/RELEASING.md](docs/RELEASING.md) for how releases reach GitHub and npm,
[AGENTS.md](AGENTS.md) for the build, test and safety rules,
[docs/internals](docs/internals/README.md) for the module map, and
[docs/adr](docs/adr) for design decisions.

## License

MIT. Derived from freebuff-auth (MIT, © 2026 Freebuff Auth contributors). See [LICENSE](LICENSE).
