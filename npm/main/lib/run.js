'use strict';

// Runs the prebuilt Go binary with the caller's argv, stdio and exit code.
// The binary owns the terminal (interactive picker, Freebuff TUI), so this
// wrapper must stay transparent: inherit stdio, never exit before the child,
// and mirror how the child ended.

const { spawn } = require('child_process');
const fs = require('fs');
const { resolveBinary, RELEASES_URL } = require('./platform');

// ensureExecutable restores the exec bit if an unusual install lost it.
function ensureExecutable(bin) {
  if (process.platform === 'win32') return;
  try {
    const mode = fs.statSync(bin).mode;
    if ((mode & 0o111) === 0) fs.chmodSync(bin, mode | 0o755);
  } catch (_) {
    // spawn reports a clear error below if it still cannot run.
  }
}

// run starts the binary with `prefix` (e.g. ['--as-freebuff-switch']) followed
// by the caller's arguments.
function run(prefix = []) {
  let bin;
  try {
    bin = resolveBinary();
  } catch (err) {
    process.stderr.write(`${err.message}\n`);
    process.exit(1);
  }
  if (!fs.existsSync(bin)) {
    process.stderr.write(
      `freebuff-auth: binary missing at ${bin}; reinstall with npm install -g freebuff-auth\n` +
        `or download one from ${RELEASES_URL}\n`
    );
    process.exit(1);
  }
  ensureExecutable(bin);

  const child = spawn(bin, [...prefix, ...process.argv.slice(2)], { stdio: 'inherit', windowsHide: false });

  // Terminal signals (Ctrl+C) reach the child directly through the shared
  // process group / console. Keep the wrapper alive until the child exits, and
  // forward signals sent only to the wrapper (kill <pid>).
  const forward = ['SIGTERM', 'SIGHUP'];
  if (process.platform !== 'win32') forward.push('SIGQUIT');
  const handlers = {};
  for (const sig of forward) {
    handlers[sig] = () => {
      if (!child.killed) child.kill(sig);
    };
    process.on(sig, handlers[sig]);
  }
  process.on('SIGINT', () => {});

  child.on('error', (err) => {
    process.stderr.write(`freebuff-auth: failed to start ${bin}: ${err.message}\n`);
    process.exit(1);
  });

  child.on('exit', (code, signal) => {
    if (signal) {
      for (const sig of Object.keys(handlers)) process.removeListener(sig, handlers[sig]);
      process.removeAllListeners('SIGINT');
      process.kill(process.pid, signal);
      return;
    }
    process.exit(code === null ? 1 : code);
  });
}

module.exports = { run };
