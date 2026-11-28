//go:build !windows && !unix

package runs

// probeAlive returns true for any resolved pid on uncommon OS builds.
func probeAlive(pid int) bool { return isAliveOther(pid) }

// isAliveOther returns true for any resolved pid on uncommon OS builds.
func isAliveOther(pid int) bool {
	return pid > 0
}
