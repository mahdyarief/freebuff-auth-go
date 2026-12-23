package gateway

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

type reservation struct {
	once sync.Once
	s    *Scheduler
	pool string
	amt  float64
}

func (r *reservation) release() {
	if r == nil {
		return
	}
	r.once.Do(func() {
		r.s.mu.Lock()
		n := r.s.poolReserved[r.pool] - r.amt
		if n < 0 {
			n = 0
		}
		if n == 0 {
			delete(r.s.poolReserved, r.pool)
		} else {
			r.s.poolReserved[r.pool] = n
		}
		r.s.mu.Unlock()
	})
}

func (s *Scheduler) chatCLI(ctx context.Context, body []byte, emit func([]byte) error) error {
	wallStart := time.Now()
	if s.admissionsStopped() {
		s.notePreAccountError()
		return &APIError{Status: 503, Code: "shutting_down"}
	}
	model, apiErr := parseRequestModel(body)
	if apiErr != nil {
		s.notePreAccountError()
		return apiErr
	}
	if s.nativeOnly && model != gatewayAutoModel && !httpValidModelName(model) {
		s.notePreAccountError()
		return &APIError{Status: 400, Code: "invalid_request"}
	}

	for attempt := 0; attempt < 4; attempt++ {
		if s.admissionsStopped() {
			s.notePreAccountError()
			return &APIError{Status: 503, Code: "shutting_down"}
		}
		if s.store().HasUncertainClaims() {
			s.notePreAccountError()
			return &APIError{Status: 503, Code: "claim_unverified"}
		}
		state, err := s.loadState()
		if err != nil {
			s.notePreAccountError()
			return &APIError{Status: 503, Code: "registry_unavailable"}
		}
		if s.nativeOnly {
			if apiErr := s.checkNativeState(state); apiErr != nil {
				s.notePreAccountError()
				return apiErr
			}
			if err := checkDirectFreebuff(); err != nil {
				s.notePreAccountError()
				return &APIError{Status: 503, Code: "session_busy"}
			}
		}
		s.syncRuntimesFromState(state)
		if len(state.Accounts) == 0 {
			s.notePreAccountError()
			return &APIError{Status: 503, Code: "no_accounts"}
		}
		claims, listErr := s.store().List()
		if listErr != nil {
			s.notePreAccountError()
			return &APIError{Status: 503, Code: "claim_unavailable"}
		}
		s.pruneSessions(state, claims)

		if s.nativeOnly {
			// Resolve the explicit or pending native choice before any claim
			// or spend: an explicit model must exactly match the active
			// session, never select another account or session.
			selectModel, apiErr := s.nativeSelection(ctx, model)
			if apiErr != nil {
				s.notePreAccountError()
				return apiErr
			}
			if selectModel != "" {
				if selectModel != model {
					rewritten, rerr := withRequestModel(body, selectModel)
					if rerr != nil {
						s.notePreAccountError()
						return &APIError{Status: 400, Code: "invalid_request"}
					}
					body = rewritten
				}
				model = selectModel
			}
		}

		sess, existingErr := s.findExistingSession(state, claims, model)
		if existingErr != nil {
			s.notePreAccountError()
			return existingErr
		}
		if sess != nil {
			return s.executeSession(ctx, sess, body, emit, wallStart)
		}

		sess, createErr := s.createSession(ctx, state, model)
		if createErr != nil {
			if createErr.Code == "retry_selection" {
				continue
			}
			s.notePreAccountError()
			return createErr
		}
		return s.executeSession(ctx, sess, body, emit, wallStart)
	}
	s.notePreAccountError()
	return &APIError{Status: 503, Code: "no_session_available"}
}

