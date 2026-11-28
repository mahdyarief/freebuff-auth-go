# ADR 0002: Token store (keychain per profile)

**Status:** Accepted
**Date:** 2026-11-28
**Owner:** -

## Context

freebuff-auth stores one OAuth token per profile. In Rust the token is kept in the OS
keychain via `Bun.secrets({service:'freebuff-cli', name:<abs path to credentials.json>})`.
Each `credentials.json` file gets its own keychain item, keyed by the **absolute path** of
that file, so two profiles that point at the same path can share a token but two different
paths get separate items.

Windows Credential Manager stores this as a Generic credential with target
`freebuff-cli/<absolute path to credentials.json>`. The file `credentials.json` itself
contains `tokenStore:'keychain'` and no `authToken`; if the keychain read fails, the token
may also be present in the file as a fallback.

Cross-platform requirement: Windows (primary), macOS, Linux.

## Decision

- Use `github.com/danieljoos/wincred` on Windows. Target name:
  `freebuff-cli/<absolute path to credentials.json>` (Generic credential).
- On macOS, use the macOS keychain via the relevant Go keychain library or direct API;
  attributes: `kSecAttrService = "freebuff-cli"`, `kSecAttrAccount = <absolute path>`.
- On Linux, use Secret Service (D-Bus) with `service = "freebuff-cli"` and
  `account = <absolute path>`; fallback to `secret-tool` if needed. The Bun source for
  `Bun.secrets` lives in `oven-sh/bun` and uses the `com.oven-sh.bun.Secret` schema;
  we match the service/account semantics, not the Bun schema itself.
- Provide a `file` backend for tests (`FREEBUFF_AUTH_STORAGE=file`) so tests never touch
  the real keychain. Tests are guarded by environment and `t.TempDir()`.
- When copying a profile, the token is copied to a new keychain item keyed by the **destination**
  path, matching Rust behavior (one item per path).
- `internal/tokenstore` is the only package that touches the keychain. Everywhere else
  works through its `Get/Set/Delete(credPath)` interface.

## Consequences

- Profile isolation is per-path, which matches the Rust semantics and the Windows Credential
  Manager target format already observed on the machine.
- The `file` backend makes CI and local tests safe: no keychain writes during `go test`.
- `go-keyring` is unsuitable on Windows because it uses `service:user`, not the
  `freebuff-cli/<path>` target format, so we use `wincred` directly.
