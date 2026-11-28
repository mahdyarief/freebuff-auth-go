---
title: Chat guard compares message ids and ignores user-only losses
author: Mahdy
date: 2026-11-28
branch: main
cost: { minutes: 334, tokens: 1767713 }
id: l-ca94c463
scope: repo
status: active
src: agent
touches:
  - README.md
  - e2e/e2e_test.go
  - e2e/run_balance_test.go
  - e2e/setup_test.go
  - e2e/update_test.go
  - internal/cli/app.go
  - internal/cli/cmd_current_status.go
  - internal/cli/cmd_list.go
  - internal/cli/cmd_rotate_remove.go
  - internal/cli/cmd_run.go
---

## Decided
The concurrent chat guard detects an overwrite when messages of the last seen
transcript are missing from the new one, matching by Freebuff's message id.
A loss made only of user-variant messages is NOT an overwrite.

## Tried and ruled out
- Comparing whole messages (JSON DeepEqual): Freebuff edits messages in place
  (streaming content, isComplete, collapse flags), so every checkpoint looked
  like a divergence.
- Snapshot files under shared/.guard with per-chat locks: unnecessary; each
  watcher keeps its own snapshots in memory and the locked conflicts.json index
  (branch_head) deduplicates forks between watchers.

## Watch out
- Freebuff removes queued "steering" user messages on interrupt and requeues
  them (use-send-message.ts), so user-only losses are legitimate. Real
  overwrites always lose an AI reply too.
- /compact does not delete transcript messages; /new moves to a new chat dir.
- A --fork at launch must never be deduplicated, or two sessions end up on the
  same fork again.
- e2e reports() is ordered by pid filename, not time: diff by pid, never slice
  by count.

In the code: internal/history/guard.go (Diverged, ForkChat, Guard),
internal/cli/cmd_run.go (on_busy_chat, --fork), docs/adr/0006-concurrent-chat-guard.md
