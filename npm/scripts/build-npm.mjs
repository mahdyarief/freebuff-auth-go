#!/usr/bin/env node
// Assemble the single npm package from the Go binaries produced by
// scripts/release-build.sh.
//
//   node npm/scripts/build-npm.mjs --version 0.1.0 [--dist dist] [--out npm/out]
//
// Produces:
//   <out>/freebuff-auth/                   the package tree (for inspection)
//   <out>/freebuff-auth-<version>.tgz      the tarball that gets published
//
// One package carries every platform: vendor/<platform>-<arch>/freebuff-auth[.exe].
// freebuff-switch is a JS launcher that runs the same binary with a hidden flag,
// so each platform needs only one binary.
//
// The tarball is written here rather than with `npm pack` so file modes are
// exact (0755 for binaries and launchers) even when publishing from Windows,
// which has no exec bit to preserve.

import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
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

export const NAME = 'freebuff-auth';
const SEMVER = /^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/;
const OUT_MARKER = '.freebuff-auth-npm-out';

export function manifest(version) {
  return {
    name: NAME,
    version,
    description:
      'Multi-account manager for the Freebuff CLI: switch accounts, run them in parallel, share chat history, see Freebucks balances.',
    keywords: ['freebuff', 'codebuff', 'cli', 'multi-account', 'account-switcher'],
    license: 'MIT',
    author: 'mahdyarief',
    homepage: 'https://github.com/mahdyarief/freebuff-auth-go#readme',
    repository: { type: 'git', url: 'git+https://github.com/mahdyarief/freebuff-auth-go.git' },
    bugs: { url: 'https://github.com/mahdyarief/freebuff-auth-go/issues' },
    bin: {
      'freebuff-auth': 'bin/freebuff-auth.js',
      'freebuff-switch': 'bin/freebuff-switch.js',
    },
    files: ['bin', 'lib', 'vendor', 'README.md', 'LICENSE'],
    os: [...new Set(Object.values(PLATFORMS).map((p) => p.os))],
    cpu: [...new Set(Object.values(PLATFORMS).map((p) => p.cpu))],
    engines: { node: '>=18' },
  };
}

export function tarballName(version) {
  return `${NAME}-${version}.tgz`;
}

// ---- minimal ustar writer -------------------------------------------------

// npm's own fixed mtime (1985-10-26T08:15:00Z) keeps tarballs reproducible.
const MTIME = 499162500;

function octal(value, width) {
  return value.toString(8).padStart(width - 1, '0') + '\0';
}

function tarHeader(name, size, mode) {
  if (Buffer.byteLength(name) > 100) throw new Error(`build-npm: path too long for tar: ${name}`);
  const h = Buffer.alloc(512, 0);
  h.write(name, 0, 100, 'utf8');
  h.write(octal(mode, 8), 100, 8, 'ascii');
  h.write(octal(0, 8), 108, 8, 'ascii'); // uid
  h.write(octal(0, 8), 116, 8, 'ascii'); // gid
  h.write(octal(size, 12), 124, 12, 'ascii');
  h.write(octal(MTIME, 12), 136, 12, 'ascii');
  h.fill(0x20, 148, 156); // checksum placeholder: spaces
  h.write('0', 156, 1, 'ascii'); // regular file
  h.write('ustar\0', 257, 6, 'ascii');
  h.write('00', 263, 2, 'ascii');
  let sum = 0;
  for (const b of h) sum += b;
  h.write(sum.toString(8).padStart(6, '0') + '\0 ', 148, 8, 'ascii');
  return h;
}

// tarGz packs [{name, mode, data}] (names relative to "package/").
export function tarGz(entries) {
  const parts = [];
  for (const e of [...entries].sort((a, b) => a.name.localeCompare(b.name))) {
    parts.push(tarHeader(`package/${e.name}`, e.data.length, e.mode), e.data);
    const pad = (512 - (e.data.length % 512)) % 512;
    if (pad) parts.push(Buffer.alloc(pad, 0));
  }
  parts.push(Buffer.alloc(1024, 0));
  return zlib.gzipSync(Buffer.concat(parts), { level: 9 });
}

