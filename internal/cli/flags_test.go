package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func TestSplitAlias(t *testing.T) {
	cases := []struct {
		args        []string
		positionals []string
		alias       string
		wantErr     bool
	}{
		{[]string{"dir", "--alias", "work"}, []string{"dir"}, "work", false},
		{[]string{"--alias", "work", "dir"}, []string{"dir"}, "work", false},
		{[]string{"dir", "--alias=work"}, []string{"dir"}, "work", false},
		{[]string{"dir"}, []string{"dir"}, "", false},
		{[]string{}, nil, "", false},
		{[]string{"--alias"}, nil, "", true},
		{[]string{"--bogus"}, nil, "", true},
	}
	for _, tc := range cases {
		positionals, alias, err := splitAlias(tc.args)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("splitAlias(%v) expected error", tc.args)
			}
			continue
		}
		if err != nil {
			t.Fatalf("splitAlias(%v): %v", tc.args, err)
		}
		if !reflect.DeepEqual(positionals, tc.positionals) || alias != tc.alias {
			t.Fatalf("splitAlias(%v) = %v/%q, want %v/%q", tc.args, positionals, alias, tc.positionals, tc.alias)
		}
	}
}

func TestAdd_AcceptsAliasFlag(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	profile := filepath.Join(root, "profile-1")
	if err := os.MkdirAll(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	creds := `{"default":{"id":"uid-9","email":"nine@test.com","fingerprintId":"fp9","fingerprintHash":"fh9","authToken":"tok-9","tokenStore":"file"}}`
	if err := os.WriteFile(filepath.Join(profile, "credentials.json"), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Run([]string{"add", profile, "--alias", "work"}); err != nil {
		t.Fatalf("add --alias: %v", err)
	}

	state := readAccState(t, root)
	if len(state.Accounts) != 1 {
		t.Fatalf("expected 1 account, got %d", len(state.Accounts))
	}
	if state.Accounts[0].Alias != "work" {
		t.Fatalf("expected alias work, got %q", state.Accounts[0].Alias)
	}
}

func TestAdd_NoDirectoryUsesLiveProfile(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	creds := `{"default":{"id":"uid-live","email":"live@test.com","fingerprintId":"fpl","fingerprintHash":"fhl","authToken":"tok-l","tokenStore":"file"}}`
	if err := os.WriteFile(filepath.Join(root, "credentials.json"), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Run([]string{"add"}); err != nil {
		t.Fatalf("add: %v", err)
	}
	state := readAccState(t, root)
	if len(state.Accounts) != 1 || state.Accounts[0].UserID != "uid-live" {
		t.Fatalf("expected live profile registered, got %+v", state.Accounts)
	}
}

func TestSessions_ShowsDisplayName(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) { s.Accounts[0].Alias = "kantor" })

	store := runs.NewStore()
	pid := os.Getpid()
	if err := store.Start("key-a", pid, root, "h", ""); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Stop(pid) }()

	state := readAccState(t, root)
	if got := runs.NameForAccount(state.Accounts[0]); got != "kantor" {
		t.Fatalf("expected display name kantor, got %q", got)
	}

	if err := Run([]string{"sessions"}); err != nil {
		t.Fatalf("sessions: %v", err)
	}
}

func TestRename_ShowsInList(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	if err := Run([]string{"rename", "1", "kantor"}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	state := readAccState(t, root)
	if state.Accounts[0].Alias != "kantor" {
		t.Fatalf("alias not stored: %+v", state.Accounts[0])
	}
	if !strings.Contains(runs.AccountDisplayName(state.Accounts[0]), "kantor") {
		t.Fatalf("display name missing alias: %q", runs.AccountDisplayName(state.Accounts[0]))
	}
}
