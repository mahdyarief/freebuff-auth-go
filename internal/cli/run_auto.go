package cli

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

// autoMinBucks is the least balance a bare `run auto` accepts on an account.
const autoMinBucks = 20

// parseAutoThreshold validates an explicit balance threshold after `run auto`:
// a nonnegative finite decimal. NaN, Inf and negatives are rejected.
func parseAutoThreshold(s string) (float64, error) {
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("run auto: %q is not a number; the threshold must be a nonnegative decimal", s)
	}
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, fmt.Errorf("run auto: %q is not a finite number", s)
	}
	if n < 0 {
		return 0, fmt.Errorf("run auto: the threshold must be nonnegative, got %s", s)
	}
	return n, nil
}

// pickAutoAccount returns the idle account whose daily pool resets soonest.
// A bare `run auto` needs at least autoMinBucks (quota-exempt accounts qualify
// on that fabricated balance); an explicit threshold needs a fresh known
// Snapshot.Total() strictly above it, quota exemption included, so no balance
// is fabricated for it. Balances are always fetched fresh from the server.
// Network reads happen outside .run-auto.lock (the shared gateway/run-auto
// ownership lock). The pick is rechecked under the lock and the claim is
// persisted before the lock is released, so a racing run auto or gateway
// request can never claim the same account.
func (a *App) pickAutoAccount(mgr *registry.Manager, state *registry.State, min float64, explicit, claim bool) (*registry.Account, error) {
	if err := mgr.EnsureRoot(); err != nil {
		return nil, err
	}
	store := runs.NewStore()
	// First pass: work out which accounts look idle to avoid fetching balances
	// for accounts already claimed. This read is only a prefilter; the real
	// availability check happens again under the shared lock.
	running, err := store.RunningAccountKeys()
	if err != nil {
		return nil, fmt.Errorf("checking running sessions: %w", err)
	}
	var candidates []registry.Account
	for _, acc := range state.Accounts {
		if !running[acc.Key] {
			candidates = append(candidates, acc)
		}
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("run auto: every account already has a running session (see freebuff-auth sessions)")
	}

	// Fresh balance reads happen before taking the ownership lock; never hold
	// the lock during network I/O.
	a.listBalances(mgr, candidates, false, true)
	if len(balancesJSON) == 0 {
		return nil, fmt.Errorf("run auto: no balances available (is credits.in_list off?); use run -a <account>")
	}
	snaps := make(map[string]*credits.Snapshot, len(candidates))
	for key, b := range balancesJSON {
		// Only a fresh read counts: a failed fetch falls back to the cache (stale).
		if b["status"] != string(credits.StatusOK) {
			continue
		}
		if snap, _ := b["balance"].(*credits.Snapshot); snap != nil {
			snaps[key] = snap
		}
	}

	lock, err := registry.Lock(filepath.Join(mgr.Root, ".run-auto.lock"))
	if err != nil {
		return nil, fmt.Errorf("run auto: taking the lock: %w", err)
	}
	defer lock.Release()

	// Recheck availability under the lock: a CLI run or gateway claim may have
	// landed while balances were being fetched.
	running, err = store.RunningAccountKeys()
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
	key := chooseAutoAccount(idle, snaps, min, explicit)
	if key == "" {
		if explicit {
			return nil, fmt.Errorf("run auto: no idle account has more than %s Freebucks, by a fresh server read (see freebuff-auth list --refresh)", strconv.FormatFloat(min, 'g', -1, 64))
		}
		return nil, fmt.Errorf("run auto: no idle account has %d Freebucks or more, by a fresh server read (see freebuff-auth list --refresh)", autoMinBucks)
	}
	for i := range state.Accounts {
		if state.Accounts[i].Key == key {
			if !claim {
				return &state.Accounts[i], nil
			}
			// Claim it now under the lock; runAccount rewrites this same record
			// with the details and preserves owner/session id.
			cwd, _ := os.Getwd()
			rec := runs.RunRecord{
				AccountKey: key,
				PID:        os.Getpid(),
				CWD:        cwd,
				Owner:      runs.OwnerCLI,
				SessionID:  runs.NewSessionID(),
				State:      runs.StateWorking,
			}
			if err := store.Claim(rec); err != nil {
				return nil, fmt.Errorf("recording run: %w", err)
			}
			return &state.Accounts[i], nil
		}
	}
	return nil, fmt.Errorf("run auto: account %s vanished", key)
}

// chooseAutoAccount picks, among accounts with at least min (or strictly more
// than it when explicit), the one whose daily reset comes first; unknown
// resets go last and ties go to the larger balance. A bare call keeps the
// quota-exempt fabricated balance; an explicit one never does. Returns ""
// when none qualifies.
func chooseAutoAccount(accounts []registry.Account, snaps map[string]*credits.Snapshot, min float64, explicit bool) string {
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
		if !explicit && snap.QuotaExempt {
			total, ok = 1e18, true
		}
		if !ok || total < min || (explicit && total <= min) {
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
