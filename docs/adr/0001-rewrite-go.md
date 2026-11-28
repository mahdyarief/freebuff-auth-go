# ADR 0001: Rewrite freebuff-auth from Rust to Go

**Status:** Accepted
**Date:** 2026-11-28
**Owner:** -

## Context

freebuff-auth currently exists as a Rust CLI (v0.2.0). The project is being rewritten in Go
to take advantage of Go's simpler cross-compilation story (single static binary per target,
no runtime), easier Windows support story, and the availability of a reference Go codebase
(agy-auth) for CLI structure, harness, and testing patterns.

The rewrite must be a drop-in replacement: same `accounts.json` v1 registry schema, same
CLI paths, same environment variables, same binary names (`freebuff-auth` and
`freebuff-switch`).

## Decision

Rewrite freebuff-auth in Go as `github.com/mahdyarief/freebuff-auth-go`, Go 1.24, adopting
the CLI structure from agy-auth (`internal/cli` with `CommandSpec`-driven dispatch, JSON
envelope output, backup/harness patterns) while reusing the existing partial registry port
(~750 lines) after review.

Module path: `github.com/mahdyarief/freebuff-auth-go`
Go version: 1.24
Dependencies: `golang.org/x/sys`, `golang.org/x/term`, `github.com/mattn/go-runewidth`,
`github.com/danieljoos/wincred`, `github.com/sevlyar/go-daemon`

Binary names: `freebuff-auth` and `freebuff-switch` (renamed from `cmd/frauth` to drop-in
replacement).

## Consequences

- `accounts.json` v1 remains the registry format; `config.json` introduced for new settings
  (e.g. shared history mode) so the registry stays compatible with Rust v0.2.0 for rollback.
- CLI dispatch follows agy-auth conventions: `CommandSpec` per command, JSON envelope
  `{ok,data}/{ok:false,error:{code,message}}`, exit codes per error category.
- Build and verify use a Makefile with `build`, `vet`, `test`, `verify`, `verify-full`
  targets, plus `go vet ./... && go test ./...` as the quick check.
- Tests must not touch real keychain or `~/.config`; use `t.TempDir()`, env vars, and fake
  `FREEBUFF_BIN`.
- Windows is primary platform; junction support via `golang.org/x/sys/windows` or
  `mklink /J`.
- `internal/history` must NOT import `internal/tokenstore` (enforced by architecture lint).
