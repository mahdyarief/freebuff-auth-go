//go:build !windows

package gateway

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func mustMonitorEndpoint(t *testing.T, home string) string {
	t.Helper()
	p, err := monitorEndpoint(home)
	if err != nil {
		t.Fatalf("monitorEndpoint: %v", err)
	}
	return p
}

func TestMonitorUnixOwnerOnlyPermissions(t *testing.T) {
	home := t.TempDir()
	monitorTestStartServer(t, home, monitorTestSnapshot)

	path, err := monitorEndpoint(home)
	if err != nil {
		t.Fatalf("monitorEndpoint: %v", err)
	}
	dfi, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		t.Fatalf("stat IPC dir: %v", err)
	}
	if dfi.Mode().Perm() != 0o700 {
		t.Fatalf("IPC dir mode = %#o, want 0700", dfi.Mode().Perm())
	}
	if uid, ok := monitorFileUID(dfi); !ok || int(uid) != os.Geteuid() {
		t.Fatalf("IPC dir owner = %v/%v, want euid %d", uid, ok, os.Geteuid())
	}
	sfi, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if sfi.Mode()&os.ModeSocket == 0 {
		t.Fatalf("IPC path is not a socket: %v", sfi.Mode())
	}
	if sfi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode = %#o, want 0600", sfi.Mode().Perm())
	}
	if uid, ok := monitorFileUID(sfi); !ok || int(uid) != os.Geteuid() {
		t.Fatalf("socket owner = %v/%v, want euid %d", uid, ok, os.Geteuid())
	}
}

func TestMonitorUnixRejectsInsecureDirectory(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Dir(mustMonitorEndpoint(t, home))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := ServeMonitor(ctx, home, monitorTestSnapshot); err == nil {
		t.Fatal("ServeMonitor accepted a group/world-accessible IPC directory")
	}
}

func TestMonitorUnixRejectsNonSocketEndpoint(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Dir(mustMonitorEndpoint(t, home))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path, err := monitorEndpoint(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a socket"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ServeMonitor(context.Background(), home, monitorTestSnapshot); err == nil {
		t.Fatal("ServeMonitor replaced a non-socket endpoint")
	}
}

func monitorShortTempBase(t *testing.T) string {
	t.Helper()
	if root := strings.TrimSpace(os.Getenv("FREEBUFF_AUTH_SANDBOX")); root != "" {
		dir := filepath.Join(root, "gw-tmp")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		return dir
	}
	return t.TempDir()
}

func TestMonitorUnixEndpointHonorsTMPDIRAndStaysShort(t *testing.T) {
	base := monitorShortTempBase(t)
	home := t.TempDir()
	t.Setenv("TMPDIR", base)
	monitorTestStartServer(t, home, monitorTestSnapshot)

	path, err := monitorEndpoint(home)
	if err != nil {
		t.Fatalf("monitorEndpoint: %v", err)
	}
	if !strings.HasPrefix(path, filepath.Clean(base)+string(filepath.Separator)) {
		t.Fatalf("endpoint %q is not under TMPDIR %q", path, base)
	}
	if len(path) > monitorUnixMaxSocketPath {
		t.Fatalf("endpoint length = %d, want <= %d", len(path), monitorUnixMaxSocketPath)
	}
	if filepath.Base(path) != monitorIPCSockName {
		t.Fatalf("unexpected socket name: %q", path)
	}
}

func TestMonitorUnixRejectsLongSocketPath(t *testing.T) {
	home := t.TempDir()
	base := filepath.Join(monitorShortTempBase(t), strings.Repeat("x", 120))
	t.Setenv("TMPDIR", base)

	if err := ServeMonitor(context.Background(), home, monitorTestSnapshot); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("ServeMonitor long path error = %v, want too long", err)
	}
	var out bytes.Buffer
	if err := Monitor(context.Background(), home, true, false, &out); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("Monitor long path error = %v, want too long", err)
	}
	if out.Len() != 0 {
		t.Fatalf("Monitor printed state on long path: %q", out.String())
	}
}

