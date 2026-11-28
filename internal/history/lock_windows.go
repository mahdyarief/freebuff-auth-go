//go:build windows

package history

import (
	"os"

	"golang.org/x/sys/windows"
)

// storeLock is an exclusive lock on the shared store.
type storeLock struct{ f *os.File }

// lockStore takes the exclusive lock, creating the file if needed. Sessions that
// merge prompt history at the same time must serialise that read-merge-write.
func lockStore(path string) (*storeLock, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	ol := new(windows.Overlapped)
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, ol); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &storeLock{f: f}, nil
}

// Release drops the lock.
func (l *storeLock) Release() {
	if l == nil || l.f == nil {
		return
	}
	ol := new(windows.Overlapped)
	_ = windows.UnlockFileEx(windows.Handle(l.f.Fd()), 0, 1, 0, ol)
	_ = l.f.Close()
	l.f = nil
}
