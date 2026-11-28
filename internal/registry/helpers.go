package registry

import (
	"fmt"
	"os"
	"path/filepath"
)

// SnapshotOriginal creates a snapshot of the original directory with a given key
func (m *Manager) SnapshotOriginal(key string) (string, error) {
	dir := filepath.Join(m.Root, "profiles", key)
	if err := privateDir(dir); err != nil {
		return "", err
	}

	// Copy credentials.json if exists
	srcCred := filepath.Join(m.OriginalDir, "credentials.json")
	dstCred := filepath.Join(dir, "credentials.json")
	if data, err := os.ReadFile(srcCred); err == nil {
		if err := writeSecureFile(dstCred, data); err != nil {
			return "", err
		}
		// Also set in keychain if token exists
		if tok, ok := profileToken(srcCred); ok {
			_ = setKeychainToken(dstCred, tok)
		}
	}

	// Copy settings.json if exists
	_ = copyIfExists(filepath.Join(m.OriginalDir, "settings.json"),
		filepath.Join(dir, "settings.json"))

	// Copy analytics-id.json if exists
	_ = copyIfExists(filepath.Join(m.OriginalDir, "analytics-id.json"),
		filepath.Join(dir, "analytics-id.json"))

	return dir, nil
}

// ProfileDirForImport is an alias for SnapshotOriginal for clarity
func (m *Manager) ProfileDirForImport(sourceDir string) (string, error) {
	// Generate a key from the source directory
	base := filepath.Base(sourceDir)
	if base == "" || base == "." {
		base = "import"
	}
	// Sanitize key
	key := sanitizeKey(base)
	return m.SnapshotOriginal(key)
}

func sanitizeKey(name string) string {
	// Simple sanitize: remove problematic characters
	result := ""
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			result += string(r)
		}
	}
	if result == "" {
		result = "import"
	}
	return result
}

// ValidateAlias validates an alias string
func ValidateAlias(alias string) error {
	return validateAlias(alias)
}

// SetAlias sets an alias on an account in the state
func SetAlias(state *State, idx int, alias string) error {
	if idx < 0 || idx >= len(state.Accounts) {
		return fmt.Errorf("invalid account index")
	}
	if err := validateAlias(alias); err != nil {
		return err
	}
	state.Accounts[idx].Alias = alias
	return nil
}

// ClearAlias clears an alias on an account in the state
func ClearAlias(state *State, idx int) error {
	if idx < 0 || idx >= len(state.Accounts) {
		return fmt.Errorf("invalid account index")
	}
	state.Accounts[idx].Alias = ""
	return nil
}