// nativeSelection resolves an explicit native model or a held pending choice
// before any claim or spend. Only catalog-listed open models are accepted, and
// an explicit model must exactly match the active session's actual model;
// otherwise the request is refused instead of switching accounts or sessions.
// With no active session a valid explicit model proceeds to claim and admit
// only when an operator consent callback is attached; otherwise it is held in
// memory as pending_model and the caller is told to start a session. The
// returned model is the one the request should run; empty means keep the
// requested model.
func (s *Scheduler) nativeSelection(ctx context.Context, model string) (string, *APIError) {
	s.mu.Lock()
	pending := s.pendingModel
	s.mu.Unlock()

	if model == gatewayAutoModel && pending == "" {
		return "", nil
	}
	models, active, err := s.nativeModels(ctx)

	if model == gatewayAutoModel {
		// A held pending choice only gates the next auto request until a
		// matching session is observed.
		if active != "" {
			if active != pending {
				return "", &APIError{Status: 400, Code: "model_mismatch"}
			}
			s.mu.Lock()
			if s.pendingModel == pending {
				s.pendingModel = ""
			}
			s.mu.Unlock()
			return active, nil
		}
		if apiErr := nativeNoActiveError(err); apiErr != nil {
			return "", apiErr
		}
		// A held pending model with no active session may proceed to decide
		// only when the operator consented; hand it back so the caller admits
		// exactly that model. Otherwise keep refusing.
		if pending != "" && HasSessionConsent(ctx) {
			return pending, nil
		}
		return "", &APIError{Status: 409, Code: "session_start_required"}
	}

	// Explicit native model: listed in the open catalog or exactly the
	// active session's model.
	listed := false
	if _, ok := models[model]; ok {
		listed = true
	}
	if active != "" {
		if model != active {
			return "", &APIError{Status: 400, Code: "model_mismatch"}
		}
		s.mu.Lock()
		s.pendingModel = ""
		s.mu.Unlock()
		return active, nil
	}
	if apiErr := nativeNoActiveError(err); apiErr != nil {
		return "", apiErr
	}
	if !listed {
		if models == nil {
			return "", &APIError{Status: 503, Code: "catalog_unavailable"}
		}
		return "", &APIError{Status: 400, Code: "model_not_allowed"}
	}
	// A valid, listed explicit model with no active session proceeds to claim
	// and admit a session for exactly this model only with an operator consent
	// callback; without one it is held as pending and refused so nothing is
	// started automatically.
	s.mu.Lock()
	if HasSessionConsent(ctx) {
		s.pendingModel = ""
		s.mu.Unlock()
		return model, nil
	}
	s.pendingModel = model
	s.mu.Unlock()
	return "", &APIError{Status: 409, Code: "session_start_required"}
}

// nativeNoActiveError returns nil only when the native probe confirmed there
// is no active session, and the fail-closed error otherwise.
func nativeNoActiveError(err error) *APIError {
	var ae *APIError
	if errors.As(err, &ae) && ae != nil && ae.Code == "no_active_session" {
		return nil
	}
	if errors.As(err, &ae) && ae != nil {
		return ae
	}
	return &APIError{Status: 503, Code: "session_uncertain"}
}

func (s *Scheduler) checkNativeState(state registry.State) *APIError {
	if len(state.Accounts) == 0 {
		return &APIError{Status: 503, Code: "no_accounts"}
	}
	if s.nativeKey == "" {
		return &APIError{Status: 503, Code: "no_active_account"}
	}
	if !s.nativePinned && state.Active != "" && state.Active != s.nativeKey {
		return &APIError{Status: 503, Code: "native_account_changed"}
	}
	for _, acc := range state.Accounts {
		if acc.Key == s.nativeKey {
			return nil
		}
	}
	return &APIError{Status: 503, Code: "no_active_account"}
}

func (s *Scheduler) nativeAccountAllowed(key string) bool {
	return !s.nativeOnly || (s.nativeKey != "" && key == s.nativeKey)
}

func (s *Scheduler) notePreAccountError() {
	s.mu.Lock()
	s.errorCount++
	s.mu.Unlock()
}

func claimConflict(sess *gatewaySession, claims []runs.RunRecord) bool {
	for _, c := range claims {
		if c.AccountKey != sess.accountKey {
			continue
		}
		if c.PID == os.Getpid() && c.SessionID == sess.id &&
			(c.Owner == runs.OwnerGateway || c.Owner == runs.OwnerCLI) {
			continue
		}
		return true
	}
	return false
}

