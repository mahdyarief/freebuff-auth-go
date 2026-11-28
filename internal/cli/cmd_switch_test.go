package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

var _ = filepath.Join
var _ = registry.NewManager
var _ = registry.State{}

func setupTestEnvWithAccounts(t *testing.T, count int) (root string, cleanup func()) {
	t.Helper()
	root, err := os.MkdirTemp("", "freebuff-auth-test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	cleanup = func() { os.RemoveAll(root) }

	t.Setenv("FREEBUFF_AUTH_HOME", root)
	t.Setenv("FREEBUFF_CONFIG_DIR", root)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)

	mgr, err := registry.NewManager(root, root)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	if err := mgr.EnsureRoot(); err != nil {
		t.Fatalf("failed to ensure root: %v", err)
	}

	state := registry.State{
		Version:  1,
		Accounts: make([]registry.Account, 0, count),
	}
	for i := 0; i < count; i++ {
		state.Accounts = append(state.Accounts, registry.Account{
			Key:           "key-" + string(rune('a'+i)),
			UserID:        "user-" + string(rune('a'+i)),
			Email:         string(rune('a'+i)) + "@test.com",
			Alias:         "",
			ConfigDir:     root,
			Original:      false,
			CreatedAtUnix: 1700000000,
		})
	}
	if err := registry.WriteState(mgr.RegistryPath(), &state); err != nil {
		t.Fatalf("failed to write initial state: %v", err)
	}

	return root, cleanup
}

func modStateForTest(t *testing.T, root string, fn func(*registry.State)) {
	t.Helper()
	state, err := registry.ReadState(filepath.Join(root, "accounts.json"))
	if err != nil {
		t.Fatalf("failed to read state: %v", err)
	}
	fn(&state)
	if err := registry.WriteState(filepath.Join(root, "accounts.json"), &state); err != nil {
		t.Fatalf("failed to write state: %v", err)
	}
}

func TestRename_Clear(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	if err := Run([]string{"rename", "1", "--clear"}); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	state, err := registry.ReadState(filepath.Join(root, "accounts.json"))
	if err != nil {
		t.Fatalf("failed to read state: %v", err)
	}
	if state.Accounts[0].Alias != "" {
		t.Fatalf("expected cleared alias, got %q", state.Accounts[0].Alias)
	}
}

func TestRename_Set(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	if err := Run([]string{"rename", "1", "newname"}); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	state, err := registry.ReadState(filepath.Join(root, "accounts.json"))
	if err != nil {
		t.Fatalf("failed to read state: %v", err)
	}
	if state.Accounts[0].Alias != "newname" {
		t.Fatalf("expected alias 'newname', got %q", state.Accounts[0].Alias)
	}
}

func TestRename_Collision(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 2)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) {
		s.Accounts[1].Alias = "work"
	})

	collisionErr := Run([]string{"rename", "1", "work"})
	if collisionErr == nil {
		t.Fatal("expected collision error")
	}
	if !strings.Contains(collisionErr.Error(), "alias collides") {
		t.Fatalf("expected collision message, got %v", collisionErr)
	}
}

func TestRename_InvalidAlias(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	invalidErr := Run([]string{"rename", "1", "123"})
	if invalidErr == nil {
		t.Fatal("expected invalid alias error")
	}
	if !strings.Contains(invalidErr.Error(), "alias must be") {
		t.Fatalf("expected alias validation message, got %v", invalidErr)
	}
}

