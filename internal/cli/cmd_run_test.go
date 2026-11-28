package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

var _ = filepath.Join
var _ = registry.ReadState
var _ = registry.WriteState
var _ = registry.ResolveIndex
var _ = registry.VerifyProfile
var _ = registry.NewManager
var _ = registry.State{}

func TestRun_AccountFlagDoesNotChangeActive(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 2)
	defer cleanup()

	// Make account 2 active.
	modStateForTest(t, root, func(s *registry.State) {
		s.Active = s.Accounts[1].Key
	})

	// run -a account1 should not change active to account1.
	// In test env, freebuff binary is missing, so this will error at exec.
	// The important part is that active should still be account2 afterward.
	if err := Run([]string{"run", "-a", "1", "--", "--help"}); err != nil {
		t.Logf("run error (expected in test env): %v", err)
	}

	state, err := registry.ReadState(filepath.Join(root, "accounts.json"))
	if err != nil {
		t.Fatalf("failed to read state: %v", err)
	}
	if state.Active != state.Accounts[1].Key {
		t.Fatalf("expected active to remain account2, got %v", state.Active)
	}
	if state.Previous != "" {
		t.Fatalf("expected previous to remain empty, got %v", state.Previous)
	}
}

func TestRun_AccountFlagResolve(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 2)
	defer cleanup()

	err := Run([]string{"run", "-a", "1", "--", "--help"})
	if err == nil {
		t.Log("run succeeded (unexpected in test env without binary)")
	}
	if err != nil && err.Error() == "no active account" {
		t.Fatalf("expected account resolution to succeed, got: %v", err)
	}
}

func TestRun_NoAccountFlagUsesActive(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 2)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) {
		s.Active = s.Accounts[0].Key
		_ = s.Accounts[0]
	})

	err := Run([]string{"run", "--", "--help"})
	if err == nil {
		t.Log("run succeeded (unexpected in test env without binary)")
	}
	if err != nil && err.Error() == "no active account" {
		t.Fatalf("expected active account to be found, got: %v", err)
	}
}

// Bare `run` is allowed by the documented contract: `run [-a Q] [-- ARGS]`
// has optional ARGS, so it must not be rejected as a usage error.
func TestRun_EmptyArgsNotUsageError(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) {
		s.Active = s.Accounts[0].Key
		_ = s.Accounts[0]
	})

	err := Run([]string{"run"})
	if err != nil && strings.HasPrefix(err.Error(), "usage:") {
		t.Fatalf("bare run must not be a usage error, got: %v", err)
	}
}

func TestRun_AccountFlagMissingArgument(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	err := Run([]string{"run", "-a"})
	if err == nil {
		t.Fatal("expected error when -a has no argument")
	}
	if err != nil && err.Error() != "usage: freebuff-auth run -a <account> [-- <freebuff-args>]" {
		t.Fatalf("expected usage error about missing account argument, got: %v", err)
	}
}

func TestEnsureChatUnused(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	store := runs.NewStore()
	other := os.Getpid()
	if err := store.Start("key-a", other, root, "h", "chat-1"); err != nil {
		t.Fatalf("starting run: %v", err)
	}
	defer func() { _ = store.Stop(other) }()

	// A different pid resuming the same chat must be refused.
	err := ensureChatUnused(store, "chat-1", other+1, false)
	if err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Fatalf("expected in-use error, got %v", err)
	}

	// --force overrides it.
	if err := ensureChatUnused(store, "chat-1", other+1, true); err != nil {
		t.Fatalf("force should bypass the check, got %v", err)
	}

	// A different chat is fine, and so is no --continue at all.
	if err := ensureChatUnused(store, "chat-2", other+1, false); err != nil {
		t.Fatalf("unexpected error for other chat: %v", err)
	}
	if err := ensureChatUnused(store, "", other+1, false); err != nil {
		t.Fatalf("unexpected error for empty chat: %v", err)
	}
}
