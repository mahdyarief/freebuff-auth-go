package credits

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/testutil/fakeapi"
)

func TestParseSession_FullResponse(t *testing.T) {
	body := `{"freebucks":{"balance":42,"daily":{"limit":100,"spent":58,"remaining":42,"resetAt":"2026-12-01T00:00:00Z","streakBonus":5,"note":"hello"},"wallet":{"balance":0,"monthlyBonus":10,"monthlyUsage":10},"quotaExempt":false}}`

	snap, err := ParseSession([]byte(body))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !snap.Available {
		t.Fatal("expected available snapshot")
	}
	if v, ok := snap.Total(); !ok || v != 42 {
		t.Fatalf("expected total 42, got %v/%v", v, ok)
	}
	if snap.Daily == nil || snap.Daily.Note != "hello" || snap.Daily.ResetAt == "" {
		t.Fatalf("daily fields lost: %+v", snap.Daily)
	}
	if snap.Wallet == nil || snap.Wallet.MonthlyBonus == nil {
		t.Fatalf("wallet fields lost: %+v", snap.Wallet)
	}
}

func TestParseSession_OldAndMissingShapes(t *testing.T) {
	old, err := ParseSession([]byte(`{"freebucks":{"balance":7}}`))
	if err != nil {
		t.Fatalf("old shape: %v", err)
	}
	if !old.Available || old.Daily != nil || old.Wallet != nil {
		t.Fatalf("old shape should keep only balance: %+v", old)
	}
	if v, ok := old.Total(); !ok || v != 7 {
		t.Fatalf("expected total 7, got %v/%v", v, ok)
	}

	missing, err := ParseSession([]byte(`{"user":{"id":"u-1"}}`))
	if err != nil {
		t.Fatalf("missing shape: %v", err)
	}
	if missing.Available {
		t.Fatal("expected unavailable snapshot")
	}
	if _, ok := missing.Total(); ok {
		t.Fatal("expected no total")
	}
}

func TestParseSession_EmptyAndInvalid(t *testing.T) {
	empty, err := ParseSession([]byte(`{}`))
	if err != nil {
		t.Fatalf("empty object: %v", err)
	}
	if empty.Available {
		t.Fatal("expected unavailable")
	}

	if _, err := ParseSession([]byte(`not json`)); err == nil {
		t.Fatal("expected an error for invalid JSON")
	}
}

