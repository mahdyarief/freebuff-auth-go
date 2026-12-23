package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

// nativeCatalogPath is the read-only server-driven Freebuff model catalog.
// The host is fixed to nativeBaseURL; nothing is taken from env or request.
const (
	nativeCatalogPath       = "/api/v1/freebuff/models"
	nativeCatalogProtocol   = 1
	nativeCatalogMaxBody    = 1 << 20
	nativeCatalogTimeout    = 20 * time.Second
	nativeCatalogOpenAccess = "open"
)

// nativeCatalogNow is a test seam; production uses the wall clock. It is used
// only to reject a catalog whose refreshAt has already passed.
var nativeCatalogNow = time.Now

// nativeModelsTimeout bounds the concurrent catalog and session probes together.
var nativeModelsTimeout = 5 * time.Second

// nativeCatalogWire is the bounded subset of the v1 catalog response the
// gateway understands (official common/src/types/freebuff-model-catalog.ts).
// Handle values are opaque: handles are per-account secrets
// and must never be exposed or persisted.
type nativeCatalogWire struct {
	FetchID   string         `json:"fetchId"`
	Protocol  int64          `json:"protocol"`
	Version   string         `json:"version"`
	IssuedAt  int64          `json:"issuedAt"`
	RefreshAt int64          `json:"refreshAt"`
	Rows      []nativeCatRow `json:"rows"`
}

type nativeCatRow struct {
	LegacyDigests []string `json:"legacyDigests"`
	Handle        string   `json:"handle"`
	Key           string   `json:"key"`
	DisplayName   string   `json:"displayName"`
	Access        string   `json:"access"`
	OpensAt       *int64   `json:"opensAt"`
}

// NativeModelEntry is one display row of an account's catalog: the public key,
// its human name and open/locked state. It never carries a private handle.
type NativeModelEntry struct {
	Key    string `json:"id"`
	Name   string `json:"name"`
	Open   bool   `json:"open"`
	Access string `json:"access"`
}

// fetchCatalog reads the pinned account's model catalog with one read-only GET
// and returns the open, released model keys mapped to their real multiplier or
// 0 when unknown. The v1 catalog carries no multiplier, so every value is 0.
// Any failure returns nil: callers treat a nil map as the catalog being
// unavailable and fall back to the active session model. It never creates a
// session, never spends, and never follows redirects.
func fetchCatalog(ctx context.Context, client *http.Client, token string) map[string]float64 {
	return parseCatalog(fetchCatalogBody(ctx, client, token), nativeCatalogNow().UnixMilli())
}
func fetchCatalogBody(ctx context.Context, client *http.Client, token string) []byte {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil || ctx.Err() != nil {
		return nil
	}
	if strings.ContainsAny(token, "\r\n") {
		return nil
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	// Copy so the caller's transport is reused while redirects are refused.
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	fetchCtx, cancel := context.WithTimeout(ctx, nativeCatalogTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, nativeBaseURL+nativeCatalogPath, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-freebuff-catalog-protocol", "1")

	resp, err := c.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, nativeCatalogMaxBody+1))
	if err != nil || len(body) > nativeCatalogMaxBody {
		return nil
	}
	return body
}

// parseCatalog returns the open, released keys. protocol must be 1, issuedAt
// and refreshAt are required Unix milliseconds, and a catalog whose refreshAt
// is already in the past (compared to nowMS) is refused as stale. hideModelPicker
// only affects presentation in other clients. opensAt is judged against the
// catalog's own issuedAt (server time), never the device clock.
func parseCatalog(body []byte, nowMS int64) map[string]float64 {
	var wire nativeCatalogWire
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil
	}
	if wire.Protocol != nativeCatalogProtocol {
		return nil
	}
	if wire.IssuedAt <= 0 || wire.RefreshAt <= 0 {
		return nil
	}
	if wire.RefreshAt < nowMS {
		return nil
	}
	out := make(map[string]float64, len(wire.Rows))
	for _, row := range wire.Rows {
		// Validate the raw key: reject padded or whitespace-bearing keys rather
		// than quietly trimming one into a valid-looking model.
		key := row.Key
		if key != strings.TrimSpace(key) || !httpValidModelName(key) {
			continue
		}
		if strings.HasPrefix(key, "fbm1.") {
			continue
		}
		if row.Access != nativeCatalogOpenAccess {
			continue
		}
		if row.OpensAt != nil && *row.OpensAt > wire.IssuedAt {
			continue
		}
		// The v1 wire has no multiplier; never guess one.
		out[key] = 0
	}
	return out
}

