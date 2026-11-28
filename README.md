# freebuff-auth-go

Go rewrite of [freebuff-auth](https://github.com/deactivated0/freebuff-auth): a multi-account manager for the official Freebuff CLI, with opt-in shared chat history across accounts.

> **Status: work in progress.** Not usable yet. See the [implementation plan](docs/exec-plans/active/2026-11-28_go-rewrite-and-shared-history.md).

Unofficial community project. Not affiliated with or endorsed by Freebuff/Codebuff.

## Quick start

```bash
make build      # build both binaries
make verify     # vet + test
make verify-full  # vet + test + build + smoke tests (uses real registry)
```

Or the quick check:

```bash
go vet ./... && go test ./...
```

## Development

See AGENTS.md for development guidance.

## License

MIT. Derived from freebuff-auth (MIT, © 2026 Freebuff Auth contributors). See [LICENSE](LICENSE).
