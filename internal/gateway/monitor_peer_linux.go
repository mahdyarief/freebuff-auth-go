//go:build linux

package gateway

import (
	"errors"
	"fmt"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

func monitorVerifyPeerPlatform(conn *net.UnixConn) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var cred *unix.Ucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return err
	}
	if sockErr != nil {
		return sockErr
	}
	if cred == nil {
		return errors.New("gateway monitor: peer credentials unavailable")
	}
	if cred.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("gateway monitor: peer uid %d is not the owner", cred.Uid)
	}
	return nil
}
