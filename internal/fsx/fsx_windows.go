//go:build windows

package fsx

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// isReparsePoint checks if a Windows path is a reparse point (junction or symlink).
func isReparsePoint(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attrs, err := windows.GetFileAttributes(p)
	if err != nil {
		return false
	}
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// linkOS creates a directory junction, which does not require admin rights.
// A plain symlink is attempted first because it works when developer mode is on.
func linkOS(oldname, newname string) error {
	if err := os.Symlink(oldname, newname); err == nil {
		return nil
	}
	abs, err := filepath.Abs(oldname)
	if err != nil {
		return err
	}
	// `mklink /J` is the documented way to make an unprivileged junction.
	cmd := exec.Command("cmd", "/c", "mklink", "/J", newname, abs)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("creating junction %s -> %s: %v: %s", newname, abs, err, out)
	}
	return nil
}

// isJunction reports whether path is a Windows reparse point.
func isJunction(path string) bool { return isReparsePoint(path) }
