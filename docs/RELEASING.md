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
3. **First publish, by hand.** npm can only attach a Trusted Publisher to a package
   that already exists, so version 0.1.0 is published from your machine (npm asks
   for your 2FA code; no token is created):

   ```bash
   npm login
   make dist VERSION=v0.1.0
   make npm-build VERSION=v0.1.0
   npm/scripts/publish.sh 0.1.0        # platform packages first, then freebuff-auth
   ```

   Then push the tag (`git push origin v0.1.0`) so the workflow creates the GitHub
   Release. Its npm step skips versions that are already published.
4. **Trusted publishing.** On npmjs.com, for **each of the 7 packages**:
   **Settings → Trusted Publisher → GitHub Actions**, with organization or user
   `mahdyarief`, repository `freebuff-auth-go`, workflow filename `release.yml`
   (no environment). After that, every tag publishes from CI through OIDC, with
   provenance, and there is no `NPM_TOKEN` secret to store, rotate or leak.
   Optionally set **Publishing access** to "Require two-factor authentication and
   disallow tokens" on each package.

   Do not create a token that bypasses 2FA: npm is revoking those (January 2027).

## Cutting a release

After the one-time setup, a release is one command:

```bash
make release VERSION=v0.1.1
```

`scripts/release-tag.sh` refuses unless you are on `main`, tracked files are
committed, `main` equals `origin/main` and the tag is new. It then runs
`make release-check` (nothing is published), asks `[y/N]`, and creates and pushes
the annotated tag. The tag starts `release.yml`: tests on 3 OSes, 6 binaries,
npm smoke test, GitHub Release, then npm publish through trusted publishing. The
version comes from the tag; nothing is bumped by hand. `YES=1` skips the prompt.

The manual equivalent:

```bash
make release-check VERSION=v0.1.1
git tag -a v0.1.1 -m "v0.1.1"
git push origin v0.1.1
```

If the workflow fails halfway, re-run it from the Actions tab: already-published
packages are skipped. A broken version cannot be republished; ship a patch and
`npm deprecate freebuff-auth@0.1.1 "use 0.1.2"`.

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
| `make release VERSION=v0.1.1` | `release-check`, confirm, then create and push the tag |

## If something goes wrong

- **Wrong code in a published version.** npm versions are immutable. Publish a new
  patch version. Use `npm deprecate freebuff-auth@0.1.0 "use 0.1.1"` if needed;
  `npm unpublish` works only within 72 hours and blocks reusing the version.
- **Platform packages published but `freebuff-auth` failed.** Re-run the workflow.
  Versions that are already published are skipped.
- **Someone installed with `--omit=optional`.** The launcher prints how to reinstall,
  and links to the GitHub release binaries.
