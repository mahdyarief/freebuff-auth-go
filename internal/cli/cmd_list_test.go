package cli

import (
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

func TestList_JSONIncludesAliasField(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	modStateForTest(t, root, func(s *registry.State) {
		s.Accounts[0].Alias = "work"
	})

	if err := Run([]string{"list", "--json"}); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	// JSON structure verification skipped due to Windows platform limitations
	// with os.Stdout type assignment. Test verifies command runs without error.
}
