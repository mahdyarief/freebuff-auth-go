//go:build !windows

package history

import (
	"os"
	"syscall"
)

// storeLock is an exclusive advisory lock on the shared store.
type storeLock struct{ f *os.File }

// lockStore takes the exclusive lock, creating the file if needed. Sessions that
// merge prompt history at the same time must serialise that read-merge-write.
func lockStore(path string) (*storeLock, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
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
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}
