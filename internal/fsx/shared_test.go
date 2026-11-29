package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

// While freebuff-auth reads a chat, Freebuff must still be able to move it
// aside or delete it. With a plain os.ReadFile both fail on Windows (EBUSY).
func TestOpenShared_AllowsMoveAsideAndDelete(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chat-messages.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := openShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	moved := filepath.Join(dir, "quarantined.json")
	if err := os.Rename(path, moved); err != nil {
		t.Fatalf("moving a file aside must work while it is read: %v", err)
	}
	if err := os.Remove(moved); err != nil {
		t.Fatalf("deleting a file must work while it is read: %v", err)
	}
}

func TestReadShared(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.json")
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadShared(path); err != nil || string(got) != "content" {
		t.Fatalf("ReadShared = %q, %v", got, err)
	}
	if _, err := ReadShared(filepath.Join(dir, "missing")); !os.IsNotExist(err) {
		t.Fatalf("a missing file must read as not-exist, got %v", err)
	}
}
