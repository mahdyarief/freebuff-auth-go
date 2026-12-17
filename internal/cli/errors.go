package cli

import "strings"

// Exit codes are stable so scripts and --json consumers can branch on them.
const (
	// ExitOK is success.
	ExitOK = 0
	// ExitError is an unclassified failure.
	ExitError = 1
	// ExitUsage covers bad flags, missing arguments and unknown commands.
	ExitUsage = 2
	// ExitNotFound covers "no accounts registered", unknown accounts, missing
	// profiles and anything else that means "there is nothing to act on".
	ExitNotFound = 3
	// ExitConflict covers state conflicts such as an alias collision.
	ExitConflict = 4
	// ExitNetwork covers endpoint failures.
	ExitNetwork = 5
	// ExitRefused covers destructive actions needing --yes/--force.
	ExitRefused = 6
)

func IsUsageError(msg string) bool {
	return strings.Contains(msg, "usage:") || strings.Contains(msg, "usage ") ||
		strings.Contains(msg, "unknown command") || strings.Contains(msg, "unknown flag") ||
		strings.Contains(msg, "unknown history mode") || strings.Contains(msg, "requires a value")
}

func IsNoAccountsError(msg string) bool {
	return strings.Contains(msg, "no accounts") || strings.Contains(msg, "no account matches") ||
		strings.Contains(msg, "no active account") || strings.Contains(msg, "no previously active account") ||
		strings.Contains(msg, "not found") || strings.Contains(msg, "no longer registered") ||
		strings.Contains(msg, "invalid account number")
}

// IsRenameCollisionError returns true for alias collision errors.
func IsRenameCollisionError(msg string) bool {
	return strings.Contains(msg, "alias collides with another account identifier")
}

// ExitCodeFor maps an error to its stable exit code.
func ExitCodeFor(err error) int {
	if err == nil {
		return ExitOK
	}
	if m, ok := err.(monitorExit); ok {
		return int(m)
	}
	msg := err.Error()
	switch {
	case IsUsageError(msg):
		return ExitUsage
	case IsRenameCollisionError(msg):
		return ExitConflict
	case strings.Contains(msg, "network error"):
		return ExitNetwork
	case strings.Contains(msg, "--yes"), strings.Contains(msg, "--force"):
		return ExitRefused
	case IsNoAccountsError(msg):
		return ExitNotFound
	default:
		return ExitError
	}
}
