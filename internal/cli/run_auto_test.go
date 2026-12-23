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
	if got := chooseAutoAccount(accs, snaps, autoMinBucks, false); got != "soon" {
		t.Fatalf("got %q, want soon", got)
	}
	delete(snaps, "soon")
	delete(snaps, "late")
	if got := chooseAutoAccount(accs, snaps, autoMinBucks, false); got != "noreset" {
		t.Fatalf("got %q, want noreset", got)
	}
	delete(snaps, "noreset")
	if got := chooseAutoAccount(accs, snaps, autoMinBucks, false); got != "" {
		t.Fatalf("got %q, want none", got)
	}
}

// An explicit threshold needs a fresh known balance strictly above N; equal,
// below, unknown and quota-exempt-without-a-balance all fall through.
func TestChooseAutoAccountExplicit(t *testing.T) {
	bal := func(b float64) *credits.Snapshot {
		return &credits.Snapshot{Available: true, Balance: &b}
	}
	accs := []registry.Account{{Key: "exact"}, {Key: "above"}, {Key: "below"}, {Key: "fx"}}
	snaps := map[string]*credits.Snapshot{
		"exact": bal(5),
		"above": bal(5.5),
		"below": bal(4.99),
	}
	// Equal 5 does not qualify (strictly above), so above wins.
	if got := chooseAutoAccount(accs, snaps, 5, true); got != "above" {
		t.Fatalf("threshold 5: got %q, want above", got)
	}
	// Threshold 0 qualifies every known nonnegative balance; ties go to reset
	// then larger balance — exact and above both eligible, above is larger.
	if got := chooseAutoAccount(accs, snaps, 0, true); got != "above" {
		t.Fatalf("threshold 0: got %q, want above", got)
	}
	// A quota-exempt account with no balance must not be fabricated for an
	// explicit threshold.
	delete(snaps, "above")
	snaps["fx"] = &credits.Snapshot{Available: true, QuotaExempt: true}
	if got := chooseAutoAccount(accs, snaps, 0, true); got == "fx" {
		t.Fatal("explicit must not fabricate quota-exempt balance")
	}
	delete(snaps, "exact")
	delete(snaps, "below")
	if got := chooseAutoAccount(accs, snaps, 0, true); got != "" {
		t.Fatalf("explicit with only quota-exempt: got %q, want none", got)
	}
	// The bare default still honours quota exemption.
	if got := chooseAutoAccount(accs, snaps, autoMinBucks, false); got != "fx" {
		t.Fatalf("bare quota-exempt: got %q, want fx", got)
	}
}

func TestParseAutoThreshold(t *testing.T) {
	for _, bad := range []string{"", "abc", "-1", "-0.5", "NaN", "Inf", "+Inf", "0x10", "5 "} {
		if _, err := parseAutoThreshold(bad); err == nil {
			t.Errorf("parseAutoThreshold(%q) accepted", bad)
		}
	}
	for _, good := range []string{"0", "5", "5.5"} {
		if _, err := parseAutoThreshold(good); err != nil {
			t.Errorf("parseAutoThreshold(%q): %v", good, err)
		}
	}
}

// Bare `run auto` keeps its 20 minimum inclusively (equal 20 qualifies).
func TestChooseAutoAccountDefaultBoundary(t *testing.T) {
	twenty := 20.0
	snaps := map[string]*credits.Snapshot{"a": {Available: true, Balance: &twenty}}
	if got := chooseAutoAccount([]registry.Account{{Key: "a"}}, snaps, autoMinBucks, false); got != "a" {
		t.Fatalf("got %q, want a", got)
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
	first, err := app.pickAutoAccount(mgr, &state, autoMinBucks, false, true)
	if err != nil {
		t.Fatalf("first pick: %v", err)
	}
	afterFirst := len(srv.Requests())
	second, err := app.pickAutoAccount(mgr, &state, autoMinBucks, false, true)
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
