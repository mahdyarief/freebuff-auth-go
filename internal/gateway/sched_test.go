package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

type schedTestAccount struct {
	key  string
	name string
	tok  string
}

func schedSetupHome(t *testing.T, accounts ...schedTestAccount) string {
	t.Helper()
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_URL", "")
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_KEY", "")
	t.Setenv("FREEBUFF_GATEWAY_MODEL", "")
	home := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_HOME", home)
	mgr := &registry.Manager{Root: home, OriginalDir: home}
	if err := mgr.EnsureRoot(); err != nil {
		t.Fatal(err)
	}
	state := registry.State{Version: 1, Accounts: []registry.Account{}}
	for _, a := range accounts {
		dir := filepath.Join(home, "profiles", a.key)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		cred := map[string]any{
			"default": map[string]any{
				"id": a.key, "user_id": a.key, "email": a.name + "@example.test",
				"authToken": a.tok, "fingerprintId": "fp-" + a.key, "fingerprintHash": "hash-" + a.key,
			},
		}
		raw, _ := json.Marshal(cred)
		if err := os.WriteFile(filepath.Join(dir, "credentials.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		state.Accounts = append(state.Accounts, registry.Account{
			Key: a.key, UserID: a.key, Email: a.name + "@example.test", Name: a.name,
			Alias: a.name, ConfigDir: dir,
		})
	}
	state.Active = ""
	if len(state.Accounts) > 0 {
		state.Active = state.Accounts[0].Key
	}
	if err := registry.WriteState(filepath.Join(home, "accounts.json"), &state); err != nil {
		t.Fatal(err)
	}
	return home
}

func schedSnap(bal float64, reset string, fetched time.Time) credits.Entry {
	b := bal
	return credits.Entry{
		Status: credits.StatusOK,
		Snapshot: &credits.Snapshot{
			Available: true,
			Balance:   &b,
			FetchedAt: fetched,
			Daily:     &credits.Window{ResetAt: reset},
		},
	}
}

