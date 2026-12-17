// Package gateway implements the loopback OpenAI-compatible gateway.
package gateway

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// ChatFunc sends one OpenAI chat request to the upstream provider.
//
// body is the raw OpenAI JSON request. emit receives one response object for
// a non-streaming request, or each response chunk without SSE framing for a
// streaming request. The HTTP handler adds SSE framing and the final [DONE]
// marker.
type ChatFunc func(ctx context.Context, body []byte, emit func([]byte) error) error

// APIError describes an upstream failure as an HTTP status and a stable code.
//
// RetryAfter is copied from the upstream response only when present and valid.
// Callers must never invent a value and must never put secrets in Code.
type APIError struct {
	Status     int
	Code       string
	RetryAfter string
}

// Error implements error on the pointer receiver.
func (e *APIError) Error() string {
	if e == nil {
		return "gateway: api error"
	}
	return fmt.Sprintf("gateway: status=%d code=%q retry_after=%q", e.Status, e.Code, e.RetryAfter)
}

const gatewayAutoModel = "freebuff-auto"

// CatalogFunc returns the dynamic model catalog: open model IDs mapped to their
// Freebucks multiplier (0 means unknown), plus the actual active session model
// (empty when none). A nil map means the catalog could not be read; an empty
// non-nil map is a valid catalog with no models. It performs read-only lookups
// only.
type CatalogFunc func(context.Context) (map[string]float64, string)

// httpModelsCacheTTL coalesces client polling of /v1/models. It caches only the
// public display list of a successful lookup, never chat authorization.
const httpModelsCacheTTL = 2 * time.Second

type httpHandler struct {
	key      string
	models   []string
	modelSet map[string]struct{}
	catalog  CatalogFunc
	chat     ChatFunc
	// localCLIVersion is diagnostic metadata resolved once at native startup.
	localCLIVersion string

	cacheMu    sync.Mutex
	cacheUntil time.Time
	cacheIDs   []string
	cacheMults map[string]float64
	cacheName  string
}

// NewHandler returns the HTTP handler for the gateway inference endpoints.
//
// An empty key enables keyless mode. Callers must use keyless mode only on a
// loopback listener. models is the public model catalog; freebuff-auto is
// always present. The optional catalog, when supplied, adds dynamic model IDs
// to /v1/models and lets the chat endpoint accept them explicitly. chat
// performs the upstream request.
func NewHandler(key string, models []string, chat ChatFunc, catalog ...CatalogFunc) http.Handler {
	names := httpNormalizeModels(models)
	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		set[name] = struct{}{}
	}
	var cat CatalogFunc
	if len(catalog) > 0 {
		cat = catalog[0]
	}
	version := ""
	if cat != nil {
		version = localCLIVersionResolver()
	}
	return &httpHandler{
		key:             key,
		models:          names,
		modelSet:        set,
		catalog:         cat,
		chat:            chat,
		localCLIVersion: version,
	}
}

// httpValidModelName matches provider.go model name rules: printable,
// non-space, 1..256 bytes. This accepts vendor/name IDs consistently.
func httpValidModelName(model string) bool {
	if model == "" || len(model) > 256 {
		return false
	}
	for _, r := range model {
		if r < 32 || r == 127 || r == ' ' {
			return false
		}
	}
	return true
}

