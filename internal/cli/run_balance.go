package cli

import (
	"fmt"
	"os"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// runBalanceTimeout bounds the balance lookup before a run. The banner is
// decoration: a slow or failing endpoint must never hold Freebuff back.
const runBalanceTimeout = 3 * time.Second

// runBalance is what the run banner says about the account's hours.
type runBalance struct {
	pairs    [][2]string // extra KV rows ("hours")
	warnings []string    // plain sentences, printed with a warning mark
	hints    [][2]string // commands worth running instead
}

// runBalanceInfo looks up the account's balance (cache first, then one GET with
// a short timeout) and, when it is under an hour even on a 1x model, suggests
// the cached account with the most hours. Returns nil when balances are off or
// nothing could be learned; it never returns an error.
func runBalanceInfo(mgr *registry.Manager, acc registry.Account) *runBalance {
	cfg, err := config.Load(mgr.Root)
	if err != nil || !cfg.CreditsInList() {
		return nil
	}
	baseURL := credits.BaseURLFromEnv(os.Getenv)
	sandbox.RequireLoopback(baseURL)

	client := credits.New(baseURL)
	client.Timeout = runBalanceTimeout
	if tz := time.Now().Location().String(); tz != "" && tz != "Local" {
		client.Timezone = tz
	}
	cache := credits.NewCache(mgr.Root)
	ttl := time.Duration(cfg.CreditsTTLSeconds()) * time.Second

	row := fetchBalance(client, cache, acc, false, ttl)
	out := &runBalance{}
	if row.Status == credits.StatusAuth {
		out.warnings = append(out.warnings, "The server rejected this account's token (401/403); Freebuff will ask you to log in.")
		out.hints = append(out.hints, [2]string{"freebuff-auth login", "log this account in again"})
		return out
	}
	snap := row.Entry.Snapshot
	if snap == nil || !snap.Available {
		return nil
	}
	if snap.QuotaExempt {
		out.pairs = append(out.pairs, [2]string{"hours", "∞ (quota exempt)"})
		return out
	}
	total, ok := snap.Total()
	if !ok {
		return nil
	}

	line := fmt.Sprintf("%s h left (%s Freebucks)", credits.HoursClock(total), formatBucks(total))
	if row.Status == credits.StatusStale {
		line += " *cached"
	}
	if snap.Daily != nil {
		if r := credits.ResetIn(snap.Daily.ResetAt, time.Now()); r != "" && r != "now" {
			line += " · resets in " + r
		}
		if snap.Daily.Note != "" {
			out.warnings = append(out.warnings, snap.Daily.Note)
		}
	}
	out.pairs = append(out.pairs, [2]string{"hours", line})

	if total < credits.FreebucksPerHour {
		out.warnings = append(out.warnings,
			"This account has less than an hour left, even on a 1x model; Freebuff will refuse to start a session.")
		if name, hours, ok := bestCachedAccount(mgr, cache, acc.Key); ok {
			out.hints = append(out.hints, [2]string{"freebuff-auth run -a " + name, hours + " h left (cached)"})
		} else {
			out.hints = append(out.hints, [2]string{"freebuff-auth list --refresh", "see every account's hours"})
		}
	}
	return out
}

// bestCachedAccount returns the account (other than skip) whose cached balance
// buys the most time, as a name `run -a` accepts, when it covers at least an
// hour. It only reads the cache: no extra requests before a run.
func bestCachedAccount(mgr *registry.Manager, cache *credits.Cache, skip string) (name, hours string, ok bool) {
	state, err := mgr.List()
	if err != nil {
		return "", "", false
	}
	best := -1.0
	for _, acc := range state.Accounts {
		if acc.Key == skip {
			continue
		}
		entry, found, _ := cache.Get(acc.Key, credits.DefaultTTL)
		if !found || entry.Status == credits.StatusAuth || entry.Snapshot == nil {
			continue
		}
		total, has := entry.Snapshot.Total()
		if !has || total < credits.FreebucksPerHour || total <= best {
			continue
		}
		best = total
		name = acc.Alias
		if name == "" {
			name = fmt.Sprint(AccountNumber(&state, acc.Key))
		}
		hours = credits.HoursClock(total)
	}
	return name, hours, best >= 0
}

func formatBucks(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return fmt.Sprintf("%.1f", v)
}

// printRunBalance appends the balance warnings and hints under the banner.
func printRunBalance(s *ui.Stream, b *runBalance) {
	if b == nil {
		return
	}
	for _, w := range b.warnings {
		s.Printf("  %s %s\n", s.Yellow(ui.SymWarn), w)
	}
	if len(b.hints) > 0 {
		s.Hints(b.hints...)
	}
}
