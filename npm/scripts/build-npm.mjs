#!/usr/bin/env node
// Assemble the npm packages from the Go binaries produced by
// scripts/release-build.sh.
//
//   node npm/scripts/build-npm.mjs --version 0.1.0 [--dist dist] [--out npm/out] [--only win32-x64]
//
// Produces:
//   <out>/freebuff-auth-<platform>-<arch>/   one per target: package.json (os/cpu), bin/<binaries>
//   <out>/freebuff-auth/                     launcher, optionalDependencies pinned to the same version
//
// Publish order: every platform package first, then freebuff-auth.

import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, '..', '..');

export const PLATFORMS = {
  'linux-x64': { os: 'linux', cpu: 'x64', goos: 'linux', goarch: 'amd64' },
  'linux-arm64': { os: 'linux', cpu: 'arm64', goos: 'linux', goarch: 'arm64' },
  'darwin-x64': { os: 'darwin', cpu: 'x64', goos: 'darwin', goarch: 'amd64' },
  'darwin-arm64': { os: 'darwin', cpu: 'arm64', goos: 'darwin', goarch: 'arm64' },
  'win32-x64': { os: 'win32', cpu: 'x64', goos: 'windows', goarch: 'amd64' },
  'win32-arm64': { os: 'win32', cpu: 'arm64', goos: 'windows', goarch: 'arm64' },
};

export const MAIN_NAME = 'freebuff-auth';
const BINARIES = ['freebuff-auth', 'freebuff-switch'];
const SEMVER = /^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/;

const common = {
  license: 'MIT',
  author: 'mahdyarief',
  homepage: 'https://github.com/mahdyarief/freebuff-auth-go#readme',
  repository: { type: 'git', url: 'git+https://github.com/mahdyarief/freebuff-auth-go.git' },
  bugs: { url: 'https://github.com/mahdyarief/freebuff-auth-go/issues' },
};

export function platformPackageName(key) {
  return `${MAIN_NAME}-${key}`;
}

export function mainManifest(version, keys = Object.keys(PLATFORMS)) {
  return {
    name: MAIN_NAME,
    version,
    description:
      'Multi-account manager for the Freebuff CLI: switch accounts, run them in parallel, share chat history, see Freebucks balances.',
    keywords: ['freebuff', 'codebuff', 'cli', 'multi-account', 'account-switcher'],
    ...common,
    bin: {
      'freebuff-auth': 'bin/freebuff-auth.js',
      'freebuff-switch': 'bin/freebuff-switch.js',
    },
    files: ['bin', 'lib', 'README.md', 'LICENSE'],
    engines: { node: '>=18' },
    optionalDependencies: Object.fromEntries(keys.map((k) => [platformPackageName(k), version])),
  };
}

export function platformManifest(version, key) {
  const p = PLATFORMS[key];
  return {
    name: platformPackageName(key),
    version,
    description: `Prebuilt ${p.goos}/${p.goarch} binaries for freebuff-auth. Install "freebuff-auth" instead.`,
    ...common,
    os: [p.os],
    cpu: [p.cpu],
    files: ['bin', 'README.md', 'LICENSE'],
    preferUnplugged: true,
  };
}

function writeJSON(file, value) {
  fs.writeFileSync(file, `${JSON.stringify(value, null, 2)}\n`);
}

function copy(src, dst, mode) {
  fs.mkdirSync(path.dirname(dst), { recursive: true });
  fs.copyFileSync(src, dst);
  if (mode) fs.chmodSync(dst, mode);
}

function copyDir(src, dst) {
  for (const entry of fs.readdirSync(src, { withFileTypes: true })) {
    const s = path.join(src, entry.name);
    const d = path.join(dst, entry.name);
    if (entry.isDirectory()) copyDir(s, d);
    else copy(s, d, entry.name.endsWith('.js') && s.includes(`${path.sep}bin${path.sep}`) ? 0o755 : undefined);
  }
}

export function build({ version, dist, out, only, mainDir = path.join(repoRoot, 'npm', 'main') }) {
  version = String(version || '').replace(/^v/, '');
  if (!SEMVER.test(version)) throw new Error(`build-npm: "${version}" is not a semver version`);
  const keys = only ? only.split(',') : Object.keys(PLATFORMS);
  for (const k of keys) if (!PLATFORMS[k]) throw new Error(`build-npm: unknown platform "${k}"`);

  // Only ever clear our own output directory.
  if (fs.existsSync(out)) {
    const marker = path.join(out, '.freebuff-auth-npm-out');
    if (!fs.existsSync(marker)) throw new Error(`build-npm: refusing to clear ${out} (not a build-npm output dir)`);
    fs.rmSync(out, { recursive: true, force: true });
  }
  fs.mkdirSync(out, { recursive: true });
  fs.writeFileSync(path.join(out, '.freebuff-auth-npm-out'), '');

  const license = path.join(repoRoot, 'LICENSE');
  const built = [];

  for (const key of keys) {
    const p = PLATFORMS[key];
    const pkgDir = path.join(out, platformPackageName(key));
    const ext = p.os === 'win32' ? '.exe' : '';
    for (const bin of BINARIES) {
      const src = path.join(dist, `${p.goos}_${p.goarch}`, `${bin}${ext}`);
      if (!fs.existsSync(src)) throw new Error(`build-npm: missing ${src}; run scripts/release-build.sh first`);
      copy(src, path.join(pkgDir, 'bin', `${bin}${ext}`), 0o755);
    }
    writeJSON(path.join(pkgDir, 'package.json'), platformManifest(version, key));
    fs.writeFileSync(
      path.join(pkgDir, 'README.md'),
      `# ${platformPackageName(key)}\n\nPrebuilt \`${p.goos}/${p.goarch}\` binaries for [freebuff-auth](https://www.npmjs.com/package/${MAIN_NAME}).\n\nDo not install this directly: \`npm install -g ${MAIN_NAME}\` picks the right one.\n`
    );
    copy(license, path.join(pkgDir, 'LICENSE'));
    built.push(pkgDir);
  }

  const mainOut = path.join(out, MAIN_NAME);
  copyDir(mainDir, mainOut);
  writeJSON(path.join(mainOut, 'package.json'), mainManifest(version, Object.keys(PLATFORMS)));
  copy(path.join(repoRoot, 'README.md'), path.join(mainOut, 'README.md'));
  copy(license, path.join(mainOut, 'LICENSE'));
  built.push(mainOut);
  return built;
}

function parseArgs(argv) {
  const args = { dist: path.join(repoRoot, 'dist'), out: path.join(repoRoot, 'npm', 'out') };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    const next = () => {
      if (i + 1 >= argv.length) throw new Error(`build-npm: ${a} needs a value`);
      return argv[++i];
    };
    if (a === '--version') args.version = next();
    else if (a === '--dist') args.dist = path.resolve(next());
    else if (a === '--out') args.out = path.resolve(next());
    else if (a === '--only') args.only = next();
    else throw new Error(`build-npm: unknown argument ${a}`);
  }
  return args;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const dirs = build(parseArgs(process.argv.slice(2)));
    for (const d of dirs) console.log(`package ready: ${path.relative(process.cwd(), d)}`);
  } catch (err) {
    console.error(err.message);
    process.exit(1);
  }
}