func httpNormalizeModels(models []string) []string {
	out := make([]string, 0, len(models)+1)
	seen := make(map[string]struct{}, len(models)+1)
	add := func(name string) {
		name = strings.TrimSpace(name)
		if !httpValidModelName(name) {
			return
		}
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	hasAuto := false
	for _, name := range models {
		if strings.TrimSpace(name) == gatewayAutoModel {
			hasAuto = true
		}
	}
	if !hasAuto {
		seen[gatewayAutoModel] = struct{}{}
		out = append(out, gatewayAutoModel)
	}
	for _, name := range models {
		add(name)
	}
	return out
}

func (h *httpHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	requestID := httpNewRequestID()
	w.Header().Set("X-Request-ID", requestID)
	sw := &httpStatusWriter{ResponseWriter: w}
	diag := &httpDiag{requestID: requestID, phase: "request"}
	defer func() {
		h.httpLogDiagnostics(diag, sw.status, time.Since(started))
	}()

	sw.Header().Set("X-Content-Type-Options", "nosniff")
	if !httpValidHost(r) {
		diag.errorCode = "invalid_host"
		httpWriteError(sw, http.StatusForbidden, "invalid_host", "Host is not allowed.")
		return
	}
	if !httpValidOrigin(r) {
		diag.errorCode = "invalid_origin"
		httpWriteError(sw, http.StatusForbidden, "invalid_origin", "Origin is not allowed.")
		return
	}
	switch r.URL.Path {
	case "/health":
		if r.Method != http.MethodGet {
			diag.errorCode = "method_not_allowed"
			httpMethodNotAllowed(sw, http.MethodGet)
			return
		}
		health := map[string]string{"status": "ok"}
		if h.localCLIVersion != "" {
			health["local_cli_version"] = h.localCLIVersion
		}
		httpWriteJSON(sw, http.StatusOK, health)
		diag.phase = "complete"
	case "/v1/models":
		if r.Method != http.MethodGet {
			diag.errorCode = "method_not_allowed"
			httpMethodNotAllowed(sw, http.MethodGet)
			return
		}
		if !h.httpAuthorize(sw, r, diag) {
			return
		}
		h.httpModels(r.Context(), sw)
		diag.phase = "complete"
	case "/v1/chat/completions":
		if r.Method != http.MethodPost {
			diag.errorCode = "method_not_allowed"
			httpMethodNotAllowed(sw, http.MethodPost)
			return
		}
		if !h.httpAuthorize(sw, r, diag) {
			return
		}
		h.httpChat(sw, r, diag)
	default:
		diag.errorCode = "not_found"
		httpWriteError(sw, http.StatusNotFound, "not_found", "Not found.")
	}
}

func httpValidHost(r *http.Request) bool {
	host := strings.TrimSpace(r.Host)
	if host == "" || strings.ContainsAny(host, " \t\r\n/\\@") {
		return false
	}
	name := host
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		name = parsed
	}
	name = strings.ToLower(strings.Trim(name, "[]"))
	if name == "localhost" {
		return true
	}
	ip := net.ParseIP(name)
	return ip != nil && ip.IsLoopback()
}

func httpValidOrigin(r *http.Request) bool {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 {
		return false
	}
	origin := strings.TrimSpace(values[0])
	if origin == "" || strings.EqualFold(origin, "null") {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	if u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	hostname := strings.ToLower(u.Hostname())
	if hostname == "" {
		return false
	}
	if hostname != "localhost" {
		ip := net.ParseIP(hostname)
		if ip == nil || !ip.IsLoopback() {
			return false
		}
	}
	return httpOriginMatchesHost(u, r.Host)
}

func httpOriginMatchesHost(u *url.URL, reqHost string) bool {
	reqHost = strings.TrimSpace(strings.ToLower(reqHost))
	originHost := strings.ToLower(u.Host)
	if reqHost == "" || originHost == "" {
		return false
	}
	defaultPort := "80"
	if strings.EqualFold(u.Scheme, "https") {
		defaultPort = "443"
	}
	oh, op := httpSplitHostPortDefault(originHost, defaultPort)
	rh, rp := httpSplitHostPortDefault(reqHost, defaultPort)
	return oh == rh && op == rp
}

func httpSplitHostPortDefault(hostPort, defaultPort string) (string, string) {
	if host, port, err := net.SplitHostPort(hostPort); err == nil {
		return strings.ToLower(strings.Trim(host, "[]")), port
	}
	if strings.HasPrefix(hostPort, "[") && strings.HasSuffix(hostPort, "]") {
		return strings.ToLower(strings.Trim(hostPort, "[]")), defaultPort
	}
	if strings.Contains(hostPort, ":") {
		// Bare IPv6 address without a port.
		return strings.ToLower(hostPort), defaultPort
	}
	return strings.ToLower(hostPort), defaultPort
}

func (h *httpHandler) httpAuthorize(w http.ResponseWriter, r *http.Request, diag *httpDiag) bool {
	if h.key == "" {
		return true
	}
	reject := func() bool {
		diag.phase = "auth"
		diag.errorCode = "invalid_api_key"
		w.Header().Set("WWW-Authenticate", "Bearer")
		httpWriteError(w, http.StatusUnauthorized, "invalid_api_key", "Invalid API key.")
		return false
	}
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return reject()
	}
	header := strings.TrimSpace(values[0])
	const prefix = "bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return reject()
	}
	got := strings.TrimSpace(header[len(prefix):])
	if subtle.ConstantTimeCompare([]byte(got), []byte(h.key)) != 1 {
		return reject()
	}
	return true
}

