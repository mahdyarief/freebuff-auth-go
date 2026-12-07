package tokenstore

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// keychainItemMissing reports the macOS `security` error for an item that is
// not in the keychain. `security delete-generic-password` exits 44 and writes
// the reason to stderr; err.Error() carries only "exit status 44". Deleting a
// missing item is success, so callers treat this as nil.
func keychainItemMissing(err error) bool {
	exitErr, ok := err.(*exec.ExitError)
	return ok && keychainStderrMissing(string(exitErr.Stderr))
}

func keychainStderrMissing(stderr string) bool {
	return strings.Contains(stderr, "could not be found in the keychain") ||
		strings.Contains(stderr, "The user name or password is wrong") ||
		strings.Contains(stderr, "No keychain")
}

// Store is the interface for token storage backends.
type Store interface {
	// Get returns the token for credPath, and whether it was found.
	Get(credPath string) (string, bool, error)
	// Set stores a token for credPath.
	Set(credPath, token string) error
	// Delete removes the token for credPath.
	Delete(credPath string) error
}

// FileStore is a file-based token store for tests.
type FileStore struct {
	dir string
}

// NewFileStore creates a file-based store in dir.
func NewFileStore(dir string) (*FileStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &FileStore{dir: dir}, nil
}

// tokenFilePath returns the path for a credential.
// It is keyed by a hash of the absolute path: every profile's file is named
// credentials.json, so the basename alone would make all profiles share one token.
func (s *FileStore) tokenFilePath(credPath string) string {
	abs, err := filepath.Abs(credPath)
	if err != nil {
		abs = credPath
	}
	sum := sha256.Sum256([]byte(filepath.Clean(abs)))
	return filepath.Join(s.dir, "token-"+hex.EncodeToString(sum[:16])+".txt")
}

func (s *FileStore) Get(credPath string) (string, bool, error) {
	p := s.tokenFilePath(credPath)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	return string(data), true, nil
}

func (s *FileStore) Set(credPath, token string) error {
	p := s.tokenFilePath(credPath)
	return os.WriteFile(p, []byte(token), 0o600)
}

func (s *FileStore) Delete(credPath string) error {
	return os.Remove(s.tokenFilePath(credPath))
}

// ResolveStore picks the appropriate backend based on environment and OS.
// FREEBUFF_AUTH_STORAGE=file forces file backend (for tests).
func ResolveStore() (Store, error) {
	if v := os.Getenv("FREEBUFF_AUTH_STORAGE"); v == "file" {
		dir := os.Getenv("FREEBUFF_AUTH_STORE_DIR")
		if dir == "" {
			dir = os.TempDir()
		}
		return NewFileStore(dir)
	}

	// Use GOOS_OVERRIDE for testing
	if os, ok := envOverride["GOOS_OVERRIDE"]; ok {
		switch os {
		case "windows":
			return newWincredStore()
		case "darwin":
			return newKeychainStore()
		case "linux":
			return newSecretServiceStore()
		}
	}

	// Real OS detection
	return resolveStoreOS()
}

// envOverride allows tests to override the OS detection.
var envOverride = map[string]string{}

// SetOSOverride sets the OS for the next ResolveStore call (for testing).
func SetOSOverride(os string) {
	envOverride["GOOS_OVERRIDE"] = os
}

// The OS-specific constructors live in build-tagged files so every supported
// platform compiles.
func newWincredStore() (Store, error)       { return newWincredOS() }
func newKeychainStore() (Store, error)      { return newKeychainOS() }
func newSecretServiceStore() (Store, error) { return newSecretServiceOS() }

// EnsureStore is a convenience that resolves and returns a store, or creates
// a file-based store as fallback.
func EnsureStore() (Store, error) {
	s, err := ResolveStore()
	if err != nil {
		// Fallback to file
		fallback, err2 := NewFileStore(os.TempDir())
		if err2 != nil {
			return nil, fmt.Errorf("token store: %v; fallback: %v", err, err2)
		}
		return fallback, nil
	}
	return s, nil
}
