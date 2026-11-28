---
title: "The test sandbox must also redirect temp dirs, or every e2e test is refused by the sandbox guard"
author: Mahdy
date: 2026-11-28
branch: main
cost: { minutes: 45, tokens: 331336 }
id: l-eed32f7b
scope: repo
status: active
src: agent
touches:
  - docs/exec-plans/active/2026-11-28_go-rewrite-and-shared-history.md
  - e2e/e2e_test.go
  - internal/cli/cmd_list.go
  - internal/registry/golden_test.go
  - internal/registry/registry.go
  - internal/registry/testdata/rust-v0.2.0/accounts.json
  - ".github/workflows/ci.yml"
  - cmd/freebuff-auth/main.go
  - cmd/freebuff-switch/main.go
  - internal/cli/errors.go
---

## Decided
Running `go test` through the sandbox script keeps the sandbox guard fully on, and the script also points TMP, TEMP and TMPDIR inside the sandbox dir. Tests create their homes with t.TempDir() and build the fake Freebuff binary into temp. With temp inside the sandbox, those paths pass the guard's "must be under FREEBUFF_AUTH_SANDBOX" check.

## Tried and ruled out
- Wrapping `go test` in the sandbox without moving temp. Every e2e test and part of internal/cli failed with "exit status 70": tests inherit FREEBUFF_AUTH_SANDBOX, but their t.TempDir() paths sit in the real %TEMP%, outside the sandbox.
- Running tests without the sandbox at all. Rejected: it was the old Makefile pattern behind the 2026-11-28 incident (smoke commands wiped the real accounts.json).

## Watch out
- Never put state-changing commands (switch, rotate, remove, login, add, import, rename, history enable) in the smoke target. It must stay read-only.
- Do not use `exec "$@"` in the sandbox script. exec skips the EXIT trap, so the sandbox dir is never deleted.
- On Git Bash, convert the sandbox path with `cygpath -m`, so the native Windows binary compares paths in the same form.

In the code:
- scripts/sandbox.sh, scripts/sandbox.ps1: export TMP/TEMP/TMPDIR=$SANDBOX/tmp, HOME/USERPROFILE, FREEBUFF_AUTH_STORAGE=file, FREEBUFF_AUTH_API_URL=http://127.0.0.1:9.
- internal/sandbox/sandbox.go Guard(): exits 70 unless FREEBUFF_AUTH_HOME, FREEBUFF_CONFIG_DIR and FREEBUFF_BIN are under the sandbox.
- Makefile: test/harness/e2e/smoke all go through $(SANDBOX); _smoke-internal refuses to run without FREEBUFF_AUTH_SANDBOX.