type httpModel struct {
	ID                  string   `json:"id"`
	Object              string   `json:"object"`
	Created             int64    `json:"created"`
	OwnedBy             string   `json:"owned_by"`
	Active              bool     `json:"active,omitempty"`
	FreebucksMultiplier *float64 `json:"freebucks_multiplier,omitempty"`
}

type httpModelList struct {
	Object string      `json:"object"`
	Data   []httpModel `json:"data"`
}

// httpCatalogModels returns the sorted, deduplicated public model IDs from the
// static catalog plus the dynamic catalog and the active session model. The
// active model is always included even when the catalog is unavailable.
func (h *httpHandler) httpCatalogModels(dyn map[string]float64, active string) (ids []string, multipliers map[string]float64) {
	multipliers = map[string]float64{}
	seen := map[string]struct{}{}
	add := func(name string) {
		name = strings.TrimSpace(name)
		if !httpValidModelName(name) {
			return
		}
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		ids = append(ids, name)
	}
	add(gatewayAutoModel)
	for _, name := range h.models {
		add(name)
	}
	active = strings.TrimSpace(active)
	if httpValidModelName(active) {
		add(active)
	}
	for name, mult := range dyn {
		if !httpValidModelName(name) {
			continue
		}
		add(name)
		if mult > 0 {
			multipliers[name] = mult
		}
	}
	sort.Strings(ids[1:])
	return ids, multipliers
}

// httpCachedCatalog returns the public display list, reusing a successful
// lookup for httpModelsCacheTTL. Only a successful catalog read is cached; a
// nil (unavailable) catalog is re-probed on the next request.
func (h *httpHandler) httpCachedCatalog(ctx context.Context) (ids []string, multipliers map[string]float64, active string) {
	now := time.Now()
	h.cacheMu.Lock()
	if h.cacheIDs != nil && now.Before(h.cacheUntil) {
		ids, multipliers, active = h.cacheIDs, h.cacheMults, h.cacheName
		h.cacheMu.Unlock()
		return ids, multipliers, active
	}
	h.cacheMu.Unlock()

	var dyn map[string]float64
	if h.catalog != nil {
		dyn, active = h.catalog(ctx)
	}
	active = strings.TrimSpace(active)
	ids, multipliers = h.httpCatalogModels(dyn, active)
	if h.catalog != nil && dyn == nil {
		return ids, multipliers, active
	}
	h.cacheMu.Lock()
	h.cacheIDs = ids
	h.cacheMults = multipliers
	h.cacheName = active
	h.cacheUntil = now.Add(httpModelsCacheTTL)
	h.cacheMu.Unlock()
	return ids, multipliers, active
}

func (h *httpHandler) httpModels(ctx context.Context, w http.ResponseWriter) {
	ids, multipliers, active := h.httpCachedCatalog(ctx)
	list := httpModelList{
		Object: "list",
		Data:   make([]httpModel, 0, len(ids)),
	}
	for _, name := range ids {
		m := httpModel{
			ID:      name,
			Object:  "model",
			Created: 0,
			OwnedBy: "freebuff",
			Active:  active != "" && name == active,
		}
		if mult, ok := multipliers[name]; ok {
			v := mult
			m.FreebucksMultiplier = &v
		}
		list.Data = append(list.Data, m)
	}
	httpWriteJSON(w, http.StatusOK, list)
}

type httpErrorEnvelope struct {
	Error httpErrorDetail `json:"error"`
}

type httpErrorDetail struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    string  `json:"code"`
}

func httpErrorType(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return "authentication_error"
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status >= 500:
		return "server_error"
	default:
		return "invalid_request_error"
	}
}

