package fsx

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
)

// PrivateDir creates a directory with 0700 permissions (owner only).
func PrivateDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// AtomicWrite writes content to path atomically: write to temp file, fsync, rename.
// The parent directory must already exist.
func AtomicWrite(path string, content []byte) error {
	parent := filepath.Dir(path)
	if parent == "" || parent == "." {
		return os.ErrInvalid
	}
	if err := PrivateDir(parent); err != nil {
		return err
	}

	f, err := os.CreateTemp(parent, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) //nolint:errcheck

	if runtime.GOOS != "windows" {
		if err := f.Chmod(0o600); err != nil {
			f.Close()
			return err
		}
	}
	if _, err := f.Write(content); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if d, err := os.Open(parent); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}

// CopyVerify copies src to dst and verifies the content matches.
func CopyVerify(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := AtomicWrite(dst, data); err != nil {
		return err
	}
	// Verify
	got, err := os.ReadFile(dst)
	if err != nil {
		return err
	}
	if len(got) != len(data) {
		return io.ErrShortBuffer
	}
	for i := range data {
		if data[i] != got[i] {
			return io.ErrShortBuffer
		}
	}
	return nil
}

// IsLink returns true if path is a symlink (Unix) or junction/reparse point (Windows).
func IsLink(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		// Reparse points (junctions, symlinks) have the reparse tag set.
		return info.Mode()&os.ModeSymlink != 0 || isJunction(path)
	}
	return info.Mode()&os.ModeSymlink != 0
}

// Link makes newname point at oldname, using a directory symlink on Unix and a
// junction (no admin rights needed) on Windows.
func Link(oldname, newname string) error {
	return linkOS(oldname, newname)
}

// Unlink removes a symlink or junction without following it.
func Unlink(path string) error {
	return os.Remove(path)
}