// pruneSessions expires sessions whose real expiry passed, drops sessions for
// removed accounts, and separates them from claims that now belong elsewhere.
func (s *Scheduler) pruneSessions(state registry.State, claims []runs.RunRecord) {
	known := map[string]bool{}
	for _, a := range state.Accounts {
		known[a.Key] = true
	}
	now := s.now()

	s.mu.Lock()
	var expired, conflicted []*gatewaySession
	var removed []*gatewaySession
	conflictKeys := map[string]bool{}
	for key, c := range claims {
		_ = key
		if c.Owner != runs.OwnerGateway {
			if sess := s.sessions[c.AccountKey]; sess != nil && c.SessionID != sess.id {
				conflictKeys[c.AccountKey] = true
			}
		}
	}
	for key, sess := range s.sessions {
		if !known[key] {
			removed = append(removed, sess)
			delete(s.sessions, key)
			continue
		}
		if !sess.expiresAt.IsZero() && !now.Before(sess.expiresAt) {
			expired = append(expired, sess)
			delete(s.sessions, key)
			continue
		}
		if claimConflict(sess, claims) || conflictKeys[key] {
			conflicted = append(conflicted, sess)
			delete(s.sessions, key)
		}
	}
	s.mu.Unlock()

	for _, sess := range removed {
		_ = s.store().Release(sess.claim)
	}
	for _, sess := range expired {
		sess.state = runs.StateExpired
		_ = s.store().Release(sess.claim)
		s.mu.Lock()
		if rt := s.runtimes[sess.accountKey]; rt != nil {
			rt.available = true
			rt.unavailable = ""
		}
		s.mu.Unlock()
	}
	for _, sess := range conflicted {
		s.quarantineSession(sess, "externally_owned")
	}
}

