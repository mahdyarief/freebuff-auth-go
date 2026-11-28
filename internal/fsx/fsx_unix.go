//go:build !windows

package fsx

import "os"

// linkOS creates a directory symlink.
func linkOS(oldname, newname string) error {
	return os.Symlink(oldname, newname)
}

// isJunction is only meaningful on Windows.
func isJunction(string) bool { return false }
