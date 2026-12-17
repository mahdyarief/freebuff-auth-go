package cli

import (
	"context"
	"testing"
	"time"
)

// The sandbox always denies: no terminal prompt is ever shown there. Tests run
// via scripts/sandbox.sh with FREEBUFF_AUTH_SANDBOX set, so this path never
// touches /dev/tty and can never block.
func TestNewSessionConsentDeniesInSandbox(t *testing.T) {
	t.Setenv("FREEBUFF_AUTH_SANDBOX", t.TempDir())
	consent := newSessionConsent()
	if consent == nil {
		t.Fatal("newSessionConsent returned nil")
	}
	if consent(context.Background(), "freebuff-auto") {
		t.Fatal("sandbox must deny consent")
	}
}

// A cancelled context must return promptly without hanging on a prompt.
func TestSessionConsentCancelledContext(t *testing.T) {
	t.Setenv("FREEBUFF_AUTH_SANDBOX", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan bool, 1)
	go func() { done <- newSessionConsent()(ctx, "freebuff-auto") }()
	select {
	case got := <-done:
		if got {
			t.Fatal("cancelled context must deny")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("consent hung on cancelled context")
	}
}

// A nil context is treated as non-cancelled but still denied under sandbox.
func TestSessionConsentNilContextDenies(t *testing.T) {
	t.Setenv("FREEBUFF_AUTH_SANDBOX", t.TempDir())
	//nolint:staticcheck // deliberately passing nil to check the guard
	if newSessionConsent()(nil, "freebuff-auto") {
		t.Fatal("nil context must deny in sandbox")
	}
}