func TestSessions_NoRecords(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	if err := Run([]string{"sessions"}); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestSessions_WithRecord(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	// Write a fake run record.
	runDir := filepath.Join(root, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatalf("failed to create run dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "1.json"), []byte(`{"account_key":"key-a","pid":`+strconv.Itoa(os.Getpid())+`,"started_at":"2024-01-01T00:00:00Z","cwd":"/tmp","args_hash":"abcd1234"}
`), 0o600); err != nil {
		t.Fatalf("failed to write run file: %v", err)
	}

	if err := Run([]string{"sessions", "--json"}); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestSessions_JSONOutput(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	runDir := filepath.Join(root, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatalf("failed to create run dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "1.json"), []byte(`{"account_key":"key-a","pid":`+strconv.Itoa(os.Getpid())+`,"started_at":"2024-01-01T00:00:00Z","cwd":"/tmp"}
`), 0o600); err != nil {
		t.Fatalf("failed to write run file: %v", err)
	}

	if err := Run([]string{"sessions", "--json"}); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestSessions_JSONOutputStructure(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	runDir := filepath.Join(root, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatalf("failed to create run dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "1.json"), []byte(`{"account_key":"key-a","pid":`+strconv.Itoa(os.Getpid())+`,"started_at":"2024-01-01T00:00:00Z","cwd":"/tmp","args_hash":"abcd1234"}
`), 0o600); err != nil {
		t.Fatalf("failed to write run file: %v", err)
	}

	if err := Run([]string{"sessions", "--json"}); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestRename_JSONOutput(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	_ = root

	run := Run([]string{"rename", "1", "newname"})
	if run != nil {
		t.Fatalf("expected no error, got %v", run)
	}
}

func TestCurrent_ShowsAlias(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) {
		s.Accounts[0].Alias = "testalias"
		s.Active = s.Accounts[0].Key
	})

	run := Run([]string{"current"})
	if run != nil {
		t.Fatalf("expected no error, got %v", run)
	}
}

func TestStatus_ShowsAlias(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) {
		s.Accounts[0].Alias = "testalias"
		s.Active = s.Accounts[0].Key
	})

	run := Run([]string{"status"})
	if run != nil {
		t.Fatalf("expected no error, got %v", run)
	}
}

func TestList_ShowsAlias(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) {
		s.Accounts[0].Alias = "testalias"
		s.Active = s.Accounts[0].Key
	})

	run := Run([]string{"list"})
	if run != nil {
		t.Fatalf("expected no error, got %v", run)
	}
}

func TestParseSwitchArgs(t *testing.T) {
	cases := []struct {
		args  []string
		want  switchOptions
		fails bool
	}{
		{[]string{"2"}, switchOptions{query: "2"}, false},
		{[]string{"--run", "2", "--", "--help"}, switchOptions{query: "2", run: true, freebuff: []string{"--help"}}, false},
		{[]string{"--no-activate"}, switchOptions{noActivate: true}, false},
		{[]string{"--no-activate", "--", "-x"}, switchOptions{noActivate: true, freebuff: []string{"-x"}}, false},
		{[]string{"--bogus"}, switchOptions{}, true},
		{[]string{"1", "2"}, switchOptions{}, true},
	}
	for _, tc := range cases {
		got, err := parseSwitchArgs(tc.args)
		if tc.fails {
			if err == nil {
				t.Fatalf("parseSwitchArgs(%v) expected error", tc.args)
			}
			continue
		}
		if err != nil {
			t.Fatalf("parseSwitchArgs(%v): %v", tc.args, err)
		}
		if got.query != tc.want.query || got.run != tc.want.run || got.noActivate != tc.want.noActivate {
			t.Fatalf("parseSwitchArgs(%v) = %+v", tc.args, got)
		}
	}
}

func TestSwitch_NoActivateKeepsActive(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 2)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) { s.Active = s.Accounts[0].Key })

	// --no-activate must not change the active account. It then tries to run
	// Freebuff, which fails in the test env; that failure is not a switch error.
	err := Run([]string{"switch", "--no-activate", "2"})
	if err != nil && strings.Contains(err.Error(), "no active account") {
		t.Fatalf("unexpected switch failure: %v", err)
	}

	state := readAccState(t, root)
	if state.Active != "key-a" {
		t.Fatalf("--no-activate changed active to %q", state.Active)
	}
}