func (s *Scheduler) findExistingSession(state registry.State, claims []runs.RunRecord, model string) (*gatewaySession, *APIError) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var all []*gatewaySession
	for _, acc := range state.Accounts {
		if !s.nativeAccountAllowed(acc.Key) {
			continue
		}
		if sess := s.sessions[acc.Key]; sess != nil {
			if !claimConflict(sess, claims) {
				all = append(all, sess)
			}
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	var compatible []*gatewaySession
	for _, sess := range all {
		if model == gatewayAutoModel || sess.model == model {
			compatible = append(compatible, sess)
		}
	}
	if len(compatible) == 0 {
		// Keep the locked model and session intact; reject before spend.
		return nil, &APIError{Status: 400, Code: "model_mismatch"}
	}
	// Reuse first: prefer an idle gateway-owned session.
	for _, sess := range compatible {
		if sess.state == runs.StateIdle && len(sess.turn) == 0 {
			return sess, nil
		}
	}
	return compatible[0], nil
}

type sessionCandidate struct {
	acc   registry.Account
	entry credits.Entry
	reset time.Time
	total float64
	index int
}

func (s *Scheduler) createSession(ctx context.Context, state registry.State, model string) (*gatewaySession, *APIError) {
	claims, listErr := s.store().List()
	if listErr != nil {
		return nil, &APIError{Status: 503, Code: "claim_unavailable"}
	}
	claimed := map[string]bool{}
	for _, c := range claims {
		claimed[c.AccountKey] = true
	}
	s.mu.Lock()
	for key := range s.sessions {
		claimed[key] = true
	}
	s.mu.Unlock()

	var candidates []registry.Account
	for _, acc := range state.Accounts {
		if !s.nativeAccountAllowed(acc.Key) {
			continue
		}
		if !claimed[acc.Key] {
			candidates = append(candidates, acc)
		}
	}
	if len(candidates) == 0 {
		return nil, &APIError{Status: 503, Code: "no_session_available"}
	}

	var eligible []sessionCandidate
	sawInsufficient := false
	sawUnverifiable := false
	reserve := reserveForModel(model)
	for i, acc := range candidates {
		entry, err := s.fetchCredits(ctx, acc, true) // fresh verified read for a new billable session
		if err != nil {
			if ctx != nil && ctx.Err() != nil {
				return nil, &APIError{Status: 503, Code: "request_cancelled"}
			}
			sawUnverifiable = true
			continue
		}
		snap := entry.Snapshot
		if entry.Status != credits.StatusOK || snap == nil || !snap.Available || snap.FetchedAt.IsZero() {
			sawUnverifiable = true
			continue
		}
		total, ok := snap.Total()
		if snap.QuotaExempt {
			total, ok = 1e18, true
		}
		if !ok {
			sawUnverifiable = true
			continue
		}
		if total < reserve {
			sawInsufficient = true
			continue
		}
		var reset time.Time
		if snap.Daily != nil && snap.Daily.ResetAt != "" {
			if t, perr := time.Parse(time.RFC3339Nano, snap.Daily.ResetAt); perr == nil {
				reset = t
			}
		}
		eligible = append(eligible, sessionCandidate{acc: acc, entry: entry, reset: reset, total: total, index: i})
	}
	if len(eligible) == 0 {
		if sawInsufficient && !sawUnverifiable {
			return nil, &APIError{Status: 402, Code: "insufficient_balance"}
		}
		if sawUnverifiable {
			return nil, &APIError{Status: 503, Code: "balance_unavailable"}
		}
		return nil, &APIError{Status: 402, Code: "insufficient_balance"}
	}
	sort.SliceStable(eligible, func(i, j int) bool {
		ri, rj := eligible[i].reset, eligible[j].reset
		if ri.IsZero() != rj.IsZero() {
			return !ri.IsZero()
		}
		if !ri.Equal(rj) {
			return ri.Before(rj)
		}
		if eligible[i].total != eligible[j].total {
			return eligible[i].total > eligible[j].total
		}
		return eligible[i].index < eligible[j].index
	})

	sess, apiErr := s.claimNewSession(ctx, eligible[0].acc, model, eligible[0].entry)
	if apiErr != nil {
		return nil, apiErr
	}
	return sess, nil
}

func (s *Scheduler) claimNewSession(ctx context.Context, acc registry.Account, model string, entry credits.Entry) (*gatewaySession, *APIError) {
	s.createMu.Lock()
	defer s.createMu.Unlock()

	s.mu.Lock()
	if s.sessions[acc.Key] != nil {
		s.mu.Unlock()
		return nil, &APIError{Status: 503, Code: "retry_selection"}
	}
	s.mu.Unlock()

	if err := os.MkdirAll(s.home, 0o700); err != nil {
		return nil, &APIError{Status: 503, Code: "claim_unavailable"}
	}
	lock, err := registry.Lock(filepath.Join(s.home, ".run-auto.lock"))
	if err != nil {
		return nil, &APIError{Status: 503, Code: "claim_unavailable"}
	}
	released := false
	releaseLock := func() {
		if !released {
			released = true
			lock.Release()
		}
	}
	defer releaseLock()

	// Recheck availability under the shared ownership lock, and persist the
	// claim before releasing it.
	st, err := s.loadState()
	if err != nil {
		return nil, &APIError{Status: 503, Code: "registry_unavailable"}
	}
	var accNow *registry.Account
	for i := range st.Accounts {
		if st.Accounts[i].Key == acc.Key {
			a := st.Accounts[i]
			accNow = &a
			break
		}
	}
	if accNow == nil {
		return nil, &APIError{Status: 503, Code: "retry_selection"}
	}
	claims, err := s.store().List()
	if err != nil {
		return nil, &APIError{Status: 503, Code: "claim_unavailable"}
	}
	for _, c := range claims {
		if c.AccountKey == acc.Key {
			return nil, &APIError{Status: 503, Code: "retry_selection"}
		}
	}
	// Revalidate the fresh verified balance under the claim before committing.
	if entry.Status != credits.StatusOK || entry.Snapshot == nil || !entry.Snapshot.Available || entry.Snapshot.FetchedAt.IsZero() {
		return nil, &APIError{Status: 503, Code: "balance_unavailable"}
	}
	if total, ok := entry.Snapshot.Total(); !entry.Snapshot.QuotaExempt && (!ok || total < reserveForModel(model)) {
		return nil, &APIError{Status: 402, Code: "insufficient_balance"}
	}

	cwd, _ := os.Getwd()
	rec := runs.RunRecord{
		AccountKey: acc.Key,
		PID:        os.Getpid(),
		StartedAt:  s.now().UTC().Format(time.RFC3339),
		CWD:        cwd,
		Owner:      runs.OwnerGateway,
		SessionID:  runs.NewSessionID(),
		Model:      model,
		State:      runs.StateWorking,
	}
	if s.admissionsStopped() {
		return nil, &APIError{Status: 503, Code: "shutting_down"}
	}
	if err := s.store().Claim(rec); err != nil {
		return nil, &APIError{Status: 503, Code: "claim_failed"}
	}
	releaseLock()

	sess := &gatewaySession{
		id:         rec.SessionID,
		accountKey: acc.Key,
		model:      model,
		state:      runs.StateWorking,
		claim:      rec,
		turn:       make(chan struct{}, 1),
	}
	s.mu.Lock()
	s.sessions[acc.Key] = sess
	rt := s.runtimeLocked(acc.Key)
	rt.account = *accNow
	rt.model = model
	rt.entry = entry
	rt.freshness, rt.reason = s.freshnessOf(entry, s.ttl(), s.now())
	rt.available = true
	rt.unavailable = ""
	s.mu.Unlock()
	return sess, nil
}

func (s *Scheduler) executeSession(ctx context.Context, sess *gatewaySession, body []byte, emit func([]byte) error, wallStart time.Time) error {
	s.mu.Lock()
	rt := s.runtimeLocked(sess.accountKey)
	rt.active++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if r := s.runtimes[sess.accountKey]; r != nil && r.active > 0 {
			r.active--
		}
		s.mu.Unlock()
	}()

	if err := s.acquireTurn(ctx, sess); err != nil {
		// The waiter never acquired the turn, so it does not own the claim.
		// The active turn may still be streaming on it; expiring here (old
		// session-scoped fresh flag) dropped another turn's live claim.
		s.recordTurn(sess.accountKey, wallStart, true)
		return err
	}
	turnHeld := true
	releaseTurn := func() {
		if turnHeld {
			turnHeld = false
			<-sess.turn
		}
	}
	defer releaseTurn()

	// Revalidate ownership and expiry after waiting for the turn.
	s.mu.Lock()
	current := s.sessions[sess.accountKey]
	s.mu.Unlock()
	if current != sess {
		s.recordTurn(sess.accountKey, wallStart, true)
		return &APIError{Status: 503, Code: "session_unavailable"}
	}
	if !sess.expiresAt.IsZero() && !s.now().Before(sess.expiresAt) {
		s.expireSession(sess)
		s.recordTurn(sess.accountKey, wallStart, true)
		return &APIError{Status: 503, Code: "session_expired"}
	}
	claims, listErr := s.store().List()
	if listErr != nil {
		s.setState(sess, runs.StateIdle)
		s.recordTurn(sess.accountKey, wallStart, true)
		return &APIError{Status: 503, Code: "claim_unavailable"}
	}
	if claimConflict(sess, claims) {
		s.quarantineSession(sess, "externally_owned")
		s.recordTurn(sess.accountKey, wallStart, true)
		return &APIError{Status: 503, Code: "session_unavailable"}
	}

	acc := s.accountFor(sess.accountKey)
	if acc.Key == "" {
		s.recordTurn(sess.accountKey, wallStart, true)
		return &APIError{Status: 503, Code: "no_session_available"}
	}
	entry, apiErr := s.admitExisting(ctx, acc, sess)
	if apiErr != nil {
		// This turn owns the turn lock, but failing admission says nothing
		// about the session claim: keep it idle instead of expiring a claim
		// the next turn can retry on.
		s.setState(sess, runs.StateIdle)
		s.recordTurn(sess.accountKey, wallStart, true)
		return apiErr
	}
	res, apiErr := s.reserve(sess.accountKey, acc, sess.model, entry)
	if apiErr != nil {
		s.setState(sess, runs.StateIdle)
		s.recordTurn(sess.accountKey, wallStart, true)
		return apiErr
	}
	defer res.release()

	s.setState(sess, runs.StateWorking)
	marker := &postMarker{}
	callParent := context.WithValue(ctx, accountContextKey{}, sess.accountKey)
	callParent = context.WithValue(callParent, nativeRecorderKey{}, nativeSessionRecorder(s.recordNativeInfo))
	callParent = context.WithValue(callParent, postMarkerKey{}, marker)
	err := s.runUpstreamOnce(callParent, body, sess, emit, true)
	if err != nil {
		if !sess.expiresAt.IsZero() && !s.now().Before(sess.expiresAt) {
			s.expireSession(sess)
			res.release()
			s.recordTurn(sess.accountKey, wallStart, true)
			return &APIError{Status: 503, Code: "session_expired"}
		}
		apiErr := mapUpstreamError(err, ctx)
		s.handleTurnError(sess, apiErr, ctx, marker)
		res.release()
		s.recordTurn(sess.accountKey, wallStart, true)
		return apiErr
	}
	s.setState(sess, runs.StateIdle)
	res.release()
	s.recordTurn(sess.accountKey, wallStart, false)
	return nil
}

