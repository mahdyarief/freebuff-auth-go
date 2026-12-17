package gateway

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
)

const schedCreditsTimeout = 4 * time.Second

// nativeCreditsHTTPClient is the test seam for the pinned native credits
// client. Production refuses redirects so the request cannot leave the fixed
// origin; see doFetchCredits.
var nativeCreditsHTTPClient = func() *http.Client {
	return &http.Client{Timeout: schedCreditsTimeout}
}

func (s *Scheduler) ttl() time.Duration {
	cfg, err := config.Load(s.home)
	if err != nil || cfg == nil {
		return credits.DefaultTTL
	}
	return time.Duration(cfg.CreditsTTLSeconds()) * time.Second
}

// snapshotUsable reports whether a cached balance is a fresh verified Freebucks
// read: status ok, real snapshot, valid timestamp, inside TTL, and not stale
// because the daily pool reset since it was fetched.
func (s *Scheduler) snapshotUsable(entry credits.Entry, ttl time.Duration, now time.Time) bool {
	if entry.Status != credits.StatusOK || entry.Snapshot == nil || !entry.Snapshot.Available {
		return false
	}
	if entry.Snapshot.FetchedAt.IsZero() {
		return false
	}
	if ttl <= 0 {
		ttl = credits.DefaultTTL
	}
	age := now.Sub(entry.Snapshot.FetchedAt)
	if age < 0 {
		age = 0
	}
	if age >= ttl {
		return false
	}
	if entry.Snapshot.Daily != nil {
		if reset, err := time.Parse(time.RFC3339Nano, entry.Snapshot.Daily.ResetAt); err == nil {
			if reset.After(entry.Snapshot.FetchedAt) && !reset.After(now) {
				return false
			}
		}
	}
	return true
}

// fetchCredits returns a balance entry using per-account singleflight. A fresh
// cache read is reused when force is false; force always performs a fresh
// server read for a new billable session. Concurrent callers share one
// in-flight fetch, and a cancelled waiter never cancels the fetch for others.
func (s *Scheduler) fetchCredits(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
	ttl := s.ttl()
	now := s.now()

	if !force {
		s.mu.Lock()
		rt := s.runtimes[acc.Key]
		var entry credits.Entry
		if rt != nil {
			entry = rt.entry
		}
		s.mu.Unlock()
		if s.snapshotUsable(entry, ttl, now) {
			return entry, nil
		}
		cache := credits.NewCache(s.home)
		if ce, found, _ := cache.Get(acc.Key, ttl); found && s.snapshotUsable(ce, ttl, now) {
			s.recordCredits(acc.Key, ce, nil)
			return ce, nil
		}
	}

	s.mu.Lock()
	if f := s.flights[acc.Key]; f != nil {
		s.mu.Unlock()
		return waitFlight(ctx, f)
	}
	f := &creditsFlight{done: make(chan struct{}), force: force}
	s.flights[acc.Key] = f
	s.mu.Unlock()

	go func() {
		fctx, cancel := context.WithTimeout(context.Background(), schedCreditsTimeout)
		defer cancel()
		entry, err := s.doFetchCredits(fctx, acc, f.force)
		if err == nil && entry.Status == credits.StatusOK && entry.Snapshot != nil {
			if entry.Snapshot.FetchedAt.IsZero() {
				entry.Snapshot.FetchedAt = s.now().UTC()
			}
			_ = credits.NewCache(s.home).Put(acc.Key, entry)
		}
		f.entry = entry
		f.err = err
		s.mu.Lock()
		delete(s.flights, acc.Key)
		s.mu.Unlock()
		s.recordCredits(acc.Key, entry, err)
		close(f.done)
	}()

	return waitFlight(ctx, f)
}

func waitFlight(ctx context.Context, f *creditsFlight) (credits.Entry, error) {
	select {
	case <-f.done:
		if f.err != nil {
			return f.entry, f.err
		}
		return f.entry, nil
	case <-ctx.Done():
		return credits.Entry{}, &APIError{Status: 503, Code: "balance_unavailable"}
	}
}

func (s *Scheduler) recordCredits(key string, entry credits.Entry, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rt := s.runtimes[key]
	if rt == nil {
		return
	}
	if err != nil {
		rt.freshness = "unverified"
		rt.reason = "fetch_failed"
		s.lastBalanceErr[key] = "fetch_failed"
		return
	}
	rt.entry = entry
	rt.freshness, rt.reason = s.freshnessOf(entry, s.ttl(), s.now())
	if entry.Status == credits.StatusAuth {
		rt.reason = "token_rejected"
	}
}

func (s *Scheduler) doFetchCredits(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
	if s.fetchHook != nil {
		return s.fetchHook(ctx, acc, force)
	}
	token, ok := registry.ReadToken(acc.ConfigDir)
	if !ok || token == "" {
		return credits.Entry{Status: credits.StatusUnknown}, errors.New("no stored token")
	}
	baseURL := credits.BaseURLFromEnv(os.Getenv)
	var httpClient *http.Client
	if s.nativeOnly {
		// Native mode never reads the balance from an env-configured origin:
		// it pins the official one. The sandbox disables native credits so a
		// sandboxed process has no egress path; test fixtures use fetchHook.
		if sandbox.Enabled() {
			return credits.Entry{Status: credits.StatusUnknown}, errors.New("gateway: native credits are disabled in the sandbox")
		}
		baseURL = nativeBaseURL
		if fn := nativeCreditsHTTPClient; fn != nil {
			c := *fn()
			c.CheckRedirect = func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}
			httpClient = &c
		}
	} else {
		sandbox.RequireLoopback(baseURL)
	}
	client := credits.New(baseURL)
	if httpClient != nil {
		client.HTTP = httpClient
	}
	client.Timeout = schedCreditsTimeout
	// Only the session endpoint returns Freebucks. The legacy usage endpoint is
	// never accepted as verified Freebucks, so it is disabled here.
	client.Source = credits.SourceSession
	if tz := time.Now().Location().String(); tz != "" && tz != "Local" {
		client.Timezone = tz
	}
	snap, err := client.Fetch(ctx, token)
	if err != nil {
		if errors.Is(err, credits.ErrAuth) {
			return credits.Entry{Status: credits.StatusAuth}, err
		}
		return credits.Entry{Status: credits.StatusUnknown}, err
	}
	return credits.Entry{Snapshot: snap, Status: credits.StatusOK}, nil
}
