# Releasing to GitHub and npm

A release is one git tag. `.github/workflows/release.yml` does the rest:

1. Tests on Ubuntu, macOS and Windows (sandboxed `go test` + npm packaging tests).
2. `scripts/release-build.sh` cross-compiles both binaries for 6 targets with
   `CGO_ENABLED=0 -trimpath` and stamps `Version`, `Commit` and `Date`. It writes
   `.tar.gz` (Linux/macOS) or `.zip` (Windows) archives plus `checksums.txt`.
3. `npm/scripts/build-npm.mjs` assembles the single npm package and writes its
   tarball. `npm/scripts/smoke.sh` installs that exact tarball with
   `--ignore-scripts` in the sandbox and runs it.
4. A GitHub Release is created with the archives and checksums, with auto-generated notes.
5. `npm/scripts/publish.sh` publishes the tarball, with `--provenance`.

Every step can be re-run. An existing GitHub release gets its assets replaced, and
an npm version that is already published is skipped.

## npm layout

One package, `freebuff-auth`, carries every platform (about 17 MB download,
41 MB installed):

```text
freebuff-auth/
├── bin/freebuff-auth.js          Node launcher
├── bin/freebuff-switch.js        Node launcher: same binary + --as-freebuff-switch
├── lib/platform.js, lib/run.js
└── vendor/<platform>-<arch>/freebuff-auth[.exe]   linux, darwin, win32 × x64, arm64
```

`freebuff-switch` is not a second binary: its launcher runs `freebuff-auth
--as-freebuff-switch ...`, a hidden entry point that applies the same argument
mapping as the standalone `freebuff-switch` binary in the GitHub Release archives.

There is no `postinstall`, no dependency and nothing is downloaded at install
time. The launcher picks `vendor/<platform>-<arch>`, spawns the binary with
inherited stdio, waits for it to exit (Ctrl+C reaches the binary, not the
wrapper) and returns its exit code or signal unchanged.

`build-npm.mjs` writes the tarball itself instead of using `npm pack`, so the
binaries and launchers are always mode 0755, even when publishing from Windows
(which has no exec bit to preserve). As a second line of defence the launcher
restores the exec bit if an unusual install dropped it.

## One-time setup (repository owner)

1. **npm account.** Create an npm account and log in with `npm login`.
2. **Turn on 2FA** for the account (**Account → Two-Factor Authentication**,
   mode "Authorization and writes"). npm refuses to publish from an account
   without it (`E403 ... Two-factor authentication ... is required`).
3. **Claim the name.** `freebuff-auth` was free on 2026-11-28 (`npm view` gave 404).
   The first publish claims it, and the account that publishes keeps it.
4. **First publish, by hand.** npm can only attach a Trusted Publisher to a package
   that already exists, so version 0.1.0 is published from your machine. Run it in
   a real terminal, because npm asks you to confirm 2FA in the browser (no token is
   created):

   ```bash
   npm login
   make dist VERSION=v0.1.0
   make npm-build VERSION=v0.1.0
   npm/scripts/publish.sh 0.1.0
   ```

   From a shell that cannot wait for the browser, pass an authenticator code:
   `OTP=123456 npm/scripts/publish.sh 0.1.0`.

   Then push the tag (`git push origin v0.1.0`) so the workflow creates the GitHub
   Release. Its npm step skips versions that are already published.
5. **Trusted publishing.** On npmjs.com, open the `freebuff-auth` package:
   **Settings → Trusted Publisher → GitHub Actions**, with organization or user
   `mahdyarief`, repository `freebuff-auth-go`, workflow filename `release.yml`
   (no environment). After that, every tag publishes from CI through OIDC, with
   provenance, and there is no `NPM_TOKEN` secret to store, rotate or leak.
   Optionally set **Publishing access** to "Require two-factor authentication and
   disallow tokens".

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

If the workflow fails halfway, re-run it from the Actions tab: an already-published
version is skipped. A broken version cannot be republished; ship a patch and
`npm deprecate freebuff-auth@0.1.1 "use 0.1.2"`.

Prereleases (`v0.1.0-rc.1`) become a GitHub prerelease and the npm dist-tag `next`.
Users install them with `npm i -g freebuff-auth@next`, and `latest` is not touched.

## Local commands

| Command | What it does |
|---|---|
| `make dist VERSION=v0.1.0` | Build 6 targets + archives + checksums into `dist/` |
| `make npm-test` | `node --test npm/test/npm.test.mjs` |
| `make npm-build VERSION=v0.1.0` | Assemble the package and its tarball into `npm/out/` |
| `make npm-smoke VERSION=v0.1.0` | Install the tarball in the sandbox, then run both commands |
| `make npm-publish-dry-run VERSION=v0.1.0` | `npm publish --dry-run` of the tarball |
| `make release-check VERSION=v0.1.0` | `verify-full` + everything above |
| `make release VERSION=v0.1.1` | `release-check`, confirm, then create and push the tag |

## If something goes wrong

- **Wrong code in a published version.** npm versions are immutable. Publish a new
  patch version. Use `npm deprecate freebuff-auth@0.1.0 "use 0.1.1"` if needed;
  `npm unpublish` works only within 72 hours and blocks reusing the version.
- **The npm step failed after the GitHub Release.** Re-run the workflow; the
  release assets are replaced and the npm publish is retried.
- **Unsupported platform** (for example FreeBSD or 32-bit). npm refuses the install
  because of `os`/`cpu`; such users build with `go install`.
