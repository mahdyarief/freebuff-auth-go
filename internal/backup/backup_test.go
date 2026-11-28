package backup

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFile_CreatesBackup(t *testing.T) {
	srcDir := t.TempDir()
	backupsDir := t.TempDir()

	src := filepath.Join(srcDir, "test.txt")
	if err := os.WriteFile(src, []byte("test content"), 0o600); err != nil {
		t.Fatal(err)
	}

	dst, err := File(src, backupsDir, "test-")
	if err != nil {
		t.Fatal(err)
	}

	// Verify backup exists
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "test content" {
		t.Fatalf("expected 'test content', got %q", data)
	}

	// Verify naming
	base := filepath.Base(dst)
	if base[:5] != "test-" {
		t.Fatalf("expected backup to start with 'test-', got %s", base)
	}
}

func TestFile_MissingSourceIsNotAnError(t *testing.T) {
	dir := t.TempDir()
	backupsDir := filepath.Join(dir, "backups")

	got, err := File(filepath.Join(dir, "does-not-exist.json"), backupsDir, "registry")
	if err != nil {
		t.Fatalf("expected no error for missing source, got %v", err)
	}
	if got != "" {
		t.Fatalf("expected empty backup path, got %q", got)
	}

	entries, err := os.ReadDir(backupsDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no backup files, got %d", len(entries))
	}
}

func TestDir_CreatesDirBackup(t *testing.T) {
	srcDir := t.TempDir()
	backupsDir := t.TempDir()

	// Create source dir with files
	if err := os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "b.txt"), []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}

	archiveDir, err := Dir(srcDir, backupsDir, "test-")
	if err != nil {
		t.Fatal(err)
	}

	// Verify archive exists
	if _, err := os.Stat(archiveDir); err != nil {
		t.Fatal(err)
	}

	// Verify files copied
	aData, err := os.ReadFile(filepath.Join(archiveDir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(aData) != "a" {
		t.Fatalf("expected 'a', got %q", aData)
	}
}

func TestCleanup_RemovesOldBackups(t *testing.T) {
	backupsDir := t.TempDir()

	timeStrs := []string{
		"20060101-100000",
		"20060101-110000",
		"20060101-120000",
		"20060101-130000",
		"20060101-140000",
		"20060101-150000",
		"20060101-160000",
	}

	// Create 7 backup files with different timestamps
	for _, ts := range timeStrs {
		name := filepath.Join(backupsDir, "backup-"+ts)
		if err := os.WriteFile(name, []byte("backup"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Cleanup with maxKeep=5
	if err := Cleanup(backupsDir, "backup-", 5); err != nil {
		t.Fatal(err)
	}

	// Verify only 5 remain
	entries, err := os.ReadDir(backupsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 {
		t.Fatalf("expected 5 backups, got %d", len(entries))
	}
}

func TestCleanup_ZeroMaxKeep(t *testing.T) {
	backupsDir := t.TempDir()

	// Create 3 backup files with different timestamps
	timeStrs := []string{
		"20060101-100000",
		"20060101-110000",
		"20060101-120000",
	}
	for _, ts := range timeStrs {
		name := filepath.Join(backupsDir, "backup-"+ts)
		if err := os.WriteFile(name, []byte("backup"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Cleanup with maxKeep=0 should do nothing
	if err := Cleanup(backupsDir, "backup-", 0); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(backupsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 backups (no cleanup), got %d", len(entries))
	}
}

func TestCleanup_NoMatchingFiles(t *testing.T) {
	backupsDir := t.TempDir()

	// Create file that doesn't match prefix
	if err := os.WriteFile(filepath.Join(backupsDir, "other.txt"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Cleanup(backupsDir, "backup-", 5); err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(backupsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 file, got %d", len(entries))
	}
}

func TestExists(t *testing.T) {
	backupsDir := t.TempDir()

	// File doesn't exist
	if Exists(backupsDir, "backup-", "20060102-150405") {
		t.Fatal("expected Exists to return false for non-existent file")
	}

	// Create file with unique timestamp
	ts := "20060102-150405"
	name := filepath.Join(backupsDir, "backup-"+ts)
	if err := os.WriteFile(name, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Verify file created
	if _, err := os.Stat(name); err != nil {
		t.Fatalf("failed to create test file: %v", err)
	}

	if !Exists(backupsDir, "backup-", ts) {
		t.Fatal("expected Exists to return true for existing file")
	}
}

func TestCleanup_MissingDirIsNotAnError(t *testing.T) {
	dir := t.TempDir()
	if err := Cleanup(filepath.Join(dir, "nope"), "registry", 5); err != nil {
		t.Fatalf("expected no error for missing backups dir, got %v", err)
	}
}
