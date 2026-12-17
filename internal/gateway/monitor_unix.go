//go:build !windows

package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	monitorDialTimeout = 750 * time.Millisecond
	monitorIOTimeout   = 3 * time.Second

	// monitorUnixMaxSocketPath keeps a margin below the smallest common Unix
	// sun_path limit (108 bytes on Linux, 104 on Darwin) including the NUL.
	monitorUnixMaxSocketPath = 100
)

// monitorEndpoint returns a short Unix socket path in an owner-only directory.
// The socket lives outside the auth home because Unix socket paths are limited
// to about 100 bytes. It uses os.TempDir so TMPDIR and the sandbox stay in
// charge; a hash of the canonical auth home keeps each home on its own
// endpoint. Paths that would still exceed the limit are rejected safely.
func monitorEndpoint(home string) (string, error) {
	if strings.TrimSpace(home) == "" {
		return "", errors.New("gateway monitor: auth home is required")
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return "", fmt.Errorf("gateway monitor: resolve auth home: %w", err)
	}
	base, err := monitorTempBase()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(filepath.Clean(abs)))
	dir := filepath.Join(base, fmt.Sprintf("fbg-%d-%s", os.Geteuid(), hex.EncodeToString(sum[:4])))
	path := filepath.Join(dir, monitorIPCSockName)
	if len(path) > monitorUnixMaxSocketPath {
		return "", fmt.Errorf("gateway monitor: IPC socket path is too long (%d bytes, max %d)", len(path), monitorUnixMaxSocketPath)
	}
	return path, nil
}

// monitorTempBase returns the temp base while honoring the sandbox boundary: if
// a sandbox root is set, the IPC directory must stay inside it.
func monitorTempBase() (string, error) {
	raw := strings.TrimSpace(os.TempDir())
	if raw == "" {
		return "", errors.New("gateway monitor: temp directory is not set")
	}
	base, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("gateway monitor: resolve temp directory: %w", err)
	}
	root := strings.TrimSpace(os.Getenv("FREEBUFF_AUTH_SANDBOX"))
	if root == "" {
		return base, nil
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("gateway monitor: resolve sandbox directory: %w", err)
	}
	if !monitorPathWithin(base, rootAbs) {
		return "", errors.New("gateway monitor: temp directory is outside the sandbox")
	}
	return base, nil
}

func monitorPathWithin(child, root string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(child))
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func monitorCheckPrivateDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("gateway monitor: inspect IPC directory: %w", err)
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("gateway monitor: IPC path is not a private directory")
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("gateway monitor: IPC directory permissions %#o are not owner-only", fi.Mode().Perm())
	}
	uid, ok := monitorFileUID(fi)
	if !ok {
		return errors.New("gateway monitor: IPC directory owner is unavailable")
	}
	if int(uid) != os.Geteuid() {
		return errors.New("gateway monitor: IPC directory is not owned by the current user")
	}
	return nil
}

func monitorEnsurePrivateDir(dir string) error {
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("gateway monitor: create IPC directory: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("gateway monitor: inspect IPC directory: %w", err)
	}
	return monitorCheckPrivateDir(dir)
}

func monitorCheckSocketFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 || fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("gateway monitor: IPC path is not a socket")
	}
	uid, ok := monitorFileUID(fi)
	if !ok {
		return errors.New("gateway monitor: IPC socket owner is unavailable")
	}
	if int(uid) != os.Geteuid() {
		return errors.New("gateway monitor: IPC socket is not owned by the current user")
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("gateway monitor: IPC socket permissions %#o are not owner-only", fi.Mode().Perm())
	}
	return nil
}

func monitorFileUID(fi os.FileInfo) (uint32, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, false
	}
	return st.Uid, true
}

func monitorServeIPC(ctx context.Context, home string, handler func() []byte) error {
	if ctx == nil {
		ctx = context.Background()
	}
	path, err := monitorEndpoint(home)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := monitorEnsurePrivateDir(dir); err != nil {
		return err
	}
	if err := monitorEnsureNoLiveSocket(path); err != nil {
		return err
	}

	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return fmt.Errorf("gateway monitor: listen: %w", err)
	}
	cleanup := func() {
		_ = ln.Close()
		_ = os.Remove(path)
		_ = os.Remove(dir)
	}
	defer cleanup()

	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("gateway monitor: set socket permissions: %w", err)
	}
	if err := monitorCheckSocketFile(path); err != nil {
		return err
	}

	var mu sync.Mutex
	conns := map[net.Conn]struct{}{}
	closeAll := func() {
		mu.Lock()
		for c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = ln.Close()
			closeAll()
		case <-done:
		}
	}()

	for {
		conn, err := ln.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("gateway monitor: accept: %w", err)
		}
		if err := monitorVerifyPeer(conn); err != nil {
			_ = conn.Close()
			continue
		}
		mu.Lock()
		conns[conn] = struct{}{}
		mu.Unlock()
		go func(c *net.UnixConn) {
			defer func() {
				mu.Lock()
				delete(conns, c)
				mu.Unlock()
				_ = c.Close()
			}()
			monitorServeConn(ctx, c, handler)
		}(conn)
	}
}

func monitorEnsureNoLiveSocket(path string) error {
	_, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("gateway monitor: inspect IPC socket: %w", err)
	}
	if err := monitorCheckSocketFile(path); err != nil {
		return err
	}
	// A socket owned by us may be stale after a crash. Remove it only when no
	// process is accepting on it; a live listener means another gateway/monitor
	// already owns this auth home.
	conn, dialErr := net.DialTimeout("unix", path, 200*time.Millisecond)
	if dialErr == nil {
		_ = conn.Close()
		return errors.New("gateway monitor: another monitor server is already running")
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("gateway monitor: remove stale socket: %w", err)
	}
	return nil
}

func monitorServeConn(ctx context.Context, conn *net.UnixConn, handler func() []byte) {
	_ = conn.SetDeadline(time.Now().Add(monitorIOTimeout))
	monitorServeStream(ctx, conn, handler)
}

func monitorRoundTrip(ctx context.Context, home string, request []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	path, err := monitorEndpoint(home)
	if err != nil {
		return nil, err
	}
	// Verify the owner-only directory and socket before dialing, then verify
	// the server's peer UID on the connected socket below.
	if err := monitorCheckPrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if err := monitorCheckSocketFile(path); err != nil {
		return nil, fmt.Errorf("gateway monitor: inspect IPC socket: %w", err)
	}
	dialer := net.Dialer{Timeout: monitorDialTimeout}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("gateway monitor: unexpected IPC connection type")
	}
	defer unixConn.Close()
	if err := monitorVerifyPeer(unixConn); err != nil {
		_ = unixConn.Close()
		return nil, err
	}

	deadline := time.Now().Add(monitorIOTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = unixConn.SetDeadline(deadline)

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = unixConn.Close()
		case <-done:
		}
	}()

	if _, err := unixConn.Write(request); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	line, err := newMonitorLineReader(unixConn, monitorWireLimit).readLine()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return line, nil
}

// monitorVerifyPeer is implemented per Unix platform to check peer ownership
// where the OS exposes it.
func monitorVerifyPeer(conn *net.UnixConn) error {
	return monitorVerifyPeerPlatform(conn)
}
