# Session monitoring

Run `freebuff-auth monitor` for a table or append `--json` for a single
`{"ok":true,"data":{...}}` response. Use `--watch 10` for a foreground
refresh every ten seconds (minimum five seconds, one JSON object per cycle).
Default observation is read-only. Only explicit recovery can send a key.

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
model, remaining, draft (empty, possible, folded or unknown), queue_signal,
dialog_signal, mail_count, dispatches, dispatch_details and
dispatch_scope_complete where observable. Mail count is independent of the
screen queue signal. A negative mail count indicates an unreadable inbox.
No raw screen text, draft contents, mail bodies or account keys are emitted.

The Orca adapter uses local /proc and the read-only terminal list/read and
orchestration worker-list/inbox commands. It rechecks process identity,
terminal incarnation, screen and dispatches. A candidate requires an idle
Glyph Cluster session with a valid timer when displayed, an empty composer, no visible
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

## Coordinating multiple workers

Use the exact project directory. Pass only terminals approved for this task.
Append `--compact` for reduced JSON. Observation recommends a ready terminal
by remaining time and free context for Glyph Cluster. A zero Bucks balance
or a zero daily allowance does not disqualify this unmetered model. Credit
comes from the fresh local cache and may be absent. No balance request is made.

```sh
freebuff-auth monitor --cwd "$PWD" --terminal "$A" --terminal "$B" --reserve --compact
# Dispatch once through Orca using only the returned selected handle.
freebuff-auth monitor --cwd "$PWD" --terminal "$SELECTED" --verify "$DISPATCH" --compact
```

Reservation returns exit 0 when one handle is selected. A five-minute local
lease coordinates callers sharing the same registry. It cannot exclude manual
input or other tools. Run `--verify` again after success when the terminal is
idle. A settled dispatch from the current run releases its matching reservation
(`lease_released=true`) when the screen is clear and dispatch coverage is complete.
Reserve again immediately before the next task. If ownership, timing or idle
state is uncertain, the lease retains its original expiry. Recheck before dispatch. Verification exits 0 for
working or a successful dispatch, 1 for unconfirmed progress
and 2 for unknown evidence. A finished turn alone can also reflect a failed
request or session expiry. Check the outcome separately. Two and five minutes
of inactivity prompt inspection. An active child process warrants waiting.

When a worker returns a final answer without a recorded completion,
`--verify` can return `progress=completed_unreported` and
`action=verify_result` (exit 1). Review the answer and acceptance tests before
closing the item. Do not resend the prompt. This signal neither sends
`worker_done` nor changes the dispatch outcome. It also works for a recently
abandoned dispatch if the answer predates abandonment and the same session
has not moved on. A normal reported success remains `dispatch_succeeded`.

The Orca adapter checks the latest 4 MiB of the attributed Freebuff log for
a nonempty final response and successful turn boundary matching the terminal,
task, dispatch, process and time window. It emits no prompt, answer or log path.
Missing evidence or unfamiliar log formats leave completion unconfirmed.

Only if needed, append `--recover` to the verification command. The original
coordinator must hold the lease and own the accepted dispatch. A verified
visible draft matching the brief or a transient retry control can receive one
Enter. By default, collapsed pastes, unclear identity, warnings, busy sessions, queues,
expired timers and explicit service refusals block recovery. The attempt is recorded
before sending, even if delivery fails. A folded attachment appears as `folded_draft` with action `inspect_draft`.
During authorized recovery, the monitor checks up to three more times for
the full text to become visible. A preview and character count cannot prove
the contents. The complete composer must match the dispatch on two reads.
After Enter, up to three observations without further input check for progress.
Only `working` or `dispatch_succeeded` confirms progress with exit 0.
If progress remains uncertain, inspect the session without resending.
An expired session needs a checkpoint and a new authorized session.

### Explicit approval for a folded follow-up

Only after the operator approves the specific hidden draft, the original
coordinator can append `--confirm-folded ID` to `--verify ID --recover`.
The two IDs must match. Never set this option by default or use it on a
schedule. A single card, empty text field, matching preview and UTF-16 count
are checked twice against the dispatch brief. These checks cannot distinguish
different hidden text of the same length with the same prefix. Without
approval, leave the card in place. The original lease, ownership, idle
checks and one-attempt limit still apply.

When the operator also approves a temporary focus change for that dispatch,
add `--focus-once` to the confirmed recovery. A background Freebuff composer
can accept pasted text while ignoring Enter. The monitor can send a terminal
focus-in event without switching tabs. It samples the blinking cursor across
a full cycle, checks the card again, and requires the cursor to be visible
before sending Enter. It requests focus-out afterwards, including on a failed
check, only for the same live terminal incarnation. `focus_restore=true`
means the restore request was accepted. `focus_unconfirmed` blocks Enter.
Do not retry or clear the attempt marker. Ordinary observation never sends focus.

After Enter, `submission=unconfirmed` means there is no evidence yet of a task starting.
`submission=observed` indicates working, dispatch success or a completed
response pending verification. Check
`progress` and do not repeat the request if delivery remains uncertain.

## Extension boundary

The CLI composes a read-only session source with an optional
`internal/monitor.Adapter`. Provider-specific commands and Linux identity
checks live under `internal/monitor/orca`. New providers can implement the
same adapter contract without changing session storage or the local reader.
