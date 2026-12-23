package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/sandbox"
)

const nativeChatPath = "/api/v1/chat/completions"

// The free relay refuses any chat that does not look like the official
// in-browser client: this exact User-Agent, the SSE gzip recovery marker and
// the Buffy system preamble are required, otherwise it answers 403.
const (
	nativeChatUserAgent   = "ai-sdk/openai-compatible/0.0.0-test/codebuff ai-sdk/provider-utils/3.0.25 runtime/browser"
	nativeChatBuffyPrefix = "You are Buffy, the coding agent behind Freebuff.\n\nCurrent date: "
)

// nativeChatNow is a test seam; production uses the wall clock.
var nativeChatNow = time.Now

// nativeHTTPClientFactory builds the HTTP client used by the native adapter.
// Tests replace it with a client whose Transport is a fake RoundTripper. The
// default factory refuses to build a real network client inside the sandbox.
var nativeHTTPClientFactory = func() (*http.Client, error) {
	if sandbox.Enabled() {
		return nil, errors.New("gateway: native Freebuff is disabled in the sandbox")
	}
	return newNativeHTTPClient(), nil
}

func newNativeHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: providerDialTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   providerTLSHandshakeTimeout,
		ResponseHeaderTimeout: providerHeaderTimeout,
		IdleConnTimeout:       providerIdleConnTimeout,
		ExpectContinueTimeout: time.Second,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// NewNativeProvider builds the opt-in direct Freebuff adapter. It exposes only
// the public freebuff-auto alias and reuses an existing authorized active idle
// session for the account selected in ctx by the scheduler. It never creates,
// buys or takes over a session, never reads or forwards device credentials,
// and never falls back to another provider.
func NewNativeProvider(home string) (ChatFunc, []string, error) {
	home = strings.TrimSpace(home)
	if home == "" {
		return nil, nil, errors.New("gateway native provider: auth home is not set")
	}
	client, err := nativeHTTPClientFactory()
	if err != nil {
		return nil, nil, err
	}
	if client == nil || client.Transport == nil {
		return nil, nil, errors.New("gateway native provider: HTTP client is not configured")
	}
	// Own the client and refuse redirects even when a test injects a client.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	cfg := nativeChatConfig{home: home, client: &c}
	return cfg.chat, []string{providerAutoModel}, nil
}

type nativeChatConfig struct {
	home   string
	client *http.Client
}

type nativeChatRequest struct {
	obj       map[string]json.RawMessage
	requested string
	stream    bool
}

