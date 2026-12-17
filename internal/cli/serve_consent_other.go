//go:build !linux

package cli

import "context"

// newSessionConsent denies on non-Linux platforms: no explicit terminal
// consent prompt is implemented there yet.
func newSessionConsent() func(context.Context, string) bool {
	return func(context.Context, string) bool { return false }
}
