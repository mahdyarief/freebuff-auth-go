// node --test npm/test/npm.test.mjs
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { createRequire } from 'node:module';
import { build, PLATFORMS, manifest, readTarGz, tarGz, tarballName } from '../scripts/build-npm.mjs';

const require = createRequire(import.meta.url);
const platform = require('../main/lib/platform.js');

test('launcher and builder agree on the platform list', () => {
  assert.deepEqual(Object.keys(platform.PLATFORMS).sort(), Object.keys(PLATFORMS).sort());
  for (const [key, p] of Object.entries(PLATFORMS)) {
    assert.equal(platform.PLATFORMS[key].goos, p.goos);
    assert.equal(platform.PLATFORMS[key].goarch, p.goarch);
  }
});

test('platformKey maps node platform/arch and rejects unsupported ones', () => {
  assert.equal(platform.platformKey('win32', 'x64'), 'win32-x64');
  assert.equal(platform.platformKey('darwin', 'arm64'), 'darwin-arm64');
  assert.throws(() => platform.platformKey('freebsd', 'x64'), /no prebuilt binary for freebsd-x64/);
  assert.throws(() => platform.platformKey('linux', 'ia32'), /go install/);
});

test('resolveBinary points into vendor/<platform>-<arch> of this package', () => {
  const root = path.join('/pkg');
  assert.equal(
    platform.resolveBinary({ platform: 'win32', arch: 'x64', root }),
    path.join(root, 'vendor', 'win32-x64', 'freebuff-auth.exe')
  );
  assert.equal(
    platform.resolveBinary({ platform: 'linux', arch: 'arm64', root }),
    path.join(root, 'vendor', 'linux-arm64', 'freebuff-auth')
  );
});

test('freebuff-switch launcher runs the same binary as switch', () => {
  const src = fs.readFileSync(new URL('../main/bin/freebuff-switch.js', import.meta.url), 'utf8');
  assert.match(src, /run\(\['--as-freebuff-switch'\]\)/);
});

test('manifest: one package, both commands, no install scripts or dependencies', () => {
  const m = manifest('1.2.3');
  assert.equal(m.name, 'freebuff-auth');
  assert.equal(m.version, '1.2.3');
  assert.deepEqual(Object.keys(m.bin).sort(), ['freebuff-auth', 'freebuff-switch']);
  assert.equal(m.scripts, undefined, 'no install scripts: must work with --ignore-scripts');
  assert.equal(m.dependencies, undefined);
  assert.equal(m.optionalDependencies, undefined);
  assert.ok(m.files.includes('vendor'));
  assert.deepEqual(m.os.sort(), ['darwin', 'linux', 'win32']);
  assert.deepEqual(m.cpu.sort(), ['arm64', 'x64']);
});

test('tarGz round-trips names, sizes and modes', () => {
  const entries = [
    { name: 'vendor/linux-x64/freebuff-auth', mode: 0o755, data: Buffer.from('elf') },
    { name: 'package.json', mode: 0o644, data: Buffer.alloc(700, 'x') },
  ];
  const got = readTarGz(tarGz(entries));
  assert.deepEqual(got, [
    { name: 'package/package.json', mode: 0o644, size: 700 },
    { name: 'package/vendor/linux-x64/freebuff-auth', mode: 0o755, size: 3 },
  ]);
});

function fakeDist(dir) {
  for (const p of Object.values(PLATFORMS)) {
    const d = path.join(dir, `${p.goos}_${p.goarch}`);
    fs.mkdirSync(d, { recursive: true });
    const ext = p.os === 'win32' ? '.exe' : '';
    for (const b of ['freebuff-auth', 'freebuff-switch']) fs.writeFileSync(path.join(d, b + ext), `bin-${p.goos}`);
  }
}

test('build writes one tarball with every platform binary, executable', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'fa-npm-'));
  const dist = path.join(tmp, 'dist');
  const out = path.join(tmp, 'out');
  fakeDist(dist);

  const { dir, tgz } = build({ version: 'v0.1.0', dist, out });
  assert.equal(path.basename(tgz), tarballName('0.1.0'));
  const pkg = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'));
  assert.equal(pkg.version, '0.1.0');

  const files = new Map(readTarGz(fs.readFileSync(tgz)).map((e) => [e.name, e.mode]));
  for (const [key, p] of Object.entries(PLATFORMS)) {
    const bin = `package/vendor/${key}/freebuff-auth${p.os === 'win32' ? '.exe' : ''}`;
    assert.equal(files.get(bin), 0o755, bin);
  }
  assert.ok(![...files.keys()].some((f) => f.includes('freebuff-switch') && f.includes('vendor')),
    'freebuff-switch is a launcher, not a second binary');
  for (const f of ['bin/freebuff-auth.js', 'bin/freebuff-switch.js']) assert.equal(files.get(`package/${f}`), 0o755, f);
  for (const f of ['package.json', 'README.md', 'LICENSE', 'lib/platform.js', 'lib/run.js']) {
    assert.equal(files.get(`package/${f}`), 0o644, f);
  }

  // Rebuilding into its own output dir is allowed.
  build({ version: '0.1.0', dist, out });
  fs.rmSync(tmp, { recursive: true, force: true });
});

test('build refuses bad versions, missing binaries and foreign output dirs', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'fa-npm-'));
  const dist = path.join(tmp, 'dist');
  fakeDist(dist);
  assert.throws(() => build({ version: 'latest', dist, out: path.join(tmp, 'o1') }), /semver/);
  assert.throws(() => build({ version: '1.0.0', dist: path.join(tmp, 'nope'), out: path.join(tmp, 'o2') }), /missing/);
  const foreign = path.join(tmp, 'foreign');
  fs.mkdirSync(foreign);
  fs.writeFileSync(path.join(foreign, 'keep.txt'), 'x');
  assert.throws(() => build({ version: '1.0.0', dist, out: foreign }), /refusing to clear/);
  assert.ok(fs.existsSync(path.join(foreign, 'keep.txt')));
  fs.rmSync(tmp, { recursive: true, force: true });
});