// NativeModels returns the pinned native account's catalog keys and the actual
// model of its active session (empty when none). Errors are dropped for
// consumers that only render the list.
func (s *Scheduler) NativeModels(ctx context.Context) (map[string]float64, string) {
	models, active, _ := s.nativeModels(ctx)
	return models, active
}

// NativeCatalog returns the pinned account's full model catalog (open and
// locked) with display names, sorted by key. It is read-only and never exposes
// a private handle.
func (s *Scheduler) NativeCatalog(ctx context.Context) ([]NativeModelEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c, token, err := s.nativeCatalogToken(ctx)
	if err != nil {
		return nil, err
	}
	body := fetchCatalogBody(ctx, c, token)
	if body == nil {
		return nil, &APIError{Status: http.StatusServiceUnavailable, Code: "catalog_unavailable"}
	}
	return parseCatalogEntries(body, nativeCatalogNow().UnixMilli()), nil
}

// nativeCatalogToken validates the native scheduler and returns a redirect-
// refusing client plus the pinned account's bearer token.
func (s *Scheduler) nativeCatalogToken(ctx context.Context) (*http.Client, string, error) {
	if s == nil || !s.nativeOnly {
		return nil, "", &APIError{Status: http.StatusNotFound, Code: "not_found"}
	}
	state, err := s.loadState()
	if err != nil {
		return nil, "", &APIError{Status: http.StatusServiceUnavailable, Code: "registry_unavailable"}
	}
	if apiErr := s.checkNativeState(state); apiErr != nil {
		return nil, "", apiErr
	}
	client, err := nativeHTTPClientFactory()
	if err != nil || client == nil {
		return nil, "", &APIError{Status: http.StatusServiceUnavailable, Code: "native_unavailable"}
	}
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	acctCtx := context.WithValue(ctx, accountContextKey{}, s.nativeKey)
	token, err := (nativeChatConfig{home: s.home}).accountToken(acctCtx)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			return nil, "", apiErr
		}
		return nil, "", &APIError{Status: http.StatusUnauthorized, Code: "unauthorized"}
	}
	return &c, token, nil
}

