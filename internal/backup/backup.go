package backup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
)

// Backup writes src to a timestamped backup file under backupsDir.
// Returns the path of the created backup.
func File(src string, backupsDir string, prefix string) (string, error) {
	// Nothing to preserve on the first write; the file may not exist yet.
	if _, err := os.Stat(src); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("backing up %s: %w", src, err)
	}
	if err := fsx.PrivateDir(backupsDir); err != nil {
		return "", err
	}

	base := filepath.Base(src)
	ts := time.Now().UTC().Format("20060102-150405")
	name := fmt.Sprintf("%s-%s%s", prefix, ts, filepath.Ext(base))
	dst := filepath.Join(backupsDir, name)
	if err := fsx.CopyVerify(src, dst); err != nil {
		return "", fmt.Errorf("backing up %s: %w", src, err)
	}
	return dst, nil
}

// Dir creates a timestamped tar.gz archive of a directory.
// Note: for simplicity and Windows compatibility, we use zip-style copy archive
// rather than tar (which requires archive/tar which is available but we keep it simple).
// For now, we create a directory backup with timestamp.
func Dir(srcDir, backupsDir, prefix string) (string, error) {
	if err := fsx.PrivateDir(backupsDir); err != nil {
		return "", err
	}

	ts := time.Now().UTC().Format("20060102-150405")
	archiveDir := filepath.Join(backupsDir, fmt.Sprintf("%s-%s", prefix, ts))
	if err := fsx.PrivateDir(archiveDir); err != nil {
		return "", err
	}

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return "", err
	}

	for _, e := range entries {
		srcPath := filepath.Join(srcDir, e.Name())
		dstPath := filepath.Join(archiveDir, e.Name())
		if e.IsDir() {
			if err := fsx.PrivateDir(dstPath); err != nil {
				return "", err
			}
			if err := copyDir(srcPath, dstPath); err != nil {
				return "", err
			}
		} else {
			if err := fsx.CopyVerify(srcPath, dstPath); err != nil {
				return "", err
			}
		}
	}
	return archiveDir, nil
}

func copyDir(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		srcPath := filepath.Join(src, e.Name())
		dstPath := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := fsx.PrivateDir(dstPath); err != nil {
				return err
			}
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			if err := fsx.CopyVerify(srcPath, dstPath); err != nil {
				return err
			}
		}
	}
	return nil
}

// Cleanup removes backups older than maxKeep, keeping the most recent ones.
func Cleanup(backupsDir string, prefix string, maxKeep int) error {
	if maxKeep <= 0 {
		return nil
	}

	entries, err := os.ReadDir(backupsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}

	type entryInfo struct {
		path    string
		modTime time.Time
	}
	var backups []entryInfo
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		backups = append(backups, entryInfo{path: e.Name(), modTime: info.ModTime()})
	}

	if len(backups) <= maxKeep {
		return nil
	}

	// Sort by mod time, oldest first
	for i := 0; i < len(backups); i++ {
		for j := i + 1; j < len(backups); j++ {
			if backups[j].modTime.Before(backups[i].modTime) {
				backups[i], backups[j] = backups[j], backups[i]
			}
		}
	}

	// Remove oldest
	toRemove := backups[:len(backups)-maxKeep]
	for _, b := range toRemove {
		_ = os.Remove(filepath.Join(backupsDir, b.path))
	}
	return nil
}

// Exists checks if a backup file exists by name pattern.
func Exists(backupsDir, prefix, ts string) bool {
	path := filepath.Join(backupsDir, prefix+ts)
	_, err := os.Stat(path)
	return err == nil
}
