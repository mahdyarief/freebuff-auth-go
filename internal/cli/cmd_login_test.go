package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/testutil/fakebin"
)

func TestLogin_RunsFreebuffInIsolatedProfile(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	fakebin.Install(t)
	t.Setenv("FAKE_USER_ID", "user-login")
	t.Setenv("FAKE_EMAIL", "login@test.com")
	t.Setenv("FAKE_REPORT_DIR", filepath.Join(root, "reports"))

	if err := Run([]string{"login", "--alias", "work"}); err != nil {
		t.Fatalf("login: %v", err)
	}

	state := readAccState(t, root)
	if len(state.Accounts) != 1 {
		t.Fatalf("expected 1 account, got %d", len(state.Accounts))
	}
	acc := state.Accounts[0]
	if acc.Alias != "work" {
		t.Fatalf("expected alias work, got %q", acc.Alias)
	}
	if acc.UserID != "user-login" || acc.Email != "login@test.com" {
		t.Fatalf("unexpected identity: %+v", acc)
	}
	// The profile must live under profiles/, not in the live dir.
	if filepath.Dir(acc.ConfigDir) != filepath.Join(root, "profiles") {
		t.Fatalf("profile should be isolated under profiles/, got %s", acc.ConfigDir)
	}
	if _, err := os.Stat(filepath.Join(acc.ConfigDir, "credentials.json")); err != nil {
		t.Fatalf("expected credentials in the profile: %v", err)
	}
	if state.Active != acc.Key {
		t.Fatalf("expected the new account to be active, got %q", state.Active)
	}

	// The live dir must not be overwritten with the new credentials by login.
	liveCreds := filepath.Join(root, "credentials.json")
	if data, err := os.ReadFile(liveCreds); err == nil {
		if containsAll(string(data), "user-login") {
			t.Fatal("login must not write the new credentials into the live dir")
		}
	}
}

func TestLogin_ReportsFreebuffFailure(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	fakebin.Install(t)
	t.Setenv("FAKE_EXIT", "9")

	err := Run([]string{"login"})
	if err == nil {
		t.Fatal("expected login to fail when freebuff exits non-zero")
	}
}
