# ADR 0007: Session activity (working / idle / unknown)

**Status:** Accepted
**Date:** 2026-12-14
**Owner:** -

## Context

Users run several Freebuff sessions at once (see [ADR 0004](0004-parallel-run-model.md)).
`sessions` already lists them, but it does not say whether a session is busy
working on a prompt or waiting for the user. That answer tells the user whether
it is safe to close a terminal, and which account is free to pick up work.

Freebuff writes a per-chat log (`log.jsonl`) in every chat folder. Its lines are
JSON (pino) with `pid`, `timestamp` and `msg`. Turn boundaries appear as
messages: `[send-message] Sending message with sdk run config` starts a turn,
and `Main prompt finished` ends one. Other end markers exist:
`[message-queue] Processing lock released`, `Agent execution failed`,
`Free session ended in AI SDK stream`, `[chat-runtime] Freebuff session over`.
Housekeeping lines (`Conversation summary`, `Compaction`, `Context compaction`)
are not turn boundaries.

The log also carries `userEmail` and other raw content. Reading it must never
leak that data.

## Decision

**Option C: query-time detection, no daemon.** `sessions` reads the logs and
the OS process tree when it runs. No background process, no PTY, no wrapper
around the session is needed. Sessions started before this feature work too,
because the log already exists on disk.

1. **Match process to log.** Each running session is matched to the log lines
   with its `pid`. The OS process tree is read without cgo (`golang.org/x/sys`),
   so the build stays `CGO_ENABLED=0` on Windows, macOS and Linux.
2. **Read the turn state from the log.** Start markers mean `working`; end
   markers mean `idle`. Housekeeping lines are skipped.
3. **Stale valve.** If the last matching log activity is more than 15 minutes
   old, the state is `unknown` with reason `stale`. A turn can run long, but
   after that the log proves nothing.
4. **Fallbacks.** A candidate log with no recognizable turn marker gives
   `unknown`. With no process tree (unsupported OS) and a shared project dir,
   only an unambiguous candidate (exactly one session for that profile and
   project) is used; otherwise `unknown` with reason `ambiguous`. A session
   with no candidate log at all, running more than 30 seconds, is `idle` with
   reason `no-log`.
5. **Output.** `sessions` shows `working`, `idle` or `unknown`. `--idle` and
   `--working` filter to one state and exclude `unknown`. `--json` adds
   `state`, `last_activity_at`, `active_chat_id` and `state_reason`. Additive
   fields only; existing JSON consumers keep working.
6. **Privacy.** Only `pid`, `timestamp` and `msg` are read from each line.
   Raw log lines and `userEmail` are never stored, printed or put in JSON.

## Alternatives rejected

| Decision | Rejected | Why |
|---|---|---|
| Query-time log reading (Option C) | PTY / output monitor (Option A) | Breaks sessions started before the feature; TUI redraws are not work; needs `creack/pty`, new terminal handling and ConPTY risk on Windows |
| Log markers as the signal | Pure OS signals: CPU, children, mtimes (pure Option B) | A working session waiting on the model uses ~0 CPU and always has children; mtime moves for reasons other than a turn. Darwin CPU sampling needs cgo, which breaks `CGO_ENABLED=0` |
| `unknown` on doubt | Guess `working` or `idle` | A wrong guess is worse than no answer: it can make the user close a busy session |
| 15-minute stale threshold | No threshold, or a much shorter one | Without it, an old log line (for example from a crashed turn) reads as `working` forever. Too short, and a genuinely long turn reads `unknown` |
| Read only `pid`/`timestamp`/`msg` | Store or echo whole log lines | Log lines can carry `userEmail` and prompt content; see the privacy rule in the Decision |

## Consequences

- `sessions`, `status` and `list` can show working vs idle with no new process,
  no PTY, and no change to how sessions are started.
- The detector depends on Freebuff's undocumented log messages. If Freebuff
  renames them, detection degrades to `unknown` instead of failing; the stale
  valve and the unknown fallbacks keep output safe.
- Process-tree support differs by OS. Where it is missing and chats are shared
  between profiles, states can be `unknown`/`ambiguous` even for healthy
  sessions.
- The 15-minute stale valve means a very long turn with no log activity for
  over 15 minutes shows `unknown` until the next log line arrives.
- Serializing the fake: `FAKE_TURN=working|idle` in `internal/testutil/fakefreebuff`
  writes the same marker lines, so detector tests need no model.
