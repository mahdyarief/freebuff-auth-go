# ADR 0006: Concurrent chat guard

**Status:** Accepted
**Date:** 2026-11-29
**Plan:** `docs/exec-plans/active/2026-11-28_concurrent-chat-guard.md`

## Context

Freebuff does not lock a chat. On every checkpoint `saveChatState`
(`cli/src/utils/run-state-storage.ts`) rewrites the whole `run-state.json` and
`chat-messages.json` from the process's memory (temp file, then rename). When
two sessions hold the same chat, the last writer wins and the other session's
turns vanish from disk, although they are still in its memory:

```
A: load X (m1..m5)          B: load X (m1..m5)
A: a6 → writes m1..m5,a6
                            B: b6 → writes m1..m5,b6   (a6 gone)
A: a7 → writes m1..m5,a6,a7                            (b6 gone)
```

Shared history makes this much more likely (every account sees every chat), but
it also happens with one account in two terminals.

A session can come to hold a chat in four ways:

| # | Path | Can freebuff-auth see it? |
|---|---|---|
| P1 | `run -- --continue X` | Yes, from the arguments |
| P2 | `run -- --continue` (Freebuff picks the newest chat) | Yes, by resolving the id with Freebuff's own rule |
| P3 | `/history` inside the TUI | No: the child owns the terminal |
| P4 | plain `freebuff` without the wrapper | No |

P3 and P4 cannot be prevented, so the guard has layers: prevent what can be
prevented, detect and save what cannot.

## Facts from the Freebuff source (checked 2026-11-29)

- Message ids are stable across checkpoints: `user-<ms>`, `sys-<ms>`,
  `ai-<ms>-<random>` (`utils/ai-message-id.ts`), `bash-result-…`, `divider-…`,
  `error-…`.
- Message contents change in place (streaming, `isComplete`, collapse state), so
  only ids can be compared.
- `/compact` sends a prompt; it does not remove transcript messages. `/new`
  rotates to a new chat folder.
- The only removal is of queued "steering" user messages on an interrupt
  (`use-send-message.ts`); they are requeued and sent again.

## Decision

**L1, prevent at launch.** A bare `--continue` is resolved to an explicit id
(newest `run-state.json`/`chat-messages.json` in the current project, as
`getMostRecentChatDir` does). If another live session holds that chat,
`history.on_busy_chat` decides: `refuse` (default, exit 6 with a hint), `fork`
(copy the chat and continue the copy) or `force` (old behaviour). `run --fork`
and `run --force` override the setting.

**L2, detect while running.** During every `run`, a watcher polls the profile's
chats (every 2 s, `stat` only). When a transcript changes it is read and
compared with the last version this watcher saw. If messages of the earlier
version are missing, another session overwrote it. A loss made only of user
messages is ignored (steering removal); an overwritten branch always loses an
AI reply too, and a lost user message is written again by its own session.
A last poll runs when Freebuff exits.

**L3, save as a fork.** The overwritten version becomes a new chat beside the
original: Freebuff's id format, `chat-messages.json` and `run-state.json` from
the snapshot, `traceSessionId` removed, the title kept, `chat-meta.json` left
out (Freebuff re-reads the transcript). It is written to `chats/.tmp-<id>` and
renamed. `shared/conflicts.json` indexes it with the first lost message as the
branch head; a later, longer loss of the same branch updates that fork, so a
long back-and-forth produces at most one fork per branch. Index updates are
serialised by a file lock, so two watchers seeing the same overwrite make one
fork.

**L4, tell the user** only after Freebuff gives the terminal back (output during
the session would corrupt the TUI): a notice with the `--continue` command,
`history conflicts`, a line in `history status`/`doctor`, and `running ×2 (same
chat)` in `list`.

Sync mode uses the same fork function and index for its newest-wins losers.

## Alternatives rejected

| Decision | Rejected | Why |
|---|---|---|
| Compare file contents (message ids) | Attribute writes per process (handles, ETW/inotify, patching Freebuff) | Not portable, or needs Freebuff changes; the content alone proves something was lost |
| Fork | Merge both branches into one transcript | `run-state.json` holds the model's session state; merging two is meaningless and could break resume |
| Default `refuse` | Default `fork` | No surprise chats; forking is a conscious choice |
| Snapshots in the watcher's memory | Snapshot files under `shared/.guard/` with a per-chat lock (the plan's first design) | Each watcher only needs what it saw itself; the locked index already deduplicates forks between watchers; no transcript copies left on disk |
| Silent during the session | Mid-session notification | It would corrupt the TUI |

## Consequences

- No message is lost in the tested ping-pong and in-TUI cases (e2e `TestGuard_*`).
- The watcher only reads chat folders; forks are always new folders.
- A plain `freebuff` session without the wrapper is not watched; a wrapper
  session on the same chat still is.
- An overwrite that happens and is overwritten again between two polls, with
  neither session writing again, can be missed; the final poll at exit narrows
  this.
- Transcripts larger than 32 MB are not read.
- `history.guard: false` turns the watcher off.
