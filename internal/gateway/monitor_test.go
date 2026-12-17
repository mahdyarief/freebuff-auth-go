package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type monitorTestServer struct {
	cancel context.CancelFunc
	done   chan error

	once sync.Once
	err  error
}

func monitorTestStartServer(t *testing.T, home string, snapshot func() map[string]any) *monitorTestServer {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &monitorTestServer{cancel: cancel, done: make(chan error, 1)}
	go func() {
		s.done <- ServeMonitor(ctx, home, snapshot)
	}()
	t.Cleanup(func() { s.stop(t) })

	deadline := time.Now().Add(3 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		var buf bytes.Buffer
		if err := Monitor(context.Background(), home, true, true, &buf); err == nil {
			return s
		} else {
			lastErr = err
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("monitor server did not become ready: %v", lastErr)
	return nil
}

func (s *monitorTestServer) stop(t *testing.T) error {
	t.Helper()
	s.once.Do(func() {
		s.cancel()
		select {
		case s.err = <-s.done:
			if s.err != nil {
				t.Errorf("ServeMonitor returned error: %v", s.err)
			}
		case <-time.After(3 * time.Second):
			t.Errorf("ServeMonitor did not stop after cancel")
			s.err = context.DeadlineExceeded
		}
	})
	return s.err
}

func monitorTestSnapshot() map[string]any {
	return map[string]any{
		"gateway":          "running",
		"active_requests":  json.Number("1"),
		"queue_depth":      json.Number("0"),
		"aliases":          []any{map[string]any{"alias": "acct-1", "model": "freebuff-auto", "session_remaining": "unknown"}},
		"latency_ms":       json.Number("12"),
		"errors":           json.Number("0"),
		"spendable_est_hr": json.Number("2.5"),
	}
}

func TestMonitorOnceText(t *testing.T) {
	home := t.TempDir()
	monitorTestStartServer(t, home, monitorTestSnapshot)

	var out bytes.Buffer
	if err := Monitor(context.Background(), home, true, false, &out); err != nil {
		t.Fatalf("Monitor: %v", err)
	}
	got := out.String()
	for _, want := range []string{
		"active_requests: 1\n",
		"alias: acct-1\n",
		"gateway: running\n",
		"model: freebuff-auto\n",
		"session_remaining: unknown\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("output missing %q:\n%s", want, got)
		}
	}
	// Top-level keys must be sorted for a stable dashboard.
	if strings.Index(got, "active_requests:") > strings.Index(got, "aliases:") ||
		strings.Index(got, "aliases:") > strings.Index(got, "gateway:") {
		t.Fatalf("top-level keys are not sorted:\n%s", got)
	}
}

func TestMonitorJSONImpliesOnceAndStableKeys(t *testing.T) {
	home := t.TempDir()
	monitorTestStartServer(t, home, monitorTestSnapshot)

	var first bytes.Buffer
	if err := Monitor(context.Background(), home, false, true, &first); err != nil {
		t.Fatalf("Monitor json: %v", err)
	}
	line := strings.TrimSpace(first.String())
	if strings.Contains(line, "\n") {
		t.Fatalf("json mode must emit one line object, got %q", line)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(line), &decoded); err != nil {
		t.Fatalf("json mode output is not a JSON object: %v", err)
	}
	if decoded["gateway"] != "running" {
		t.Fatalf("unexpected gateway value: %v", decoded["gateway"])
	}
	if _, ok := decoded["aliases"]; !ok {
		t.Fatal("snapshot aliases missing from json output")
	}
	if idx := strings.Index(line, `"active_requests"`); idx < 0 || idx > strings.Index(line, `"aliases"`) {
		t.Fatalf("json keys are not stable/sorted: %s", line)
	}

	var second bytes.Buffer
	if err := Monitor(context.Background(), home, false, true, &second); err != nil {
		t.Fatalf("Monitor json second: %v", err)
	}
	if second.String() != first.String() {
		t.Fatalf("json output is not stable: %q != %q", second.String(), first.String())
	}
}

func TestMonitorUnavailableFailsWithoutOutput(t *testing.T) {
	home := t.TempDir()
	var out bytes.Buffer
	err := Monitor(context.Background(), home, true, false, &out)
	if err == nil {
		t.Fatal("expected error when gateway is unavailable")
	}
	if out.Len() != 0 {
		t.Fatalf("unavailable monitor must not print fabricated state, got %q", out.String())
	}
	if strings.TrimSpace(err.Error()) == "" {
		t.Fatal("unavailable error has no reason")
	}
}

func TestMonitorErrorsFromSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name string
		fn   func() map[string]any
	}{
		{"nil", func() map[string]any { return nil }},
		{"panic", func() map[string]any { panic("boom") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- ServeMonitor(ctx, home, tc.fn) }()
			defer func() {
				cancel()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Error("ServeMonitor did not stop")
				}
			}()

			deadline := time.Now().Add(3 * time.Second)
			for {
				var out bytes.Buffer
				err := Monitor(context.Background(), home, true, false, &out)
				if err != nil && strings.Contains(err.Error(), "snapshot unavailable") {
					if out.Len() != 0 {
						t.Fatalf("error snapshot printed state: %q", out.String())
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("monitor error not reported, last: %v", err)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

type monitorTestSyncWriter struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	written chan struct{}
	once    sync.Once
}

func (w *monitorTestSyncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	w.once.Do(func() { close(w.written) })
	return n, err
}

func (w *monitorTestSyncWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestMonitorLiveCancelsMonitorOnly(t *testing.T) {
	home := t.TempDir()
	var calls atomic.Int64
	monitorTestStartServer(t, home, func() map[string]any {
		n := calls.Add(1)
		return map[string]any{"gateway": "running", "snapshot_hits": n, "aliases": []any{}}
	})

	ctx, cancel := context.WithCancel(context.Background())
	out := &monitorTestSyncWriter{written: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- Monitor(ctx, home, false, false, out) }()

	select {
	case <-out.written:
	case <-time.After(3 * time.Second):
		t.Fatal("live monitor did not print a snapshot")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Monitor after cancel: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("monitor did not exit after cancel")
	}
	if !strings.Contains(out.String(), "gateway: running") {
		t.Fatalf("live output missing snapshot: %q", out.String())
	}

	// Cancelling the monitor must not stop the gateway monitor server.
	var after bytes.Buffer
	if err := Monitor(context.Background(), home, true, true, &after); err != nil {
		t.Fatalf("snapshot after monitor cancel failed: %v", err)
	}
}

func TestMonitorServerRestartAfterStop(t *testing.T) {
	home := t.TempDir()
	first := monitorTestStartServer(t, home, monitorTestSnapshot)
	if err := first.stop(t); err != nil {
		t.Fatalf("first server stop: %v", err)
	}
	monitorTestStartServer(t, home, monitorTestSnapshot)
	var out bytes.Buffer
	if err := Monitor(context.Background(), home, true, true, &out); err != nil {
		t.Fatalf("Monitor on restarted server: %v", err)
	}
}

func TestMonitorRejectsEmptyHome(t *testing.T) {
	var out bytes.Buffer
	if err := Monitor(context.Background(), "", true, false, &out); err == nil {
		t.Fatal("expected error for empty home")
	}
	if err := ServeMonitor(context.Background(), "", monitorTestSnapshot); err == nil {
		t.Fatal("expected error for empty home in ServeMonitor")
	}
}

func TestMonitorNoSecretsOrPayloadsAdded(t *testing.T) {
	home := t.TempDir()
	monitorTestStartServer(t, home, func() map[string]any {
		// The snapshot is owned by the gateway worker; the monitor must only
		// echo it and add nothing of its own (no environment, paths or tokens).
		return map[string]any{"gateway": "running", "aliases": []any{}}
	})
	var out bytes.Buffer
	if err := Monitor(context.Background(), home, true, false, &out); err != nil {
		t.Fatalf("Monitor: %v", err)
	}
	got := out.String()
	for _, forbidden := range []string{home, os.Getenv("FREEBUFF_AUTH_HOME"), runtime.GOOS + "-injected"} {
		if forbidden != "" && strings.Contains(got, forbidden) {
			t.Fatalf("monitor output leaked %q: %s", forbidden, got)
		}
	}
}

func TestMonitorEndpointDeterministic(t *testing.T) {
	home := t.TempDir()
	first, err := monitorEndpoint(home)
	if err != nil {
		t.Fatalf("monitorEndpoint: %v", err)
	}
	second, err := monitorEndpoint(home)
	if err != nil {
		t.Fatalf("monitorEndpoint second: %v", err)
	}
	if first != second {
		t.Fatalf("endpoint not deterministic: %q != %q", first, second)
	}
	if runtime.GOOS == "windows" {
		if !strings.HasPrefix(first, `\\.\pipe\`) {
			t.Fatalf("windows endpoint is not a named pipe: %q", first)
		}
	} else {
		if len(first) >= 100 || !strings.HasSuffix(first, "/"+monitorIPCSockName) {
			t.Fatalf("unix endpoint is too long or malformed: %q", first)
		}
	}
}
