//go:build !windows

package fsx

import "os"

// Unix lets a file be renamed over or removed while it is open.
func openShared(path string) (*os.File, error) { return os.Open(path) }
