package fsx

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAtomicWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.txt")

	content := []byte("hello atomic")
	if err := AtomicWrite(path, content); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("expected %q, got %q", content, got)
	}

	// Verify permissions on Unix (if applicable)
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600, got %o", info.Mode().Perm())
		}
	}
}

func TestCopyVerify(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()

	src := filepath.Join(srcDir, "source.txt")
	if err := os.WriteFile(src, []byte("test content"), 0o600); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(dstDir, "dest.txt")
	if err := CopyVerify(src, dst); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "test content" {
		t.Fatalf("expected 'test content', got %q", got)
	}
}

func TestIsLink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notalink.txt")
	if err := os.WriteFile(path, []byte("test"), 0o600); err != nil {
		t.Fatal(err)
	}

	if IsLink(path) {
		t.Fatal("expected IsLink to return false for regular file")
	}
}

func TestLink_IsLinkAndUnlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")

	if err := Link(target, link); err != nil {
		t.Fatalf("Link: %v", err)
	}
	if !IsLink(link) {
		t.Fatal("expected the link to be detected")
	}
	if err := os.WriteFile(filepath.Join(link, "file.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("writing through the link: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "file.txt")); err != nil {
		t.Fatalf("expected the file to appear in the target: %v", err)
	}
	if err := Unlink(link); err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("unlink must not remove the target: %v", err)
	}
}
