package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

func (a *App) cmdBackup(mgr *registry.Manager) error {
	if len(a.args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: freebuff-auth backup <list|restore FILE>")
		return fmt.Errorf("backup: missing subcommand")
	}

	switch a.args[1] {
	case "list":
		return a.cmdBackupList(mgr)
	case "restore":
		if len(a.args) < 3 {
			fmt.Fprintln(os.Stderr, "Usage: freebuff-auth backup restore <FILE>")
			return fmt.Errorf("backup restore: missing FILE argument")
		}
		return a.cmdBackupRestore(mgr, a.args[2])
	default:
		return fmt.Errorf("backup: unknown subcommand %q", a.args[1])
	}
}

func (a *App) cmdBackupList(mgr *registry.Manager) error {
	if a.jsonMode {
		return a.cmdBackupListJSON(mgr)
	}
	return a.cmdBackupListPlain(mgr)
}

func (a *App) cmdBackupListPlain(mgr *registry.Manager) error {
	backups, err := mgr.ListBackups()
	if err != nil {
		return err
	}
	if len(backups) == 0 {
		fmt.Fprintln(os.Stdout, "No backups found.")
		return nil
	}
	fmt.Fprintln(os.Stdout, "Backups:")
	for _, b := range backups {
		fmt.Fprintf(os.Stdout, "  %s\n", filepath.Base(b))
	}
	return nil
}

func (a *App) cmdBackupListJSON(mgr *registry.Manager) error {
	backups, err := mgr.ListBackups()
	if err != nil {
		return err
	}
	out := map[string]interface{}{
		"backups": backups,
	}
	return a.jsonOutputMap(out)
}

func (a *App) cmdBackupRestore(mgr *registry.Manager, path string) error {
	if !filepath.IsAbs(path) {
		cwd, _ := os.Getwd()
		path = filepath.Join(cwd, path)
	}
	if err := mgr.RestoreBackup(path); err != nil {
		return fmt.Errorf("restore backup: %w", err)
	}
	fmt.Fprintf(os.Stdout, "Restored from %s\n", filepath.Base(path))
	return nil
}
