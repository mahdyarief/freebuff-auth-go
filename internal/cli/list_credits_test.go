package cli

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/testutil/fakeapi"
)

// setupCreditsAccounts registers n accounts backed by synthetic tokens and
// points FREEBUFF_AUTH_API_URL at a fresh fake server.
func setupCreditsAccounts(t *testing.T, tokens map[string]float64) (*fakeapi.Server, string) {
	t.Helper()
	root, cleanup := setupTestEnvWithAccounts(t, 0)
	t.Cleanup(cleanup)

	srv := fakeapi.New()
	t.Cleanup(srv.Close)

	i := 0
	for token, balance := range tokens {
		profile := filepath.Join(root, "profiles", "p"+token)
		addProfile(t, profile, "user-"+token, token)
		if err := Run([]string{"add", profile, "--alias", token}); err != nil {
			t.Fatalf("add %s: %v", token, err)
		}
		srv.SetBalance(token, balance)
		i++
	}
	t.Setenv("FREEBUFF_AUTH_API_URL", srv.URL())
	return srv, root
}

func TestList_BucksColumnFromFakeAPI(t *testing.T) {
	srv, _ := setupCreditsAccounts(t, map[string]float64{"alice": 42})

	if err := Run([]string{"list"}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if got := len(srv.Requests()); got != 1 {
		t.Fatalf("expected 1 balance request, got %d", got)
	}
	if srv.Requests()[0].Method != "GET" {
		t.Fatalf("expected GET only, got %s", srv.Requests()[0].Method)
	}
}

func TestList_NoCreditsSkipsNetwork(t *testing.T) {
	srv, _ := setupCreditsAccounts(t, map[string]float64{"alice": 42})

	if err := Run([]string{"list", "--no-credits"}); err != nil {
		t.Fatalf("list --no-credits: %v", err)
	}
	if got := len(srv.Requests()); got != 0 {
		t.Fatalf("expected no requests with --no-credits, got %d", got)
	}
}

func TestList_CreditsDisabledByConfig(t *testing.T) {
	srv, root := setupCreditsAccounts(t, map[string]float64{"alice": 42})

	inList := false
	if err := config.Save(root, &config.Config{Credits: config.Credits{InList: &inList}}); err != nil {
		t.Fatal(err)
	}

	if err := Run([]string{"list"}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if got := len(srv.Requests()); got != 0 {
		t.Fatalf("config credits.in_list=false must skip the network, got %d requests", got)
	}
}

func TestList_CacheAvoidsRepeatRequests(t *testing.T) {
	srv, _ := setupCreditsAccounts(t, map[string]float64{"alice": 42})

	if err := Run([]string{"list"}); err != nil {
		t.Fatalf("first list: %v", err)
	}
	if err := Run([]string{"list"}); err != nil {
		t.Fatalf("second list: %v", err)
	}
	if got := len(srv.Requests()); got != 1 {
		t.Fatalf("expected the cache to serve the second list, got %d requests", got)
	}

	// --refresh must bypass the cache.
	if err := Run([]string{"list", "--refresh"}); err != nil {
		t.Fatalf("list --refresh: %v", err)
	}
	if got := len(srv.Requests()); got != 2 {
		t.Fatalf("expected --refresh to refetch, got %d requests", got)
	}
}

func TestList_JSONIncludesCreditsField(t *testing.T) {
	_, root := setupCreditsAccounts(t, map[string]float64{"alice": 42})

	// Capture JSON via the app's own output helper instead of stdout: the
	// command writes to the process stdout, so assert on the computed map.
	state, err := registry.ReadState(filepath.Join(root, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	app := &App{jsonMode: true, args: []string{"list"}}
	display, _ := app.listBalances(mustManager(t, root), state.Accounts, false, true)
	if len(display) != 1 {
		t.Fatalf("expected one balance row, got %v", display)
	}
	for _, v := range display {
		if v != "42" {
			t.Fatalf("expected 42, got %q", v)
		}
	}
	raw, err := json.Marshal(balancesJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !containsAll(string(raw), `"status":"ok"`, `"display":"42"`) {
		t.Fatalf("unexpected credits JSON: %s", raw)
	}
}

func TestList_AuthFailureShowsMarker(t *testing.T) {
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

	if err := Run([]string{"list"}); err != nil {
		t.Fatalf("list must tolerate a 401: %v", err)
	}

	app := &App{args: []string{"list"}}
	state, err := registry.ReadState(filepath.Join(root, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	display, _ := app.listBalances(mustManager(t, root), state.Accounts, false, true)
	for _, v := range display {
		if v != "!auth" {
			t.Fatalf("expected !auth marker, got %q", v)
		}
	}
}

func mustManager(t *testing.T, root string) *registry.Manager {
	t.Helper()
	mgr, err := registry.NewManager(root, root)
	if err != nil {
		t.Fatalf("manager: %v", err)
	}
	return mgr
}

func containsAll(haystack string, needles ...string) bool {
	for _, n := range needles {
		found := false
		for i := 0; i+len(n) <= len(haystack); i++ {
			if haystack[i:i+len(n)] == n {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