// recordNativeInfo updates the live session with the authoritative expiry,
// actual model and server session identity returned by the native probe. It
// runs under the shared ownership lock, verifies this scheduler still owns the
// claim, and never overwrites a CLI or foreign claim. The server session id is
// stored only in memory and is never exposed in snapshots or errors.
func (s *Scheduler) recordNativeInfo(parent context.Context, info nativeSessionInfo) error {
	key := AccountFromContext(parent)
	if key == "" {
		return &APIError{Status: 503, Code: "session_unavailable"}
	}
	now := s.now()
	if apiErr := validateNativeIdentity(info.ID, info.Model, info.ExpiresAt, now); apiErr != nil {
		return apiErr
	}
	if s.home == "" {
		return &APIError{Status: 503, Code: "claim_unavailable"}
	}
	if err := os.MkdirAll(s.home, 0o700); err != nil {
		return &APIError{Status: 503, Code: "claim_unavailable"}
	}
	lock, err := registry.Lock(filepath.Join(s.home, ".run-auto.lock"))
	if err != nil {
		return &APIError{Status: 503, Code: "claim_unavailable"}
	}
	defer lock.Release()

	claims, err := s.store().List()
	if err != nil {
		return &APIError{Status: 503, Code: "claim_unavailable"}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[key]
	if sess == nil {
		return &APIError{Status: 503, Code: "session_unavailable"}
	}
	if claimConflict(sess, claims) {
		return &APIError{Status: 503, Code: "session_unavailable"}
	}
	owned := false
	for _, c := range claims {
		if c.AccountKey == key && c.Owner == runs.OwnerGateway && c.PID == os.Getpid() && c.SessionID == sess.id {
			owned = true
			break
		}
	}
	if !owned {
		return &APIError{Status: 503, Code: "session_unavailable"}
	}
	if sess.state == runs.StateUnknown || sess.state == runs.Quarantined || sess.state == runs.StateExpired {
		return &APIError{Status: 503, Code: "session_unavailable"}
	}
	if sess.nativeID != "" && sess.nativeID != info.ID {
		// The server session rotated (another client or a new admission). Do
		// not silently adopt it.
		return &APIError{Status: 409, Code: "session_superseded"}
	}
	if s.pendingModel != "" && s.pendingModel != info.Model {
		return &APIError{Status: 400, Code: "model_mismatch"}
	}
	if sess.model != "" && sess.model != gatewayAutoModel && sess.model != info.Model {
		return &APIError{Status: 400, Code: "model_mismatch"}
	}

	claim := sess.claim
	claim.Model = info.Model
	claim.ExpiresAt = info.ExpiresAt.UTC().Format(time.RFC3339Nano)
	if err := s.store().Update(claim); err != nil {
		return &APIError{Status: 503, Code: "claim_unavailable"}
	}
	sess.nativeID = info.ID
	s.pendingModel = ""
	sess.model = info.Model
	sess.expiresAt = info.ExpiresAt
	sess.claim = claim
	if rt := s.runtimes[key]; rt != nil {
		rt.model = info.Model
	}
	return nil
}

func (s *Scheduler) acquireTurn(ctx context.Context, sess *gatewaySession) *APIError {
	select {
	case sess.turn <- struct{}{}:
		return nil
	default:
	}
	s.mu.Lock()
	rt := s.runtimeLocked(sess.accountKey)
	rt.queued++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if r := s.runtimes[sess.accountKey]; r != nil && r.queued > 0 {
			r.queued--
		}
		s.mu.Unlock()
	}()

	var timer *time.Timer
	var deadline <-chan time.Time
	if _, ok := ctx.Deadline(); !ok {
		timer = time.NewTimer(schedDefaultWait)
		defer timer.Stop()
		deadline = timer.C
	}
	select {
	case sess.turn <- struct{}{}:
		return nil
	case <-s.stopCh:
		return &APIError{Status: 503, Code: "shutting_down"}
	case <-ctx.Done():
		return &APIError{Status: 503, Code: "session_busy"}
	case <-deadline:
		return &APIError{Status: 503, Code: "session_busy"}
	}
}

