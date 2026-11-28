package registry

import (
	"encoding/json"
	"os"
	"testing"
)

func TestAutoBackup_CreatesBackup(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager(root, root)
	if err != nil {
		t.Fatal(err)
	}

	// Write initial state
	state := defaultState()
	state.Accounts = []Account{
		{Key: "k1", Email: "a@b.com", ConfigDir: root},
	}
	if err := writeState(mgr.RegistryPath(), &state); err != nil {
		t.Fatal(err)
	}

	// Perform an edit (should trigger auto-backup)
	err = mgr.Edit(func(s *State) error {
		s.Accounts = append(s.Accounts, Account{Key: "k2", Email: "c@d.com", ConfigDir: root})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Check that backup exists
	backups, err := mgr.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) == 0 {
		t.Fatal("expected at least one backup, got none")
	}

	// Verify backup content
	backupData, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	var backupState State
	if err := json.Unmarshal(backupData, &backupState); err != nil {
		t.Fatal(err)
	}
	if len(backupState.Accounts) != 1 || backupState.Accounts[0].Key != "k1" {
		t.Fatalf("backup should contain original state, got %+v", backupState)
	}
}

func TestResolveIndex(t *testing.T) {
	state := State{
		Accounts: []Account{
			{Key: "k1", Email: "a@b.com", Alias: "work"},
			{Key: "k2", Email: "b@c.com", Alias: "home"},
		},
		Active:   "k1",
		Previous: "k2",
	}

	// By number
	idx, err := ResolveIndex(&state, "1")
	if err != nil {
		t.Fatal(err)
	}
	if idx != 0 {
		t.Fatalf("expected index 0, got %d", idx)
	}

	// By key
	idx, err = ResolveIndex(&state, "k2")
	if err != nil {
		t.Fatal(err)
	}
	if idx != 1 {
		t.Fatalf("expected index 1, got %d", idx)
	}

	// By email
	idx, err = ResolveIndex(&state, "a@b.com")
	if err != nil {
		t.Fatal(err)
	}
	if idx != 0 {
		t.Fatalf("expected index 0, got %d", idx)
	}

	// By alias
	idx, err = ResolveIndex(&state, "home")
	if err != nil {
		t.Fatal(err)
	}
	if idx != 1 {
		t.Fatalf("expected index 1, got %d", idx)
	}

	// Previous
	idx, err = ResolveIndex(&state, "-")
	if err != nil {
		t.Fatal(err)
	}
	if idx != 1 {
		t.Fatalf("expected index 1 for previous, got %d", idx)
	}

	// Invalid
	_, err = ResolveIndex(&state, "99")
	if err == nil {
		t.Fatal("expected error for invalid number")
	}

	// Ambiguous
	state2 := State{Accounts: []Account{
		{Key: "k1", Email: "same@test.com"},
		{Key: "k2", Email: "same@test.com"},
	}}
	_, err = ResolveIndex(&state2, "same@test.com")
	if err == nil {
		t.Fatal("expected error for ambiguous query")
	}
}

func TestRegister_Collision(t *testing.T) {
	state := State{
		Accounts: []Account{
			{Key: "k1", Email: "a@b.com", Alias: "work"},
		},
	}

	// Try to register with same alias
	prof := Profile{ID: "new-id", Email: "c@d.com", Name: "New"}
	_, err := register(&state, prof, "/tmp/dir", false, "work")
	if err == nil {
		t.Fatal("expected collision error")
	}
	if err.Error() != "alias collides with another account identifier" {
		t.Fatalf("expected alias collision, got %v", err)
	}
}

func TestRegister_SameUserIsUpdatedNotDuplicated(t *testing.T) {
	state := &State{Version: 1, Accounts: []Account{}}
	profile := Profile{ID: "uid-1", UserID: "uid-1", Email: "a@test.com"}

	first, err := Register(state, profile, "/tmp/profile-a", false, "")
	if err != nil {
		t.Fatalf("first register: %v", err)
	}

	// Same Freebuff user from another directory: update, don't append.
	again, err := Register(state, profile, "/tmp/profile-b", false, "work")
	if err != nil {
		t.Fatalf("second register: %v", err)
	}
	if len(state.Accounts) != 1 {
		t.Fatalf("expected 1 account, got %d", len(state.Accounts))
	}
	if again.Key != first.Key {
		t.Fatalf("expected the same account key, got %q then %q", first.Key, again.Key)
	}
	if again.Alias != "work" || again.ConfigDir != "/tmp/profile-b" {
		t.Fatalf("expected the entry to be updated, got %+v", again)
	}
}
