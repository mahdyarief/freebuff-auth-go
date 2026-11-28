package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func readAccState(t *testing.T, root string) registry.State {
	t.Helper()
	state, err := registry.ReadState(filepath.Join(root, "accounts.json"))
	if err != nil {
		t.Fatalf("reading state: %v", err)
	}
	return state
}

func TestRotate_CyclesAndSyncsActive(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 3)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) {
		s.Active = s.Accounts[0].Key
	})

	if err := Run([]string{"rotate"}); err != nil {
		t.Fatalf("rotate: %v", err)
	}

	state := readAccState(t, root)
	if state.Active != state.Accounts[1].Key {
		t.Fatalf("expected active %q, got %q", state.Accounts[1].Key, state.Active)
	}
	if state.Previous != state.Accounts[0].Key {
		t.Fatalf("expected previous %q, got %q", state.Accounts[0].Key, state.Previous)
	}

	// Wrap around from the last account to the first.
	modStateForTest(t, root, func(s *registry.State) { s.Active = s.Accounts[2].Key })
	if err := Run([]string{"rotate"}); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	state = readAccState(t, root)
	if state.Active != state.Accounts[0].Key {
		t.Fatalf("expected wrap-around to %q, got %q", state.Accounts[0].Key, state.Active)
	}
}

func TestRotate_NoAccounts(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	err := Run([]string{"rotate"})
	if err == nil || !strings.Contains(err.Error(), "no accounts") {
		t.Fatalf("expected no-accounts error, got %v", err)
	}
}

func TestRemove_RequiresYesAndForgetsAccount(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 2)
	defer cleanup()

	if err := Run([]string{"remove", "1"}); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("expected --yes refusal, got %v", err)
	}
	if got := len(readAccState(t, root).Accounts); got != 2 {
		t.Fatalf("account removed without --yes: %d left", got)
	}

	modStateForTest(t, root, func(s *registry.State) { s.Active = s.Accounts[0].Key })
	if err := Run([]string{"remove", "1", "--yes"}); err != nil {
		t.Fatalf("remove: %v", err)
	}

	state := readAccState(t, root)
	if len(state.Accounts) != 1 {
		t.Fatalf("expected 1 account left, got %d", len(state.Accounts))
	}
	if state.Accounts[0].Key != "key-b" {
		t.Fatalf("removed the wrong account: %+v", state.Accounts)
	}
	if state.Active != "key-b" {
		t.Fatalf("expected active to move to remaining account, got %q", state.Active)
	}
	// The profile directory must survive: remove only forgets the registration.
	if _, err := registry.NewManager(root, root); err != nil {
		t.Fatalf("manager: %v", err)
	}
}

func TestRemove_KeepsProfileDirectory(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 2)
	defer cleanup()

	profile := filepath.Join(root, "profiles", "keep-me")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	modStateForTest(t, root, func(s *registry.State) {
		s.Accounts[0].ConfigDir = profile
	})

	if err := Run([]string{"remove", "1", "--yes"}); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := os.Stat(profile); err != nil {
		t.Fatalf("profile directory should be kept: %v", err)
	}
}

func TestRemove_RejectedWhileRunning(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 2)
	defer cleanup()

	// A live session for key-a: the test process itself is certainly alive.
	store := runs.NewStore()
	pid := os.Getpid()
	if err := store.Start("key-a", pid, root, "hash", ""); err != nil {
		t.Fatalf("starting run record: %v", err)
	}
	defer func() { _ = store.Stop(pid) }()
	running, err := store.IsAccountRunning("key-a")
	if err != nil || !running {
		t.Fatalf("expected key-a to look running, got %v/%v", running, err)
	}

	err = Run([]string{"remove", "1", "--yes"})
	if err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("expected running-session refusal, got %v", err)
	}
	if got := len(readAccState(t, root).Accounts); got != 2 {
		t.Fatalf("account removed while running: %d left", got)
	}

	// --force overrides the guard.
	if err := Run([]string{"remove", "1", "--yes", "--force"}); err != nil {
		t.Fatalf("forced remove: %v", err)
	}
	if got := len(readAccState(t, root).Accounts); got != 1 {
		t.Fatalf("expected forced removal, %d accounts left", got)
	}
}

func TestRemove_LastAccountRejected(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	err := Run([]string{"remove", "1", "--yes"})
	if err == nil || !strings.Contains(err.Error(), "only account") {
		t.Fatalf("expected only-account error, got %v", err)
	}
}

func TestContinuedChatID(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--", "--continue", "abc"}, "abc"},
		{[]string{"--", "--continue=abc"}, "abc"},
		{[]string{"--", "hello"}, ""},
		{nil, ""},
	}
	for _, tc := range cases {
		if got := continuedChatID(tc.args); got != tc.want {
			t.Fatalf("continuedChatID(%v) = %q, want %q", tc.args, got, tc.want)
		}
	}
}