// readTarGz is the inverse, used by tests to check names and modes.
export function readTarGz(buf) {
  const raw = zlib.gunzipSync(buf);
  const out = [];
  for (let off = 0; off + 512 <= raw.length; ) {
    const h = raw.subarray(off, off + 512);
    if (h.every((b) => b === 0)) break;
    const name = h.subarray(0, 100).toString('utf8').replace(/\0.*$/s, '');
    const mode = parseInt(h.subarray(100, 108).toString('ascii'), 8);
    const size = parseInt(h.subarray(124, 136).toString('ascii'), 8);
    out.push({ name, mode, size });
    off += 512 + Math.ceil(size / 512) * 512;
  }
  return out;
}

// ---- build ----------------------------------------------------------------

function listFiles(dir, base = dir) {
  const files = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, entry.name);
    if (entry.isDirectory()) files.push(...listFiles(p, base));
    else files.push(path.relative(base, p).split(path.sep).join('/'));
  }
  return files;
}

function isExecutable(rel) {
  return rel.startsWith('vendor/') || (rel.startsWith('bin/') && rel.endsWith('.js'));
}

export function build({ version, dist, out, mainDir = path.join(repoRoot, 'npm', 'main') }) {
  version = String(version || '').replace(/^v/, '');
  if (!SEMVER.test(version)) throw new Error(`build-npm: "${version}" is not a semver version`);

  // Only ever clear our own output directory.
  if (fs.existsSync(out)) {
    if (!fs.existsSync(path.join(out, OUT_MARKER))) {
      throw new Error(`build-npm: refusing to clear ${out} (not a build-npm output dir)`);
    }
    fs.rmSync(out, { recursive: true, force: true });
  }
  fs.mkdirSync(out, { recursive: true });
  fs.writeFileSync(path.join(out, OUT_MARKER), '');

  const pkgDir = path.join(out, NAME);
  const put = (rel, data) => {
    const dst = path.join(pkgDir, ...rel.split('/'));
    fs.mkdirSync(path.dirname(dst), { recursive: true });
    fs.writeFileSync(dst, data);
  };

  for (const rel of listFiles(mainDir)) put(rel, fs.readFileSync(path.join(mainDir, ...rel.split('/'))));
  for (const [key, p] of Object.entries(PLATFORMS)) {
    const file = p.os === 'win32' ? 'freebuff-auth.exe' : 'freebuff-auth';
    const src = path.join(dist, `${p.goos}_${p.goarch}`, file);
    if (!fs.existsSync(src)) throw new Error(`build-npm: missing ${src}; run scripts/release-build.sh first`);
    put(`vendor/${key}/${file}`, fs.readFileSync(src));
  }
  put('package.json', `${JSON.stringify(manifest(version), null, 2)}\n`);
  put('README.md', fs.readFileSync(path.join(repoRoot, 'README.md')));
  put('LICENSE', fs.readFileSync(path.join(repoRoot, 'LICENSE')));

  const entries = listFiles(pkgDir).map((rel) => ({
    name: rel,
    mode: isExecutable(rel) ? 0o755 : 0o644,
    data: fs.readFileSync(path.join(pkgDir, ...rel.split('/'))),
  }));
  const tgz = path.join(out, tarballName(version));
  fs.writeFileSync(tgz, tarGz(entries));
  return { dir: pkgDir, tgz };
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
    else throw new Error(`build-npm: unknown argument ${a}`);
  }
  return args;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const { dir, tgz } = build(parseArgs(process.argv.slice(2)));
    const mb = (fs.statSync(tgz).size / 1024 / 1024).toFixed(1);
    console.log(`package ready: ${path.relative(process.cwd(), dir)}`);
    console.log(`tarball ready: ${path.relative(process.cwd(), tgz)} (${mb} MB)`);
  } catch (err) {
    console.error(err.message);
    process.exit(1);
  }
}
