package cli

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
)

// Bounds for the list balance fetch (ADR 0005): at most 4 concurrent requests,
// 4 s per account and 6 s overall, so `list` never stalls on the network.
const (
	listCreditsConcurrency = 4
	listCreditsPerAccount  = 4 * time.Second
	listCreditsTotal       = 6 * time.Second
)

// balancesJSON carries the JSON view of each row's balance, filled alongside
// the display strings.
var balancesJSON map[string]map[string]interface{}

// balancesResets holds, per account key, when its daily pool resets ("1h 36m"),
// filled by listBalances for the RESETS column.
var balancesResets map[string]string

// listBalances returns the Bucks column per account key plus any server note
// about a shared daily pool. It never returns an error: balances are decoration.
func (a *App) listBalances(mgr *registry.Manager, accounts []registry.Account, noCredits, refresh bool) (map[string]string, string) {
	display := make(map[string]string, len(accounts))
	balancesJSON = make(map[string]map[string]interface{}, len(accounts))
	balancesResets = make(map[string]string, len(accounts))

	cfg, err := config.Load(mgr.Root)
	if err != nil {
		return display, ""
	}
	if noCredits || !cfg.CreditsInList() || len(accounts) == 0 {
		return display, ""
	}

	baseURL := credits.BaseURLFromEnv(os.Getenv)
	sandbox.RequireLoopback(baseURL)

	client := credits.New(baseURL)
	client.Timeout = listCreditsPerAccount
	if tz := time.Now().Location().String(); tz != "" && tz != "Local" {
		client.Timezone = tz
	}
	cache := credits.NewCache(mgr.Root)
	ttl := time.Duration(cfg.CreditsTTLSeconds()) * time.Second

	ctx, cancel := context.WithTimeout(context.Background(), listCreditsTotal)
	defer cancel()

	type result struct {
		key   string
		row   balanceRow
		note  string
		entry credits.Entry
	}

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results []result
		sem     = make(chan struct{}, listCreditsConcurrency)
	)

	for _, acc := range accounts {
		wg.Add(1)
		go func(acc registry.Account) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			row := fetchBalanceCtx(ctx, client, cache, acc, refresh, ttl)
			res := result{key: acc.Key, row: row, entry: row.Entry}
			if row.Entry.Snapshot != nil && row.Entry.Snapshot.Daily != nil {
				res.note = row.Entry.Snapshot.Daily.Note
			}
			mu.Lock()
			results = append(results, res)
			mu.Unlock()
		}(acc)
	}
	wg.Wait()

	note := ""
	for _, res := range results {
		display[res.key] = credits.Format(res.entry.Snapshot, res.row.Status)
		if snap := res.entry.Snapshot; snap != nil && snap.Daily != nil && res.row.Status != credits.StatusAuth {
			balancesResets[res.key] = credits.ResetIn(snap.Daily.ResetAt, time.Now())
		}
		balancesJSON[res.key] = map[string]interface{}{
			"status":  string(res.row.Status),
			"display": display[res.key],
			"balance": res.entry.Snapshot,
		}
		if total, ok := res.entry.Snapshot.Total(); ok && res.row.Status != credits.StatusAuth {
			balancesJSON[res.key]["minutes"] = credits.Minutes(total)
		}
		if res.note != "" {
			note = res.note
		}
	}
	return display, note
}

// fetchBalanceCtx is fetchBalance with a caller-supplied context, used by list
// so the overall 6 s budget is shared.
func fetchBalanceCtx(ctx context.Context, client *credits.Client, cache *credits.Cache, acc registry.Account, refresh bool, ttl time.Duration) balanceRow {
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
		}
		return row
	}

	snap, err := client.Fetch(ctx, token)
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