func (s *Scheduler) accountFor(key string) registry.Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rt := s.runtimes[key]; rt != nil {
		return rt.account
	}
	return registry.Account{}
}

func (s *Scheduler) admitExisting(ctx context.Context, acc registry.Account, sess *gatewaySession) (credits.Entry, *APIError) {
	entry, err := s.fetchCredits(ctx, acc, s.nativeOnly && HasSessionConsent(ctx))
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return credits.Entry{}, &APIError{Status: 503, Code: "request_cancelled"}
		}
		return credits.Entry{}, &APIError{Status: 503, Code: "balance_unavailable"}
	}
	snap := entry.Snapshot
	if entry.Status != credits.StatusOK || snap == nil || !snap.Available {
		return credits.Entry{}, &APIError{Status: 503, Code: "balance_unavailable"}
	}
	if !snap.QuotaExempt {
		if _, ok := snap.Total(); !ok {
			return credits.Entry{}, &APIError{Status: 503, Code: "balance_unavailable"}
		}
	}
	s.mu.Lock()
	if rt := s.runtimes[acc.Key]; rt != nil {
		rt.entry = entry
		rt.freshness, rt.reason = s.freshnessOf(entry, s.ttl(), s.now())
		rt.model = sess.model
	}
	s.mu.Unlock()
	return entry, nil
}

