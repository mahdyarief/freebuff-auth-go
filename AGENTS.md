# AGENTS.md - freebuff-auth-go development

## Project Overview

freebuff-auth using Go: a multi-account manager for the official Freebuff CLI, with opt-in shared chat history across accounts.

## Build & Test

```bash
make build        # build both binaries
make vet          # go vet ./...
make test         # go test ./... inside scripts/sandbox.sh
make verify       # vet + test + every non-cmd package has tests
make e2e          # end-to-end scenarios (fake Freebuff + fake API), sandboxed
make smoke        # read-only smoke tests of the built binaries, sandboxed
make verify-full  # verify + harness + e2e + cross-vet + smoke + docs
make clean        # remove bin/
```

### Safety rule (2026-11-28 incident)

Never run `bin/freebuff-auth`, `bin/freebuff-switch` or `go test` outside
`scripts/sandbox.sh` (or `scripts/sandbox.ps1` on PowerShell). The sandbox points
`HOME`, `USERPROFILE`, `TMP`, `FREEBUFF_AUTH_HOME`, `FREEBUFF_CONFIG_DIR`, `FREEBUFF_BIN`
and the API URL at a throwaway dir, and the binary exits 70 if any of them escape it.
Never add a Makefile recipe that runs the binary outside the sandbox, and never add
state-changing commands (`switch`, `rotate`, `remove`, `login`, `add`, `import`,
`rename`, `history enable`) to `_smoke-internal`.

```bash
scripts/sandbox.sh ./bin/freebuff-auth list --no-credits   # ad-hoc, safe
```

## Architecture

- `cmd/freebuff-auth/` - Main CLI binary
- `cmd/freebuff-switch/` - Switch command binary  
- `internal/cli/` - Command definitions and dispatch
- `internal/registry/` - Account registry management (accounts.json)
- `internal/fsx/` - Cross-platform file system operations
- `internal/backup/` - Backup management
- `internal/tokenstore/` - Keychain integration (WIP)
- `internal/freebuff/` - Freebuff binary integration (WIP)
- `internal/history/` - Shared chat history (WIP)

## Environment

- `FREEBUFF_AUTH_HOME` - Override auth home directory
- `FREEBUFF_CONFIG_DIR` - Override Freebuff config directory
- `FREEBUFF_AUTH_STORAGE=file` - Use file-based storage for testing

## Binaries

- `freebuff-auth` - Main CLI (list, add, switch, remove, run, etc.)
- `freebuff-switch` - Interactive account switcher

## Key Files

- `accounts.json` - Registry of all accounts (v1 schema)
- `config.json` - Settings including history mode
- `profiles/<key>/` - Per-account profile directories
- `shared/projects/` - Shared chat history store

## Notes

- Token extraction from credentials.json is handled by internal/registry
- Profile validation checks required fields (id, email, fingerprintId, fingerprintHash, token)
- Account operations maintain registry consistency with proper locking
