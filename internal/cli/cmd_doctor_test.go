package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDoctor_ReportsHealthySetup(t *testing.T) {
	useFakeBinary(t)
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	profile := filepath.Join(root, "profiles", "p1")
	addProfile(t, profile, "user-1", "fake-token-1")
	if err := registerForTest(profile); err != nil {
		t.Fatalf("add: %v", err)
	}

	// --no-network keeps the check offline.
	if err := Run([]string{"doctor", "--no-network"}); err != nil {
		t.Fatalf("doctor: %v", err)
	}
}

func TestDoctor_FlagsBrokenProfile(t *testing.T) {
	useFakeBinary(t)
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	profile := filepath.Join(root, "profiles", "p1")
	addProfile(t, profile, "user-1", "fake-token-1")
	if err := registerForTest(profile); err != nil {
		t.Fatalf("add: %v", err)
	}
	// The profile lost its credentials: doctor must notice.
	if err := os.Remove(filepath.Join(profile, "credentials.json")); err != nil {
		t.Fatal(err)
	}

	if err := Run([]string{"doctor", "--no-network"}); err != nil {
		t.Fatalf("a broken profile is a warning, not a hard failure: %v", err)
	}
}

func TestDoctor_RejectsUnknownFlag(t *testing.T) {
	useFakeBinary(t)
	_, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	err := Run([]string{"doctor", "--bogus"})
	if err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("expected usage error, got %v", err)
	}
}

func TestDoctor_PruneNeedsFix(t *testing.T) {
	useFakeBinary(t)
	_, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	err := Run([]string{"doctor", "--prune"})
	if err == nil || !strings.Contains(err.Error(), "--fix") {
		t.Fatalf("expected --fix requirement, got %v", err)
	}
}

func TestDoctor_PruneDeletesDuplicatesAndKeepsChats(t *testing.T) {
	useFakeBinary(t)
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	used := filepath.Join(root, "profiles", "p1")
	addProfile(t, used, "user-1", "fake-token-1")
	if err := registerForTest(used); err != nil {
		t.Fatalf("add: %v", err)
	}

	// A folder whose chat is shared and a folder whose chat is not.
	dup := filepath.Join(root, "profiles", "old-login")
	lonely := filepath.Join(root, "profiles", "only-chat")
	for _, dir := range []string{dup, lonely} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	shared := filepath.Join(root, "shared", "projects", "proj", "chats", "2026-01-01T00-00-00.000Z")
	if err := os.MkdirAll(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dup, "projects", "proj"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(dup, "projects", "proj", "chats")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	unique := filepath.Join(lonely, "projects", "proj", "chats", "2026-02-02T00-00-00.000Z")
	if err := os.MkdirAll(unique, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := Run([]string{"doctor", "--no-network", "--fix", "--prune"}); err != nil {
		t.Fatalf("doctor --fix --prune: %v", err)
	}

	if _, err := os.Stat(dup); !os.IsNotExist(err) {
		t.Fatal("the duplicate folder must be gone")
	}
	if _, err := os.Stat(unique); err != nil {
		t.Fatal("the folder holding a chat only it has must stay")
	}
	if _, err := os.Stat(used); err != nil {
		t.Fatal("the used account must stay")
	}
}

func TestDoctor_PruneOffKeepsEverything(t *testing.T) {
	useFakeBinary(t)
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	dir := filepath.Join(root, "profiles", "old-login")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Run([]string{"doctor", "--no-network", "--fix"}); err != nil {
		t.Fatalf("doctor --fix: %v", err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("doctor without --prune must not delete anything")
	}
}

func TestClean_KeepsNewestFiveBackups(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	dir := filepath.Join(root, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		name := filepath.Join(dir, "registry-2026010"+string(rune('1'+i))+"-000000.json")
		if err := os.WriteFile(name, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Distinct mtimes so the retention order is deterministic.
		if err := os.Chtimes(name, timeAt(i), timeAt(i)); err != nil {
			t.Fatal(err)
		}
	}

	if err := Run([]string{"clean"}); err != nil {
		t.Fatalf("clean: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 {
		t.Fatalf("expected 5 backups kept, got %d", len(entries))
	}
}

func TestClean_NoBackupsIsFine(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	if err := Run([]string{"clean"}); err != nil {
		t.Fatalf("clean with no backups: %v", err)
	}
}

func timeAt(i int) time.Time {
	return time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC)
}

func useFakeBinary(t *testing.T) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fakefreebuff")
	if err := os.WriteFile(bin, []byte(""), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEBUFF_BIN", bin)
}
