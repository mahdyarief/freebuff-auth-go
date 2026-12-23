package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

const (
	schedReserveFreebucks = 5.0 // one hour at 1x
	schedDefaultWait      = 2 * time.Minute

	schedEnvURL   = "FREEBUFF_GATEWAY_UPSTREAM_URL"
	schedEnvKey   = "FREEBUFF_GATEWAY_UPSTREAM_KEY"
	schedEnvModel = "FREEBUFF_GATEWAY_MODEL"
)

type accountContextKey struct{}

// AccountFromContext returns the registry key of the account chosen for this
// request. It is empty outside the CLI scheduler or when no account is used.
func AccountFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	key, _ := ctx.Value(accountContextKey{}).(string)
	return key
}

type schedMode int

const (
	modeCLI schedMode = iota
	modeExternal
)

// Scheduler owns account selection, balance admission, session claims and
// in-flight reservations. It never holds its mutex or the shared
// .run-auto.lock during network I/O.
type Scheduler struct {
	home     string
	upstream ChatFunc
	mode     schedMode
	now      func() time.Time
	// nativeOnly pins --native to the operator's active account and the
	// freebuff-auto model. It never reads external provider env or switches
	// accounts to evade a queue or limit.
	nativeOnly bool
	nativeKey  string
	// nativePinned is true when the operator chose nativeKey explicitly
	// (PinNativeAccount) rather than inheriting state.Active; the registry's
	// active account may then legitimately differ from the pinned key.
	nativePinned bool
	// pendingModel holds only the id of an explicit native model the client
	// chose while no session was active. It is never persisted, never spent
	// on, and is cleared once a matching session or matching choice appears.
	// Guarded by mu.
	pendingModel string

	mu             sync.Mutex
	runtimes       map[string]*accountRuntime
	sessions       map[string]*gatewaySession // registry key -> one gateway session
	flights        map[string]*creditsFlight
	poolReserved   map[string]float64
	poolKeys       map[string]string
	queueDepth     int
	activeRequests int
	errorCount     int64
	latencyTotalMs int64
	latencyCount   int64
	lastBalanceErr map[string]string

	createMu   sync.Mutex // serializes same-process session claim creation
	stopCh     chan struct{}
	stopOnce   sync.Once
	extSlot    chan struct{}
	extModel   string
	extActive  int
	extQueued  int
	extErrors  int64
	extLatency int64
	extCalls   int64

	// Test seam: when set, replaces the HTTP credits read while keeping the
	// singleflight and admission rules identical.
	fetchHook func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error)
}

type accountRuntime struct {
	key         string
	alias       string
	account     registry.Account
	entry       credits.Entry
	freshness   string
	reason      string
	model       string
	available   bool
	unavailable string
	active      int
	queued      int
	errorCount  int64
	latencySum  int64
	latencyN    int64
	poolKey     string
}

type gatewaySession struct {
	id         string
	nativeID   string // server session id; never exposed in snapshots/logs
	accountKey string
	model      string
	state      string // working, idle, unknown, quarantined, expired
	expiresAt  time.Time
	claim      runs.RunRecord
	turn       chan struct{} // cap 1; a token means one turn owns the session
}

// postMarker records, for a single turn, whether a billable chat POST was
// attempted. The native adapter stores into it right before client.Do so a
// cancellation can be classified as pre-delivery (released) or ambiguous
// (quarantined, resolved only by an explicit restart).
type postMarker struct {
	attempted atomic.Bool
}

type postMarkerKey struct{}

func postMarkerFrom(ctx context.Context) *postMarker {
	if ctx == nil {
		return nil
	}
	m, _ := ctx.Value(postMarkerKey{}).(*postMarker)
	return m
}

type creditsFlight struct {
	done  chan struct{}
	force bool
	entry credits.Entry
	err   error
}

