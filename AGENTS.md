# AGENTS.md - freebuff-auth-go development

## Project Overview

Go rewrite of freebuff-auth: a multi-account manager for the official Freebuff CLI, with opt-in shared chat history across accounts.

## Build & Test

```bash
make build   # build both binaries
make vet     # go vet ./...
make test    # run tests (none yet)
make verify # vet + test
make verify-full  # vet + test + build + smoke tests
make clean  # remove bin/
```

### Quick check

```bash
go vet ./... && go test ./...
```

Or use the Makefile target:

```bash
make verify
```

### Verify-full

Runs vet, test, build, and smoke tests against the real registry. Useful before committing:

```bash
make verify-full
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
