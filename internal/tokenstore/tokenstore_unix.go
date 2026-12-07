//go:build !windows

package tokenstore

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// macOS keychain store.
type keychainStore struct{}

func newMacOSKeychain() (*keychainStore, error) {
	// Verify security command is available
	if _, err := exec.LookPath("security"); err != nil {
		return nil, fmt.Errorf("security command not found")
	}
	return &keychainStore{}, nil
}

// macOSService returns the macOS keychain service attribute.
const macOSSservice = "freebuff-cli"

func (s *keychainStore) credAccount(credPath string) string {
	absPath, err := filepath.Abs(credPath)
	if err != nil {
		return credPath
	}
	return absPath
}

func runSecurity(args ...string) (string, error) {
	cmd := exec.Command("security", args...)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("security %v: %w", args, err)
	}
	return string(out), nil
}

func (s *keychainStore) Get(credPath string) (string, bool, error) {
	account := s.credAccount(credPath)
	// Use security command to read generic password
	// This uses: security find-generic-password -a <account> -s <service> -w
	// The -w flag returns only the password
	out, err := exec.Command("security", "find-generic-password",
		"-a", account,
		"-s", macOSSservice,
		"-w",
	).Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			if strings.Contains(string(exitErr.Stderr), "The user name or password is wrong") ||
				strings.Contains(string(exitErr.Stderr), "No keychain") {
				return "", false, nil
			}
		}
		// If not found, return false
		return "", false, nil
	}
	return strings.TrimSpace(string(out)), true, nil
}

func (s *keychainStore) Set(credPath, token string) error {
	account := s.credAccount(credPath)
	// Use security add-generic-password
	// -a account, -s service, -w password, -w writes the password
	cmd := exec.Command("security", "add-generic-password",
		"-a", account,
		"-s", macOSSservice,
		"-w", token,
		"-l", "freebuff-cli",
		"-D", "generic",
	)
	if err := cmd.Run(); err != nil {
		// Might be duplicate item; try update
		cmd2 := exec.Command("security", "update-generic-password",
			"-a", account,
			"-s", macOSSservice,
			"-w", token,
		)
		return cmd2.Run()
	}
	return nil
}

func (s *keychainStore) Delete(credPath string) error {
	account := s.credAccount(credPath)
	cmd := exec.Command("security", "delete-generic-password",
		"-a", account,
		"-s", macOSSservice,
	)
	if err := cmd.Run(); err != nil {
		if keychainItemMissing(err) {
			return nil
		}
		return fmt.Errorf("security delete-generic-password: %w", err)
	}
	return nil
}

// Linux Secret Service store (D-Bus).
type secretServiceStore struct{}

func newLinuxSecretService() (*secretServiceStore, error) {
	// Verify secret-tool is available (used for CLI fallback too)
	if _, err := exec.LookPath("secret-tool"); err != nil {
		// libsecret might not be installed; fall back to file
		return nil, fmt.Errorf("secret-tool not found; libsecret may not be installed")
	}
	return &secretServiceStore{}, nil
}

func resolveStoreOS() (Store, error) {
	switch runtime.GOOS {
	case "darwin":
		return newKeychainStore()
	case "linux":
		return newSecretServiceStore()
	default:
		return NewFileStore(os.TempDir())
	}
}

const (
	linuxService = "freebuff-cli"
	linuxSchema  = "com.oven-sh.bun.Secret"
)

func (s *secretServiceStore) credAccount(credPath string) string {
	absPath, err := filepath.Abs(credPath)
	if err != nil {
		return credPath
	}
	return absPath
}

func (s *secretServiceStore) Get(credPath string) (string, bool, error) {
	account := s.credAccount(credPath)
	cmd := exec.Command("secret-tool", "lookup",
		"service", linuxService,
		"account", account,
	)
	out, err := cmd.Output()
	if err != nil {
		if strings.Contains(err.Error(), "Secret item not found") {
			return "", false, nil
		}
		return "", false, nil
	}
	return strings.TrimSpace(string(out)), true, nil
}

func (s *secretServiceStore) Set(credPath, token string) error {
	account := s.credAccount(credPath)
	cmd := exec.Command("secret-tool", "store",
		"--label=freebuff-cli/"+account,
		"service", linuxService,
		"account", account,
		"xdg:schema", linuxSchema,
	)
	cmd.Stdin = strings.NewReader(token)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("secret-tool store: %w", err)
	}
	return nil
}

func (s *secretServiceStore) Delete(credPath string) error {
	account := s.credAccount(credPath)
	cmd := exec.Command("secret-tool", "clear",
		"service", linuxService,
		"account", account,
		"xdg:schema", linuxSchema,
	)
	if err := cmd.Run(); err != nil {
		if strings.Contains(err.Error(), "Secret item not found") {
			return nil
		}
		return err
	}
	return nil
}

func newWincredOS() (Store, error) {
	return nil, fmt.Errorf("Windows Credential Manager is only available on Windows")
}

func newKeychainOS() (Store, error) { return &keychainStore{}, nil }

func newSecretServiceOS() (Store, error) { return &secretServiceStore{}, nil }