// NewScheduler creates the gateway scheduler for home. When an explicit
// external API-key upstream is configured it uses one isolated serialized slot
// with unknown session and Freebucks, never CLI accounts. Otherwise it uses the
// CLI account registry, shared ownership claims and fresh verified Freebucks.
func NewScheduler(home string, upstream ChatFunc) *Scheduler {
	if strings.TrimSpace(os.Getenv(schedEnvURL)) != "" && strings.TrimSpace(os.Getenv(schedEnvKey)) != "" {
		s := newBaseScheduler(home, upstream)
		s.mode = modeExternal
		s.extModel = strings.TrimSpace(os.Getenv(schedEnvModel))
		return s
	}
	return newCLIScheduler(home, upstream, false)
}

// NewNativeScheduler creates the CLI-account scheduler for the opt-in
// --native provider. It never selects the external API-key provider, pins the
// active account so errors cannot switch accounts, and accepts only
// freebuff-auto.
func NewNativeScheduler(home string, upstream ChatFunc) *Scheduler {
	return newCLIScheduler(home, upstream, true)
}

// PinNativeAccount makes a native scheduler act on one explicit account,
// including one that is not the registry's active account. It must be called
// before any other method and only when caller-side session admission is
// acceptable (the caller supplies its own consent); the scheduler then permits
// only that account and refuses a vanished one.
func (s *Scheduler) PinNativeAccount(key string) {
	if s == nil || !s.nativeOnly || key == "" {
		return
	}
	s.nativeKey = key
	s.nativePinned = true
}

func newBaseScheduler(home string, upstream ChatFunc) *Scheduler {
	return &Scheduler{
		home:           home,
		upstream:       upstream,
		now:            time.Now,
		runtimes:       map[string]*accountRuntime{},
		sessions:       map[string]*gatewaySession{},
		flights:        map[string]*creditsFlight{},
		poolReserved:   map[string]float64{},
		poolKeys:       map[string]string{},
		lastBalanceErr: map[string]string{},
		stopCh:         make(chan struct{}),
		extSlot:        make(chan struct{}, 1),
	}
}

func newCLIScheduler(home string, upstream ChatFunc, nativeOnly bool) *Scheduler {
	s := newBaseScheduler(home, upstream)
	s.mode = modeCLI
	s.nativeOnly = nativeOnly
	if nativeOnly {
		if state, err := s.loadState(); err == nil {
			if state.Active != "" {
				s.nativeKey = state.Active
			} else if len(state.Accounts) == 1 {
				s.nativeKey = state.Accounts[0].Key
			}
		}
	}
	s.preloadAccounts()
	s.recoverClaims()
	return s
}

func (s *Scheduler) store() *runs.Store {
	if s.home == "" {
		return runs.NewStore()
	}
	return runs.NewStoreAt(s.home)
}

func (s *Scheduler) manager() *registry.Manager {
	return &registry.Manager{Root: s.home, OriginalDir: s.home}
}

func (s *Scheduler) loadState() (registry.State, error) {
	if s.home == "" {
		return registry.State{}, errors.New("gateway: auth home is not set")
	}
	return s.manager().List()
}

// opaqueAlias returns a stable non-identifying label for an account. The
// caller-provided alias is used only when it carries no e-mail-like identity;
// otherwise a numbered label is generated.
func opaqueAlias(acc registry.Account, index int) string {
	a := strings.TrimSpace(acc.Alias)
	if a != "" && !strings.Contains(a, "@") && a != acc.UserID && a != acc.Email && len(a) <= 64 {
		clean := registry.Sanitize(a)
		if clean != "" {
			return clean
		}
	}
	return fmt.Sprintf("account-%d", index+1)
}

