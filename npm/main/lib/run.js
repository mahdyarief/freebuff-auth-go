'use strict';

// Runs the prebuilt Go binary with the caller's argv, stdio and exit code.
// The binary owns the terminal (interactive picker, Freebuff TUI), so this
// wrapper must stay transparent: inherit stdio, never exit before the child,
// and mirror how the child ended.

const { spawn } = require('child_process');
const fs = require('fs');
const { resolveBinary } = require('./platform');

function run(name) {
  let bin;
  try {
    bin = resolveBinary(name);
  } catch (err) {
    process.stderr.write(`${err.message}\n`);
    process.exit(1);
  }
  if (!fs.existsSync(bin)) {
    process.stderr.write(`freebuff-auth: binary missing at ${bin}; reinstall the package.\n`);
    process.exit(1);
  }

  const child = spawn(bin, process.argv.slice(2), { stdio: 'inherit', windowsHide: false });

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