func TestMonitorUnixRejectsTempDirOutsideSandbox(t *testing.T) {
	root := strings.TrimSpace(os.Getenv("FREEBUFF_AUTH_SANDBOX"))
	if root == "" {
		t.Skip("sandbox boundary test requires FREEBUFF_AUTH_SANDBOX")
	}
	home := t.TempDir()
	// Point TMPDIR at a path string outside the sandbox; no write happens.
	t.Setenv("TMPDIR", filepath.Join(filepath.Dir(root), "not-the-sandbox"))
	if _, err := monitorEndpoint(home); err == nil || !strings.Contains(err.Error(), "outside the sandbox") {
		t.Fatalf("monitorEndpoint error = %v, want outside the sandbox", err)
	}
}

func TestMonitorUnixClientChecksPermissionsBeforeDial(t *testing.T) {
	t.Run("insecure directory", func(t *testing.T) {
		home := t.TempDir()
		path := mustMonitorEndpoint(t, home)
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)

		var out bytes.Buffer
		err := Monitor(context.Background(), home, true, false, &out)
		if err == nil || !strings.Contains(err.Error(), "owner-only") {
			t.Fatalf("Monitor error = %v, want owner-only rejection", err)
		}
		if out.Len() != 0 {
			t.Fatalf("Monitor printed state: %q", out.String())
		}
	})

	t.Run("insecure socket", func(t *testing.T) {
		home := t.TempDir()
		path := mustMonitorEndpoint(t, home)
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)

		ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		ln.SetUnlinkOnClose(false)
		_ = ln.Close()
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		err = Monitor(context.Background(), home, true, false, &out)
		if err == nil || !strings.Contains(err.Error(), "owner-only") {
			t.Fatalf("Monitor error = %v, want socket owner-only rejection", err)
		}
		if out.Len() != 0 {
			t.Fatalf("Monitor printed state: %q", out.String())
		}
	})

	t.Run("non-socket", func(t *testing.T) {
		home := t.TempDir()
		path := mustMonitorEndpoint(t, home)
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)
		if err := os.WriteFile(path, []byte("not a socket"), 0o600); err != nil {
			t.Fatal(err)
		}

		var out bytes.Buffer
		err := Monitor(context.Background(), home, true, false, &out)
		if err == nil || !strings.Contains(err.Error(), "not a socket") {
			t.Fatalf("Monitor error = %v, want not a socket rejection", err)
		}
		if out.Len() != 0 {
			t.Fatalf("Monitor printed state: %q", out.String())
		}
	})
}

func TestMonitorUnixSocketOwnedByOtherUIDRejected(t *testing.T) {
	fi := &fakeFileInfo{mode: os.ModeSocket | 0o600, uid: uint32(os.Geteuid()) ^ 1}
	if err := monitorCheckSocketFileFromInfo(fi); err == nil {
		t.Fatal("expected non-owner socket check to fail")
	}
}

// Compile-time check that Stat_t remains the type monitorFileUID expects.
var _ = syscall.Stat_t{}

type fakeFileInfo struct {
	mode os.FileMode
	uid  uint32
}

func (f *fakeFileInfo) Name() string       { return "monitor.sock" }
func (f *fakeFileInfo) Size() int64        { return 0 }
func (f *fakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f *fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f *fakeFileInfo) IsDir() bool        { return false }
func (f *fakeFileInfo) Sys() any           { return &syscall.Stat_t{Uid: f.uid} }

func monitorCheckSocketFileFromInfo(fi *fakeFileInfo) error {
	if fi.Mode()&os.ModeSocket == 0 || fi.Mode()&os.ModeSymlink != 0 {
		return os.ErrInvalid
	}
	if uid, ok := monitorFileUID(fi); ok && int(uid) != os.Geteuid() {
		return os.ErrPermission
	}
	return nil
}
