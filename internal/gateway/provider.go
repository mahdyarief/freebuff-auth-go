package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Environment variables that configure the single trusted upstream provider.
// Only this explicit configuration is supported; the gateway never forwards
// Freebuff CLI tokens to a custom endpoint.
const (
	envUpstreamURL   = "FREEBUFF_GATEWAY_UPSTREAM_URL"
	envUpstreamKey   = "FREEBUFF_GATEWAY_UPSTREAM_KEY"
	envUpstreamModel = "FREEBUFF_GATEWAY_MODEL"
)

// providerAutoModel is the public alias routed through the scheduler.
const providerAutoModel = "freebuff-auto"

const providerMaxJSONBytes = 32 << 20
const providerMaxErrorBytes = 64 << 10

// providerMaxSSELineBytes is a var so tests can use a short limit while the
// reader still refuses oversized lines before allocating them.
var providerMaxSSELineBytes = 8 << 20

var errProviderSSELineTooLong = errors.New("gateway: upstream SSE line too long")

// Timeouts kept as vars so tests can use short values. They enforce a finite
// deadline on upstream dial, headers, whole exchange and idle connections.
var (
	providerDialTimeout         = 10 * time.Second
	providerTLSHandshakeTimeout = 10 * time.Second
	providerHeaderTimeout       = 5 * time.Minute
	providerIdleConnTimeout     = 90 * time.Second
	// providerBodyIdleTimeout cancels a response body that stops sending
	// data. Each successful read resets it, so a healthy long stream is never
	// cut off by a fixed total duration.
	providerBodyIdleTimeout = 5 * time.Minute
)

type providerConfig struct {
	endpoint string
	key      string
	model    string
}

// NewProvider builds the ChatFunc adapter for an explicitly configured,
// trusted OpenAI-compatible upstream. It returns the public model IDs the
// gateway exposes. It fails clearly when no provider is configured and never
// invents one.
func NewProvider(home string) (ChatFunc, []string, error) {
	_ = home // reserved: provider configuration is explicit environment only
	rawURL := strings.TrimSpace(os.Getenv(envUpstreamURL))
	key := strings.TrimSpace(os.Getenv(envUpstreamKey))
	model := strings.TrimSpace(os.Getenv(envUpstreamModel))

	missing := make([]string, 0, 3)
	if rawURL == "" {
		missing = append(missing, envUpstreamURL)
	}
	if key == "" {
		missing = append(missing, envUpstreamKey)
	}
	if model == "" {
		missing = append(missing, envUpstreamModel)
	}
	if len(missing) == 3 {
		return nil, nil, fmt.Errorf("gateway provider not configured: set %s, %s and %s", envUpstreamURL, envUpstreamKey, envUpstreamModel)
	}
	if len(missing) > 0 {
		return nil, nil, fmt.Errorf("gateway provider incomplete: missing %s", strings.Join(missing, ", "))
	}

	endpoint, err := providerValidateUpstreamURL(rawURL)
	if err != nil {
		return nil, nil, err
	}
	if err := providerValidateModelName(model); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", envUpstreamModel, err)
	}

	cfg := providerConfig{endpoint: endpoint, key: key, model: model}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: providerDialTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   providerTLSHandshakeTimeout,
		ResponseHeaderTimeout: providerHeaderTimeout,
		IdleConnTimeout:       providerIdleConnTimeout,
		ExpectContinueTimeout: time.Second,
	}
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	emit := func(ctx context.Context, body []byte, out func([]byte) error) error {
		return cfg.chat(ctx, client, body, out)
	}
	models := []string{providerAutoModel}
	if model != providerAutoModel {
		models = append(models, model)
	}
	return emit, models, nil
}

func providerValidateModelName(model string) error {
	if model == "" {
		return errors.New("model must not be empty")
	}
	if len(model) > 256 {
		return errors.New("model name is too long")
	}
	for _, r := range model {
		if r < 32 || r == 127 || r == ' ' {
			return errors.New("model contains invalid characters")
		}
	}
	return nil
}

// validateUpstreamURL enforces a base URL ending in /v1, HTTPS or loopback
// HTTP only, with no user info, query or fragment.
func providerValidateUpstreamURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%s is not a valid URL", envUpstreamURL)
	}
	if u.User != nil {
		return "", fmt.Errorf("%s must not contain user info", envUpstreamURL)
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("%s must not contain a query or fragment", envUpstreamURL)
	}
	if u.Host == "" {
		return "", fmt.Errorf("%s has no host", envUpstreamURL)
	}
	base := strings.TrimRight(u.Path, "/")
	if base == "" || !(base == "/v1" || strings.HasSuffix(base, "/v1")) {
		return "", fmt.Errorf("%s base path must end with /v1", envUpstreamURL)
	}
	for _, seg := range strings.Split(base, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%s base path must not contain ..", envUpstreamURL)
		}
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !providerIsLoopbackHost(u.Hostname()) {
			return "", fmt.Errorf("%s must use https or a loopback http address", envUpstreamURL)
		}
	default:
		return "", fmt.Errorf("%s must use https or a loopback http address", envUpstreamURL)
	}
	u.Path = base
	u.RawPath = ""
	return strings.TrimRight(u.String(), "/") + "/chat/completions", nil
}

func providerIsLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c providerConfig) chat(ctx context.Context, client *http.Client, body []byte, emit func([]byte) error) error {
	payload, publicModel, streamRequested, err := c.prepareBody(body)
	if err != nil {
		return err
	}

	reqCtx, cancelReq := context.WithCancel(ctx)
	defer cancelReq()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	req.Header.Set("Authorization", "Bearer "+c.key)

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
	}
	defer resp.Body.Close()
	idle := newProviderIdleTimer(cancelReq, providerBodyIdleTimeout)
	defer idle.stop()
	idleBody := &providerIdleBody{ReadCloser: resp.Body, idle: idle}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(idleBody, providerMaxErrorBytes))
		return providerStatusError(resp)
	}

	contentType := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if strings.HasPrefix(contentType, "text/event-stream") {
		return c.readSSE(ctx, idleBody, publicModel, emit)
	}
	return c.readJSON(idleBody, publicModel, streamRequested, emit)
}

// providerIdleTimer cancels the upstream request when the response body stays
// idle for too long. Every read resets the deadline, so long healthy streams
// are not truncated. It uses a timer callback (no per-read goroutine) and a
// mutex so stop/reset never race with firing or leak goroutines.
type providerIdleTimer struct {
	mu      sync.Mutex
	timer   *time.Timer
	idle    time.Duration
	last    time.Time
	stopped bool
	cancel  context.CancelFunc
}

func newProviderIdleTimer(cancel context.CancelFunc, idle time.Duration) *providerIdleTimer {
	w := &providerIdleTimer{idle: idle, last: time.Now(), cancel: cancel}
	w.timer = time.AfterFunc(idle, w.onIdle)
	return w
}

func (w *providerIdleTimer) onIdle() {
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return
	}
	remaining := w.idle - time.Since(w.last)
	if remaining > 0 {
		// A read reset the deadline while this callback was waiting.
		w.timer.Reset(remaining)
		w.mu.Unlock()
		return
	}
	w.stopped = true
	cancel := w.cancel
	w.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (w *providerIdleTimer) touch() {
	w.mu.Lock()
	if !w.stopped {
		w.last = time.Now()
		w.timer.Reset(w.idle)
	}
	w.mu.Unlock()
}

func (w *providerIdleTimer) stop() {
	w.mu.Lock()
	w.stopped = true
	if w.timer != nil {
		w.timer.Stop()
	}
	w.mu.Unlock()
}

type providerIdleBody struct {
	io.ReadCloser
	idle *providerIdleTimer
}

func (b *providerIdleBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.idle.touch()
	}
	return n, err
}

// prepareBody validates the request JSON, maps freebuff-auto to the configured
// upstream model, and rejects any other explicit model before spend. It also
// returns the public model alias requested by the client so responses keep it.
func (c providerConfig) prepareBody(body []byte) ([]byte, string, bool, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
		return nil, "", false, &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
	}
	var model string
	if raw, ok := obj["model"]; ok && len(raw) > 0 {
		if err := json.Unmarshal(raw, &model); err != nil {
			return nil, "", false, &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
		}
	}
	var streamRequested bool
	if raw, ok := obj["stream"]; ok && len(raw) > 0 {
		_ = json.Unmarshal(raw, &streamRequested)
	}
	publicModel := model
	if model == "" || model == providerAutoModel {
		publicModel = providerAutoModel
		m, _ := json.Marshal(c.model)
		obj["model"] = m
	} else if model != c.model {
		return nil, "", false, &APIError{Status: http.StatusBadRequest, Code: "model_mismatch"}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, "", false, &APIError{Status: http.StatusBadRequest, Code: "invalid_request"}
	}
	return out, publicModel, streamRequested, nil
}

// providerRewriteResponseModel restores the public alias in one response object
// so clients see the model they asked for, never the internal upstream model.
// It rejects a top-level error field carried in an HTTP 200 response before the
// object is forwarded, and returns only a sanitized APIError. When requireChunk
// is set (a JSON fallback for a streaming request), the object must look like a
// chat completion chunk; a full response or arbitrary JSON is rejected.
func providerRewriteResponseModel(chunk []byte, publicModel string, requireChunk bool) ([]byte, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(chunk, &obj); err != nil || obj == nil {
		return nil, &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_bad_response"}
	}
	if raw, ok := obj["error"]; ok && !providerJSONNull(raw) {
		return nil, &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_bad_response"}
	}
	if requireChunk && !providerValidStreamChunk(obj) {
		return nil, &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_bad_response"}
	}
	if publicModel != "" {
		m, _ := json.Marshal(publicModel)
		obj["model"] = m
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_bad_response"}
	}
	return out, nil
}

func providerJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

func providerValidStreamChunk(obj map[string]json.RawMessage) bool {
	if raw, ok := obj["object"]; ok {
		var kind string
		if json.Unmarshal(raw, &kind) == nil && kind != "" && kind != "chat.completion.chunk" {
			return false
		}
	}
	raw, ok := obj["choices"]
	if !ok {
		return false
	}
	var choices []json.RawMessage
	if err := json.Unmarshal(raw, &choices); err != nil || choices == nil {
		return false
	}
	for _, rawiChoice := range choices {
		var choice map[string]json.RawMessage
		if err := json.Unmarshal(rawiChoice, &choice); err != nil || choice == nil {
			return false
		}
		if _, hasDelta := choice["delta"]; !hasDelta {
			if _, hasMessage := choice["message"]; hasMessage {
				return false
			}
		}
	}
	return true
}

func (c providerConfig) readJSON(r io.Reader, publicModel string, streamRequested bool, emit func([]byte) error) error {
	data, err := io.ReadAll(io.LimitReader(r, providerMaxJSONBytes+1))
	if err != nil {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
	}
	if len(data) > providerMaxJSONBytes {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' || !json.Valid(data) {
		return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_bad_response"}
	}
	data, err = providerRewriteResponseModel(data, publicModel, streamRequested)
	if err != nil {
		return err
	}
	return emit(data)
}

// providerReadSSELine reads one line without letting a peer force an unbounded
// allocation: bytes beyond max are rejected before they are appended.
func providerReadSSELine(rd *bufio.Reader, max int) ([]byte, error) {
	var line []byte
	for {
		frag, err := rd.ReadSlice('\n')
		if len(frag) > 0 {
			if len(line) > max-len(frag) {
				return nil, errProviderSSELineTooLong
			}
			line = append(line, frag...)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return line, err
	}
}

// readSSE parses an upstream event stream and passes each JSON chunk without
// SSE framing. An explicit [DONE] is required: EOF before it is a truncated
// stream and fails, so the HTTP handler never synthesizes a successful ending.
func (c providerConfig) readSSE(ctx context.Context, r io.Reader, publicModel string, emit func([]byte) error) error {
	rd := bufio.NewReaderSize(r, 64<<10)
	var dataLines []string
	flush := func() (done bool, err error) {
		if len(dataLines) == 0 {
			return false, nil
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = dataLines[:0]
		if payload == "" {
			return false, nil
		}
		if payload == "[DONE]" {
			return true, nil
		}
		if len(payload) > providerMaxJSONBytes || !json.Valid([]byte(payload)) {
			return false, &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_bad_response"}
		}
		chunk, rerr := providerRewriteResponseModel([]byte(payload), publicModel, false)
		if rerr != nil {
			return false, rerr
		}
		return false, emit(chunk)
	}

	for {
		lineBytes, err := providerReadSSELine(rd, providerMaxSSELineBytes)
		if errors.Is(err, errProviderSSELineTooLong) {
			return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_bad_response"}
		}
		if len(lineBytes) > 0 {
			line := strings.TrimRight(string(lineBytes), "\r\n")
			if line == "" {
				done, ferr := flush()
				if ferr != nil {
					return ferr
				}
				if done {
					return nil
				}
			} else if strings.HasPrefix(line, ":") {
				// comment / keep-alive
			} else {
				field, value, found := strings.Cut(line, ":")
				if found && field == "data" {
					value = strings.TrimPrefix(value, " ")
					dataLines = append(dataLines, value)
				}
			}
		}
		if err != nil {
			// A final event may arrive without its trailing blank line; still
			// require [DONE] before treating the stream as complete.
			if done, ferr := flush(); ferr != nil {
				return ferr
			} else if done {
				return nil
			}
			if errors.Is(err, io.EOF) {
				return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_bad_response"}
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
		}
	}
}

// upstreamStatusError maps upstream failures to sanitized gateway errors.
// Raw provider bodies and headers are never copied into the error.
func providerStatusError(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		return &APIError{
			Status:     http.StatusTooManyRequests,
			Code:       "rate_limit_exceeded",
			RetryAfter: providerValidRetryAfter(resp.Header.Get("Retry-After")),
		}
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return &APIError{Status: http.StatusBadRequest, Code: "upstream_rejected"}
	default:
		return &APIError{Status: http.StatusServiceUnavailable, Code: "upstream_unavailable"}
	}
}

// validRetryAfter returns the upstream value verbatim only when it is a valid
// HTTP Retry-After (delta-seconds or HTTP-date). Otherwise it returns "".
func providerValidRetryAfter(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 64 {
		return ""
	}
	if providerIsDeltaSeconds(v) {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil || n > 1<<32 {
			return ""
		}
		return v
	}
	if _, err := http.ParseTime(v); err == nil {
		return v
	}
	return ""
}

func providerIsDeltaSeconds(v string) bool {
	if v == "" {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	return true
}
