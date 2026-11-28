package cli

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func TestPickerRows_ShowActiveRunningAndBucks(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 2)
	defer cleanup()

	state, err := registry.ReadState(root + string(os.PathSeparator) + "accounts.json")
	if err != nil {
		t.Fatal(err)
	}
	state.Active = state.Accounts[0].Key
	state.Accounts[0].Alias = "kantor"

	p := &picker{
		mgr:     mustManager(t, root),
		state:   &state,
		running: map[string]bool{"key-b": true},
		credits: map[string]string{"key-b": "42"},
	}

	lines := p.rows()
	if len(lines) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(lines))
	}
	if !strings.Contains(lines[0], "kantor") || !strings.Contains(lines[0], "active") {
		t.Fatalf("row 0 missing alias/active: %q", lines[0])
	}
	if strings.Contains(lines[0], "running") {
		t.Fatalf("row 0 should not be running: %q", lines[0])
	}
	if !strings.Contains(lines[1], "running") || !strings.Contains(lines[1], " 42 ") {
		t.Fatalf("row 1 missing running/bucks: %q", lines[1])
	}
	if strings.Contains(strings.Join(lines, ""), "\x1b[") {
		t.Fatal("rows() must be plain text")
	}
}

func TestPicker_ReadsRunningSessionsFromStore(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	store := runs.NewStore()
	pid := os.Getpid()
	if err := store.Start("key-a", pid, root, "h", ""); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Stop(pid) }()

	state, err := registry.ReadState(root + string(os.PathSeparator) + "accounts.json")
	if err != nil {
		t.Fatal(err)
	}
	p := newPicker(mustManager(t, root), &state, false)
	if !p.running["key-a"] {
		t.Fatalf("expected key-a to be marked running, got %v", p.running)
	}
	if lines := p.rows(); !strings.Contains(lines[0], "running") {
		t.Fatalf("row should show running: %q", lines[0])
	}
}

func TestPicker_BucksComeFromCacheOnly(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	state, err := registry.ReadState(root + string(os.PathSeparator) + "accounts.json")
	if err != nil {
		t.Fatal(err)
	}

	// An empty cache must not fabricate a balance.
	p := newPicker(mustManager(t, root), &state, false)
	if _, ok := p.credits["key-a"]; ok {
		t.Fatalf("expected no cached balance, got %q", p.credits["key-a"])
	}

	// A cached entry must be displayed.
	bal := 42.0
	cache := credits.NewCache(root)
	entry := credits.Entry{
		Snapshot: &credits.Snapshot{Available: true, Balance: &bal, FetchedAt: time.Now()},
		Status:   credits.StatusOK,
	}
	if err := cache.Put("key-a", entry); err != nil {
		t.Fatal(err)
	}

	p = newPicker(mustManager(t, root), &state, false)
	if got := p.credits["key-a"]; got != "42" {
		t.Fatalf("expected cached balance 42, got %q", got)
	}
}
