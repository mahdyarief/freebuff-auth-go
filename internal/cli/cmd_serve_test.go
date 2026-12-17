package cli

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseServeOptions(t *testing.T) {
	opts, err := parseServeOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if opts.port != 8877 || opts.host != "127.0.0.1" || !opts.keyless || opts.keyed || opts.native || opts.external || opts.useExternal() {
		t.Fatalf("defaults = %+v", opts)
	}
	opts, err = parseServeOptions([]string{"--port=9000", "--host", "::1", "--keyless", "--native"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.port != 9000 || opts.host != "::1" || !opts.keyless || !opts.native || opts.useExternal() {
		t.Fatalf("parsed = %+v", opts)
	}
	opts, err = parseServeOptions([]string{"--external"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.native || !opts.external || !opts.useExternal() {
		t.Fatalf("--external = %+v", opts)
	}
	if _, err := parseServeOptions([]string{"--native", "--external"}); err == nil {
		t.Fatal("--native with --external must be rejected")
	}
	opts, err = parseServeOptions([]string{"--native"})
	if err != nil {
		t.Fatal(err)
	}
	if !opts.native || !opts.keyless || opts.keyed || opts.port != 8877 || opts.host != "127.0.0.1" {
		t.Fatalf("native = %+v", opts)
	}
	opts, err = parseServeOptions([]string{"--keyed"})
	if err != nil {
		t.Fatal(err)
	}
	if !opts.keyed || opts.keyless {
		t.Fatalf("--keyed = %+v", opts)
	}
	opts, err = parseServeOptions([]string{"--port", "8318"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.port != 8318 {
		t.Fatalf("port = %d", opts.port)
	}

	// --keyed and --keyless conflict in either order.
	for _, args := range [][]string{{"--keyed", "--keyless"}, {"--keyless", "--keyed"}} {
		if _, err := parseServeOptions(args); err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
			t.Errorf("%v: expected mutually-exclusive error, got %v", args, err)
		}
	}

	bad := [][]string{
		{"--port"},
		{"--port", "0"},
		{"--port", "65536"},
		{"--port", "abc"},
		{"--port", "-1"},
		{"--host", "0.0.0.0"},
		{"--host", "192.168.1.10"},
		{"--host"},
		{"--native=true"},
		{"--bogus"},
		{"extra"},
	}
	for _, args := range bad {
		if _, err := parseServeOptions(args); err == nil {
			t.Errorf("%v: expected error", args)
		}
	}
}

func TestParseMonitorOptions(t *testing.T) {
	opts, err := parseMonitorOptions(nil)
	if err != nil || opts.once || opts.json {
		t.Fatalf("defaults = %+v, err=%v", opts, err)
	}
	opts, err = parseMonitorOptions([]string{"--json"})
	if err != nil || !opts.once || !opts.json {
		t.Fatalf("--json = %+v, err=%v", opts, err)
	}
	if _, err := parseMonitorOptions([]string{"--bogus"}); err == nil {
		t.Fatal("expected unknown flag error")
	}
}

func TestLoadOrCreateGatewayKey(t *testing.T) {
	home := t.TempDir()
	key1, created, err := loadOrCreateGatewayKey(home)
	if err != nil {
		t.Fatal(err)
	}
	if !created || !strings.HasPrefix(key1, gatewayKeyPrefix) || len(key1) <= len(gatewayKeyPrefix) {
		t.Fatalf("created key = %q created=%v", key1, created)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(gatewayKeyPath(home))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("key file mode = %o, want 600", info.Mode().Perm())
		}
	}
	key2, created2, err := loadOrCreateGatewayKey(home)
	if err != nil {
		t.Fatal(err)
	}
	if created2 || key2 != key1 {
		t.Fatalf("second load = %q created=%v, want same key", key2, created2)
	}
}

func TestLoadOrCreateGatewayKeyEmptyFileFails(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, gatewayKeyFileName), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadOrCreateGatewayKey(home); err == nil {
		t.Fatal("expected error for empty key file")
	}
}

func TestServeKeylessDefaultsToNativeAndCreatesNoKey(t *testing.T) {
	root, cleanup := setupTestEnv(t)
	defer cleanup()
	clearGatewayExternalEnv(t)

	for _, args := range [][]string{{"serve"}, {"serve", "--keyless"}, {"serve", "--keyless", "--native"}} {
		err := Run(args)
		if err == nil {
			t.Fatalf("%v: expected native provider to fail closed in sandbox", args)
		}
		if _, statErr := os.Stat(filepath.Join(root, gatewayKeyFileName)); !os.IsNotExist(statErr) {
			t.Fatalf("%v: keyless mode created a key file: %v", args, statErr)
		}
	}
}

func TestServeDefaultRefusesExternalSettingsWithoutExternalFlag(t *testing.T) {
	root, cleanup := setupTestEnv(t)
	defer cleanup()
	clearGatewayExternalEnv(t)
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_URL", "https://upstream.example/v1")
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_KEY", "test-key")
	t.Setenv("FREEBUFF_GATEWAY_MODEL", "test-model")

	for _, args := range [][]string{{"serve", "--keyless"}, {"serve", "--keyless", "--native"}} {
		err := Run(args)
		if err == nil {
			t.Fatalf("%v: expected external settings to be refused without --external", args)
		}
		if !strings.Contains(err.Error(), "--external") {
			t.Fatalf("%v: error lacks actionable --external hint: %v", args, err)
		}
		if _, statErr := os.Stat(filepath.Join(root, gatewayKeyFileName)); !os.IsNotExist(statErr) {
			t.Fatalf("%v: refused run created a key file: %v", args, statErr)
		}
	}
	if err := Run([]string{"serve", "--keyless", "--native", "--external"}); err == nil || !strings.Contains(err.Error(), "--external") {
		t.Fatalf("mixed flags: expected actionable error, got %v", err)
	}
}

func TestServeRefusesNonLoopbackHost(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()
	clearGatewayExternalEnv(t)
	err := Run([]string{"serve", "--host", "0.0.0.0"})
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("expected loopback refusal, got %v", err)
	}
}

func TestServeHelpRegistered(t *testing.T) {
	c, ok := findCommand("serve")
	if !ok || c.Group != groupServe || !strings.Contains(c.Args, "monitor") || !strings.Contains(c.Args, "--native") {
		t.Fatalf("serve help = %+v ok=%v", c, ok)
	}
	out, err := captureStdout(t, func() error { return Run([]string{"help"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "serve") || !strings.Contains(out, "Gateway") {
		t.Fatalf("overview missing serve/gateway:\n%s", out)
	}
	out, err = captureStdout(t, func() error { return Run([]string{"serve", "--help"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "--native") || !strings.Contains(out, "native") || !strings.Contains(out, "--external") || !strings.Contains(out, "--keyless") || !strings.Contains(out, "--keyed") || !strings.Contains(out, "8877") {
		t.Fatalf("serve help missing native/external/keyless/keyed/8877:\n%s", out)
	}
}

func clearGatewayExternalEnv(t *testing.T) {
	t.Helper()
	for _, name := range gatewayExternalEnvNames {
		t.Setenv(name, "")
	}
}

func TestServeNativeRefusesMixedExternalEnv(t *testing.T) {
	values := map[string]string{
		"FREEBUFF_GATEWAY_UPSTREAM_URL": "https://upstream.example/v1",
		"FREEBUFF_GATEWAY_UPSTREAM_KEY": "test-key",
		"FREEBUFF_GATEWAY_MODEL":        "test-model",
	}
	names := []string{
		"FREEBUFF_GATEWAY_UPSTREAM_URL",
		"FREEBUFF_GATEWAY_UPSTREAM_KEY",
		"FREEBUFF_GATEWAY_MODEL",
	}
	var cases [][]string
	for _, n := range names {
		cases = append(cases, []string{n})
	}
	for i := 0; i < len(names); i++ {
		for j := i + 1; j < len(names); j++ {
			cases = append(cases, []string{names[i], names[j]})
		}
	}
	cases = append(cases, names)

	for _, set := range cases {
		set := set
		t.Run(strings.Join(set, "+"), func(t *testing.T) {
			root, cleanup := setupTestEnv(t)
			defer cleanup()
			clearGatewayExternalEnv(t)
			for _, name := range set {
				t.Setenv(name, values[name])
			}
			err := Run([]string{"serve", "--native"})
			if err == nil {
				t.Fatal("expected --native with external env to fail")
			}
			if !strings.Contains(err.Error(), "--native") || !strings.Contains(err.Error(), "external") {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, name := range set {
				if !strings.Contains(err.Error(), name) {
					t.Fatalf("error %q does not name %s", err, name)
				}
			}
			if _, statErr := os.Stat(filepath.Join(root, gatewayKeyFileName)); !os.IsNotExist(statErr) {
				t.Fatalf("mixed env created a key file: %v", statErr)
			}
		})
	}
}

func TestServeExternalFlowUsesExternalProviderEnv(t *testing.T) {
	root, cleanup := setupTestEnv(t)
	defer cleanup()
	clearGatewayExternalEnv(t)
	t.Setenv("FREEBUFF_GATEWAY_UPSTREAM_URL", "https://upstream.example/v1")

	err := Run([]string{"serve", "--external"})
	if err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("expected external provider incomplete error, got %v", err)
	}
	if !strings.Contains(err.Error(), "FREEBUFF_GATEWAY_UPSTREAM_KEY") || !strings.Contains(err.Error(), "FREEBUFF_GATEWAY_MODEL") {
		t.Fatalf("expected missing external env names, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, gatewayKeyFileName)); !os.IsNotExist(statErr) {
		t.Fatalf("external flow created an unexpected key file: %v", statErr)
	}
}

func TestServeExternalWithoutSettingsFailsClosed(t *testing.T) {
	_, cleanup := setupTestEnv(t)
	defer cleanup()
	clearGatewayExternalEnv(t)
	err := Run([]string{"serve", "--external"})
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("expected external provider not configured error, got %v", err)
	}
}

// ReleaseIdleClaims runs only after in-flight HTTP has drained, not during it.
func TestRunGatewayServerReleasesIdleClaimsAfterDrain(t *testing.T) {
	home := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{})
	release := make(chan struct{})
	released := make(chan struct{}, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	})
	done := make(chan error, 1)
	go func() {
		done <- runGatewayServer(base, home, ln, handler,
			func() map[string]any { return map[string]any{} }, nil,
			func() { released <- struct{}{} })
	}()
	// The in-flight request blocks in the handler, so Get cannot run on this
	// goroutine; post it and wait for the handler to read it.
	respCh := make(chan *http.Response, 1)
	errCh := make(chan error, 1)
	go func() {
		resp, err := http.Get("http://" + ln.Addr().String() + "/")
		if err != nil {
			errCh <- err
			return
		}
		respCh <- resp
	}()
	select {
	case <-entered:
	case err := <-errCh:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("request never reached the handler")
	}
	cancel()
	select {
	case <-released:
		t.Fatal("claims released while a request was still in flight")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	resp := <-respCh
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	select {
	case <-released:
	case <-time.After(2 * time.Second):
		t.Fatal("releaseClaims not called after drain")
	}
	if err := <-done; err != nil {
		t.Fatalf("runGatewayServer = %v", err)
	}
}