func (s *Scheduler) reserve(key string, acc registry.Account, model string, entry credits.Entry) (*reservation, *APIError) {
	snap := entry.Snapshot
	if entry.Status != credits.StatusOK || snap == nil || !snap.Available {
		return nil, &APIError{Status: 503, Code: "balance_unavailable"}
	}
	total, ok := snap.Total()
	exempt := snap.QuotaExempt
	amt := reserveForModel(model)
	pool := s.poolKeyFor(acc)

	s.mu.Lock()
	defer s.mu.Unlock()
	if !exempt {
		if !ok {
			return nil, &APIError{Status: 503, Code: "balance_unavailable"}
		}
		if total < amt+s.poolReserved[pool] {
			return nil, &APIError{Status: 402, Code: "insufficient_balance"}
		}
	}
	s.poolReserved[pool] += amt
	rt := s.runtimeLocked(key)
	rt.entry = entry
	rt.model = model
	return &reservation{once: sync.Once{}, s: s, pool: pool, amt: amt}, nil
}

func (s *Scheduler) setState(sess *gatewaySession, state string) {
	s.mu.Lock()
	sess.state = state
	claim := sess.claim
	claim.State = state
	sess.claim = claim
	rt := s.runtimes[sess.accountKey]
	if rt != nil && state == runs.StateIdle {
		rt.available = true
		rt.unavailable = ""
	}
	s.mu.Unlock()
	_ = s.store().Update(claim)
}