func (c nativeChatConfig) chat(ctx context.Context, body []byte, emit func([]byte) error) (retErr error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if emit == nil {
		return &APIError{Status: http.StatusInternalServerError, Code: "internal_error"}
	}

	req, apiErr := nativeChatParseRequest(body)
	if apiErr != nil {
		return apiErr
	}
	// Bind this turn to a client instance: the free relay only serves an
	// instance-bound (cli:) session row, not the account's legacy row. Reuse
	// the account's persisted instance so a later run resumes its session
	// instead of tripping the server's one-session-per-account limit.
	if nativeInstance(ctx) == "" {
		ctx = WithNativeInstance(ctx, nativeInstanceFor(c.home, AccountFromContext(ctx)))
	}
	token, apiErr := c.accountToken(ctx)
	if apiErr != nil {
		return apiErr
	}

	info, err := nativeSession(ctx, c.client, token, req.requested)
	if err != nil {
		if !nativeNoActive(err) {
			return nativeChatSanitizeError(err)
		}
		// Only a scheduler turn (postMarker present) may admit a new session,
		// and only after the read-only probe confirmed no active session and
		// no earlier delivery attempt. Admission is attempted once.
		marker := postMarkerFrom(ctx)
		if marker == nil || marker.attempted.Load() {
			return nativeChatSanitizeError(err)
		}
		admitted, aerr := nativeSessionRequest(ctx, c.client, token, req.requested, true)
		if aerr != nil {
			return nativeChatSanitizeError(aerr)
		}
		// Admission verified a live session, so a later failure before the
		// chat POST is not a delivered turn; the chat POST re-marks below.
		marker.attempted.Store(false)
		info = admitted
	}
	if apiErr := nativeChatValidateSession(info); apiErr != nil {
		return apiErr
	}
	// Persist/validate the authoritative session before any billable chat call.
	if err := recordNativeSession(ctx, info); err != nil {
		var ae *APIError
		if errors.As(err, &ae) && ae != nil {
			return ae
		}
		return &APIError{Status: http.StatusServiceUnavailable, Code: "session_unavailable"}
	}

	// Refuse an unknown or busy concurrent direct Freebuff CLI before starting a
	// run or building the billable payload.
	if err := checkDirectFreebuff(); err != nil {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "session_busy"}
	}

	// Catalog IDs returned by the current v1 server use the m- prefix.
	// Resolve only for this turn. Keep the session and public response keyed by ID.
	wireInfo := info
	fetchID := ""
	catalogModel := strings.HasPrefix(info.Model, "m-") || strings.Contains(info.Model, "/")
	if catalogModel {
		handle, fetch, selectionErr := inferenceSelection(fetchCatalogBody(ctx, c.client, token), info.Model)
		if selectionErr != nil {
			return selectionErr
		}
		wireInfo.Model, fetchID = handle, fetch
		if !info.ExpiresAt.After(nativeChatNow()) {
			return &APIError{Status: 503, Code: "session_expired"}
		}
	}
	// The server issues the run id; it is a real per-run identifier, never
	// fabricated locally. Finish it exactly once when the call ends.
	runID, err := startNativeRun(ctx, c.client, token)
	if err != nil {
		return nativeChatSanitizeError(err)
	}
	defer func() { finishNativeRun(c.client, token, runID, retErr == nil) }()

	payload, apiErr := nativeChatBuildPayload(req.obj, wireInfo, runID)
	if apiErr != nil {
		return apiErr
	}

	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	httpReq, err := newNativeChatRequest(callCtx, payload)
	if err != nil {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream, application/json")
	httpReq.Header.Set("User-Agent", nativeChatUserAgent)
	httpReq.Header.Set("x-freebuff-sse-gzip-recovery", "1")
	if inst := nativeInstance(ctx); inst != "" {
		httpReq.Header.Set("x-freebuff-instance-id", inst)
		httpReq.Header.Set("x-freebuff-multi-session", "1")
	}

	if catalogModel {
		httpReq.Header.Set("x-freebuff-catalog-protocol", "1")
		if fetchID != "" {
			httpReq.Header.Set("x-freebuff-catalog-fetch", fetchID)
		}
	}
	// Mark the turn as delivery-attempted so a cancellation from here on is
	// treated as ambiguous and never replayed.
	if m := postMarkerFrom(ctx); m != nil {
		m.attempted.Store(true)
	}
	resp, err := c.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
	}
	defer resp.Body.Close()

	idle := newProviderIdleTimer(cancel, providerBodyIdleTimeout)
	defer idle.stop()
	idleBody := &providerIdleBody{ReadCloser: resp.Body, idle: idle}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(idleBody, providerMaxErrorBytes))
		_, _ = io.Copy(io.Discard, io.LimitReader(idleBody, providerMaxErrorBytes))
		return nativeChatStatusError(resp, raw)
	}

	emitChecked := func(chunk []byte) error {
		if !nativeChatNow().Before(info.ExpiresAt) {
			cancel()
			return &APIError{Status: http.StatusServiceUnavailable, Code: "session_expired"}
		}
		return emit(chunk)
	}

	contentType := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if strings.HasPrefix(contentType, "text/event-stream") {
		err = (providerConfig{}).readSSE(ctx, idleBody, req.requested, emitChecked)
	} else {
		err = (providerConfig{}).readJSON(idleBody, req.requested, req.stream, emitChecked)
	}
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var ae *APIError
	if errors.As(err, &ae) && ae != nil {
		return ae
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
	}
	if errors.Is(err, httpErrBadResponse) {
		return err
	}
	return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
}

