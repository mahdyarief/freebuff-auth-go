//go:build windows

package runs

import (
	"golang.org/x/sys/windows"
)

const stillActive = 0x00000103 // STILL_ACTIVE

// probeAlive returns true if pid is alive on Windows.
func probeAlive(pid int) bool { return isAliveWindows(pid) }

// isAliveWindows returns true if pid is alive on Windows.
func isAliveWindows(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var exitCode uint32
	if err := windows.GetExitCodeProcess(h, &exitCode); err != nil {
		return false
	}
	return exitCode == stillActive
}