func (s *Scheduler) expireSession(sess *gatewaySession) {
	s.mu.Lock()
	if s.sessions[sess.accountKey] == sess {
		delete(s.sessions, sess.accountKey)
	}
	sess.state = runs.StateExpired
	rt := s.runtimes[sess.accountKey]
	if rt != nil {
		rt.available = true
		rt.unavailable = ""
	}
	s.mu.Unlock()
	_ = s.store().Release(sess.claim)
}

func (s *Scheduler) quarantineSession(sess *gatewaySession, reason string) {
	s.mu.Lock()
	if s.sessions[sess.accountKey] == sess {
		delete(s.sessions, sess.accountKey)
	}
	sess.state = runs.StateUnknown
	claim := sess.claim
	claim.State = runs.Quarantined
	sess.claim = claim
	if rt := s.runtimes[sess.accountKey]; rt != nil {
		rt.available = false
		if reason != "" {
			rt.unavailable = reason
		} else {
			rt.unavailable = "quarantined"
		}
	}
	s.mu.Unlock()
	_ = s.store().Update(claim)
}

func (s *Scheduler) handleTurnError(sess *gatewaySession, apiErr *APIError, ctx context.Context, marker *postMarker) {
	if apiErr == nil {
		s.setState(sess, runs.StateIdle)
		return
	}
	switch apiErr.Code {
	case "session_expired", "update_required":
		s.expireSession(sess)
		return
	case "session_start_required", "no_active_session", "model_mismatch":
		// A pre-POST probe refusal delivered nothing, so release the owned
		// claim; a POST that reached the provider stays quarantined.
		if marker != nil && marker.attempted.Load() {
			s.quarantineSession(sess, "quarantined")
			return
		}
		s.expireSession(sess)
		return
	case "request_cancelled":
		if marker != nil && !marker.attempted.Load() {
			// Cancelled before any billable POST (for example the read-only
			// probe). Nothing was delivered, so release the owned claim safely
			// and let the next request revalidate and reclaim it.
			s.expireSession(sess)
			return
		}
		// A POST may have reached the provider; do not replay. Keep the claim
		// quarantined so an explicit restart reconciles it, never a silent retry.
		s.quarantineSession(sess, "quarantined")
		return
	case "stream_interrupted", "session_uncertain", "session_superseded", "session_unavailable", "claim_unavailable":
		// Delivery may have reached the provider, or the authoritative session
		// state changed/vanished: do not replay and do not assume it is idle.
		s.quarantineSession(sess, "quarantined")
		return
	}
	if apiErr.Status == 429 || apiErr.Status == 400 || apiErr.Status == 401 || apiErr.Status == 403 || apiErr.Status == 404 {
		// Provider refusal invalidates the session state; the next request
		// refreshes before admission and never silently renews this turn.
		s.expireSession(sess)
		return
	}
	if marker != nil && marker.attempted.Load() {
		// A billable POST was attempted and then failed ambiguously (transport
		// reset, idle timeout, unverifiable response): no replay, no assumed
		// idle; an explicit restart reconciles the quarantined claim.
		s.quarantineSession(sess, "quarantined")
		return
	}
	if ctx != nil && ctx.Err() != nil {
		s.quarantineSession(sess, "quarantined")
		return
	}
	// Transient upstream unavailable before any emission: keep the session
	// idle; the reservation is released and a later request may reuse it.
	s.setState(sess, runs.StateIdle)
}

func (s *Scheduler) recordTurn(key string, wallStart time.Time, isErr bool) {
	ms := time.Since(wallStart).Milliseconds()
	s.mu.Lock()
	defer s.mu.Unlock()
	if rt := s.runtimes[key]; rt != nil {
		rt.latencySum += ms
		rt.latencyN++
		if isErr {
			rt.errorCount++
		}
	}
}

var _ = errors.Is
