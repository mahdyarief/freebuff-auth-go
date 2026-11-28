//go:build !windows

package history

import (
	"errors"
	"syscall"
)

// linkUnsupported reports whether creating a link failed because the platform or
// filesystem does not allow one, as opposed to a real IO error worth surfacing.
func linkUnsupported(err error) bool {
	return errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.ENOSYS)
}
