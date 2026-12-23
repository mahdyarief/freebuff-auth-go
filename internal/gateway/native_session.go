package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// nativeBaseURL is the fixed public Freebuff origin for the native session
// probe. The host is never taken from environment variables or request input.
const nativeBaseURL = "https://www.codebuff.com"

const (
	nativeSessionPath     = "/api/v1/freebuff/session"
	nativeAdmissionPath   = nativeSessionPath + "/admission"
	nativeSessionMaxBody  = 1 << 20
	nativeSessionTimeout  = 20 * time.Second
	nativeSessionIDMaxLen = 256
)

// nativeSessionNow is a test seam; production uses the wall clock.
var nativeSessionNow = time.Now

// nativeSessionInfo is the validated, authoritative active session identity
// returned by the read-only Freebuff session endpoint.
type nativeSessionInfo struct {
	ID        string
	Model     string
	ExpiresAt time.Time
}

type nativeSessionWire struct {
	Status         string `json:"status"`
	InstanceID     string `json:"instanceId"`
	Model          string `json:"model"`
	ExpiresAt      string `json:"expiresAt"`
	AdmittedAt     string `json:"admittedAt"`
	RemainingMs    *int64 `json:"remainingMs"`
	RetryAfterMs   *int64 `json:"retryAfterMs"`
	Message        string `json:"message"`
	Error          string `json:"error"`
	CurrentModel   string `json:"currentModel"`
	RequestedModel string `json:"requestedModel"`
}

// nativeInstanceKey binds one turn to a client instance so the session calls
// address that instance's own row instead of the account's legacy row.
type nativeInstanceKey struct{}

// WithNativeInstance returns ctx bound to inst. An empty inst leaves ctx as is.
func WithNativeInstance(ctx context.Context, inst string) context.Context {
	inst = strings.TrimSpace(inst)
	if ctx == nil || inst == "" {
		return ctx
	}
	return context.WithValue(ctx, nativeInstanceKey{}, inst)
}

func nativeInstance(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	inst, _ := ctx.Value(nativeInstanceKey{}).(string)
	return inst
}

// nativeSession probes the current Freebuff session with a read-only GET and
// accepts only an existing, authorized, active, unexpired session whose actual
// model is compatible with requested. It never creates, buys, takes over or
// extends a session and never changes its state.
func nativeSession(ctx context.Context, client *http.Client, token, requested string) (nativeSessionInfo, error) {
	return nativeSessionRequest(ctx, client, token, requested, false)
}