func schedBody(model string) []byte {
	if model == "" {
		return []byte(`{"messages":[{"role":"user","content":"hi"}]}`)
	}
	return []byte(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}]}`, model))
}

func schedFutureReset() string { return time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339) }

func TestScheduler_ExternalModeIsolatedSerializedSlot(t *testing.T) {
	// No registry accounts at all: the external provider must not need CLI auth.
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_URL", "http://127.0.0.1:9/v1")
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_KEY", "test-key")
	t.Setenv("FREEBUFF_GATEWAY_MODEL", "model-x")
	home := t.TempDir()

	var active, maxActive, calls int32
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	up := func(ctx context.Context, body []byte, emit func([]byte) error) error {
		n := atomic.AddInt32(&active, 1)
		for {
			m := atomic.LoadInt32(&maxActive)
			if n <= m || atomic.CompareAndSwapInt32(&maxActive, m, n) {
				break
			}
		}
		defer atomic.AddInt32(&active, -1)
		atomic.AddInt32(&calls, 1)
		if AccountFromContext(ctx) != "" {
			t.Errorf("external mode must not use a CLI account context")
		}
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return emit([]byte(`{"id":"x","choices":[{"delta":{"content":"ok"}}]}`))
	}
	s := NewScheduler(home, up)
	if s.mode != modeExternal {
		t.Fatalf("expected external mode, got %v", s.mode)
	}
	if _, err := os.Stat(filepath.Join(home, "accounts.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("external mode must not read/create CLI registry: %v", err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = s.Chat(context.Background(), schedBody("model-x"), func([]byte) error { return nil })
		}(i)
	}
	<-started
	// The second request must queue behind the single serialized slot.
	deadline := time.Now().Add(2 * time.Second)
	for {
		snap := s.Snapshot()
		if snap["queue_depth"].(int) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("second call did not queue: %+v", snap)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected 1 active upstream call, got %d", calls)
	}
	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d failed: %v", i, err)
		}
	}
	if atomic.LoadInt32(&maxActive) != 1 || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("not serialized: maxActive=%d calls=%d", maxActive, calls)
	}
	snap := s.Snapshot()
	if snap["mode"] != "external" {
		t.Fatalf("snapshot mode = %v", snap["mode"])
	}
	aliases := snap["aliases"].(map[string]any)
	ext := aliases["external"].(map[string]any)
	if ext["session_remaining"] != "unknown" || ext["spendable_estimate"] != "unknown" || ext["token_expiry"] != "unknown" {
		t.Fatalf("external snapshot must keep session/bucks unknown: %+v", ext)
	}
}

func TestScheduler_ReuseFreshReadAndSnapshotPrivacy(t *testing.T) {
	home := schedSetupHome(t,
		schedTestAccount{key: "k1", name: "alpha", tok: "secret-token-alpha"},
		schedTestAccount{key: "k2", name: "beta", tok: "secret-token-beta"},
	)
	reset := schedFutureReset()
	var mu sync.Mutex
	fetches := map[string]int{}
	forces := map[string][]bool{}
	hook := func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		mu.Lock()
		fetches[acc.Key]++
		forces[acc.Key] = append(forces[acc.Key], force)
		mu.Unlock()
		return schedSnap(100, reset, time.Now().UTC()), nil
	}
	var upMu sync.Mutex
	var accountsUsed []string
	var emits int
	up := func(ctx context.Context, body []byte, emit func([]byte) error) error {
		upMu.Lock()
		accountsUsed = append(accountsUsed, AccountFromContext(ctx))
		upMu.Unlock()
		emits++
		return emit([]byte(`{"id":"r1","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}
	s := NewScheduler(home, up)
	s.fetchHook = hook

	for i := 0; i < 2; i++ {
		if err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil }); err != nil {
			t.Fatalf("chat %d: %v", i, err)
		}
	}
	claims, err := runs.NewStoreAt(home).List()
	if err != nil {
		t.Fatal(err)
	}
	if len(claims) != 1 {
		t.Fatalf("expected 1 reused claim, got %d: %+v", len(claims), claims)
	}
	c := claims[0]
	if c.Owner != runs.OwnerGateway || c.AccountKey != "k1" || c.SessionID == "" || c.PID != os.Getpid() {
		t.Fatalf("claim missing ownership fields: %+v", c)
	}
	if c.Model != gatewayAutoModel || c.State != runs.StateIdle {
		t.Fatalf("unexpected claim model/state: %+v", c)
	}
	if len(accountsUsed) != 2 || accountsUsed[0] != "k1" || accountsUsed[1] != "k1" {
		t.Fatalf("expected both requests on k1, got %v", accountsUsed)
	}
	mu.Lock()
	if fetches["k1"] != 1 {
		t.Fatalf("expected one fresh fetch for reused session, got %d (forces=%v)", fetches["k1"], forces["k1"])
	}
	if len(forces["k1"]) != 1 || !forces["k1"][0] {
		t.Fatalf("new session admission must force a fresh read: %v", forces["k1"])
	}
	mu.Unlock()

	// Snapshot exposes R2 fields per opaque alias and leaks nothing.
	snap := s.Snapshot()
	raw, _ := json.Marshal(snap)
	text := string(raw)
	for _, secret := range []string{"secret-token-alpha", "secret-token-beta", "alpha@example.test", "beta@example.test", home, "k1", "k2"} {
		if strings.Contains(text, secret) {
			t.Fatalf("snapshot leaked %q: %s", secret, text)
		}
	}
	aliases := snap["aliases"].(map[string]any)
	a := aliases["alpha"].(map[string]any)
	for _, field := range []string{"session_remaining", "cache_ttl_remaining", "spendable_estimate", "daily_reset", "token_expiry", "freshness", "reason", "model", "queue_depth", "active_requests", "error_count", "latency_ms"} {
		if _, ok := a[field]; !ok {
			t.Fatalf("snapshot alias missing %q: %+v", field, a)
		}
	}
	if a["session_remaining"] != "unknown" || a["token_expiry"] != "unknown" {
		t.Fatalf("unknown session/token expiry must render unknown: %+v", a)
	}
	if a["daily_reset"] != reset {
		t.Fatalf("daily_reset = %v, want %v", a["daily_reset"], reset)
	}
	if a["model"] != gatewayAutoModel {
		t.Fatalf("model = %v", a["model"])
	}
	if a["freshness"] != "fresh" {
		t.Fatalf("freshness = %v", a["freshness"])
	}
}

