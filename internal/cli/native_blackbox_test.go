package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

// newNativeBlackboxEnv prepares an isolated auth home under the sandbox and
// clears every external provider variable so a test controls the full CLI
// environment. It fails the test if the real network could be reached by
// accident: FREEBUFF_AUTH_API_URL points at this local recorder and must record
// zero requests.
func newNativeBlackboxEnv(t *testing.T) (root string, hits *int, cleanup func()) {
	t.Helper()
	root, envCleanup := setupTestEnv(t)
	clearGatewayExternalEnv(t)
	count := 0
	hits = &count
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	t.Setenv("FREEBUFF_AUTH_API_URL", srv.URL)
	srv.Client().Transport = &http.Transport{Proxy: nil}
	cleanup = func() {
		srv.Close()
		envCleanup()
	}
	return root, hits, cleanup
}

func TestNativeBlackbox_NoAccountsFailsClosed(t *testing.T) {
	root, hits, cleanup := newNativeBlackboxEnv(t)
	defer cleanup()

	for _, args := range [][]string{
		{"serve"},
		{"serve", "--native", "--keyless"},
		{"serve", "--native"},
	} {
		out, err := captureStdout(t, func() error { return Run(args) })
		if err == nil {
			t.Fatalf("%v: expected fail-closed error with no accounts", args)
		}
		if strings.TrimSpace(out) != "" {
			t.Fatalf("%v: unexpected stdout: %q", args, out)
		}
		if _, statErr := os.Stat(filepath.Join(root, gatewayKeyFileName)); !os.IsNotExist(statErr) {
			t.Fatalf("%v: no-account run created a gateway key file: %v", args, statErr)
		}
	}
	if *hits != 0 {
		t.Fatalf("no-account run contacted the balance API %d time(s)", *hits)
	}
}

func TestNativeBlackbox_ExternalEnvIsolated(t *testing.T) {
	root, hits, cleanup := newNativeBlackboxEnv(t)
	defer cleanup()

	var upstreamHits int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		http.Error(w, "unexpected upstream request", http.StatusBadGateway)
	}))
	defer upstream.Close()
	upstreamURL := upstream.URL + "/v1"

	// Any single external provider variable must block --native before
	// listening, never combining native and external providers.
	for _, kv := range [][2]string{
		{"FREEBUFF_GATEWAY_UPSTREAM_URL", upstreamURL},
		{"FREEBUFF_GATEWAY_UPSTREAM_KEY", "fake-external-key"},
		{"FREEBUFF_GATEWAY_MODEL", "fake-external-model"},
	} {
		clearGatewayExternalEnv(t)
		t.Setenv(kv[0], kv[1])
		out, err := captureStdout(t, func() error {
			return Run([]string{"serve", "--native", "--keyless"})
		})
		if err == nil {
			t.Fatalf("%s set: expected --native to refuse external env", kv[0])
		}
		if !strings.Contains(err.Error(), "--native") || !strings.Contains(err.Error(), kv[0]) {
			t.Fatalf("%s set: unexpected error: %v", kv[0], err)
		}
		if strings.Contains(out, kv[1]) {
			t.Fatalf("%s set: external value leaked to stdout", kv[0])
		}
		if _, statErr := os.Stat(filepath.Join(root, gatewayKeyFileName)); !os.IsNotExist(statErr) {
			t.Fatalf("%s set: unexpected key file: %v", kv[0], statErr)
		}
	}

	clearGatewayExternalEnv(t)
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_URL", upstreamURL)
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_KEY", "fake-external-key")
	t.Setenv("FREEBUFF_GATEWAY_MODEL", "fake-external-model")
	if _, err := captureStdout(t, func() error {
		return Run([]string{"serve", "--native", "--keyless"})
	}); err == nil {
		t.Fatal("all external vars set: expected --native to refuse")
	}
	if upstreamHits != 0 {
		t.Fatalf("external upstream was contacted %d time(s) in --native mode", upstreamHits)
	}
	if *hits != 0 {
		t.Fatalf("balance API was contacted %d time(s)", *hits)
	}
}