// nativeSessionRequest performs the read-only GET, or with admit=true a single
// POST to the admission endpoint that starts one session. Admission is never
// attempted without an operator consent callback; it carries the wallet spend
// limit only after ConfirmSessionStart approves and names the explicit model
// only when the request pinned one. Both modes share one response parser and
// refuse redirects, and an ambiguous reply is reported as session_uncertain so
// the caller fails closed instead of retrying.
func nativeSessionRequest(ctx context.Context, client *http.Client, token, requested string, admit bool) (nativeSessionInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "native_unavailable"}
	}
	if strings.ContainsAny(token, "\r\n") {
		return nativeSessionInfo{}, &APIError{Status: 401, Code: "unauthorized"}
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nativeSessionInfo{}, &APIError{Status: 401, Code: "unauthorized"}
	}
	if ctx.Err() != nil {
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "request_cancelled"}
	}
	explicit := nativeExplicitModel(requested)
	var handle, fetchID string
	if admit && explicit {
		var selectionErr error
		handle, fetchID, selectionErr = admissionSelection(fetchCatalogBody(ctx, client, token), requested)
		if selectionErr != nil {
			return nativeSessionInfo{}, selectionErr
		}
	}
	// Consent is required before the billable admission POST; without it the
	// gateway refuses to start a session.
	if admit {
		if !ConfirmSessionStart(ctx, requested) {
			return nativeSessionInfo{}, &APIError{Status: http.StatusConflict, Code: "session_start_required"}
		}
		// The admission POST itself is billable/delivery-attempted; mark it so
		// a cancellation or transport failure after this point is quarantined
		// rather than replayed.
		if m := postMarkerFrom(ctx); m != nil {
			m.attempted.Store(true)
		}
	}
	// Copy the supplied client so its transport is reused (tests and the
	// gateway can supply a client), while redirects are refused. A redirect
	// could leave the fixed host.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	probeCtx, cancel := context.WithTimeout(ctx, nativeSessionTimeout)
	defer cancel()

	method, path := http.MethodGet, nativeSessionPath
	if admit {
		method, path = http.MethodPost, nativeAdmissionPath
	}
	req, err := http.NewRequestWithContext(probeCtx, method, nativeBaseURL+path, nil)
	if err != nil {
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "native_unavailable"}
	}
	// Only the caller's Freebuff authorization, plus the instance this turn
	// bound in ctx, is sent. No device credentials or takeover headers.
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-freebuff-catalog-protocol", "1")
	if fetchID != "" {
		req.Header.Set("x-freebuff-catalog-fetch", fetchID)
	}
	if inst := nativeInstance(ctx); inst != "" {
		// An instance-bound call is treated as one official freebuff client.
		req.Header.Set("x-freebuff-instance-id", inst)
		req.Header.Set("x-freebuff-multi-session", "1")
	}
	if admit {
		// Consent was granted above; the wallet spend limit is scoped to this
		// single session.
		req.Header.Set("x-freebuff-wallet-spend-limit", "session")
		if explicit {
			req.Header.Set("x-freebuff-model", handle)
		}
		if nativeInstance(ctx) != "" {
			// Keeps an instance bound to its own session row on re-admission.
			req.Header.Set("x-freebuff-purchase-continuity", "1")
		}
	}

	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nativeSessionInfo{}, &APIError{Status: 503, Code: "request_cancelled"}
		}
		if errors.Is(err, context.DeadlineExceeded) || probeCtx.Err() != nil {
			return nativeSessionInfo{}, &APIError{Status: 503, Code: "native_timeout"}
		}
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "native_unavailable"}
	}
	defer resp.Body.Close()

	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, nativeSessionMaxBody+1))
	if readErr != nil {
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "native_unavailable"}
	}
	if len(respBody) > nativeSessionMaxBody {
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "session_uncertain"}
	}
	var wire nativeSessionWire
	parseErr := json.Unmarshal(respBody, &wire)

	if resp.StatusCode == http.StatusNotFound {
		// The server has no active session. Never create one with a GET; an
		// admission that is refused is reported the same way and not retried.
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "no_active_session"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nativeSessionInfo{}, nativeHTTPError(resp, &wire, parseErr)
	}
	if parseErr != nil {
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "session_uncertain"}
	}

	switch wire.Status {
	case "active":
		// A legacy row cannot serve an instance-bound turn.
		if nativeInstance(ctx) != "" && !strings.HasPrefix(wire.InstanceID, "cli:") {
			return nativeSessionInfo{}, &APIError{Status: 503, Code: "no_active_session"}
		}
		// An admitted session must report the requested model when one was
		// pinned; validateNativeActive enforces that exact match.
		return validateNativeActive(wire, requested)
	case "":
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "session_uncertain"}
	default:
		return nativeSessionInfo{}, nativeStatusError(wire.Status, wire.Message)
	}
}

// nativeExplicitModel reports whether requested pins a concrete model rather
// than the freebuff-auto alias (or nothing).
func nativeExplicitModel(requested string) bool {
	req := strings.TrimSpace(requested)
	return req != "" && req != gatewayAutoModel && req != "auto"
}

func nativeHTTPError(resp *http.Response, wire *nativeSessionWire, parseErr error) *APIError {
	status := resp.StatusCode
	code := ""
	if status >= 500 {
		// Do not relay an arbitrary upstream server error string as a stable
		// gateway code.
	} else if parseErr == nil {
		if isNativeStatus(wire.Status) {
			code = wire.Status
		} else if isNativeErrorCode(wire.Error) {
			code = wire.Error
		}
	}
	if code == "" {
		code = nativeDefaultCode(status)
	}
	ae := &APIError{Status: status, Code: code}
	if status == http.StatusTooManyRequests || status == http.StatusPreconditionRequired {
		ae.RetryAfter = schedulerValidRetryAfter(resp.Header.Get("Retry-After"))
	}
	return ae
}

func nativeStatusError(status, message string) *APIError {
	switch status {
	case "none":
		return &APIError{Status: 503, Code: "no_active_session"}
	case "ended":
		return &APIError{Status: 503, Code: "no_active_session"}
	case "superseded":
		return &APIError{Status: 409, Code: "session_superseded"}
	case "model_locked":
		return &APIError{Status: 409, Code: "model_locked"}
	case "model_unavailable":
		return &APIError{Status: 410, Code: "model_unavailable"}
	case "waiting_room_required":
		return &APIError{Status: 428, Code: "waiting_room_required"}
	case "waiting_room_queued":
		return &APIError{Status: 429, Code: "waiting_room_queued"}
	case "session_limit_reached":
		return &APIError{Status: 409, Code: "session_limit_reached"}
	case "session_superseded":
		return &APIError{Status: 409, Code: "session_superseded"}
	case "session_model_mismatch":
		return &APIError{Status: 400, Code: "model_mismatch"}
	case "rate_limited":
		return &APIError{Status: 429, Code: "rate_limited"}
	case "spend_limited":
		return &APIError{Status: 429, Code: "spend_limited"}
	case "ip_capped":
		return &APIError{Status: 429, Code: "ip_capped"}
	case "premium_slot_taken":
		return &APIError{Status: 409, Code: "premium_slot_taken"}
	case "purchase_in_use", "purchase_capacity", "purchase_claim_released":
		return &APIError{Status: 409, Code: status}
	case "banned", "country_blocked":
		return &APIError{Status: 403, Code: status}
	default:
		return &APIError{Status: 503, Code: "session_uncertain"}
	}
}