func TestScheduler_ModelMismatchRejectedBeforeSpend(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	reset := schedFutureReset()
	var fetches, ups int
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		ups++
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		fetches++
		return schedSnap(100, reset, time.Now().UTC()), nil
	}
	if err := s.Chat(context.Background(), schedBody("model-a"), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	err := s.Chat(context.Background(), schedBody("model-b"), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 400 || ae.Code != "model_mismatch" {
		t.Fatalf("expected model_mismatch 400, got %v", err)
	}
	if ups != 1 || fetches != 1 {
		t.Fatalf("mismatch must not spend/fetch: ups=%d fetches=%d", ups, fetches)
	}
	claims, _ := runs.NewStoreAt(home).List()
	if len(claims) != 1 || claims[0].Model != "model-a" || claims[0].State != runs.StateIdle {
		t.Fatalf("locked session must stay intact: %+v", claims)
	}
}

func TestScheduler_FailClosedInsufficientAndUnverifiable(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	var ups int
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		ups++
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(1, schedFutureReset(), time.Now().UTC()), nil
	}
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 402 || ae.Code != "insufficient_balance" {
		t.Fatalf("expected insufficient_balance 402, got %v", err)
	}
	claims, _ := runs.NewStoreAt(home).List()
	if len(claims) != 0 || ups != 0 {
		t.Fatalf("refusal left state: claims=%d ups=%d", len(claims), ups)
	}

	s2 := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		ups++
		return emit([]byte(`{"id":"r1"}`))
	})
	s2.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return credits.Entry{Status: credits.StatusUnknown}, errors.New("upstream balance unavailable")
	}
	err = s2.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	if !errors.As(err, &ae) || ae.Status != 503 || ae.Code != "balance_unavailable" {
		t.Fatalf("expected 503 balance_unavailable, got %v", err)
	}
	if ups != 0 {
		t.Fatalf("unverifiable balance must not call upstream")
	}
	claims, _ = runs.NewStoreAt(home).List()
	if len(claims) != 0 {
		t.Fatalf("unverifiable request must not claim: %+v", claims)
	}
}

func TestScheduler_ExcludesLegacyCLIRecord(t *testing.T) {
	home := schedSetupHome(t,
		schedTestAccount{key: "k1", name: "alpha", tok: "tok1"},
		schedTestAccount{key: "k2", name: "beta", tok: "tok2"},
	)
	// A legacy CLI run on k1 (no owner/session fields) is externally owned.
	if err := runs.NewStoreAt(home).Start("k1", os.Getpid(), home, "", ""); err != nil {
		t.Fatal(err)
	}
	reset := schedFutureReset()
	var used string
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		used = AccountFromContext(ctx)
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, reset, time.Now().UTC()), nil
	}
	if err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if used != "k2" {
		t.Fatalf("expected k2 (k1 is CLI-owned), got %q", used)
	}
	claims, _ := runs.NewStoreAt(home).List()
	sawK1Legacy := false
	for _, c := range claims {
		if c.AccountKey == "k1" && c.Owner == "" {
			sawK1Legacy = true
		}
	}
	if !sawK1Legacy {
		t.Fatalf("legacy claim was not preserved: %+v", claims)
	}
}

