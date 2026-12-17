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

func TestRun_ContinueUsageErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"missing id auto", []string{"run", "auto", "--continue"}, "usage: "},
		{"missing id account", []string{"run", "-a", "1", "--continue"}, "usage: "},
		{"flag after continue", []string{"run", "--continue", "--fork"}, "usage: "},
		{"empty id", []string{"run", "--continue="}, "usage: "},
		{"empty id after account", []string{"run", "-a", "1", "--continue="}, "usage: "},
		{"duplicate before and after", []string{"run", "-a", "1", "--continue", "X", "--", "--continue", "Y"}, "pass --continue once"},
		{"bare after", []string{"run", "-a", "1", "--continue", "X", "--", "--continue"}, "pass --continue once"},
		{"duplicate before", []string{"run", "-a", "1", "--continue", "X", "--continue", "Y"}, "pass --continue once"},
		{"duplicate equals form", []string{"run", "-a", "1", "--continue=X", "--continue=Y"}, "pass --continue once"},
		{"duplicate mixed", []string{"run", "-a", "1", "--continue", "X", "--continue=Y"}, "pass --continue once"},
		{"duplicate after equals", []string{"run", "-a", "1", "--continue", "X", "--", "--continue=Y"}, "pass --continue once"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, cleanup := setupTestEnvWithAccounts(t, 2)
			defer cleanup()
			err := Run(c.args)
			if err == nil {
				t.Fatalf("args %v: expected error containing %q, got nil", c.args, c.want)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("args %v: error = %q, want substring %q", c.args, err, c.want)
			}
		})
	}
}

func TestRun_ContinueAccepted(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"account separate", []string{"run", "-a", "1", "--continue", "X"}},
		{"account equals", []string{"run", "-a", "1", "--continue=X"}},
		{"auto separate", []string{"run", "auto", "--continue", "X"}},
		{"auto equals", []string{"run", "auto", "--continue=X"}},
		{"plain", []string{"run", "--continue", "X"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, cleanup := setupTestEnvWithAccounts(t, 2)
			defer cleanup()
			err := Run(c.args)
			if err != nil && strings.HasPrefix(err.Error(), "usage:") {
				t.Fatalf("args %v: got usage error %v; want accepted (any other error is ok)", c.args, err)
			}
			if err != nil && strings.Contains(err.Error(), "pass --continue once") {
				t.Fatalf("args %v: got duplicate error %v", c.args, err)
			}
		})
	}
}

func TestChatHolder(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	store := runs.NewStore()
	other := os.Getpid()
	if err := store.Start("key-a", other, root, "h", "chat-1"); err != nil {
		t.Fatalf("starting run: %v", err)
	}
	defer func() { _ = store.Stop(other) }()

	if holder, err := chatHolder(store, "chat-1", other+1); err != nil || holder != other {
		t.Fatalf("holder = %d, %v; want %d", holder, err, other)
	}
	if holder, _ := chatHolder(store, "chat-1", other); holder != 0 {
		t.Fatal("a session never blocks itself")
	}
	if holder, _ := chatHolder(store, "chat-2", other+1); holder != 0 {
		t.Fatal("a different chat is free")
	}
}

func TestReplaceContinueID(t *testing.T) {
	for _, c := range []struct{ in, want []string }{
		{[]string{"--continue", "x", "-p", "hi"}, []string{"--continue", "fork", "-p", "hi"}},
		{[]string{"--continue=x"}, []string{"--continue=fork"}},
	} {
		if got := replaceContinueID(c.in, "fork"); strings.Join(got, " ") != strings.Join(c.want, " ") {
			t.Errorf("replaceContinueID(%v) = %v", c.in, got)
		}
	}
}

// A live gateway claim blocks an explicit or default run, even with --force;
// a plain CLI claim on the same account does not (same-account parallelism).
func TestPrepareAccountRun_OnlyGatewayClaimsBlock(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 2)
	defer cleanup()
	store := runs.NewStore()
	other := os.Getppid() // another genuinely live pid

	// Same-account CLI claim from a different live session must not block.
	if err := store.Claim(runs.RunRecord{AccountKey: "key-a", PID: other, Owner: runs.OwnerCLI, SessionID: "other"}); err != nil {
		t.Fatal(err)
	}
	mgr, err := registry.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	state, err := mgr.List()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareAccountRun(mgr, &state, "1"); err != nil {
		t.Fatalf("CLI claim wrongly blocked run: %v", err)
	}
	_ = store.Stop(os.Getpid())

	// A gateway claim blocks; --force does not override it. Gateway claims use
	// <pid>-<session>.json, so this PID's own Stop never removes it.
	if err := store.Claim(runs.RunRecord{AccountKey: "key-a", PID: other, Owner: runs.OwnerGateway, SessionID: "gw"}); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareAccountRun(mgr, &state, "1"); err == nil || !strings.Contains(err.Error(), "gateway") {
		t.Fatalf("gateway claim not refused: %v", err)
	}
	err = Run([]string{"run", "-a", "1", "--force", "--", "--help"})
	if err == nil || !strings.Contains(err.Error(), "gateway") {
		t.Fatalf("--force must not bypass a gateway claim, got %v", err)
	}
}

// Corrupt run records block an explicit run instead of being ignored.
func TestPrepareAccountRun_RefusesUncertainClaims(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()
	runDir := filepath.Join(root, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "7.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := registry.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	state, err := mgr.List()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareAccountRun(mgr, &state, "1"); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("corrupt claim not refused: %v", err)
	}
}
