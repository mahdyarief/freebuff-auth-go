//go:build !windows && !linux && !darwin && !freebsd && !netbsd && !openbsd && !solaris && !illumos

package runs

// probeAlive returns true for any resolved pid on uncommon Unix builds.
func probeAlive(pid int) bool { return isAliveOtherUnix(pid) }

// isAliveOtherUnix returns true for any resolved pid on uncommon Unix builds.
func isAliveOtherUnix(pid int) bool {
	return pid > 0
}