func TestScheduler_WaitsOnBusySessionAndNeverSwitches(t *testing.T) {
	home := schedSetupHome(t,
		schedTestAccount{key: "k1", name: "alpha", tok: "tok1"},
		schedTestAccount{key: "k2", name: "beta", tok: "tok2"},
	)
	reset := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	s := NewScheduler(home, nil)
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		// k1 resets sooner, so it is chosen first.
		if acc.Key == "k2" {
			return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
		}
		return schedSnap(100, reset, time.Now().UTC()), nil
	}
	started := make(chan string, 2)
	release := make(chan struct{})
	var active, maxActive, calls int32
	var mu sync.Mutex
	var used []string
	s.upstream = func(ctx context.Context, body []byte, emit func([]byte) error) error {
		n := atomic.AddInt32(&active, 1)
		for {
			m := atomic.LoadInt32(&maxActive)
			if n <= m || atomic.CompareAndSwapInt32(&maxActive, m, n) {
				break
			}
		}
		defer atomic.AddInt32(&active, -1)
		idx := atomic.AddInt32(&calls, 1)
		mu.Lock()
		used = append(used, AccountFromContext(ctx))
		mu.Unlock()
		started <- AccountFromContext(ctx)
		if idx == 1 {
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return emit([]byte(`{"id":"r1"}`))
	}

	done1 := make(chan error, 1)
	go func() {
		done1 <- s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	}()
	first := <-started

	done2 := make(chan error, 1)
	go func() {
		done2 <- s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		snap := s.Snapshot()
		if snap["queue_depth"].(int) >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("second request did not queue: %+v", snap)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("second request started a second turn while busy: calls=%d", calls)
	}
	close(release)
	if err := <-done1; err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := <-done2; err != nil {
		t.Fatalf("second: %v", err)
	}
	if first != "k1" {
		t.Fatalf("first used %q, want k1", first)
	}
	if maxActive != 1 || calls != 2 {
		t.Fatalf("session lock failed: maxActive=%d calls=%d", maxActive, calls)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, k := range used {
		if k != "k1" {
			t.Fatalf("busy session was switched to %q to jump the queue: %v", k, used)
		}
	}
	claims, _ := runs.NewStoreAt(home).List()
	gatewayClaims := 0
	for _, c := range claims {
		if c.Owner == runs.OwnerGateway {
			gatewayClaims++
		}
	}
	if gatewayClaims != 1 {
		t.Fatalf("expected 1 reused gateway claim, got %d: %+v", gatewayClaims, claims)
	}
}

func TestScheduler_SharedPoolReservationPreventsOversubscribe(t *testing.T) {
	// Same login token => one shared pool. Each snapshot says 8 Bucks; one
	// request reserves 5. A second reservation on the same pool must fail so
	// concurrent picks never oversubscribe it or count the pool twice.
	home := schedSetupHome(t,
		schedTestAccount{key: "k1", name: "alpha", tok: "shared-token"},
		schedTestAccount{key: "k2", name: "beta", tok: "shared-token"},
	)
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return emit([]byte(`{"id":"r1"}`))
	})
	entry := schedSnap(8, schedFutureReset(), time.Now().UTC())
	r1, err := s.reserve("k1", registry.Account{Key: "k1", ConfigDir: filepath.Join(home, "profiles", "k1")}, gatewayAutoModel, entry)
	if err != nil {
		t.Fatalf("first reserve: %v", err)
	}
	_, err = s.reserve("k2", registry.Account{Key: "k2", ConfigDir: filepath.Join(home, "profiles", "k2")}, gatewayAutoModel, entry)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 402 {
		t.Fatalf("expected shared-pool refusal 402, got %v", err)
	}
	r1.release()
	r1.release() // idempotent
	if len(s.poolReserved) != 0 {
		t.Fatalf("reservation not released once: %+v", s.poolReserved)
	}
	r2, err := s.reserve("k2", registry.Account{Key: "k2", ConfigDir: filepath.Join(home, "profiles", "k2")}, gatewayAutoModel, entry)
	if err != nil {
		t.Fatalf("reserve after release: %v", err)
	}
	r2.release()
}

