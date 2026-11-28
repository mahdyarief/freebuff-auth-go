package registry

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/backup"
)

// backupsDir returns the backups directory for the manager.
func (m *Manager) BackupsDir() string {
	return filepath.Join(m.Root, "backups")
}

// autoBackup creates a timestamped backup of the current registry
// and cleans up old backups keeping the 5 most recent.
func (m *Manager) AutoBackup() error {
	if _, err := backup.File(m.RegistryPath(), m.BackupsDir(), "registry"); err != nil {
		return fmt.Errorf("auto-backup registry: %w", err)
	}
	return backup.Cleanup(m.BackupsDir(), "registry", 5)
}

// ListBackups returns a list of backup file paths (registry-*.json).
func (m *Manager) ListBackups() ([]string, error) {
	entries, err := os.ReadDir(m.BackupsDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var res []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "registry-") {
			res = append(res, filepath.Join(m.BackupsDir(), e.Name()))
		}
	}
	return res, nil
}

// RestoreBackup reads the registry from a backup file and overwrites
// the current registry atomically.
func (m *Manager) RestoreBackup(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	parent := filepath.Dir(m.RegistryPath())
	if err := privateDir(parent); err != nil {
		return err
	}
	tmp := filepath.Join(parent, ".tmp-restore-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.RegistryPath())
}
