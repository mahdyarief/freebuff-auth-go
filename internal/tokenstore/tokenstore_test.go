package tokenstore

import (
	"path/filepath"
	"testing"
)

func TestFileStore_GetSetDelete(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFileStore(dir)
	if err != nil {
		t.Fatal(err)
	}

	credPath := "/fake/path/credentials.json"
	token := "test-token-123"

	// Get non-existent
	_, ok, err := store.Get(credPath)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("expected Get to return false for non-existent token")
	}

	// Set
	if err := store.Set(credPath, token); err != nil {
		t.Fatal(err)
	}

	// Get after Set
	got, ok, err := store.Get(credPath)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("expected Get to return true after Set")
	}
	if got != token {
		t.Fatalf("expected %q, got %q", token, got)
	}

	// Delete
	if err := store.Delete(credPath); err != nil {
		t.Fatal(err)
	}

	// Get after Delete
	_, ok, err = store.Get(credPath)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("expected Get to return false after Delete")
	}
}

// The macOS bug: `security delete-generic-password` exits 44 with the reason
// on stderr when the item is absent, so login cleanup aborted with
// "exit status 44". A missing item must read as success.
func TestKeychainItemMissing(t *testing.T) {
	missing := "security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.\n"
	if !keychainStderrMissing(missing) {
		t.Fatal("the macOS exit-44 message must be treated as missing")
	}
	if keychainStderrMissing("security: SecKeychainItemDelete: UNIX[Operation not permitted]") {
		t.Fatal("a real failure must not be swallowed")
	}
}

func TestResolveStore_FileBackend(t *testing.T) {
	t.Setenv("FREEBUFF_AUTH_STORAGE", "file")
	t.Setenv("FREEBUFF_AUTH_STORE_DIR", t.TempDir())

	s, err := ResolveStore()
	if err != nil {
		t.Fatal(err)
	}
	if s == nil {
		t.Fatal("expected non-nil store")
	}
}

// Every profile's file is called credentials.json; the file backend must still
// keep one token per profile.
func TestFileStore_KeysByFullPath(t *testing.T) {
	s, err := NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := filepath.Join(t.TempDir(), "credentials.json")
	b := filepath.Join(t.TempDir(), "credentials.json")
	if err := s.Set(a, "tok-a"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(b, "tok-b"); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{a: "tok-a", b: "tok-b"} {
		got, ok, err := s.Get(path)
		if err != nil || !ok || got != want {
			t.Fatalf("Get(%s) = %q, %v, %v; want %q", path, got, ok, err, want)
		}
	}
}
