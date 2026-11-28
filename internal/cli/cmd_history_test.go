package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

// makeChatProfile writes a profile with one chat and registers it.
func makeChatProfile(t *testing.T, root, name, chatID string) string {
	t.Helper()
	dir := filepath.Join(root, "profiles", name)
	if err := os.MkdirAll(filepath.Join(dir, "projects", "proj", "chats", chatID), 0o700); err != nil {
		t.Fatal(err)
	}
	chat := filepath.Join(dir, "projects", "proj", "chats", chatID)
	if err := os.WriteFile(filepath.Join(chat, "run-state.json"), []byte(`{"traceSessionId":"t-`+chatID+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chat, "chat-messages.json"), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	addProfile(t, dir, name, "fake-token-"+name)
	return dir
}

func TestHistory_StatusOffByDefault(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	if err := Run([]string{"history", "status"}); err != nil {
		t.Fatalf("history status: %v", err)
	}
}

func TestHistory_EnableRequiresYes(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	err := Run([]string{"history", "enable"})
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("expected confirmation refusal, got %v", err)
	}
	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode() != config.HistoryOff {
		t.Fatalf("mode changed without --yes: %q", cfg.Mode())
	}
}

func TestHistory_EnableThenDisable(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	p1 := makeChatProfile(t, root, "one", "chat-1")
	p2 := makeChatProfile(t, root, "two", "chat-2")
	for _, dir := range []string{p1, p2} {
		if err := Run([]string{"add", dir}); err != nil {
			t.Fatalf("add: %v", err)
		}
	}

	if err := Run([]string{"history", "enable", "--yes"}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	cfg, err := config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode() == config.HistoryOff {
		t.Fatal("mode should be enabled")
	}

	state := readAccState(t, root)
	for _, acc := range state.Accounts {
		if !fsx.IsLink(filepath.Join(acc.ConfigDir, "projects")) {
			t.Fatalf("%s should be linked", acc.ConfigDir)
		}
		if _, err := os.Stat(filepath.Join(acc.ConfigDir, "credentials.json")); err != nil {
			t.Fatalf("credentials must stay per account: %v", err)
		}
	}

	if err := Run([]string{"history", "disable", "--yes"}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	cfg, err = config.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode() != config.HistoryOff {
		t.Fatalf("expected off after disable, got %q", cfg.Mode())
	}
	for _, acc := range readAccState(t, root).Accounts {
		if fsx.IsLink(filepath.Join(acc.ConfigDir, "projects")) {
			t.Fatalf("%s should no longer be a link", acc.ConfigDir)
		}
	}
}

func TestHistory_EnableRejectedWhileRunning(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) { s.Accounts[0].ConfigDir = root })
	store := newRunStoreForTest(t, root)
	if err := store.Start("key-a", os.Getpid(), root, "h", ""); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Stop(os.Getpid()) }()

	err := Run([]string{"history", "enable", "--yes"})
	if err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("expected running-session refusal, got %v", err)
	}
}

func TestHistory_DoctorReportsUnlinkedProfile(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	p1 := makeChatProfile(t, root, "one", "chat-1")
	if err := Run([]string{"add", p1}); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := Run([]string{"history", "enable", "--yes"}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// Freebuff recreated projects/ as a real directory.
	if err := fsx.Unlink(filepath.Join(p1, "projects")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(p1, "projects"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := Run([]string{"history", "doctor"}); err != nil {
		t.Fatalf("doctor: %v", err)
	}
	if err := Run([]string{"history", "doctor", "--fix"}); err != nil {
		t.Fatalf("doctor --fix: %v", err)
	}
	if !fsx.IsLink(filepath.Join(p1, "projects")) {
		t.Fatal("doctor --fix should re-link projects/")
	}
}

func TestHistory_ExportRequiresDestination(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	err := Run([]string{"history", "export"})
	if err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("expected usage error, got %v", err)
	}
}

func TestHistory_NewAccountInheritsChats(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	p1 := makeChatProfile(t, root, "one", "chat-1")
	if err := Run([]string{"add", p1}); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := Run([]string{"history", "enable", "--yes"}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// A third account registered after enable must see chat-1.
	p3 := makeChatProfile(t, root, "three", "chat-3")
	if err := Run([]string{"add", p3}); err != nil {
		t.Fatalf("add third: %v", err)
	}
	if _, err := os.Stat(filepath.Join(p3, "projects", "proj", "chats", "chat-1")); err != nil {
		t.Fatalf("new account should inherit chat-1: %v", err)
	}
}

func newRunStoreForTest(t *testing.T, root string) *runs.Store {
	t.Helper()
	t.Setenv("FREEBUFF_AUTH_HOME", root)
	return runs.NewStore()
}
