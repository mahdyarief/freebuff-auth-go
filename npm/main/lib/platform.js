'use strict';

// Maps the running Node platform to the prebuilt Go binary shipped inside this
// package under vendor/<platform>-<arch>/. Keep in sync with
// npm/scripts/build-npm.mjs (PLATFORMS).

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
const PACKAGE_ROOT = path.resolve(__dirname, '..');

function platformKey(platform = process.platform, arch = process.arch) {
  const key = `${platform}-${arch}`;
  if (!PLATFORMS[key]) {
    const supported = Object.keys(PLATFORMS).join(', ');
    throw new Error(
      `freebuff-auth: no prebuilt binary for ${key} (supported: ${supported}).\n` +
        `Build from source: go install github.com/mahdyarief/freebuff-auth-go/cmd/freebuff-auth@latest`
    );
  }
  return key;
}

function binaryFile(platform = process.platform) {
  return platform === 'win32' ? 'freebuff-auth.exe' : 'freebuff-auth';
}

// resolveBinary returns the absolute path of the freebuff-auth binary for this
// platform. Both launchers (freebuff-auth, freebuff-switch) run the same binary.
function resolveBinary(opts = {}) {
  const platform = opts.platform || process.platform;
  const arch = opts.arch || process.arch;
  const root = opts.root || PACKAGE_ROOT;
  return path.join(root, 'vendor', platformKey(platform, arch), binaryFile(platform));
}

module.exports = { PLATFORMS, platformKey, binaryFile, resolveBinary, RELEASES_URL };
