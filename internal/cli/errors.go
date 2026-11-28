package cli

import "strings"

func IsUsageError(msg string) bool {
	return strings.Contains(msg, "usage:") || strings.Contains(msg, "usage ")
}

func IsNoAccountsError(msg string) bool {
	return strings.Contains(msg, "no accounts") || strings.Contains(msg, "no account matches") || strings.Contains(msg, "no active account")
}

// IsRenameCollisionError returns true for alias collision errors.
func IsRenameCollisionError(msg string) bool {
	return strings.Contains(msg, "alias collides with another account identifier")
}
