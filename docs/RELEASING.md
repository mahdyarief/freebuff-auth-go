# Releasing to GitHub and npm

A release is one git tag. `.github/workflows/release.yml` does the rest:

1. Tests on Ubuntu, macOS and Windows (sandboxed `go test` + npm packaging tests).
2. `scripts/release-build.sh` cross-compiles both binaries for 6 targets with
   `CGO_ENABLED=0 -trimpath` and stamps `Version`, `Commit` and `Date`. It writes
   `.tar.gz` (Linux/macOS) or `.zip` (Windows) archives plus `checksums.txt`.
3. `npm/scripts/build-npm.mjs` assembles 7 npm packages. `npm/scripts/smoke.sh`
   installs the linux-x64 package with `--ignore-scripts` in the sandbox and runs it.
4. A GitHub Release is created with the archives and checksums, with auto-generated notes.
5. `npm/scripts/publish.sh` publishes the 6 platform packages first, then
   `freebuff-auth`, with `--provenance`.

Every step can be re-run. An existing GitHub release gets its assets replaced, and
npm versions that are already published are skipped.

## npm layout

| Package | Contents |
|---|---|
| `freebuff-auth` | `bin/freebuff-auth.js`, `bin/freebuff-switch.js` (Node launcher), `lib/`. `optionalDependencies` pins every platform package to the same version |
| `freebuff-auth-linux-x64`, `-linux-arm64`, `-darwin-x64`, `-darwin-arm64`, `-win32-x64`, `-win32-arm64` | `bin/freebuff-auth[.exe]`, `bin/freebuff-switch[.exe]`, with `os`/`cpu` set so npm installs only the matching one |

There is no `postinstall` and nothing is downloaded at install time. The launcher
resolves the platform package, spawns the binary with inherited stdio, waits for it
to exit (Ctrl+C reaches the binary, not the wrapper) and returns its exit code or
signal unchanged.

## One-time setup (repository owner)

1. **npm account.** Create an npm account and log in with `npm login`.
2. **Claim the names.** All 7 names were free on 2026-11-28 (`npm view <name>` gave 404).
   The first publish claims them, and the account that publishes must be the one that
   keeps them.
3. **Token.** Create an npm *granular access token* with read and write access to
   packages, then add it to the GitHub repo:
   **Settings → Secrets and variables → Actions → New repository secret**, named `NPM_TOKEN`.
   Before the first publish the packages don't exist yet, so the token needs
   permission for all packages (or a classic Automation token). After the first
   release, narrow it to the 7 package names.
4. **Provenance.** Nothing to configure. The workflow has `id-token: write`, and the
   `repository.url` in every package matches this repo.

## Cutting a release

```bash
# 1. Check everything locally. Nothing is published.
make release-check VERSION=v0.1.0

# 2. Bump nothing by hand: the version comes from the tag.
git tag -a v0.1.0 -m "v0.1.0"
git push origin main v0.1.0
```

Prereleases (`v0.1.0-rc.1`) become a GitHub prerelease and the npm dist-tag `next`.
Users install them with `npm i -g freebuff-auth@next`, and `latest` is not touched.

## Local commands

| Command | What it does |
|---|---|
| `make dist VERSION=v0.1.0` | Build 6 targets + archives + checksums into `dist/` |
| `make npm-test` | `node --test npm/test/npm.test.mjs` |
| `make npm-build VERSION=v0.1.0` | Assemble packages into `npm/out/` |
| `make npm-smoke VERSION=v0.1.0` | Pack and install this machine's package in the sandbox, then run it |
| `make npm-publish-dry-run VERSION=v0.1.0` | `npm publish --dry-run` for all 7 packages |
| `make release-check VERSION=v0.1.0` | `verify-full` + everything above |

## If something goes wrong

- **Wrong code in a published version.** npm versions are immutable. Publish a new
  patch version. Use `npm deprecate freebuff-auth@0.1.0 "use 0.1.1"` if needed;
  `npm unpublish` works only within 72 hours and blocks reusing the version.
- **Platform packages published but `freebuff-auth` failed.** Re-run the workflow.
  Versions that are already published are skipped.
- **Someone installed with `--omit=optional`.** The launcher prints how to reinstall,
  and links to the GitHub release binaries.