func (s *Scheduler) preloadAccounts() {
	state, err := s.loadState()
	if err != nil {
		return
	}
	cache := credits.NewCache(s.home)
	cfg, _ := config.Load(s.home)
	ttl := credits.DefaultTTL
	if cfg != nil {
		ttl = time.Duration(cfg.CreditsTTLSeconds()) * time.Second
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for i, acc := range state.Accounts {
		seen[acc.Key] = true
		rt := s.runtimeLocked(acc.Key)
		rt.account = acc
		rt.alias = opaqueAlias(acc, i)
		rt.available = true
		rt.unavailable = ""
		if entry, found, _ := cache.Get(acc.Key, ttl); found {
			rt.entry = entry
			rt.freshness, rt.reason = s.freshnessOf(entry, ttl, now)
		} else if rt.freshness == "" {
			rt.freshness, rt.reason = "unknown", "not_fetched"
		}
	}
	for key := range s.runtimes {
		if !seen[key] {
			delete(s.runtimes, key)
		}
	}
}

func (s *Scheduler) runtimeLocked(key string) *accountRuntime {
	rt := s.runtimes[key]
	if rt == nil {
		rt = &accountRuntime{key: key, available: true}
		s.runtimes[key] = rt
	}
	return rt
}

func (s *Scheduler) freshnessOf(entry credits.Entry, ttl time.Duration, now time.Time) (string, string) {
	if entry.Status == "" && entry.Snapshot == nil {
		return "unknown", "not_fetched"
	}
	switch entry.Status {
	case credits.StatusAuth:
		return "auth", "token_rejected"
	case credits.StatusOK:
		if s.snapshotUsable(entry, ttl, now) {
			return "fresh", "fresh_server_read"
		}
		if entry.Snapshot != nil && entry.Snapshot.Daily != nil {
			if t, err := time.Parse(time.RFC3339Nano, entry.Snapshot.Daily.ResetAt); err == nil {
				if t.After(entry.Snapshot.FetchedAt) && !t.After(now) {
					return "stale", "daily_reset"
				}
			}
		}
		return "stale", "cache_expired"
	case credits.StatusStale:
		return "stale", "cached"
	default:
		return string(entry.Status), "unverified"
	}
}

// recoverClaims reconciles persisted claims once at startup under the shared
// ownership lock. Proven stale claims (dead process or expired) are released
// once. Live claims that are not verified idle sessions owned by this process
// are never mutated; they only block admission for their account.
func (s *Scheduler) recoverClaims() {
	if s.mode != modeCLI {
		return
	}
	store := s.store()
	if s.home != "" {
		if err := os.MkdirAll(s.home, 0o700); err != nil {
			return
		}
	}
	lock, err := registry.Lock(filepath.Join(s.home, ".run-auto.lock"))
	if err != nil {
		return
	}
	defer lock.Release()

	_, _ = store.Reconcile() // releases dead-pid claims once
	claims, err := store.List()
	if err != nil {
		return
	}
	state, _ := s.loadState()
	accountExists := map[string]bool{}
	for _, a := range state.Accounts {
		accountExists[a.Key] = true
	}
	now := s.now()
	myPID := os.Getpid()
	adopt := map[string]runs.RunRecord{}
	blocked := map[string]string{}
	for _, c := range claims {
		if c.Owner != runs.OwnerGateway {
			blocked[c.AccountKey] = "externally_owned"
			continue
		}
		if c.State == runs.Quarantined || c.State == runs.StateUnknown {
			blocked[c.AccountKey] = "quarantined"
			continue
		}
		if !accountExists[c.AccountKey] {
			// Keep the file intact: it is not proven stale and we must not
			// rewrite a claim we do not own.
			continue
		}
		if c.PID != myPID {
			// Live foreign claim: leave the file untouched and fail closed.
			blocked[c.AccountKey] = "claim_uncertain"
			continue
		}
		if s.claimExpired(c, now) {
			// Expired claims are proven stale and released once under the lock.
			_ = store.Release(c)
			continue
		}
		if c.SessionID == "" || c.State != runs.StateIdle || adopt[c.AccountKey].SessionID != "" {
			blocked[c.AccountKey] = "claim_uncertain"
			continue
		}
		adopt[c.AccountKey] = c
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for key, reason := range blocked {
		if rt := s.runtimes[key]; rt != nil {
			rt.available = false
			rt.unavailable = reason
		}
	}
	for key, c := range adopt {
		model := c.Model
		if model == "" {
			model = gatewayAutoModel
		}
		sess := &gatewaySession{
			id:         c.SessionID,
			accountKey: c.AccountKey,
			model:      model,
			state:      runs.StateIdle,
			expiresAt:  parseClaimTime(c.ExpiresAt),
			claim:      c,
			turn:       make(chan struct{}, 1),
		}
		s.sessions[key] = sess
		if rt := s.runtimeLocked(key); rt != nil {
			rt.model = model
		}
	}
}

func parseClaimTime(v string) time.Time {
	if v == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t
	}
	t, _ := time.Parse(time.RFC3339, v)
	return t
}

func (s *Scheduler) claimExpired(c runs.RunRecord, now time.Time) bool {
	exp := parseClaimTime(c.ExpiresAt)
	return !exp.IsZero() && !now.Before(exp)
}

// Chat is the ChatFunc passed to the HTTP handler. It routes either to the
// isolated external API-key slot or through the CLI account scheduler.
func (s *Scheduler) Chat(ctx context.Context, body []byte, emit func([]byte) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if emit == nil {
		return &APIError{Status: 500, Code: "internal_error"}
	}
	if s.mode == modeExternal {
		return s.chatExternal(ctx, body, emit)
	}
	return s.chatCLI(ctx, body, emit)
}

// StopAdmissions stops accepting new requests and wakes queued waiters so
// shutdown can drain active work to a finite deadline.
func (s *Scheduler) StopAdmissions() {
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
}

// ReleaseIdleClaims releases only the claims this process owns and that are
// idle, on drain. Working or uncertain claims are left in place so the next
// start can reconcile them explicitly instead of silently dropping live work.
func (s *Scheduler) ReleaseIdleClaims() {
	if s.mode != modeCLI {
		return
	}
	var release []runs.RunRecord
	s.mu.Lock()
	for key, sess := range s.sessions {
		if sess.state == runs.StateIdle {
			release = append(release, sess.claim)
			delete(s.sessions, key)
		}
	}
	s.mu.Unlock()
	store := s.store()
	for _, rec := range release {
		_ = store.Release(rec)
	}
}

func (s *Scheduler) admissionsStopped() bool {
	select {
	case <-s.stopCh:
		return true
	default:
		return false
	}
}

func (s *Scheduler) chatExternal(ctx context.Context, body []byte, emit func([]byte) error) error {
	if s.admissionsStopped() {
		return &APIError{Status: 503, Code: "shutting_down"}
	}
	// Queue while another external request holds the single serialized slot.
	s.mu.Lock()
	s.extQueued++
	s.mu.Unlock()
	select {
	case s.extSlot <- struct{}{}:
	case <-s.stopCh:
		s.mu.Lock()
		s.extQueued--
		s.mu.Unlock()
		return &APIError{Status: 503, Code: "shutting_down"}
	case <-ctx.Done():
		s.mu.Lock()
		s.extQueued--
		s.mu.Unlock()
		return &APIError{Status: 503, Code: "request_cancelled"}
	}
	s.mu.Lock()
	s.extQueued--
	s.extActive++
	s.mu.Unlock()
	defer func() {
		<-s.extSlot
		s.mu.Lock()
		s.extActive--
		s.mu.Unlock()
	}()

	start := time.Now()
	err := s.runUpstreamOnce(ctx, body, nil, emit, false)
	if err != nil {
		s.mu.Lock()
		s.extErrors++
		s.extLatency += time.Since(start).Milliseconds()
		s.extCalls++
		s.mu.Unlock()
		return mapUpstreamError(err, ctx)
	}
	s.mu.Lock()
	s.extLatency += time.Since(start).Milliseconds()
	s.extCalls++
	s.mu.Unlock()
	return nil
}

// runUpstreamOnce calls upstream exactly once. There are no automatic retries:
// a 5xx, auth failure, expiry or ambiguous delivery is never replayed.
func (s *Scheduler) runUpstreamOnce(ctx context.Context, body []byte, sess *gatewaySession, emit func([]byte) error, _ bool) error {
	emitted := false
	callCtx, cancel := context.WithCancel(ctx)
	err := s.upstreamCall(callCtx, body, func(chunk []byte) error {
		if sess != nil && !sess.expiresAt.IsZero() && !s.now().Before(sess.expiresAt) {
			cancel()
			return &APIError{Status: 503, Code: "session_expired"}
		}
		emitted = true
		if e := emit(chunk); e != nil {
			cancel()
			return &APIError{Status: 503, Code: "stream_interrupted"}
		}
		return nil
	})
	cancel()
	if err == nil {
		return nil
	}
	if emitted {
		return &APIError{Status: 503, Code: "stream_interrupted"}
	}
	return mapUpstreamError(err, ctx)
}

func (s *Scheduler) upstreamCall(ctx context.Context, body []byte, emit func([]byte) error) error {
	if s.upstream == nil {
		return &APIError{Status: 503, Code: "upstream_unavailable"}
	}
	return s.upstream(ctx, body, emit)
}

func mapUpstreamError(err error, ctx context.Context) *APIError {
	if err == nil {
		return nil
	}
	var ae *APIError
	if errors.As(err, &ae) && ae != nil {
		cp := *ae
		if cp.Status == 0 {
			cp.Status = 503
		}
		if cp.RetryAfter != "" {
			if cp.Status == 429 || cp.Status == 428 {
				cp.RetryAfter = schedulerValidRetryAfter(cp.RetryAfter)
			} else {
				// 503/other errors never carry a fabricated Retry-After.
				cp.RetryAfter = ""
			}
		}
		if cp.Code == "" {
			cp.Code = defaultErrorCode(cp.Status)
		}
		return &cp
	}
	if ctx != nil && ctx.Err() != nil {
		return &APIError{Status: 503, Code: "request_cancelled"}
	}
	return &APIError{Status: 503, Code: "upstream_unavailable"}
}

func defaultErrorCode(status int) string {
	switch status {
	case 400:
		return "invalid_request"
	case 402:
		return "insufficient_balance"
	case 429:
		return "rate_limit_exceeded"
	case 503:
		return "upstream_unavailable"
	default:
		return "upstream_error"
	}
}

func schedulerValidRetryAfter(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 64 {
		return ""
	}
	digits := true
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			digits = false
			break
		}
	}
	if digits {
		return v
	}
	if _, err := time.Parse(time.RFC1123, v); err == nil {
		return v
	}
	if _, err := time.Parse(time.RFC850, v); err == nil {
		return v
	}
	if _, err := time.Parse(time.ANSIC, v); err == nil {
		return v
	}
	return ""
}