func nativeDefaultCode(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "no_active_session"
	case http.StatusConflict:
		return "session_conflict"
	case http.StatusTooManyRequests:
		return "rate_limited"
	case http.StatusServiceUnavailable:
		return "upstream_unavailable"
	}
	if status >= 500 {
		return "upstream_unavailable"
	}
	return "native_refused"
}

func isNativeStatus(s string) bool {
	switch s {
	case "active", "none", "ended", "superseded", "model_locked", "model_unavailable",
		"waiting_room_required", "waiting_room_queued", "session_limit_reached",
		"session_superseded", "session_model_mismatch", "rate_limited", "spend_limited",
		"ip_capped", "premium_slot_taken", "purchase_in_use", "purchase_capacity",
		"purchase_claim_released", "banned", "country_blocked":
		return true
	default:
		return false
	}
}

// isNativeErrorCode accepts only known gateway error codes. An unknown server
// string is never relayed as a gateway code.
func isNativeErrorCode(s string) bool {
	switch s {
	case "waiting_room_required", "waiting_room_queued", "rate_limited", "spend_limited",
		"ip_capped", "premium_slot_taken", "purchase_in_use", "purchase_capacity",
		"purchase_claim_released", "banned", "country_blocked", "model_locked",
		"model_unavailable", "session_limit_reached", "session_superseded",
		"session_model_mismatch", "session_expired", "free_mode_cli_required":
		return true
	default:
		return false
	}
}

type nativeRecorderKey struct{}

type nativeSessionRecorder func(context.Context, nativeSessionInfo) error

// recordNativeSession updates the scheduler's live session with the
// authoritative expiry, model and identity verified by the native probe. It is
// a no-op when no scheduler recorder is attached to ctx (for example external
// mode or direct unit tests).
func recordNativeSession(ctx context.Context, info nativeSessionInfo) error {
	if ctx == nil {
		return nil
	}
	rec, _ := ctx.Value(nativeRecorderKey{}).(nativeSessionRecorder)
	if rec == nil {
		return nil
	}
	return rec(ctx, info)
}

func validateNativeIdentity(id, model string, exp time.Time, now time.Time) *APIError {
	if id == "" || len(id) > nativeSessionIDMaxLen {
		return &APIError{Status: 503, Code: "session_uncertain"}
	}
	for _, r := range id {
		if r < 0x21 || r == 0x7f {
			return &APIError{Status: 503, Code: "session_uncertain"}
		}
	}
	if model == "" || !httpValidModelName(model) {
		return &APIError{Status: 503, Code: "session_uncertain"}
	}
	if exp.IsZero() {
		return &APIError{Status: 503, Code: "session_uncertain"}
	}
	if !exp.After(now) {
		return &APIError{Status: 503, Code: "session_expired"}
	}
	return nil
}

func validateNativeActive(wire nativeSessionWire, requested string) (nativeSessionInfo, error) {
	id := strings.TrimSpace(wire.InstanceID)
	if id == "" || len(id) > nativeSessionIDMaxLen || id != wire.InstanceID {
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "session_uncertain"}
	}
	model := strings.TrimSpace(wire.Model)
	if model == "" || model != wire.Model || !httpValidModelName(model) {
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "session_uncertain"}
	}
	exp, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(wire.ExpiresAt))
	if err != nil || exp.IsZero() {
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "session_uncertain"}
	}
	now := nativeSessionNow()
	if apiErr := validateNativeIdentity(id, model, exp, now); apiErr != nil {
		return nativeSessionInfo{}, apiErr
	}
	if wire.RemainingMs != nil && *wire.RemainingMs <= 0 {
		return nativeSessionInfo{}, &APIError{Status: 503, Code: "session_expired"}
	}

	req := strings.TrimSpace(requested)
	if req != "" && req != gatewayAutoModel && req != "auto" && req != model {
		return nativeSessionInfo{}, &APIError{Status: 400, Code: "model_mismatch"}
	}
	return nativeSessionInfo{
		ID:        id,
		Model:     model,
		ExpiresAt: exp.UTC(),
	}, nil
}
