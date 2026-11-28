# Agent prompt: history E2E + gaps

Paste the block below into a fresh agent session started in the repo root
(`D:\Github\agent-workspace\freebuff-auth-go`).

---

You are working in the Go repo `freebuff-auth-go`: a multi-account manager for
the official Freebuff CLI, published on npm as `freebuff-auth` (current release
v0.1.1). Your job is to execute the plan in
`docs/exec-plans/active/2026-11-28_history-e2e-and-gaps.md`, Phases A through C,
and stop before Phase D.

## Read first, in this order

1. `docs/exec-plans/active/2026-11-28_history-e2e-and-gaps.md`: your task list,
   rules and definition of done. Follow it.
2. `docs/exec-plans/active/2026-11-28_go-rewrite-and-shared-history.md`: the
   parent plan. Read the scenario table J1–J16 and the "Fake Freebuff" and
   "Fake API" sections.
3. `docs/adr/0003-shared-history.md` and `docs/adr/0005-freebucks-balance.md`.
4. Code:
   - `internal/history/history.go`
   - `internal/cli/history_hooks.go`
   - `internal/cli/cmd_history.go`
   - `internal/cli/cmd_run.go`
   - `internal/testutil/fakefreebuff/fake.go`
   - `internal/testutil/fakeapi/`
   - `e2e/e2e_test.go`: reuse `newEnv`, `addProfile`, `registryHash`,
     `reports`, `tableRow` and the J1 v1-key helper.

## Hard rules (non-negotiable)

- **Sandbox only.** Run the binary and the tests only through
  `bash scripts/sandbox.sh <cmd>` or `make` targets. Never read or write
  `~/.config/freebuff-auth`, `~/.config/manicode`, or the real OS keychain or
  Credential Manager. Never run an installed `freebuff-auth` or `freebuff`
  against real data.
- **Secrets.** Never print, log, write or commit tokens, `credentials.json`
  contents or `device-key.json`.
- **Architecture.** `internal/history` and `internal/credits` must not import
  `registry` or `tokenstore`. The harness enforces this.
- **Test hooks.** Test-only hooks (`FREEBUFF_AUTH_TEST_CRASH_AT`,
  `FREEBUFF_AUTH_TEST_NO_LINKS`) must be honoured only when `internal/sandbox`
  reports an active sandbox. Add a unit test proving they are ignored outside
  it.
- **TDD.** Write the test, watch it fail for the right reason, implement, watch
  it pass, then run `bash scripts/sandbox.sh go test ./...`.
- **Suspected bug.** The plan describes a suspected bug: `Enable` links profiles
  even in sync mode. Prove it with a red J11 test before fixing it. If it turns
  out not to be a bug, say so and record it in the plan's Decision log.
- **Don't guess.** If a fact is unknown (for example the BYOK marker field in
  C2), look it up in the Codebuff sources via `gh api` (repo
  `CodebuffAI/codebuff`). If it is still unclear, mark the task ◐, explain why
  in the Decision log and move on.
- **Git.**
  - Make one small commit per task.
  - Stage explicit paths only; never `git add -A` or `git commit -a`.
  - End every commit message with
    `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
  - Do not push, tag, run `make release` or `npm publish`. Do not rewrite
    history.
- **Windows host.** The Bash tool is Git Bash. If a heredoc mangles `\n` in an
  inline Python or Go snippet, write the script to a file first, or use the
  Edit tool.
- **Status markers.** Update the ☐/◐/☑ markers in the plan as you go, and commit
  that change with the task it describes.

## Order

A0 → A1 → A2 → J6 → J7 → J8 → J9 → J10 → J11 (expected red) → B-fix → J12 → J13 → J15 → C1 → C2 → C2b → C3.

If a J test exposes a product bug other than the suspected one:

1. Fix it in its own commit with a regression test.
2. Note it in the plan's Decision log.
3. Continue.

## Done means

- `make e2e` lists J1 through J16 as PASS.
- `make verify-full` is green.
- The plan's markers are accurate.
- The working tree is clean, apart from the pre-existing untracked
  `.trail/cache/` and `MEMORY.md`.

## Final report

Your final message must contain:

1. The real `make e2e` output: the `--- PASS` / `--- FAIL` lines.
2. `git log --oneline origin/main..HEAD`.
3. Each bug found, its cause and its fix commit.
4. Any task not ☑, and why.
5. The exact commands for Phase D that the user must approve: push, then
   `make release VERSION=v0.1.2`, then the M1–M6 manual checks.

Do not claim anything is done without the command output that proves it.
