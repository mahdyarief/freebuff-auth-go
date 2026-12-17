# Session monitoring

Run `freebuff-auth monitor` for a table or append `--json` for a single
`{"ok":true,"data":{...}}` response. Use `--watch 10` for a foreground
refresh every ten seconds (minimum five seconds, one JSON object per cycle).
There is no background service, model request, terminal input or session cleanup.

```sh
freebuff-auth monitor --json
freebuff-auth monitor --cwd "$PWD" --terminal "$HANDLE" --check --json
```

Inside an Orca session or when you specify a terminal handle, the monitor
automatically checks Orca terminals on Linux. Otherwise it reads local sessions,
including gateway records, and skips stale records without deleting them.
Local activity alone never grants reuse.

## Automation

Build the optional monitor-only launcher with
`go build -o bin/freebuff-monitor ./cmd/freebuff-monitor`. The names
`freebuff-monitor` and `freebuff-ready` also work as symlinks to an installed
version of freebuff-auth containing this command. Both names default to flat
JSON for existing bot prechecks. The second implies `--check`.

Use `--check` with the exact Freebuff project directory and one or more
repeated `--terminal` handles before reuse. The workspace root may differ.
A check exits 0 only when every requested handle is ready, 1 for a known
blocker, 2 on unknown status, invalid arguments or failed observation.
Without a check, known blockers are informational. Check and watch are exclusive.

Each snapshot includes adapter, timestamp (UTC), elapsed_ms, total, summary
and results. Per-row fields include PID, cwd, state, state_reason, timestamps
when available, status and reason. The adapter adds terminal_info, screen,
model, remaining, draft (empty, possible or unknown), queue_signal,
dialog_signal, mail_count, dispatches, dispatch_details and
dispatch_scope_complete where observable. Mail count is independent of the
screen queue signal. A negative mail count indicates an unreadable inbox.
No raw screen text, draft contents, mail bodies or account keys are emitted.

The Orca adapter uses local /proc and the read-only terminal list/read and
orchestration worker-list/inbox commands. It rechecks process identity,
terminal incarnation, screen and dispatches. A candidate requires an idle
Glyph Cluster session with time remaining, an empty composer, no visible
queue or warning, no pending mail and no blocking dispatch. Only the read-only
`worker-list` subprocess omits `ORCA_AGENT_SESSION_ID` to request dispatches
across runs. The caller, terminal reads and inbox keep their original context.
If Orca still returns a restricted scope, an otherwise idle candidate stays
`unknown` with reason `partial_dispatch_scope` and cannot pass a reuse check.
Missing evidence never falls back to local readiness. Screen parsing is
heuristic and may reject unfamiliar UI versions.

Require `reuse_eligible: true` for a specific handle and project. This is a
point-in-time observation, not a reservation. Recheck ownership, permission,
credits and current task before dispatch. Never launch a replacement or
resend input solely because a check fails.

## Extension boundary

The CLI composes a read-only session source with an optional
`internal/monitor.Adapter`. Provider-specific commands and Linux identity
checks live under `internal/monitor/orca`. New providers can implement the
same adapter contract without changing session storage or the local reader.
