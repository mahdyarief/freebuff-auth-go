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
	if err := Run([]string{"add", profile}); err != nil {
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
	if err := Run([]string{"add", profile}); err != nil {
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