func parseRequestModel(body []byte) (string, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
		return "", &APIError{Status: 400, Code: "invalid_request"}
	}
	raw, ok := obj["model"]
	if !ok || len(raw) == 0 {
		return gatewayAutoModel, nil
	}
	var model string
	if err := json.Unmarshal(raw, &model); err != nil {
		return "", &APIError{Status: 400, Code: "invalid_request"}
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return gatewayAutoModel, nil
	}
	return model, nil
}

func reserveForModel(model string) float64 {
	r := schedReserveFreebucks
	lower := strings.ToLower(model)
	if strings.Contains(lower, "3x") {
		r *= 3
	}
	return r
}

// Snapshot builds the operator status map without any network request or
// secret/payload content. It is safe to call while Chat is running.
func (s *Scheduler) Snapshot() map[string]any {
	if s.mode == modeExternal {
		return s.snapshotExternal()
	}
	return s.snapshotCLI()
}

func (s *Scheduler) snapshotExternal() map[string]any {
	s.mu.Lock()
	queued := s.extQueued
	active := s.extActive
	errs := s.extErrors
	latency := int64(0)
	if s.extCalls > 0 {
		latency = s.extLatency / s.extCalls
	}
	calls := s.extCalls
	model := s.extModel
	s.mu.Unlock()
	if model == "" {
		model = "unknown"
	}
	alias := "external"
	aliasObj := map[string]any{
		"alias":                       alias,
		"available":                   true,
		"model":                       model,
		"session_remaining":           "unknown",
		"cache_ttl_remaining":         "unknown",
		"cache_ttl_remaining_seconds": 0,
		"spendable_estimate":          "unknown",
		"daily_reset":                 "unknown",
		"token_expiry":                "unknown",
		"freshness":                   "external_api_key",
		"reason":                      "configured external provider; CLI accounts and Freebucks are not used",
		"queue_depth":                 queued,
		"active_requests":             active,
		"error_count":                 errs,
		"latency_ms":                  latency,
		"latency_count":               calls,
	}
	return map[string]any{
		"ok":              true,
		"generated_at":    s.now().UTC().Format(time.RFC3339),
		"mode":            "external",
		"queue_depth":     queued,
		"active_requests": active,
		"error_count":     errs,
		"latency_ms":      latency,
		"aliases": map[string]any{
			alias: aliasObj,
		},
	}
}

