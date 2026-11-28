//go:build linux || darwin || freebsd || netbsd || openbsd || solaris || illumos

package runs

import (
	"os"
	"syscall"
)

// probeAlive returns true if pid is alive on Unix.
func probeAlive(pid int) bool { return isAliveUnix(pid) }

// isAliveUnix returns true if pid is alive on Unix.
func isAliveUnix(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}
