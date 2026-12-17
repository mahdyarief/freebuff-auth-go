package gateway

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

func nativeSessionBody() string {
	return `{"freebucks":{"balance":12,"daily":{"remaining":12}}}`
}

// withNativeCreditsClient swaps the native credits test seam and restores it.
func withNativeCreditsClient(t *testing.T, fn func() *http.Client) {
	t.Helper()
	old := nativeCreditsHTTPClient
	nativeCreditsHTTPClient = fn
	t.Cleanup(func() { nativeCreditsHTTPClient = old })
}

// Native credit lookup pins the official origin and ignores an env base URL
// override outside the sandbox.
func TestNativeCredits_IgnoresEnvBaseURLAndPinsOfficialHost(t *testing.T) {
	// The suite runs under scripts/sandbox.sh which sets the sandbox marker;
	// native egress is disabled there, so clear it for this outside-sandbox
	// test and assert the pinned host instead.
	t.Setenv("FREEBUFF_AUTH_SANDBOX", "")
	t.Setenv("FREEBUFF_AUTH_API_URL", "http://127.0.0.1:9")
	t.Setenv("NEXT_PUBLIC_CODEBUFF_APP_URL", "http://127.0.0.1:9")

	var got string
	withNativeCreditsClient(t, func() *http.Client {
		return &http.Client{Transport: nativeRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			got = r.URL.Scheme + "://" + r.URL.Host
			return nativeResp(200, nativeSessionBody(), nil), nil
		})}
	})

	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	st, err := (&registry.Manager{Root: home, OriginalDir: home}).List()
	if err != nil || len(st.Accounts) != 1 {
		t.Fatalf("setup: %v", err)
	}
	s := newCLIScheduler(home, nil, true)
	entry, err := s.doFetchCredits(context.Background(), st.Accounts[0], false)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if entry.Status != credits.StatusOK || entry.Snapshot == nil {
		t.Fatalf("unexpected entry %+v", entry)
	}
	if got != nativeBaseURL {
		t.Fatalf("native lookup hit %q, want pinned %q", got, nativeBaseURL)
	}
}

// Native credit lookup refuses redirects so the request cannot leave the fixed
// host, and is disabled entirely inside the sandbox (no egress).
func TestNativeCredits_RefusesRedirectAndSandboxEgress(t *testing.T) {
	t.Setenv("FREEBUFF_AUTH_SANDBOX", "")
	var calls int32
	withNativeCreditsClient(t, func() *http.Client {
		return &http.Client{Transport: nativeRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			atomic.AddInt32(&calls, 1)
			return nativeResp(302, ``, map[string]string{"Location": "https://evil.invalid/x"}), nil
		})}
	})
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	st, _ := (&registry.Manager{Root: home, OriginalDir: home}).List()
	s := newCLIScheduler(home, nil, true)
	if _, err := s.doFetchCredits(context.Background(), st.Accounts[0], false); err == nil {
		t.Fatal("redirect must fail, not be followed")
	}
	if calls != 1 {
		t.Fatalf("redirect was followed: calls=%d", calls)
	}

	// Inside the sandbox native credits are disabled and never egress.
	t.Setenv("FREEBUFF_AUTH_SANDBOX", t.TempDir())
	calls = 0
	if _, err := s.doFetchCredits(context.Background(), st.Accounts[0], false); err == nil {
		t.Fatal("native credits must be disabled in the sandbox")
	}
	if calls != 0 {
		t.Fatalf("sandboxed native credits made %d requests, want 0", calls)
	}
}

// Only whitelisted error codes are relayed; arbitrary server strings are not.
func TestIsNativeErrorCode_WhitelistOnly(t *testing.T) {
	for _, ok := range []string{"rate_limited", "session_superseded", "model_unavailable", "waiting_room_required"} {
		if !isNativeErrorCode(ok) {
			t.Errorf("%q should be allowed", ok)
		}
	}
	for _, bad := range []string{"", "Freebucks exceeded", "some_random_code", "UPPER", "code-with-dash", strings.Repeat("a", 129)} {
		if isNativeErrorCode(bad) {
			t.Errorf("%q must be rejected", bad)
		}
	}
}
