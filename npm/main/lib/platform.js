'use strict';

// Maps the running Node platform to the npm package that carries the prebuilt
// Go binary. Keep in sync with npm/scripts/build-npm.mjs (PLATFORMS).

const path = require('path');

const PLATFORMS = {
  'linux-x64': { goos: 'linux', goarch: 'amd64' },
  'linux-arm64': { goos: 'linux', goarch: 'arm64' },
  'darwin-x64': { goos: 'darwin', goarch: 'amd64' },
  'darwin-arm64': { goos: 'darwin', goarch: 'arm64' },
  'win32-x64': { goos: 'windows', goarch: 'amd64' },
  'win32-arm64': { goos: 'windows', goarch: 'arm64' },
};

const RELEASES_URL = 'https://github.com/mahdyarief/freebuff-auth-go/releases';

function platformKey(platform = process.platform, arch = process.arch) {
  return `${platform}-${arch}`;
}

function packageName(platform = process.platform, arch = process.arch) {
  const key = platformKey(platform, arch);
  if (!PLATFORMS[key]) {
    const supported = Object.keys(PLATFORMS).join(', ');
    throw new Error(
      `freebuff-auth: no prebuilt binary for ${key} (supported: ${supported}).\n` +
        `Build from source: go install github.com/mahdyarief/freebuff-auth-go/cmd/freebuff-auth@latest`
    );
  }
  return `freebuff-auth-${key}`;
}

function binaryFile(name, platform = process.platform) {
  return platform === 'win32' ? `${name}.exe` : name;
}

// resolveBinary returns the absolute path of `name` (freebuff-auth or
// freebuff-switch) inside the platform package. `resolve` is injectable for tests.
function resolveBinary(name, opts = {}) {
  const platform = opts.platform || process.platform;
  const arch = opts.arch || process.arch;
  const resolve = opts.resolve || require.resolve;
  const pkg = packageName(platform, arch);
  let manifest;
  try {
    manifest = resolve(`${pkg}/package.json`);
  } catch (err) {
    throw new Error(
      `freebuff-auth: the platform package "${pkg}" is not installed.\n` +
        `It is an optionalDependency; reinstall without --omit=optional / --no-optional:\n` +
        `  npm install -g freebuff-auth\n` +
        `or download a binary from ${RELEASES_URL}`
    );
  }
  return path.join(path.dirname(manifest), 'bin', binaryFile(name, platform));
}

module.exports = { PLATFORMS, platformKey, packageName, binaryFile, resolveBinary, RELEASES_URL };
