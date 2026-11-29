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
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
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
	source := credits.SourceAuto
	for i := 0; i < len(a.args[1:]); i++ {
		arg := a.args[1:][i]
		switch {
		case arg == "--all":
			all = true
		case arg == "--refresh":
			refresh = true
		case arg == "--cached":
			cachedOnly = true
		case arg == "--source" && i+1 < len(a.args[1:]):
			i++
			parsed, err := credits.ParseSource(a.args[1+i])
			if err != nil {
				return fmt.Errorf("%v\nusage: freebuff-auth credits [<query>|--all] [--refresh] [--cached] [--source session|usage|auto]", err)
			}
			source = parsed
		case strings.HasPrefix(arg, "--source="):
			parsed, err := credits.ParseSource(strings.TrimPrefix(arg, "--source="))
			if err != nil {
				return fmt.Errorf("%v\nusage: freebuff-auth credits [<query>|--all] [--refresh] [--cached] [--source session|usage|auto]", err)
			}
			source = parsed
		default:
			if strings.HasPrefix(arg, "-") || query != "" {
				return fmt.Errorf("usage: freebuff-auth credits [<query>|--all] [--refresh] [--cached] [--source session|usage|auto]")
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
	client.Source = source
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
				"minutes": minutesOrNil(row),
				"credits": row.Entry.Snapshot,
				// Other account numbers signed in with the same login: their
				// balances are one balance.
				"shares_login_with": sharedLoginOf(&state, row.Account.Key),
			})
		}
		if err := a.jsonOutput(true, map[string]interface{}{"accounts": out}); err != nil {
			return err
		}
	} else {
		for i, row := range rows {
			if i > 0 {
				ui.Out.Println()
			}
			printBalance(ui.Out, row)
		}
		warnSharedLogins(ui.Out, &state)
	}

	// A total network outage is a real failure; individual accounts are not.
	if networkFailures > 0 && networkFailures == len(rows) {
		return fmt.Errorf("network error: could not reach the balance endpoint")
	}
	return nil
}

// printBalance is the Freebucks card for one account.
func printBalance(s *ui.Stream, row balanceRow) {
	acc := row.Account
	header := s.AccentBold(accountLabel(acc))
	if acc.Alias != "" {
		header += "  " + s.Dim(registry.Sanitize(acc.Email))
	}
	s.Println(header)

	snap := row.Entry.Snapshot
	if row.Status == credits.StatusAuth {
		s.Printf("  %s %s\n", s.Red(ui.SymFail), "The server rejected this account's token (401/403).")
		s.Hints([2]string{"freebuff-auth login", "log this account in again (the old entry can then be removed)"})
		return
	}
	if snap == nil || !snap.Available {
		reason := "no balance in the server response"
		if row.Err != nil {
			reason = row.Err.Error()
		}
		s.Printf("  %s %s\n", s.Yellow(ui.SymWarn), "Balance unavailable: "+reason)
		return
	}

	total := credits.Format(snap, row.Status)
	// One KV block for the whole card so every label lines up.
	var pairs [][2]string
	if snap.QuotaExempt {
		pairs = append(pairs, [2]string{"Spendable", s.Accent("∞") + "  " + s.Dim("quota exempt")})
	} else {
		spend := s.Bold(styleBucks(s, total)) + " " + s.Dim("Freebucks")
		if h := credits.HoursCell(total); h != "" {
			spend += "  " + s.Dim(ui.SymDot) + "  " + s.Bold(strings.TrimSuffix(h, "*")) + " " + s.Dim("hours")
		}
		pairs = append(pairs, [2]string{"Spendable", spend})
	}

	if d := snap.Daily; d != nil {
		pool := numOrNA(d.Remaining) + " of " + numOrNA(d.Limit) + " left"
		if d.Remaining != nil && d.Limit != nil {
			pool += s.Dim("  (" + credits.HoursClock(*d.Remaining) + " of " + credits.HoursClock(*d.Limit) + " h)")
		}
		if d.Remaining != nil && d.Limit != nil && *d.Limit > 0 {
			pool = meter(s, *d.Remaining / *d.Limit) + "  " + pool
		}
		pairs = append(pairs, [2]string{"Daily pool", pool})
		if r := resetLabel(d.ResetAt); r != "" {
			pairs = append(pairs, [2]string{"Resets", r})
		}
		if d.StreakBonus != nil && *d.StreakBonus > 0 {
			pairs = append(pairs, [2]string{"Streak", "+" + numOrNA(d.StreakBonus) + " today"})
		}
	}
	if w := snap.Wallet; w != nil {
		wallet := numOrNA(w.Balance)
		if w.Balance != nil {
			wallet += s.Dim("  (" + credits.HoursClock(*w.Balance) + " h)")
		}
		if w.MonthlyBonus != nil && *w.MonthlyBonus > 0 {
			wallet += s.Dim("  monthly bonus " + numOrNA(w.MonthlyBonus))
		}
		pairs = append(pairs, [2]string{"Wallet", wallet})
	}
	s.KV(pairs...)

	if snap.Daily != nil && snap.Daily.Note != "" {
		s.Printf("  %s %s\n", s.Yellow(ui.SymWarn), snap.Daily.Note)
	}
	if row.Status == credits.StatusStale {
		s.Printf("  %s\n", s.Dim("* cached value: the server could not be reached. Try --refresh later."))
	}
}

// meter draws a 16-cell bar for a 0..1 fraction.
func meter(s *ui.Stream, frac float64) string {
	const cells = 16
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	full := int(frac*cells + 0.5)
	bar := strings.Repeat("█", full)
	rest := strings.Repeat("░", cells-full)
	switch {
	case frac >= 0.5:
		bar = s.Green(bar)
	case frac >= 0.2:
		bar = s.Yellow(bar)
	default:
		bar = s.Red(bar)
	}
	return bar + s.Dim(rest)
}

// resetLabel renders an ISO reset instant as "in 5h 12m (18:00)".
func resetLabel(iso string) string {
	if iso == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		if t, err = time.Parse(time.RFC3339Nano, iso); err != nil {
			return iso
		}
	}
	d := time.Until(t)
	local := t.Local().Format("15:04")
	if t.Local().YearDay() != time.Now().YearDay() {
		local = t.Local().Format("Mon 15:04")
	}
	switch {
	case d <= 0:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("in %dm (%s)", int(d.Minutes()), local)
	default:
		return fmt.Sprintf("in %dh %dm (%s)", int(d.Hours()), int(d.Minutes())%60, local)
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

// minutesOrNil is the spendable balance in minutes for JSON, or null when
// there is no usable number (auth failure, no balance).
func minutesOrNil(row balanceRow) interface{} {
	if row.Status == credits.StatusAuth {
		return nil
	}
	total, ok := row.Entry.Snapshot.Total()
	if !ok {
		return nil
	}
	return credits.Minutes(total)
}