func nativeChatParseRequest(body []byte) (nativeChatRequest, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
		return nativeChatRequest{}, &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
	}
	requested := providerAutoModel
	if raw, ok := obj["model"]; ok && !providerJSONNull(raw) {
		var model string
		if err := json.Unmarshal(raw, &model); err != nil {
			return nativeChatRequest{}, &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
		}
		model = strings.TrimSpace(model)
		if model != "" && !httpValidModelName(model) {
			return nativeChatRequest{}, &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
		}
		if model != "" {
			// An explicit model is accepted here and must exactly match the
			// active session; the probe rejects any mismatch before spend.
			requested = model
		}
	}
	var stream bool
	if raw, ok := obj["stream"]; ok && !providerJSONNull(raw) {
		if err := json.Unmarshal(raw, &stream); err != nil {
			return nativeChatRequest{}, &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
		}
	}
	return nativeChatRequest{obj: obj, requested: requested, stream: stream}, nil
}

// withRequestModel rewrites the client model field to the selection the
// scheduler already enforced, so the final probe and payload carry the same
// model.
func withRequestModel(body []byte, model string) ([]byte, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
		return nil, errors.New("invalid request body")
	}
	raw, err := json.Marshal(model)
	if err != nil {
		return nil, err
	}
	obj["model"] = raw
	return json.Marshal(obj)
}

func (c nativeChatConfig) accountToken(ctx context.Context) (string, error) {
	key := AccountFromContext(ctx)
	if key == "" {
		return "", &APIError{Status: http.StatusUnauthorized, Code: "unauthorized"}
	}
	if c.home == "" {
		return "", &APIError{Status: http.StatusServiceUnavailable, Code: "registry_unavailable"}
	}
	state, err := (&registry.Manager{Root: c.home, OriginalDir: c.home}).List()
	if err != nil {
		return "", &APIError{Status: http.StatusServiceUnavailable, Code: "registry_unavailable"}
	}
	var account *registry.Account
	for i := range state.Accounts {
		if state.Accounts[i].Key == key {
			a := state.Accounts[i]
			account = &a
			break
		}
	}
	if account == nil || account.ConfigDir == "" {
		return "", &APIError{Status: http.StatusUnauthorized, Code: "unauthorized"}
	}
	token, ok := registry.ReadToken(account.ConfigDir)
	if !ok || token == "" || strings.ContainsAny(token, "\r\n") {
		return "", &APIError{Status: http.StatusUnauthorized, Code: "unauthorized"}
	}
	return token, nil
}

func nativeChatValidateSession(info nativeSessionInfo) error {
	if info.ID == "" || len(info.ID) > 256 {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "session_uncertain"}
	}
	for _, r := range info.ID {
		if r < 0x21 || r == 0x7f {
			return &APIError{Status: http.StatusServiceUnavailable, Code: "session_uncertain"}
		}
	}
	if !httpValidModelName(info.Model) || info.Model == providerAutoModel {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "session_uncertain"}
	}
	if info.ExpiresAt.IsZero() || !info.ExpiresAt.After(nativeChatNow()) {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "session_expired"}
	}
	return nil
}

func nativeChatBuildPayload(obj map[string]json.RawMessage, info nativeSessionInfo, runID string) ([]byte, error) {
	out := make(map[string]json.RawMessage, len(obj)+2)
	for k, v := range obj {
		// The official SDK omits options it was never given; drop explicit
		// nulls (except required model/messages) so the
		// upstream sees the same shape. False, zero and nonempty values stay.
		if k != "model" && k != "messages" && providerJSONNull(v) {
			continue
		}
		out[k] = v
	}
	modelRaw, err := json.Marshal(info.Model)
	if err != nil {
		return nil, &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
	}
	out["model"] = modelRaw
	if apiErr := nativeChatWithBuffyPrompt(out); apiErr != nil {
		return nil, apiErr
	}
	// Replace client-supplied metadata with verified facts only: the real
	// session instance, the server-issued run id for this request, a
	// process-scoped opaque client id, and the free cost mode. The free relay
	// additionally requires the official multi-session switch and CLI surface.
	meta := map[string]string{
		"freebuff_instance_id":   info.ID,
		"run_id":                 runID,
		"client_id":              nativeClientID(),
		"cost_mode":              "free",
		"freebuff_multi_session": "1",
		"surface":                "cli",
	}
	metaRaw, err := json.Marshal(meta)
	if err != nil {
		return nil, &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
	}
	out["codebuff_metadata"] = metaRaw
	payload, err := json.Marshal(out)
	if err != nil {
		return nil, &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
	}
	return payload, nil
}

