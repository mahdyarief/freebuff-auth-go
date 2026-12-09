package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

// autoMinBucks is the least balance `run auto` accepts on an account.
const autoMinBucks = 20

// pickAutoAccount returns the idle account with at least autoMinBucks whose
// daily pool resets soonest. Balances are always fetched fresh from the server.
// The pick and the run record that claims it happen under one lock, so two
// `run auto` started together never land on the same account.
func (a *App) pickAutoAccount(mgr *registry.Manager, state *registry.State) (*registry.Account, error) {
	if err := mgr.EnsureRoot(); err != nil {
		return nil, err
	}
	lock, err := registry.Lock(filepath.Join(mgr.Root, ".run-auto.lock"))
	if err != nil {
		return nil, fmt.Errorf("run auto: taking the lock: %w", err)
	}
	defer lock.Release()

	store := runs.NewStore()
	running, err := store.RunningAccountKeys()
	if err != nil {
		return nil, fmt.Errorf("checking running sessions: %w", err)
	}
	var idle []registry.Account
	for _, acc := range state.Accounts {
		if !running[acc.Key] {
			idle = append(idle, acc)
		}
	}
	if len(idle) == 0 {
		return nil, fmt.Errorf("run auto: every account already has a running session (see freebuff-auth sessions)")
	}
	a.listBalances(mgr, idle, false, true)
	if len(balancesJSON) == 0 {
		return nil, fmt.Errorf("run auto: no balances available (is credits.in_list off?); use run -a <account>")
	}
	snaps := make(map[string]*credits.Snapshot, len(idle))
	for key, b := range balancesJSON {
		// Only a fresh read counts: a failed fetch falls back to the cache (stale).
		if b["status"] != string(credits.StatusOK) {
			continue
		}
		if snap, _ := b["balance"].(*credits.Snapshot); snap != nil {
			snaps[key] = snap
		}
	}
	key := chooseAutoAccount(idle, snaps)
	if key == "" {
		return nil, fmt.Errorf("run auto: no idle account has %d Freebucks or more, by a fresh server read (see freebuff-auth list --refresh)", autoMinBucks)
	}
	for i := range state.Accounts {
		if state.Accounts[i].Key == key {
			// Claim it now; runAccount rewrites this same record with the details.
			cwd, _ := os.Getwd()
			if err := store.Start(key, os.Getpid(), cwd, "", ""); err != nil {
				return nil, fmt.Errorf("recording run: %w", err)
			}
			return &state.Accounts[i], nil
		}
	}
	return nil, fmt.Errorf("run auto: account %s vanished", key)
}

// chooseAutoAccount picks, among accounts with at least autoMinBucks (or quota
// exempt), the one whose daily reset comes first; unknown resets go last and
// ties go to the larger balance. Returns "" when none qualifies.
func chooseAutoAccount(accounts []registry.Account, snaps map[string]*credits.Snapshot) string {
	type cand struct {
		key   string
		reset time.Time // zero when unknown
		total float64
	}
	var cs []cand
	for _, acc := range accounts {
		snap := snaps[acc.Key]
		if snap == nil || !snap.Available {
			continue
		}
		total, ok := snap.Total()
		if snap.QuotaExempt {
			total, ok = 1e18, true
		}
		if !ok || total < autoMinBucks {
			continue
		}
		c := cand{key: acc.Key, total: total}
		if snap.Daily != nil {
			c.reset, _ = time.Parse(time.RFC3339Nano, snap.Daily.ResetAt)
		}
		cs = append(cs, c)
	}
	if len(cs) == 0 {
		return ""
	}
	sort.SliceStable(cs, func(i, j int) bool {
		ri, rj := cs[i].reset, cs[j].reset
		if ri.IsZero() != rj.IsZero() {
			return !ri.IsZero()
		}
		if !ri.Equal(rj) {
			return ri.Before(rj)
		}
		return cs[i].total > cs[j].total
	})
	return cs[0].key
}
