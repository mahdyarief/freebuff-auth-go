//go:build !windows && !linux && !darwin

package gateway

import "net"

// On platforms without a peer-credential helper, owner-only directory and
// socket permissions still restrict access to the current user.
func monitorVerifyPeerPlatform(conn *net.UnixConn) error {
	return nil
}
