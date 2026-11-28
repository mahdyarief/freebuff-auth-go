package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/testutil/fakeapi"
)

// addProfile creates a profile directory with synthetic credentials.
func addProfile(t *testing.T, dir, userID, token string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	creds := `{"default":{"id":"` + userID + `","email":"` + userID + `@test.com",` +
		`"fingerprintId":"fp-` + userID + `","fingerprintHash":"fh-` + userID + `",` +
		`"authToken":"` + token + `","tokenStore":"file"}}`
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCredits_ShowsBalanceFromFakeAPI(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	profile := filepath.Join(root, "profiles", "p1")
	addProfile(t, profile, "user-1", "fake-token-1")
	if err := Run([]string{"add", profile, "--alias", "work"}); err != nil {
		t.Fatalf("add: %v", err)
	}

	srv := fakeapi.New()
	defer srv.Close()
	srv.SetBalance("fake-token-1", 42)
	t.Setenv("FREEBUFF_AUTH_API_URL", srv.URL())

	if err := Run([]string{"credits", "work"}); err != nil {
		t.Fatalf("credits: %v", err)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	if reqs[0].Method != "GET" {
		t.Fatalf("expected GET, got %s", reqs[0].Method)
	}
}

func TestCredits_401ShowsAuthStatus(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	profile := filepath.Join(root, "profiles", "p1")
	addProfile(t, profile, "user-1", "unknown-token")
	if err := Run([]string{"add", profile}); err != nil {
		t.Fatalf("add: %v", err)
	}

	srv := fakeapi.New()
	defer srv.Close()
	t.Setenv("FREEBUFF_AUTH_API_URL", srv.URL())

	// A rejected token is shown per account, not as a command failure.
	if err := Run([]string{"credits"}); err != nil {
		t.Fatalf("credits should tolerate a 401: %v", err)
	}
}

func TestCredits_NetworkFailureReportsError(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	profile := filepath.Join(root, "profiles", "p1")
	addProfile(t, profile, "user-1", "fake-token-1")
	if err := Run([]string{"add", profile}); err != nil {
		t.Fatalf("add: %v", err)
	}

	srv := fakeapi.New()
	srv.SetBalance("fake-token-1", 42)
	baseURL := srv.URL()
	srv.Close()
	t.Setenv("FREEBUFF_AUTH_API_URL", baseURL)

	err := Run([]string{"credits"})
	if err == nil {
		t.Fatal("expected a network error when the endpoint is down")
	}
	if !strings.Contains(err.Error(), "network") {
		t.Fatalf("expected network category error, got %v", err)
	}
}

func TestCredits_CacheServesStaleValueOffline(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	defer cleanup()

	profile := filepath.Join(root, "profiles", "p1")
	addProfile(t, profile, "user-1", "fake-token-1")
	if err := Run([]string{"add", profile}); err != nil {
		t.Fatalf("add: %v", err)
	}

	srv := fakeapi.New()
	srv.SetBalance("fake-token-1", 7)
	t.Setenv("FREEBUFF_AUTH_API_URL", srv.URL())

	if err := Run([]string{"credits", "--refresh"}); err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	baseURL := srv.URL()
	srv.Close()
	t.Setenv("FREEBUFF_AUTH_API_URL", baseURL)

	// The cached entry is stale but still shown, without failing the command.
	if err := Run([]string{"credits"}); err != nil {
		t.Fatalf("expected cached fallback, got %v", err)
	}
}

func TestCredits_NoActiveAccount(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) { s.Active = "" })
	err := Run([]string{"credits"})
	if err == nil || !strings.Contains(err.Error(), "no active account") {
		t.Fatalf("expected no-active error, got %v", err)
	}
}
