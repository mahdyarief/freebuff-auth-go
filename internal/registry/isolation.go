package registry

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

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
		_ = os.Remove(dir) // only if still empty
		return "", fmt.Errorf("clearing an old login for %s: %w", dir, err)
	}
	return dir, nil
}

// CopyProfile copies the profile in src (credentials and its own token,
// settings, chats and prompt history) into a managed folder. Device-bound
// files (device-key.json, analytics-id.json) are not copied.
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
	if err := copyIfExists(filepath.Join(src, "message-history.json"), filepath.Join(dir, "message-history.json")); err != nil {
		return "", err
	}
	if _, err := copyTree(filepath.Join(src, "projects"), filepath.Join(dir, "projects"), 0); err != nil {
		return "", fmt.Errorf("copying chats: %w", err)
	}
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

// DiscardLoginProfile removes a profile folder made by NewLoginProfile whose
// login did not finish, together with any credential item Freebuff wrote for
// it. It refuses anything that is not a login-* folder under profiles/.
func (m *Manager) DiscardLoginProfile(dir string) error {
	parent := filepath.Clean(filepath.Join(m.Root, "profiles"))
	if filepath.Dir(filepath.Clean(dir)) != parent || !strings.HasPrefix(filepath.Base(dir), "login-") {
		return fmt.Errorf("refusing to remove %s: not a login profile", dir)
	}
	_ = deleteKeychainToken(filepath.Join(dir, "credentials.json"))
	return os.RemoveAll(dir)
}

// ProbeTokenStore checks that the token store this OS uses can delete a
// missing item, then save, read back and delete one. It uses its own path,
// never an account's.
func ProbeTokenStore(root string) error {
	cred := filepath.Join(root, ".doctor-probe", "credentials.json")
	if err := deleteKeychainToken(cred); err != nil {
		return fmt.Errorf("deleting a missing item: %w", err)
	}
	if err := setKeychainToken(cred, "freebuff-auth-doctor-probe"); err != nil {
		return fmt.Errorf("saving: %w", err)
	}
	defer func() { _ = deleteKeychainToken(cred) }()
	if got, ok := getKeychainToken(cred); !ok || got != "freebuff-auth-doctor-probe" {
		return fmt.Errorf("an item just saved could not be read back")
	}
	if err := deleteKeychainToken(cred); err != nil {
		return fmt.Errorf("deleting: %w", err)
	}
	if _, ok := getKeychainToken(cred); ok {
		return fmt.Errorf("an item just deleted is still there")
	}
	return nil
}

// Leftover is a folder under profiles/ that no account uses.
type Leftover struct {
	Dir      string    `json:"dir"`
	Empty    bool      `json:"empty"`     // holds no files at all
	HasLogin bool      `json:"has_login"` // holds a credentials.json
	ModTime  time.Time `json:"mod_time"`
}

// Leftovers lists the folders under profiles/ that no account points at:
// failed logins, removed accounts, older logins of a re-added account.
func (m *Manager) Leftovers(state State) []Leftover {
	used := map[string]bool{}
	for _, a := range state.Accounts {
		used[samePathKey(a.ConfigDir)] = true
	}
	entries, err := os.ReadDir(filepath.Join(m.Root, "profiles"))
	if err != nil {
		return nil
	}
	var out []Leftover
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(m.Root, "profiles", e.Name())
		if used[samePathKey(dir)] {
			continue
		}
		info, _ := e.Info()
		lo := Leftover{Dir: dir, Empty: true}
		if info != nil {
			lo.ModTime = info.ModTime()
		}
		_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				lo.Empty = false
				return filepath.SkipAll
			}
			return nil
		})
		if _, err := os.Stat(filepath.Join(dir, "credentials.json")); err == nil {
			lo.HasLogin = true
		}
		out = append(out, lo)
	}
	return out
}

func samePathKey(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = p
	}
	abs = filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
	}
	return abs
}

// ReloginBackupPath is where relogin keeps the previous login while the new
// one runs; it only outlives a relogin that was interrupted.
func ReloginBackupPath(dir string) string {
	return filepath.Join(dir, "credentials.json.relogin-backup")
}

// RecoverRelogin finishes an interrupted relogin for one profile: with no
// credentials.json the backup is put back; when the profile already holds a
// login of the right account the backup is dropped. It reports what it did
// ("restored", "dropped") or "" when it left things alone.
func RecoverRelogin(acc Account) (string, error) {
	backup := ReloginBackupPath(acc.ConfigDir)
	if _, err := os.Stat(backup); err != nil {
		return "", nil
	}
	cred := filepath.Join(acc.ConfigDir, "credentials.json")
	if _, err := os.Stat(cred); errors.Is(err, fs.ErrNotExist) {
		if err := os.Rename(backup, cred); err != nil {
			return "", err
		}
		return "restored", nil
	}
	if verifyProfile(acc) == nil {
		return "dropped", os.Remove(backup)
	}
	return "", nil
}

// LoginHeldBy returns the index of a registered account, other than one of
// userID, whose token is the same as the one in dir, or -1. Registering dir
// then would make Freebuff sign two accounts in as one. Tokens are compared
// inside this function only.
func LoginHeldBy(accounts []Account, dir, userID string) int {
	tok, ok := ReadToken(dir)
	if !ok {
		return -1
	}
	want := sha256.Sum256([]byte(tok))
	for i, acc := range accounts {
		if acc.UserID == userID || samePathKey(acc.ConfigDir) == samePathKey(dir) {
			continue
		}
		if other, ok := ReadToken(acc.ConfigDir); ok && sha256.Sum256([]byte(other)) == want {
			return i
		}
	}
	return -1
}