func TestScheduler_CancelMidstreamNoReplayAndReleaseOnce(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	ctx, cancel := context.WithCancel(context.Background())
	var calls int32
	var emitted int32
	s := NewScheduler(home, func(callCtx context.Context, body []byte, emit func([]byte) error) error {
		atomic.AddInt32(&calls, 1)
		if err := emit([]byte(`{"choices":[{"delta":{"content":"one"}}]}`)); err != nil {
			return err
		}
		<-callCtx.Done()
		return callCtx.Err()
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	done := make(chan error, 1)
	go func() {
		done <- s.Chat(ctx, schedBody(""), func([]byte) error {
			atomic.AddInt32(&emitted, 1)
			cancel()
			return nil
		})
	}()
	err := <-done
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	if atomic.LoadInt32(&calls) != 1 || atomic.LoadInt32(&emitted) != 1 {
		t.Fatalf("unexpected replay: calls=%d emitted=%d", calls, emitted)
	}
	snap := s.Snapshot()
	if snap["active_requests"].(int) != 0 {
		t.Fatalf("active request leaked: %+v", snap)
	}
	if len(s.poolReserved) != 0 {
		t.Fatalf("reservation not released: %+v", s.poolReserved)
	}
	claims, _ := runs.NewStoreAt(home).List()
	if len(claims) != 1 || claims[0].State != runs.Quarantined {
		t.Fatalf("uncertain session must be quarantined, not idle: %+v", claims)
	}
	// Next request must not replay or reuse the uncertain session.
	err = s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 503 {
		t.Fatalf("expected 503 on quarantined account, got %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("quarantined session was replayed: calls=%d", calls)
	}
}

func TestScheduler_RetriesBoundedAndErrorMapping(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	s := NewScheduler(home, nil)
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	var calls int32
	s.upstream = func(ctx context.Context, body []byte, emit func([]byte) error) error {
		atomic.AddInt32(&calls, 1)
		return &APIError{Status: 503, Code: "upstream_unavailable"}
	}
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 503 || ae.RetryAfter != "" {
		t.Fatalf("expected 503 without Retry-After, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected no automatic retry on 5xx, got %d calls", calls)
	}

	// Upstream refuses the session: 429 with valid Retry-After preserved.
	atomic.StoreInt32(&calls, 0)
	s.upstream = func(ctx context.Context, body []byte, emit func([]byte) error) error {
		atomic.AddInt32(&calls, 1)
		return &APIError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: "120"}
	}
	err = s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	if !errors.As(err, &ae) || ae.Status != 429 || ae.RetryAfter != "120" {
		t.Fatalf("expected 429 RetryAfter=120, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("429 must not retry, got %d", calls)
	}
	// Invalid Retry-After is dropped, never invented.
	s.upstream = func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return &APIError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: "not-a-date"}
	}
	err = s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	if !errors.As(err, &ae) || ae.Status != 429 || ae.RetryAfter != "" {
		t.Fatalf("invalid Retry-After must be dropped, got %v", err)
	}

	// Midstream failure: exactly one call, no replay, stream interruption.
	atomic.StoreInt32(&calls, 0)
	s.upstream = func(ctx context.Context, body []byte, emit func([]byte) error) error {
		atomic.AddInt32(&calls, 1)
		if err := emit([]byte(`{"choices":[{"delta":{"content":"one"}}]}`)); err != nil {
			return err
		}
		return &APIError{Status: 503, Code: "upstream_unavailable"}
	}
	emits := 0
	err = s.Chat(context.Background(), schedBody(""), func([]byte) error {
		emits++
		return nil
	})
	if !errors.As(err, &ae) || ae.Code != "stream_interrupted" {
		t.Fatalf("expected stream_interrupted, got %v", err)
	}
	if calls != 1 || emits != 1 {
		t.Fatalf("midstream failure replayed: calls=%d emits=%d", calls, emits)
	}
}

func TestScheduler_SingleflightSharesFetchAndSurvivesCancelledWaiter(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	s := NewScheduler(home, nil)
	started := make(chan struct{})
	release := make(chan struct{})
	var calls int32
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		atomic.AddInt32(&calls, 1)
		close(started)
		<-release
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	acc := registry.Account{Key: "k1"}

	type res struct {
		entry credits.Entry
		err   error
	}
	ctx1, cancel1 := context.WithCancel(context.Background())
	res1 := make(chan res, 1)
	res2 := make(chan res, 1)
	go func() {
		e, err := s.fetchCredits(ctx1, acc, true)
		res1 <- res{e, err}
	}()
	<-started
	go func() {
		e, err := s.fetchCredits(context.Background(), acc, true)
		res2 <- res{e, err}
	}()
	// Give the second caller time to join the in-flight fetch, then cancel the
	// first waiter. The shared fetch must still complete for the second.
	time.Sleep(20 * time.Millisecond)
	cancel1()
	select {
	case r := <-res1:
		if r.err == nil {
			t.Fatal("cancelled waiter should return an error")
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled waiter blocked")
	}
	close(release)
	select {
	case r := <-res2:
		if r.err != nil {
			t.Fatalf("second waiter failed: %v", r.err)
		}
	case <-time.After(time.Second):
		t.Fatal("second waiter did not finish")
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("expected single shared fetch, got %d", calls)
	}
}

func TestScheduler_RecoveryReusesVerifiedIdleClaimAndReleasesExpired(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	store := runs.NewStoreAt(home)
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if err := store.Claim(runs.RunRecord{
		AccountKey: "k1", PID: os.Getpid(), Owner: runs.OwnerGateway,
		SessionID: "sess-reuse", Model: "model-a", State: runs.StateIdle, ExpiresAt: future,
	}); err != nil {
		t.Fatal(err)
	}
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	if err := s.Chat(context.Background(), schedBody("model-a"), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	claims, _ := store.List()
	if len(claims) != 1 || claims[0].SessionID != "sess-reuse" {
		t.Fatalf("verified idle claim should be reused, got %+v", claims)
	}
	snap := s.Snapshot()
	alpha := snap["aliases"].(map[string]any)["alpha"].(map[string]any)
	if alpha["model"] != "model-a" {
		t.Fatalf("recovered model not shown: %+v", alpha)
	}
	if sr, _ := alpha["session_remaining"].(string); sr == "" || sr == "unknown" {
		t.Fatalf("known expiry should render session_remaining, got %v", alpha["session_remaining"])
	}

	// Expired idle claim is released once and a fresh session is created later.
	home2 := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	store2 := runs.NewStoreAt(home2)
	expired := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	_ = store2.Claim(runs.RunRecord{
		AccountKey: "k1", PID: os.Getpid(), Owner: runs.OwnerGateway,
		SessionID: "sess-old", Model: "model-a", State: runs.StateIdle, ExpiresAt: expired,
	})
	s2 := NewScheduler(home2, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return emit([]byte(`{"id":"r1"}`))
	})
	s2.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	claims2, _ := store2.List()
	if len(claims2) != 0 {
		t.Fatalf("expired claim should be released: %+v", claims2)
	}
	if err := s2.Chat(context.Background(), schedBody("model-a"), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	claims2, _ = store2.List()
	if len(claims2) != 1 || claims2[0].SessionID == "sess-old" {
		t.Fatalf("expired session was reused: %+v", claims2)
	}
}

func TestScheduler_ClaimWaitsForSharedLockAndRechecks(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	reset := schedFutureReset()
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, reset, time.Now().UTC()), nil
	}
	lock, err := registry.Lock(filepath.Join(home, ".run-auto.lock"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	}()
	time.Sleep(50 * time.Millisecond)
	if _, err := runs.NewStoreAt(home).List(); err != nil {
		t.Fatal(err)
	}
	if claims, _ := runs.NewStoreAt(home).List(); len(claims) != 0 {
		t.Fatalf("claim persisted while shared lock still held: %+v", claims)
	}
	// Another owner claims k1 before the lock is released; the gateway must
	// recheck and refuse rather than overwrite/steal it.
	cli := runs.RunRecord{AccountKey: "k1", PID: os.Getpid(), Owner: runs.OwnerCLI, SessionID: "cli-race"}
	if err := runs.NewStoreAt(home).Claim(cli); err != nil {
		t.Fatal(err)
	}
	lock.Release()
	err = <-done
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 503 {
		t.Fatalf("expected 503 after losing claim race, got %v", err)
	}
	claims, _ := runs.NewStoreAt(home).List()
	if len(claims) != 1 || claims[0].Owner != runs.OwnerCLI {
		t.Fatalf("gateway overwrote racing claim: %+v", claims)
	}
}

func TestScheduler_StaleCacheRefreshedBeforeAdmission(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	reset := schedFutureReset()
	var calls int32
	var lastForce []bool
	var mu sync.Mutex
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		atomic.AddInt32(&calls, 1)
		mu.Lock()
		lastForce = append(lastForce, force)
		mu.Unlock()
		return schedSnap(100, reset, time.Now().UTC()), nil
	}
	if err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	// Move the scheduler clock past the cache TTL; the existing session must
	// refresh before admission.
	s.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected stale cache refresh, calls=%d", calls)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lastForce) != 2 || lastForce[0] != true || lastForce[1] != false {
		t.Fatalf("expected new-session force read then stale refresh, got %v", lastForce)
	}
}
