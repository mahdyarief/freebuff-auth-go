// node --test npm/test
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { createRequire } from 'node:module';
import { build, PLATFORMS, mainManifest, platformManifest, platformPackageName } from '../scripts/build-npm.mjs';

const require = createRequire(import.meta.url);
const platform = require('../main/lib/platform.js');

test('launcher and builder agree on the platform list', () => {
  assert.deepEqual(Object.keys(platform.PLATFORMS).sort(), Object.keys(PLATFORMS).sort());
  for (const [key, p] of Object.entries(PLATFORMS)) {
    assert.equal(platform.PLATFORMS[key].goos, p.goos);
    assert.equal(platform.PLATFORMS[key].goarch, p.goarch);
  }
});

test('packageName maps node platform/arch and rejects unsupported ones', () => {
  assert.equal(platform.packageName('win32', 'x64'), 'freebuff-auth-win32-x64');
  assert.equal(platform.packageName('darwin', 'arm64'), 'freebuff-auth-darwin-arm64');
  assert.throws(() => platform.packageName('freebsd', 'x64'), /no prebuilt binary for freebsd-x64/);
  assert.throws(() => platform.packageName('linux', 'ia32'), /go install/);
});

test('resolveBinary finds the exe inside the platform package', () => {
  const fakeResolve = (id) => {
    assert.equal(id, 'freebuff-auth-win32-x64/package.json');
    return path.join('/nm', 'freebuff-auth-win32-x64', 'package.json');
  };
  const got = platform.resolveBinary('freebuff-switch', { platform: 'win32', arch: 'x64', resolve: fakeResolve });
  assert.equal(got, path.join('/nm', 'freebuff-auth-win32-x64', 'bin', 'freebuff-switch.exe'));
});

test('resolveBinary explains a skipped optional dependency', () => {
  const missing = () => {
    throw new Error('MODULE_NOT_FOUND');
  };
  assert.throws(
    () => platform.resolveBinary('freebuff-auth', { platform: 'linux', arch: 'x64', resolve: missing }),
    /--omit=optional[\s\S]*releases/
  );
});

test('manifests pin every platform package to the exact same version', () => {
  const m = mainManifest('1.2.3');
  assert.equal(m.name, 'freebuff-auth');
  assert.deepEqual(Object.keys(m.bin).sort(), ['freebuff-auth', 'freebuff-switch']);
  assert.equal(m.scripts, undefined, 'no install scripts: must work with --ignore-scripts');
  assert.equal(Object.keys(m.optionalDependencies).length, 6);
  for (const v of Object.values(m.optionalDependencies)) assert.equal(v, '1.2.3');

  const p = platformManifest('1.2.3', 'darwin-arm64');
  assert.deepEqual([p.os, p.cpu], [['darwin'], ['arm64']]);
  assert.equal(p.bin, undefined, 'platform packages must not claim the bin names');
});

function fakeDist(dir) {
  for (const p of Object.values(PLATFORMS)) {
    const d = path.join(dir, `${p.goos}_${p.goarch}`);
    fs.mkdirSync(d, { recursive: true });
    const ext = p.os === 'win32' ? '.exe' : '';
    for (const b of ['freebuff-auth', 'freebuff-switch']) fs.writeFileSync(path.join(d, b + ext), 'bin');
  }
}

test('build writes 6 platform packages plus the main package', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'fa-npm-'));
  const dist = path.join(tmp, 'dist');
  const out = path.join(tmp, 'out');
  fakeDist(dist);

  const dirs = build({ version: 'v0.1.0', dist, out });
  assert.equal(dirs.length, 7);
  for (const key of Object.keys(PLATFORMS)) {
    const dir = path.join(out, platformPackageName(key));
    const pkg = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'));
    assert.equal(pkg.version, '0.1.0');
    const ext = PLATFORMS[key].os === 'win32' ? '.exe' : '';
    assert.ok(fs.existsSync(path.join(dir, 'bin', `freebuff-auth${ext}`)));
    assert.ok(fs.existsSync(path.join(dir, 'LICENSE')));
  }
  const main = path.join(out, 'freebuff-auth');
  for (const f of ['bin/freebuff-auth.js', 'bin/freebuff-switch.js', 'lib/platform.js', 'lib/run.js', 'README.md', 'LICENSE']) {
    assert.ok(fs.existsSync(path.join(main, f)), f);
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
