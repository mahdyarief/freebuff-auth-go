package cli

import (
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

func TestChooseAutoAccount(t *testing.T) {
	snap := func(bal float64, reset string) *credits.Snapshot {
		return &credits.Snapshot{Available: true, Balance: &bal, Daily: &credits.Window{ResetAt: reset}}
	}
	accs := []registry.Account{{Key: "poor"}, {Key: "late"}, {Key: "soon"}, {Key: "noreset"}, {Key: "missing"}}
	snaps := map[string]*credits.Snapshot{
		"poor":    snap(19, "2026-12-09T01:00:00Z"),
		"late":    snap(100, "2026-12-09T05:00:00Z"),
		"soon":    snap(20, "2026-12-09T02:00:00Z"),
		"noreset": snap(500, ""),
	}
	if got := chooseAutoAccount(accs, snaps); got != "soon" {
		t.Fatalf("got %q, want soon", got)
	}
	delete(snaps, "soon")
	delete(snaps, "late")
	if got := chooseAutoAccount(accs, snaps); got != "noreset" {
		t.Fatalf("got %q, want noreset", got)
	}
	delete(snaps, "noreset")
	if got := chooseAutoAccount(accs, snaps); got != "" {
		t.Fatalf("got %q, want none", got)
	}
}

// Back-to-back picks (the second sees the first's claim) must land on
// different accounts, and each pick asks the server rather than the cache.
func TestPickAutoAccount_ClaimsAndFetchesFresh(t *testing.T) {
	srv, _ := setupCreditsAccounts(t, map[string]float64{"alice": 100, "bob": 100, "carol": 5})
	mgr, err := registry.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	state, err := mgr.List()
	if err != nil {
		t.Fatal(err)
	}
	app := &App{}
	first, err := app.pickAutoAccount(mgr, &state)
	if err != nil {
		t.Fatalf("first pick: %v", err)
	}
	afterFirst := len(srv.Requests())
	second, err := app.pickAutoAccount(mgr, &state)
	if err != nil {
		t.Fatalf("second pick: %v", err)
	}
	if first.Key == second.Key {
		t.Fatalf("both picks chose %s", first.Alias)
	}
	if len(srv.Requests()) == afterFirst {
		t.Fatal("second pick used the cache instead of the server")
	}
	if second.Alias == "carol" || first.Alias == "carol" {
		t.Fatal("picked an account under the minimum")
	}
}
