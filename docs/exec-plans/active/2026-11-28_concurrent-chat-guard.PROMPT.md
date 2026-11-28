# Agent prompt: concurrent chat guard

Paste the block below into a fresh agent session started in the repo root.
Start it only after the history-e2e plan's task **C2b** is ☑: layer L1
depends on it.

---

You are working in the Go repo `freebuff-auth-go`, a multi-account manager for
the Freebuff CLI. Execute
`docs/exec-plans/active/2026-11-28_concurrent-chat-guard.md`, phases G0 to G3.

## Goal

When two sessions hold the same Freebuff chat, no message may ever be lost.
Freebuff rewrites the whole chat on every checkpoint, so the last writer wins.

The fix has four layers:

- **L1:** prevent the conflict at launch.
- **L2:** detect overwrites from file contents.
- **L3:** save the losing branch as a fork chat.
- **L4:** tell the user after the session ends.

## Read first

1. The plan above: design, decisions, tasks, risks.
2. `docs/exec-plans/active/2026-11-28_history-e2e-and-gaps.md`: the hard rules
   section, and task C2b.
3. `docs/adr/0003-shared-history.md`.
4. Code:
   - `internal/cli/cmd_run.go` (`ensureChatUnused`, `continuedChatID`)
   - `internal/runs/`
   - `internal/history/history.go` (sync "loser is kept aside")
   - `internal/testutil/fakefreebuff/fake.go`
   - `e2e/`

## Hard rules

- **Sandbox only.** Run the binary and tests only via `bash scripts/sandbox.sh`
  or `make`. Never touch `~/.config/freebuff-auth`, `~/.config/manicode` or the
  real keychain. Never print tokens or credentials.
- **The watcher never writes into a chat folder Freebuff owns.** Forks always
  go to a new folder through tmp + rename.
- **Test-only env vars** (`FREEBUFF_AUTH_TEST_GUARD_MS`, fake `FAKE_*`) take
  effect only inside the sandbox.
- **G0.1 comes first.** Confirm the facts it lists from the Codebuff sources via
  `gh api repos/CodebuffAI/codebuff/contents/<path>`: message ids, id
  stability, and compaction behaviour. Record what you found in the plan's
  Decision log. If a fact cannot be confirmed, stop G2 and report it. Do not
  guess.
- **TDD.** Write a red test, then make it green, then run
  `bash scripts/sandbox.sh go test ./...`.
- **Git.**
  - One small commit per task.
  - Stage explicit paths only.
  - End every commit message with
    `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
  - No push, tag, release or npm publish.
- **Windows host.** The Bash tool is Git Bash. Write multi-line scripts to a
  file or use the Edit tool instead of heredocs with `\n`.
- **Status markers.** Update the ☐/◐/☑ markers in the plan as you go.

## Done means

- `make e2e` passes, including the guard scenarios: G1.3, the ping-pong test
  G2.4 and the in-TUI switch test G2.5. In G2.4 and G2.5 every message from
  both sessions must exist in the original chat or its fork.
- `make verify-full` is green.
- ADR 0006 and the README section are written.

## Final report

1. Real `make e2e` output: the `--- PASS` / `--- FAIL` lines.
2. `git log --oneline origin/main..HEAD`.
3. The G0.1 findings.
4. Every bug found and its fix commit.
5. Any task not ☑, and why.
