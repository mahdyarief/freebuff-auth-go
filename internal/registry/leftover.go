package registry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/backup"
	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
)

// LeftoverStats measures what deleting an unused profile would lose: chats
// that exist only there (history sharing copies them into shared/ or another
// profile) and whether the OS store still holds its login.
type LeftoverStats struct {
	Chats int  `json:"chats"` // distinct chats only this folder holds
	Login bool `json:"login"`
}

// Measure reports what DeleteLeftover would drop for this folder.
func (m *Manager) Measure(lo Leftover) (LeftoverStats, error) {
	var st LeftoverStats
	if err := m.checkProfileDir(lo.Dir); err != nil {
		return st, err
	}
	login, err := profileHasLogin(lo.Dir)
	if err != nil {
		return st, err
	}
	st.Login = login
	mine := m.chatSet(lo.Dir)
	entries, err := os.ReadDir(m.profileRoot())
	if err != nil {
		return st, err
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(m.profileRoot(), e.Name())
		if samePathKey(dir) == samePathKey(lo.Dir) {
			continue
		}
		for k := range m.chatSet(dir) {
			delete(mine, k)
		}
	}
	for k := range m.chatSet(filepath.Join(m.Root, "shared")) {
		delete(mine, k)
	}
	st.Chats = len(mine)
	return st, nil
}

// DeleteLeftover moves an unused profile into backups/ and then removes it,
// together with the login the OS credential store kept at its path. The move
// comes first so a failed backup cannot leave a half-deleted folder, and so a
// login item another folder still shares is not thrown away.
func (m *Manager) DeleteLeftover(lo Leftover) error {
	if _, err := m.Measure(lo); err != nil {
		return err
	}
	cred := filepath.Join(lo.Dir, "credentials.json")
	// Remove the credential item before the folder goes: token retention falls
	// back to the file it cannot read, so an item shared with another folder
	// is spared.
	_ = deleteKeychainToken(cred)
	if err := m.preserveDir(lo.Dir); err != nil {
		return err
	}
	return os.RemoveAll(lo.Dir)
}

func (m *Manager) profileRoot() string {
	return filepath.Join(m.Root, "profiles")
}

// checkProfileDir refuses anything that is not one direct folder under
// profiles/, so a typo can never delete an account or the whole root.
func (m *Manager) checkProfileDir(dir string) error {
	rel, err := filepath.Rel(m.profileRoot(), dir)
	if err != nil || filepath.IsAbs(rel) || rel == "." || rel == ".." ||
		strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
		strings.ContainsRune(rel, filepath.Separator) || strings.HasPrefix(rel, ".") {
		return fmt.Errorf("%s is not a profile folder", dir)
	}
	return nil
}

// preserveDir copies dir into backups/unused-<ts>-<pid>/; the folder is still
// in place, so the copy is deleted too when the caller removes it.
func (m *Manager) preserveDir(dir string) error {
	parent := m.BackupsDir()
	if err := fsx.PrivateDir(parent); err != nil {
		return err
	}
	name := "unused-" + time.Now().UTC().Format("20060102-150405") + "-" + strconv.Itoa(os.Getpid())
	if err := copyProfileDir(dir, filepath.Join(parent, name)); err != nil {
		_ = os.RemoveAll(filepath.Join(parent, name))
		return fmt.Errorf("backing up %s: %w", dir, err)
	}
	// Keep the last few whole-folder backups; they duplicate data the user
	// meant to drop, so they do not have to pile up.
	return backup.Cleanup(parent, "unused-", 5)
}

// chatSet lists the chats a profile holds, keyed so the same chat found in two
// stores compares equal. Links are followed: shared history is a link, not a
// different app.
func (m *Manager) chatSet(root string) map[string]bool {
	out := map[string]bool{}
	projectsDir := filepath.Join(root, "projects")
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		return out
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		for _, chat := range chatsOf(filepath.Join(projectsDir, e.Name())) {
			out[e.Name()+"/"+chat] = true
		}
	}
	return out
}

func chatsOf(project string) []string {
	entries, err := os.ReadDir(filepath.Join(project, "chats"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// profileHasLogin reports whether the OS store still holds a token for this
// profile's credentials.json.
func profileHasLogin(dir string) (bool, error) {
	cred := filepath.Join(dir, "credentials.json")
	if _, err := os.Stat(cred); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	_, ok := getKeychainToken(cred)
	return ok, nil
}

// copyProfileDir copies a profile the way CopyProfile does: chat links are
// copied by content, so the backup keeps its chats after the links go away.
func copyProfileDir(src, dst string) error {
	if err := fsx.PrivateDir(dst); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		from := filepath.Join(src, e.Name())
		info, err := os.Stat(from) // follows links
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		to := filepath.Join(dst, e.Name())
		if !info.IsDir() {
			data, err := os.ReadFile(from)
			if err != nil {
				return err
			}
			if err := writeSecureFile(to, data); err != nil {
				return err
			}
			continue
		}
		if err := copyProfileDir(from, to); err != nil {
			return err
		}
	}
	return nil
}