func (s *Scheduler) snapshotCLI() map[string]any {
	state, err := s.loadState()
	if err == nil {
		s.syncRuntimesFromState(state)
	}
	cfg, _ := config.Load(s.home)
	ttl := credits.DefaultTTL
	if cfg != nil {
		ttl = time.Duration(cfg.CreditsTTLSeconds()) * time.Second
	}
	now := s.now()

	// Compute pool keys outside the mutex (reading a token/device file).
	s.mu.Lock()
	poolKeys := make(map[string]string, len(s.runtimes))
	for key, rt := range s.runtimes {
		if rt.account.Key != "" {
			if k := s.poolKeys[rt.account.Key]; k != "" {
				poolKeys[key] = k
			} else {
				poolKeys[key] = ""
			}
		}
	}
	s.mu.Unlock()
	for key, pk := range poolKeys {
		if pk != "" {
			continue
		}
		s.mu.Lock()
		acc := registry.Account{}
		if rt := s.runtimes[key]; rt != nil {
			acc = rt.account
		}
		s.mu.Unlock()
		if acc.Key != "" {
			poolKeys[key] = s.poolKeyFor(acc)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	aliases := map[string]any{}
	totalQueue, totalActive := 0, 0
	totalErrors := int64(0)
	var latencyTotal, latencyCount int64
	poolSeen := map[string]int{}

	// Deterministic order by registry order (runtimes hold alias assigned in
	// loadState order); sort aliases for stable output.
	keys := make([]string, 0, len(s.runtimes))
	for k := range s.runtimes {
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		return s.runtimes[keys[i]].alias < s.runtimes[keys[j]].alias
	})

	for _, key := range keys {
		rt := s.runtimes[key]
		if rt.account.Key == "" {
			continue
		}
		// Keep an opaque, unique alias key.
		alias := rt.alias
		if alias == "" {
			alias = "account"
		}
		baseAlias := alias
		for n := 2; ; n++ {
			if _, exists := aliases[alias]; !exists {
				break
			}
			alias = fmt.Sprintf("%s-%d", baseAlias, n)
		}

		poolKey := poolKeys[key]
		if poolKey == "" {
			poolKey = s.poolKeys[key]
		}
		poolSeen[poolKey]++
		reserved := s.poolReserved[poolKey]

		freshness, reason := rt.freshness, rt.reason
		if freshness == "" {
			freshness, reason = s.freshnessOf(rt.entry, ttl, now)
		}
		if rt.unavailable == "quarantined" && reason == "" {
			reason = "quarantined"
		}

		spendable := any("unknown")
		hours := any("unknown")
		var cacheTTL any = "unknown"
		var cacheTTLSec any = 0
		if entry := rt.entry; entry.Snapshot != nil {
			if total, ok := entry.Snapshot.Total(); ok {
				remaining := total - reserved
				if remaining < 0 {
					remaining = 0
				}
				spendable = remaining
				hours = remaining / float64(credits.FreebucksPerHour)
			}
			if !entry.Snapshot.FetchedAt.IsZero() {
				left := ttl - now.Sub(entry.Snapshot.FetchedAt)
				if left < 0 {
					left = 0
				}
				cacheTTL = left.Round(time.Second).String()
				cacheTTLSec = int64(left / time.Second)
			}
		}

		sessionRemaining := "unknown"
		model := rt.model
		if sess := s.sessions[key]; sess != nil {
			if sess.model != "" {
				model = sess.model
			}
			if !sess.expiresAt.IsZero() {
				d := sess.expiresAt.Sub(now)
				if d <= 0 {
					sessionRemaining = "expired"
				} else {
					sessionRemaining = d.Round(time.Second).String()
				}
			}
		}
		if model == "" {
			model = "unknown"
		}

		dailyReset := "unknown"
		if rt.entry.Snapshot != nil && rt.entry.Snapshot.Daily != nil && rt.entry.Snapshot.Daily.ResetAt != "" {
			dailyReset = rt.entry.Snapshot.Daily.ResetAt
		}

		queue := rt.queued
		if sess := s.sessions[key]; sess != nil {
			// queued is tracked under rt.queued as well
		}
		latency := int64(0)
		if rt.latencyN > 0 {
			latency = rt.latencySum / rt.latencyN
		}

		obj := map[string]any{
			"alias":                       alias,
			"available":                   rt.available && rt.unavailable == "",
			"model":                       model,
			"session_remaining":           sessionRemaining,
			"cache_ttl_remaining":         cacheTTL,
			"cache_ttl_remaining_seconds": cacheTTLSec,
			"spendable_estimate":          spendable,
			"hours_estimate":              hours,
			"daily_reset":                 dailyReset,
			"token_expiry":                "unknown",
			"freshness":                   freshness,
			"reason":                      reason,
			"queue_depth":                 queue,
			"active_requests":             rt.active,
			"error_count":                 rt.errorCount,
			"latency_ms":                  latency,
			"latency_count":               rt.latencyN,
			"pooled":                      poolSeen[poolKey] > 1,
		}
		if rt.unavailable != "" {
			obj["unavailable_reason"] = rt.unavailable
		}
		aliases[alias] = obj
		totalQueue += queue
		totalActive += rt.active
		totalErrors += rt.errorCount
		latencyTotal += rt.latencySum
		latencyCount += rt.latencyN
	}
	avgLatency := int64(0)
	if latencyCount > 0 {
		avgLatency = latencyTotal / latencyCount
	}
	return map[string]any{
		"ok":              true,
		"generated_at":    now.UTC().Format(time.RFC3339),
		"mode":            "cli",
		"queue_depth":     totalQueue + s.queueDepth,
		"active_requests": totalActive + s.activeRequests,
		"error_count":     totalErrors + s.errorCount,
		"latency_ms":      avgLatency,
		"aliases":         aliases,
		"pending_model":   s.pendingModel,
	}
}

func (s *Scheduler) syncRuntimesFromState(state registry.State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	for i, acc := range state.Accounts {
		seen[acc.Key] = true
		rt := s.runtimeLocked(acc.Key)
		rt.account = acc
		rt.alias = opaqueAlias(acc, i)
		if rt.freshness == "" {
			rt.freshness, rt.reason = "unknown", "not_fetched"
		}
	}
	for key := range s.runtimes {
		if !seen[key] {
			delete(s.runtimes, key)
		}
	}
}

func (s *Scheduler) poolKeyFor(acc registry.Account) string {
	if acc.Key == "" {
		return ""
	}
	s.mu.Lock()
	if k := s.poolKeys[acc.Key]; k != "" {
		s.mu.Unlock()
		return k
	}
	s.mu.Unlock()
	key := computePoolKey(acc)
	s.mu.Lock()
	s.poolKeys[acc.Key] = key
	s.mu.Unlock()
	return key
}

// computePoolKey groups accounts that may share one device allowance: the
// same stored login token or the same device-key identity. The raw token or
// key never leaves this function.
func computePoolKey(acc registry.Account) string {
	if tok, ok := registry.ReadToken(acc.ConfigDir); ok && tok != "" {
		h := sha256.Sum256([]byte("token\x00" + tok))
		return "pool-tok-" + hex.EncodeToString(h[:8])
	}
	if acc.ConfigDir != "" {
		if data, err := os.ReadFile(filepath.Join(acc.ConfigDir, "device-key.json")); err == nil && len(data) > 0 {
			h := sha256.Sum256(append([]byte("device\x00"), data...))
			return "pool-dev-" + hex.EncodeToString(h[:8])
		}
	}
	return "pool-acct-" + acc.Key
}
