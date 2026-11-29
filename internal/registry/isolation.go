package registry

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/mahdyarief/freebuff-auth-go/internal/tokenstore"
)

// Every profile must hold its own login. Freebuff keeps the token in one OS
// credential item per credentials.json path ("freebuff-cli/<path>"), so a
// token copied into another profile's item makes that profile sign in as the
// copied account, whatever email its credentials.json shows.

// deleteKeychainToken removes the credential item for credPath, if any.
func deleteKeychainToken(credPath string) error {
	if useTokenStore() {
		store, err := tokenstore.ResolveStore()
		if err != nil {
			return err
		}
		if err := store.Delete(credPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	bin, err := exec.LookPath("secret-tool")
	if err != nil {
		return nil // no keychain here, nothing to delete
	}
	_ = exec.Command(bin, "clear", "service", "freebuff-cli", "account", credPath).Run()
	return nil
}

// NewLoginProfile creates an empty profile folder for `freebuff login`. It
// copies nothing from the live profile: credentials, token and fingerprint
// must come from the login itself. A credential item left for the same path
// is removed so it cannot outlive the folder.
func (m *Manager) NewLoginProfile(key string) (string, error) {
	dir := filepath.Join(m.Root, "profiles", key)
	if err := privateDir(dir); err != nil {
		return "", err
	}
	if err := deleteKeychainToken(filepath.Join(dir, "credentials.json")); err != nil {
		return "", fmt.Errorf("clearing an old login for %s: %w", dir, err)
	}
	return dir, nil
}

// CopyProfile copies the profile in src (credentials and its own token,
// settings) into a managed folder.
func (m *Manager) CopyProfile(src, key string) (string, error) {
	dir := filepath.Join(m.Root, "profiles", key)
	if err := privateDir(dir); err != nil {
		return "", err
	}
	srcCred := filepath.Join(src, "credentials.json")
	dstCred := filepath.Join(dir, "credentials.json")
	data, err := os.ReadFile(srcCred)
	if err != nil {
		return "", err
	}
	if err := writeSecureFile(dstCred, data); err != nil {
		return "", err
	}
	if tok, ok := profileToken(srcCred); ok {
		if err := setKeychainToken(dstCred, tok); err != nil {
			// Keep the token usable: Freebuff reads a file token first.
			if out, werr := withAuthToken(data, tok); werr == nil {
				_ = writeSecureFile(dstCred, out)
			}
		}
	} else {
		_ = deleteKeychainToken(dstCred)
	}
	_ = copyIfExists(filepath.Join(src, "settings.json"), filepath.Join(dir, "settings.json"))
	return dir, nil
}

// ResetLogin signs a profile out so `freebuff login` starts from nothing:
// credentials.json is moved aside and the credential item deleted. restore
// puts both back (use it when the new login fails); commit drops the backup.
func ResetLogin(dir string) (restore func() error, commit func(), err error) {
	cred := filepath.Join(dir, "credentials.json")
	backup := cred + ".relogin-backup"
	oldToken, hadToken := profileToken(cred)
	if err := os.Rename(cred, backup); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	if err := deleteKeychainToken(cred); err != nil {
		_ = os.Rename(backup, cred)
		return nil, nil, err
	}
	restore = func() error {
		_ = os.Remove(cred)
		if err := os.Rename(backup, cred); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if hadToken {
			return setKeychainToken(cred, oldToken)
		}
		return nil
	}
	commit = func() { _ = os.Remove(backup) }
	return restore, commit, nil
}

// SharedLogins returns groups of accounts (by index into accounts) whose
// stored login token is identical: the server sees each group as one
// account. Tokens are compared by hash and never leave this function.
func SharedLogins(accounts []Account) [][]int {
	byToken := map[[32]byte][]int{}
	var order [][32]byte
	for i, acc := range accounts {
		tok, ok := ReadToken(acc.ConfigDir)
		if !ok {
			continue
		}
		h := sha256.Sum256([]byte(tok))
		if _, seen := byToken[h]; !seen {
			order = append(order, h)
		}
		byToken[h] = append(byToken[h], i)
	}
	var groups [][]int
	for _, h := range order {
		if len(byToken[h]) > 1 {
			groups = append(groups, byToken[h])
		}
	}
	return groups
}