func httpErrorBody(status int, code, message string) []byte {
	body, err := json.Marshal(httpErrorEnvelope{
		Error: httpErrorDetail{
			Message: message,
			Type:    httpErrorType(status),
			Param:   nil,
			Code:    code,
		},
	})
	if err != nil {
		return []byte(`{"error":{"message":"Request failed.","type":"server_error","param":null,"code":"error"}}`)
	}
	return body
}

func httpWriteError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(httpErrorBody(status, code, message))
}

func httpWriteJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		httpWriteError(w, http.StatusInternalServerError, "internal_error", "Internal server error.")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func httpMethodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	httpWriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
}

type httpFailure struct {
	status     int
	code       string
	message    string
	retryAfter string
}

func httpClassifyUpstreamError(err error) httpFailure {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr != nil {
		status := apiErr.Status
		if status < 400 || status > 599 {
			status = http.StatusServiceUnavailable
		}
		code := httpSanitizeCode(apiErr.Code, status)
		retryAfter := ""
		if httpValidRetryAfter(apiErr.RetryAfter) {
			retryAfter = strings.TrimSpace(apiErr.RetryAfter)
		}
		return httpFailure{
			status:     status,
			code:       code,
			message:    httpMessageFor(status, code),
			retryAfter: retryAfter,
		}
	}
	if errors.Is(err, httpErrBadResponse) {
		return httpFailure{
			status:  http.StatusServiceUnavailable,
			code:    "upstream_bad_response",
			message: "Upstream returned an invalid response.",
		}
	}
	return httpFailure{
		status:  http.StatusServiceUnavailable,
		code:    "upstream_unavailable",
		message: "Upstream is unavailable.",
	}
}

func httpWriteUpstreamError(w http.ResponseWriter, err error) {
	failure := httpClassifyUpstreamError(err)
	if failure.retryAfter != "" {
		w.Header().Set("Retry-After", failure.retryAfter)
	}
	httpWriteError(w, failure.status, failure.code, failure.message)
}

func httpSanitizeCode(code string, status int) string {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 64 {
		return httpDefaultCode(status)
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return httpDefaultCode(status)
	}
	return code
}

func httpDefaultCode(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "invalid_request"
	case http.StatusUnauthorized:
		return "unauthorized"
	case http.StatusForbidden:
		return "forbidden"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusTooManyRequests:
		return "rate_limit_exceeded"
	case http.StatusServiceUnavailable:
		return "upstream_unavailable"
	case http.StatusInternalServerError:
		return "internal_error"
	}
	if status >= 500 {
		return "server_error"
	}
	return "error"
}

func httpMessageFor(status int, code string) string {
	switch code {
	case "session_start_required":
		return "No active Freebuff session. Start the official Freebuff CLI with the chosen model, then resend the message."
	case "catalog_unavailable":
		return "The model catalog is unavailable. Try again later."
	case "update_required":
		return "Freebuff rejected this client. Check for an official Freebuff update."
	case "model_mismatch":
		return "The requested model does not match the active session model."
	case "insufficient_funds", "insufficient_balance":
		return "Insufficient balance."
	case "rate_limit_exceeded", "rate_limited":
		return "Rate limit exceeded."
	case "upstream_unavailable":
		return "Upstream is unavailable."
	case "upstream_bad_response":
		return "Upstream returned an invalid response."
	case "unverifiable_state":
		return "Upstream state cannot be verified."
	case "queue_timeout":
		return "The session stayed busy for too long."
	}
	switch status {
	case http.StatusBadRequest:
		return "Invalid request."
	case http.StatusUnauthorized:
		return "Unauthorized."
	case http.StatusForbidden:
		return "Forbidden."
	case http.StatusNotFound:
		return "Not found."
	case http.StatusConflict:
		return "Conflict."
	case http.StatusRequestEntityTooLarge:
		return "Request is too large."
	case http.StatusUnsupportedMediaType:
		return "Unsupported media type."
	case http.StatusTooManyRequests:
		return "Rate limit exceeded."
	case http.StatusServiceUnavailable:
		return "Upstream is unavailable."
	}
	if status >= 500 {
		return "Server error."
	}
	return "Request failed."
}

func httpValidRetryAfter(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			_, err := http.ParseTime(value)
			return err == nil
		}
	}
	return true
}