// parseCatalogEntries lists every displayable row (open or locked) by key,
// applying the same key and release filters as parseCatalog.
func parseCatalogEntries(body []byte, nowMS int64) []NativeModelEntry {
	var wire nativeCatalogWire
	if json.Unmarshal(body, &wire) != nil {
		return nil
	}
	if wire.Protocol != nativeCatalogProtocol || wire.IssuedAt <= 0 || wire.RefreshAt <= 0 || wire.RefreshAt < nowMS {
		return nil
	}
	out := make([]NativeModelEntry, 0, len(wire.Rows))
	for _, row := range wire.Rows {
		key := row.Key
		if key != strings.TrimSpace(key) || !httpValidModelName(key) || strings.HasPrefix(key, "fbm1.") {
			continue
		}
		if row.OpensAt != nil && *row.OpensAt > wire.IssuedAt {
			continue
		}
		name := strings.TrimSpace(row.DisplayName)
		if name == "" {
			name = key
		}
		open := row.Access == nativeCatalogOpenAccess
		access := row.Access
		if access == "" {
			access = "locked"
		}
		out = append(out, NativeModelEntry{Key: key, Name: name, Open: open, Access: access})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// nativeModels pins the catalog and session probe to the operator's active
// account. It performs bounded read-only GETs only: no session creation, no
// spend, no redirects, no account switching.
func (s *Scheduler) nativeModels(ctx context.Context) (map[string]float64, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c, token, err := s.nativeCatalogToken(ctx)
	if err != nil {
		return nil, "", err
	}
	// nil means the catalog is unavailable; an empty non-nil map is a valid
	// catalog with no models.
	modelsCtx, cancel := context.WithTimeout(ctx, nativeModelsTimeout)
	defer cancel()
	var wg sync.WaitGroup
	var models map[string]float64
	var info nativeSessionInfo
	var probeErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		models = fetchCatalog(modelsCtx, c, token)
	}()
	go func() {
		defer wg.Done()
		info, probeErr = nativeSession(modelsCtx, c, token, gatewayAutoModel)
	}()
	wg.Wait()
	if probeErr != nil {
		if errors.Is(modelsCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return models, "", &APIError{Status: http.StatusServiceUnavailable, Code: "native_timeout"}
		}
		if errors.Is(probeErr, context.Canceled) {
			return models, "", &APIError{Status: http.StatusServiceUnavailable, Code: "request_cancelled"}
		}
		var apiErr *APIError
		if errors.As(probeErr, &apiErr) {
			return models, "", apiErr
		}
		return models, "", &APIError{Status: http.StatusServiceUnavailable, Code: "native_unavailable"}
	}
	active := info.Model
	if active != "" && (active != strings.TrimSpace(active) || strings.HasPrefix(active, "fbm1.")) {
		active = ""
	}
	return models, active, nil
}

// Resolve a single public key from this account, without caching private handles.
func admissionSelection(body []byte, key string) (string, string, error) {
	now := nativeCatalogNow().UnixMilli()
	var w nativeCatalogWire
	fail := &APIError{Status: 503, Code: "catalog_unavailable"}
	if json.Unmarshal(body, &w) != nil || w.RefreshAt <= now {
		return "", "", fail
	}
	if _, ok := parseCatalog(body, now)[key]; !ok {
		return "", "", fail
	}
	valid := func(v string) bool {
		for _, r := range v {
			if r < 33 || r > 126 {
				return false
			}
		}
		return len(v) <= 16384
	}
	handle := ""
	for _, row := range w.Rows {
		if row.Key != key {
			continue
		}
		if handle != "" || row.Handle == "" || row.Handle == key || !valid(row.Handle) {
			return "", "", fail
		}
		handle = row.Handle
	}
	if handle == "" || !valid(w.FetchID) {
		return "", "", fail
	}
	return handle, w.FetchID, nil
}

// legacyDigest matches freebuffLegacyModelDigest over UTF-16 code units.
func legacyDigest(id string) string {
	a, b := uint32(0x811c9dc5), uint32(0x01000193^0x5bd1e995)
	for _, c := range utf16.Encode([]rune("freebuff-legacy-model:" + id)) {
		a = (a ^ uint32(c)) * 0x01000193
		b = (b ^ uint32(c)) * 0x5bd1e995
	}
	return fmt.Sprintf("%08x%08x", a, b)
}

func inferenceSelection(body []byte, id string) (string, string, error) {
	if !strings.Contains(id, "/") {
		return admissionSelection(body, id)
	}
	var w nativeCatalogWire
	fail := &APIError{Status: 503, Code: "catalog_unavailable"}
	if json.Unmarshal(body, &w) != nil {
		return "", "", fail
	}
	for _, r := range w.Rows {
		if r.Key == id {
			return admissionSelection(body, id)
		}
	}
	digest := legacyDigest(id)
	key := ""
	found := false
	for _, r := range w.Rows {
		for _, v := range r.LegacyDigests {
			if v != digest {
				continue
			}
			if found {
				return "", "", fail
			}
			found = true
			key = r.Key
			break
		}
	}
	if !found {
		return "", "", fail
	}
	return admissionSelection(body, key)
}