func TestNativeBlackbox_KeylessAndNoSecrets(t *testing.T) {
	root, hits, cleanup := newNativeBlackboxEnv(t)
	defer cleanup()

	const (
		canaryToken    = "fake-canary-native-token-7f3d9a"
		canaryEmail    = "canary-native@example.test"
		canaryDevice   = "fake-canary-device-key-4b21c8"
		canaryUserID   = "canary-native-user-91e2"
		canaryDeviceID = "fake-canary-profile-55c0"
	)

	profileDir := filepath.Join(root, "profiles", "user-canary")
	if err := os.MkdirAll(profileDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The profile is intentionally incomplete (no login token) so the native
	// path must fail closed locally before any network use. It still carries
	// canary identity and device values that must never appear in output.
	creds := `{"default":{"id":"` + canaryDeviceID + `","user_id":"` + canaryUserID + `",` +
		`"email":"` + canaryEmail + `","fingerprintId":"fp-canary","fingerprintHash":"fh-canary"}}`
	credsPath := filepath.Join(profileDir, "credentials.json")
	if err := os.WriteFile(credsPath, []byte(creds), 0o600); err != nil {
		t.Fatal(err)
	}
	devicePath := filepath.Join(profileDir, "device-key.json")
	device := `{"version":1,"publicKey":"` + canaryDevice + `","privateKey":"` + canaryToken + `","registrations":{}}`
	if err := os.WriteFile(devicePath, []byte(device), 0o600); err != nil {
		t.Fatal(err)
	}

	state := registry.State{
		Version:  1,
		Accounts: []registry.Account{{Key: "canary-key", UserID: canaryUserID, Email: canaryEmail, ConfigDir: profileDir, Original: true}},
		Active:   "canary-key",
	}
	if err := registry.WriteState(filepath.Join(root, "accounts.json"), &state); err != nil {
		t.Fatal(err)
	}
	before := fileHash(t, credsPath)

	out, err := captureStdout(t, func() error {
		return Run([]string{"serve", "--native", "--keyless"})
	})
	if err == nil {
		t.Fatal("expected fail-closed error without credentials or an existing authorized active idle session")
	}
	if strings.TrimSpace(out) != "" {
		t.Fatalf("unexpected stdout: %q", out)
	}
	if _, statErr := os.Stat(filepath.Join(root, gatewayKeyFileName)); !os.IsNotExist(statErr) {
		t.Fatalf("keyless --native created a gateway key file: %v", statErr)
	}
	combined := err.Error() + "\n" + out
	for _, secret := range []string{canaryToken, canaryEmail, canaryUserID, canaryDevice, canaryDeviceID} {
		if strings.Contains(combined, secret) {
			t.Fatalf("native failure leaked secret %q in output/error", secret)
		}
	}
	if after := fileHash(t, credsPath); after != before {
		t.Fatal("native failure modified credentials.json")
	}
	if entries, readErr := os.ReadDir(filepath.Join(root, "run")); readErr == nil && len(entries) != 0 {
		t.Fatalf("native failure created run records: %d", len(entries))
	}
	if *hits != 0 {
		t.Fatalf("native failure contacted the balance API %d time(s)", *hits)
	}
}

func TestNativeBlackbox_NoRealNetwork(t *testing.T) {
	_, hits, cleanup := newNativeBlackboxEnv(t)
	defer cleanup()

	// A recorder in place of the real endpoints: any request is a failure. With
	// no preconditions met the native path must fail closed before dialing.
	var externalHits int
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalHits++
		w.WriteHeader(http.StatusNoContent)
	}))
	defer external.Close()
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_URL", external.URL+"/v1")
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_KEY", "fake")
	t.Setenv("FREEBUFF_GATEWAY_MODEL", "fake")

	_, err := captureStdout(t, func() error {
		return Run([]string{"serve", "--native", "--keyless"})
	})
	if err == nil {
		t.Fatal("expected --native to fail before any network use")
	}
	if externalHits != 0 || *hits != 0 {
		t.Fatalf("unexpected network requests: external=%d balance=%d", externalHits, *hits)
	}
}

func fileHash(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
