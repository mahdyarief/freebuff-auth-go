package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
)

// balanceRow is one account's balance result.
type balanceRow struct {
	Account registry.Account
	Token   string
	Status  credits.Status
	Entry   credits.Entry
	Err     error
}

// fetchBalance reads one account's balance, honouring the cache unless refresh
// is set. It never returns the token in an error.
func fetchBalance(client *credits.Client, cache *credits.Cache, acc registry.Account, refresh bool, ttl time.Duration) balanceRow {
	row := balanceRow{Account: acc, Status: credits.StatusUnknown}

	if entry, found, fresh := cache.Get(acc.Key, ttl); found && fresh && !refresh {
		row.Entry = entry
		row.Status = entry.Status
		if row.Status == "" {
			row.Status = credits.StatusOK
		}
		return row
	}

	cached, cachedFound, _ := cache.Get(acc.Key, ttl)
	token, ok := registry.ReadToken(acc.ConfigDir)
	if !ok {
		if cachedFound {
			row.Entry, row.Status = cached, credits.StatusStale
			return row
		}
		return row
	}
	row.Token = token

	snap, err := client.Fetch(context.Background(), token)
	if err != nil {
		row.Err = err
		switch {
		case errors.Is(err, credits.ErrAuth):
			row.Status = credits.StatusAuth
			_ = cache.Put(acc.Key, credits.Entry{Status: credits.StatusAuth})
		default:
			if cachedFound && cached.Snapshot != nil {
				row.Entry, row.Status = cached, credits.StatusStale
			}
		}
		return row
	}

	row.Entry = credits.Entry{Snapshot: snap, Status: credits.StatusOK}
	row.Status = credits.StatusOK
	_ = cache.Put(acc.Key, row.Entry)
	return row
}

func (a *App) cmdCredits(mgr *registry.Manager) error {
	var query string
	all := false
	refresh := false
	cachedOnly := false
	for _, arg := range a.args[1:] {
		switch arg {
		case "--all":
			all = true
		case "--refresh":
			refresh = true
		case "--cached":
			cachedOnly = true
		default:
			if strings.HasPrefix(arg, "-") || query != "" {
				return fmt.Errorf("usage: freebuff-auth credits [<query>|--all] [--refresh] [--cached]")
			}
			query = arg
		}
	}

	state, err := mgr.List()
	if err != nil {
		return err
	}
	if len(state.Accounts) == 0 {
		return fmt.Errorf("no accounts registered")
	}

	var targets []registry.Account
	switch {
	case all:
		targets = state.Accounts
	case query != "":
		idx, err := registry.ResolveIndex(&state, query)
		if err != nil {
			return err
		}
		targets = []registry.Account{state.Accounts[idx]}
	default:
		found := false
		for _, acc := range state.Accounts {
			if acc.Key == state.Active {
				targets = []registry.Account{acc}
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("no active account")
		}
	}

	baseURL := credits.BaseURLFromEnv(os.Getenv)
	// Never let a sandboxed run reach a non-loopback host.
	sandbox.RequireLoopback(baseURL)

	client := credits.New(baseURL)
	if tz := time.Now().Location().String(); tz != "" && tz != "Local" {
		client.Timezone = tz
	}
	cache := credits.NewCache(mgr.Root)

	rows := make([]balanceRow, 0, len(targets))
	networkFailures := 0
	for _, acc := range targets {
		if cachedOnly {
			entry, found, _ := cache.Get(acc.Key, credits.DefaultTTL)
			row := balanceRow{Account: acc, Status: credits.StatusUnknown, Entry: entry}
			if found {
				row.Status = entry.Status
				if row.Status == "" {
					row.Status = credits.StatusOK
				}
			}
			rows = append(rows, row)
			continue
		}
		row := fetchBalance(client, cache, acc, refresh, credits.DefaultTTL)
		if row.Err != nil && !errors.Is(row.Err, credits.ErrAuth) && row.Status != credits.StatusStale {
			networkFailures++
		}
		rows = append(rows, row)
	}

	if a.jsonMode {
		out := make([]map[string]interface{}, 0, len(rows))
		for _, row := range rows {
			out = append(out, map[string]interface{}{
				"key":     row.Account.Key,
				"name":    row.Account.Alias,
				"email":   row.Account.Email,
				"status":  string(row.Status),
				"display": credits.Format(row.Entry.Snapshot, row.Status),
				"credits": row.Entry.Snapshot,
			})
		}
		if err := a.jsonOutput(true, map[string]interface{}{"accounts": out}); err != nil {
			return err
		}
	} else {
		for _, row := range rows {
			printBalance(row)
		}
	}

	// A total network outage is a real failure; individual accounts are not.
	if networkFailures > 0 && networkFailures == len(rows) {
		return fmt.Errorf("network error: could not reach the balance endpoint")
	}
	return nil
}

func printBalance(row balanceRow) {
	name := row.Account.Email
	if row.Account.Alias != "" {
		name = row.Account.Alias
	}
	fmt.Printf("%s <%s>\n", registry.Sanitize(name), row.Account.UserID)
	fmt.Printf("  Balance: %s\n", credits.Format(row.Entry.Snapshot, row.Status))

	snap := row.Entry.Snapshot
	if row.Status == credits.StatusAuth {
		fmt.Println("  Token was rejected (401/403); re-login this account.")
		return
	}
	if snap == nil || !snap.Available {
		if row.Err != nil {
			fmt.Printf("  Unavailable: %v\n", row.Err)
		} else {
			fmt.Println("  Unavailable: no balance in the server response.")
		}
		return
	}
	if snap.Daily != nil {
		fmt.Printf("  Daily: limit %s, spent %s, remaining %s, reset %s\n",
			numOrNA(snap.Daily.Limit), numOrNA(snap.Daily.Spent), numOrNA(snap.Daily.Remaining), strOrNA(snap.Daily.ResetAt))
		if snap.Daily.StreakBonus != nil {
			fmt.Printf("  Streak bonus: %s\n", numOrNA(snap.Daily.StreakBonus))
		}
	}
	if snap.Wallet != nil {
		fmt.Printf("  Wallet: %s (monthly bonus %s, used %s)\n",
			numOrNA(snap.Wallet.Balance), numOrNA(snap.Wallet.MonthlyBonus), numOrNA(snap.Wallet.MonthlyUsage))
	}
	if snap.Daily != nil && snap.Daily.Note != "" {
		fmt.Printf("  Note: %s\n", snap.Daily.Note)
	}
	if row.Status == credits.StatusStale {
		fmt.Println("  (cached value; run with --refresh to update)")
	}
}

func numOrNA(v *float64) string {
	if v == nil {
		return "n/a"
	}
	if *v == float64(int64(*v)) {
		return fmt.Sprintf("%d", int64(*v))
	}
	return fmt.Sprintf("%.1f", *v)
}

func strOrNA(s string) string {
	if s == "" {
		return "n/a"
	}
	return s
}