func TestFetch_SendsOnlyAllowedHeaders(t *testing.T) {
	srv := fakeapi.New()
	defer srv.Close()
	srv.SetBalance("fake-token-1", 42)

	client := New(srv.URL())
	client.Timezone = "Asia/Jakarta"

	snap, err := client.Fetch(context.Background(), "fake-token-1")
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if v, ok := snap.Total(); !ok || v != 42 {
		t.Fatalf("expected 42, got %v/%v", v, ok)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	if reqs[0].Method != http.MethodGet {
		t.Fatalf("expected GET, got %s", reqs[0].Method)
	}
	for _, forbidden := range []string{
		"x-freebuff-heartbeat", "x-fb-instance", "x-fb-multi-session",
		"x-fb-takeover", "x-fb-device-signature", "x-fb-model",
	} {
		if reqs[0].Header.Get(forbidden) != "" {
			t.Fatalf("forbidden header %s was sent", forbidden)
		}
	}
	if !strings.HasPrefix(reqs[0].Header.Get("Authorization"), "Bearer ") {
		t.Fatal("missing bearer token")
	}
	// The token must never leak into the URL.
	if strings.Contains(reqs[0].Query, "fake-token-1") {
		t.Fatal("token leaked into query string")
	}
}

func TestFetch_UnknownTokenIsAuthError(t *testing.T) {
	srv := fakeapi.New()
	defer srv.Close()

	_, err := New(srv.URL()).Fetch(context.Background(), "nope")
	if !errors.Is(err, ErrAuth) {
		t.Fatalf("expected ErrAuth, got %v", err)
	}
	if strings.Contains(err.Error(), "nope") {
		t.Fatal("token leaked into the error")
	}
}

func TestFetch_Timeout(t *testing.T) {
	srv := fakeapi.New()
	defer srv.Close()
	srv.SetBalance("fake-token-1", 42)
	srv.SetMode(fakeapi.ModeSlow)

	client := New(srv.URL())
	client.Timeout = 50 * time.Millisecond

	if _, err := client.Fetch(context.Background(), "fake-token-1"); !errors.Is(err, ErrNetwork) {
		t.Fatalf("expected ErrNetwork on timeout, got %v", err)
	}
}

func TestFetch_FallsBackToUsageWhenSessionMissing(t *testing.T) {
	srv := fakeapi.New()
	defer srv.Close()
	srv.SetMode(fakeapi.ModeSession404)
	srv.SetBalance("token-usage", 21)

	client := New(srv.URL())
	snap, err := client.Fetch(context.Background(), "token-usage")
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if v, ok := snap.Total(); !ok || v != 21 {
		t.Fatalf("expected the usage balance 21, got %v/%v", v, ok)
	}
	if snap.Daily == nil || snap.Daily.ResetAt == "" {
		t.Fatalf("next_quota_reset should become the daily reset: %+v", snap.Daily)
	}

	var sawUsage bool
	for _, req := range srv.Requests() {
		if strings.Contains(req.Query, "token-usage") || strings.Contains(req.Path, "token-usage") {
			t.Fatal("the token leaked into the URL")
		}
		if req.Header.Get("Authorization") == "Bearer token-usage" && req.Path == UsagePath {
			t.Fatal("the fallback must not send the token in a header")
		}
		if req.Path == UsagePath {
			sawUsage = true
			if req.Method != http.MethodPost {
				t.Fatalf("usage fallback should POST, got %s", req.Method)
			}
			if !strings.Contains(req.Body, `"fingerprintId":"cli-usage"`) {
				t.Fatalf("unexpected usage body: %s", req.Body)
			}
			if !strings.Contains(req.Body, `"authToken":"token-usage"`) {
				t.Fatalf("the token should travel in the body: %s", req.Body)
			}
		}
	}
	if !sawUsage {
		t.Fatal("the usage endpoint was never called")
	}
}

func TestFetch_SourceControlsTheEndpoint(t *testing.T) {
	srv := fakeapi.New()
	defer srv.Close()
	srv.SetMode(fakeapi.ModeSession404)
	srv.SetBalance("token-src", 5)

	// session only: no fallback, the endpoint is reported as unsupported.
	sessionOnly := New(srv.URL())
	sessionOnly.Source = SourceSession
	if _, err := sessionOnly.Fetch(context.Background(), "token-src"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}

	// usage only: never touches the session endpoint.
	before := len(srv.Requests())
	usageOnly := New(srv.URL())
	usageOnly.Source = SourceUsage
	snap, err := usageOnly.Fetch(context.Background(), "token-src")
	if err != nil {
		t.Fatalf("usage source: %v", err)
	}
	if v, ok := snap.Total(); !ok || v != 5 {
		t.Fatalf("expected 5, got %v/%v", v, ok)
	}
	for _, req := range srv.Requests()[before:] {
		if req.Path == SessionPath {
			t.Fatal("consuming the usage source must not call the session endpoint")
		}
	}
}

func TestFormat(t *testing.T) {
	bal := 42.0
	fresh := &Snapshot{Available: true, Balance: &bal}

	if got := Format(fresh, StatusOK); got != "42" {
		t.Fatalf("expected 42, got %q", got)
	}
	if got := Format(fresh, StatusStale); got != "42*" {
		t.Fatalf("expected 42*, got %q", got)
	}
	if got := Format(nil, StatusAuth); got != "!auth" {
		t.Fatalf("expected !auth, got %q", got)
	}
	if got := Format(nil, StatusUnknown); got != "—" {
		t.Fatalf("expected dash, got %q", got)
	}
	if got := Format(&Snapshot{Available: true, QuotaExempt: true}, StatusOK); got != "∞" {
		t.Fatalf("expected ∞, got %q", got)
	}
}

func TestCache_TTLAndPersistence(t *testing.T) {
	home := t.TempDir()
	cache := NewCache(home)

	bal := 12.0
	entry := Entry{Snapshot: &Snapshot{Available: true, Balance: &bal, FetchedAt: time.Now()}, Status: StatusOK}
	if err := cache.Put("acc-1", entry); err != nil {
		t.Fatalf("put: %v", err)
	}

	got, found, fresh := cache.Get("acc-1", time.Minute)
	if !found || !fresh {
		t.Fatalf("expected fresh entry, got found=%v fresh=%v", found, fresh)
	}
	if v, _ := got.Snapshot.Total(); v != 12 {
		t.Fatalf("expected 12, got %v", v)
	}

	// Expired TTL reports stale, not missing.
	if _, found, fresh = cache.Get("acc-1", time.Nanosecond); !found || fresh {
		t.Fatalf("expected stale entry, got found=%v fresh=%v", found, fresh)
	}

	// Unknown keys are missing.
	if _, found, _ := cache.Get("nope", time.Minute); found {
		t.Fatal("unexpected entry for unknown key")
	}
}

func TestCache_NeverStoresTokens(t *testing.T) {
	home := t.TempDir()
	cache := NewCache(home)
	bal := 1.0
	if err := cache.Put("acc-1", Entry{Snapshot: &Snapshot{Available: true, Balance: &bal, FetchedAt: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	data, err := osReadFile(cache.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "fake-token") || strings.Contains(string(data), "Bearer") {
		t.Fatalf("cache must not contain credentials: %s", data)
	}
}

func TestIsLoopback(t *testing.T) {
	for _, base := range []string{"http://127.0.0.1:8080", "http://localhost:1234", "http://[::1]:9000"} {
		if !IsLoopback(base) {
			t.Fatalf("%s should be loopback", base)
		}
	}
	for _, base := range []string{"https://codebuff.com", "https://example.test", ""} {
		if IsLoopback(base) {
			t.Fatalf("%s should not be loopback", base)
		}
	}
}

func osReadFile(path string) ([]byte, error) { return os.ReadFile(path) }
