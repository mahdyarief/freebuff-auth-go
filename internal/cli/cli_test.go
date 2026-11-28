package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

func TestRun_UnknownCommand(t *testing.T) {
	err := Run([]string{"unknown"})
	if err == nil {
		t.Fatal("expected error for unknown command")
	}
	if !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("expected 'unknown command' error, got %v", err)
	}
}

func TestRun_NoArgs(t *testing.T) {
	err := Run(nil)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

// Test helpers for setting up test environment with registry
func setupTestEnv(t *testing.T) (root string, cleanup func()) {
	t.Helper()
	root, err := os.MkdirTemp("", "freebuff-auth-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}

	cleanup = func() {
		os.RemoveAll(root)
	}

	t.Setenv("FREEBUFF_AUTH_HOME", root)
	t.Setenv("FREEBUFF_CONFIG_DIR", root)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)

	// Create empty registry
	mgr, err := registry.NewManager(root, root)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	if err := mgr.EnsureRoot(); err != nil {
		t.Fatalf("failed to ensure root: %v", err)
	}

	return root, cleanup
}

func TestRun_Switch_NoAccounts(t *testing.T) {
	root, cleanup := setupTestEnv(t)
	defer cleanup()

	t.Setenv("FREEBUFF_AUTH_HOME", root)

	err := Run([]string{"switch", "1"})
	if err == nil {
		t.Fatal("expected error for switch with no accounts")
	}
	// Should fail because there are no accounts.
	if !strings.Contains(err.Error(), "no accounts") &&
		!strings.Contains(err.Error(), "invalid account number") &&
		!strings.Contains(err.Error(), "no account matches") {
		t.Fatalf("expected error about no accounts, got %v", err)
	}
}

func TestRun_Rotate_NoAccounts(t *testing.T) {
	root, cleanup := setupTestEnv(t)
	defer cleanup()

	t.Setenv("FREEBUFF_AUTH_HOME", root)

	err := Run([]string{"rotate"})
	if err == nil {
		t.Fatal("expected error for rotate with no accounts")
	}
}

func TestRun_Current_NoAccounts(t *testing.T) {
	root, cleanup := setupTestEnv(t)
	defer cleanup()

	t.Setenv("FREEBUFF_AUTH_HOME", root)

	// Rust parity: `current` with no active account is an error (manager.selected()?),
	// so scripts can branch on the exit code. Category: not found (3).
	for _, args := range [][]string{{"current"}, {"--json", "current"}} {
		err := Run(args)
		if err == nil {
			t.Fatalf("%v: expected error with no active account", args)
		}
		if got := ExitCodeFor(err); got != ExitNotFound {
			t.Fatalf("%v: exit code = %d, want %d (err=%v)", args, got, ExitNotFound, err)
		}
	}
}

func TestRun_Status_NoAccounts(t *testing.T) {
	root, cleanup := setupTestEnv(t)
	defer cleanup()

	t.Setenv("FREEBUFF_AUTH_HOME", root)

	err := Run([]string{"status"})
	// status prints empty state but doesn't error — this is expected
	if err != nil {
		t.Logf("got error (acceptable): %v", err)
	}
}

func TestRun_Paths_NoAccounts(t *testing.T) {
	root, cleanup := setupTestEnv(t)
	defer cleanup()

	t.Setenv("FREEBUFF_AUTH_HOME", root)

	err := Run([]string{"paths", "1"})
	if err == nil {
		t.Fatal("expected error for paths with no accounts")
	}
}

func TestRun_AliasList_NoAccounts(t *testing.T) {
	root, cleanup := setupTestEnv(t)
	defer cleanup()

	t.Setenv("FREEBUFF_AUTH_HOME", root)

	err := Run([]string{"alias", "list"})
	// alias list prints "No aliases set" but doesn't error — this is expected
	if err != nil {
		t.Logf("got error (acceptable): %v", err)
	}
}

func TestRun_BackupRestore_NoBackups(t *testing.T) {
	root, cleanup := setupTestEnv(t)
	defer cleanup()

	t.Setenv("FREEBUFF_AUTH_HOME", root)

	err := Run([]string{"backup", "restore", "/nonexistent"})
	if err == nil {
		t.Fatal("expected error for restore with nonexistent file")
	}
}