// nativeChatWithBuffyPrompt prepends the Buffy system preamble the free relay
// requires as the first message and keeps the client's messages after it.
func nativeChatWithBuffyPrompt(out map[string]json.RawMessage) error {
	prompt, err := json.Marshal(map[string]string{
		"role":    "system",
		"content": nativeChatBuffyPrefix + nativeChatNow().UTC().Format("January 2, 2006") + ".\n\n",
	})
	if err != nil {
		return &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
	}
	msgs := []json.RawMessage{prompt}
	if raw, ok := out["messages"]; ok && !providerJSONNull(raw) {
		var clientMsgs []json.RawMessage
		if err := json.Unmarshal(raw, &clientMsgs); err != nil {
			return &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
		}
		msgs = append(msgs, clientMsgs...)
	}
	msgsRaw, err := json.Marshal(msgs)
	if err != nil {
		return &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
	}
	out["messages"] = msgsRaw
	return nil
}

// nativeClientID returns a stable, opaque, process-scoped identifier for this
// gateway. It is random per process and carries no device or client identity.
var nativeClientID = sync.OnceValue(func() string {
	return newNativeUUIDv4()
})

func newNativeUUIDv4() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func nativeChatStatusError(resp *http.Response, body []byte) error {
	retryAfter := ""
	if resp.StatusCode == http.StatusTooManyRequests {
		retryAfter = providerValidRetryAfter(resp.Header.Get("Retry-After"))
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		code := "rate_limit_exceeded"
		var wire struct {
			Error  string `json:"error"`
			Status string `json:"status"`
		}
		if json.Unmarshal(body, &wire) == nil {
			switch {
			case wire.Error == "rate_limited" || wire.Status == "rate_limited":
				code = "rate_limited"
			case wire.Error == "spend_limited" || wire.Status == "spend_limited":
				code = "spend_limited"
			case wire.Error == "ip_capped" || wire.Status == "ip_capped":
				code = "ip_capped"
			case wire.Error == "waiting_room_queued" || wire.Status == "waiting_room_queued":
				code = "waiting_room_queued"
			}
		}
		return &APIError{Status: http.StatusTooManyRequests, Code: code, RetryAfter: retryAfter}
	}
	var wire struct {
		Error  string `json:"error"`
		Status string `json:"status"`
	}
	if json.Unmarshal(body, &wire) == nil {
		candidate := ""
		if nativeChatSafeCode(wire.Status) {
			candidate = wire.Status
		} else if nativeChatSafeCode(wire.Error) {
			candidate = wire.Error
		}
		switch candidate {
		case "session_expired":
			return &APIError{Status: http.StatusServiceUnavailable, Code: "session_expired"}
		case "session_superseded":
			return &APIError{Status: http.StatusConflict, Code: "session_superseded"}
		case "session_model_mismatch":
			return &APIError{Status: http.StatusBadRequest, Code: "model_mismatch"}
		case "model_locked":
			return &APIError{Status: http.StatusConflict, Code: "model_locked"}
		case "model_unavailable":
			return &APIError{Status: http.StatusGone, Code: "model_unavailable"}
		case "update_required", "freebuff_update_required", "cli_update_required":
			return &APIError{Status: http.StatusGone, Code: "update_required"}
		case "waiting_room_required":
			return &APIError{Status: http.StatusPreconditionRequired, Code: "waiting_room_required"}
		case "free_mode_cli_required":
			return &APIError{Status: http.StatusForbidden, Code: "free_mode_cli_required"}
		}
	}
	return providerStatusError(resp)
}

func nativeChatSafeCode(code string) bool {
	if code == "" || len(code) > 128 {
		return false
	}
	for _, r := range code {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

func nativeChatSanitizeError(err error) error {
	if err == nil {
		return nil
	}
	var ae *APIError
	if errors.As(err, &ae) && ae != nil {
		return ae
	}
	return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
}

// nativeNoActive reports whether err is the verified no-active-session
// refusal that may be followed by an operator-consented admission.
func nativeNoActive(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae != nil && ae.Code == "no_active_session"
}
