//go:build windows

package history

import (
	"errors"

	"golang.org/x/sys/windows"
)

// linkUnsupported reports whether creating a link failed because the platform or
// filesystem does not allow one, as opposed to a real IO error worth surfacing.
func linkUnsupported(err error) bool {
	return errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) ||
		errors.Is(err, windows.ERROR_NOT_SUPPORTED) ||
		errors.Is(err, windows.ERROR_INVALID_FUNCTION)
}
