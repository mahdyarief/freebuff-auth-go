package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

// A transport failure after the billable POST was attempted is ambiguous even
// when the caller's context is still healthy: quarantine, never replay.
func TestScheduler_AmbiguousPostTransportFailureQuarantines(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	var calls int32
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		atomic.AddInt32(&calls, 1)
		if m := postMarkerFrom(ctx); m != nil {
			m.attempted.Store(true)
		}
		// Transport-style failure mapped to upstream_unavailable, ctx healthy.
		return io.ErrUnexpectedEOF
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 503 || ae.Code != "upstream_unavailable" {
		t.Fatalf("expected upstream_unavailable 503, got %v", err)
	}
	claims, _ := runs.NewStoreAt(home).List()
	if len(claims) != 1 || claims[0].State != runs.Quarantined {
		t.Fatalf("ambiguous transport failure must quarantine, got %+v", claims)
	}
	err = s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	if !errors.As(err, &ae) || ae.Status != 503 {
		t.Fatalf("quarantined claim must block until explicit restart, got %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("ambiguous transport failure replayed: calls=%d", calls)
	}
}

// A definite HTTP rejection before/without delivery keeps the non-ambiguous
// path: session expires, the next request refreshes and reclaims.
func TestScheduler_DefiniteRejectionNotQuarantined(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	var calls int32
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		atomic.AddInt32(&calls, 1)
		if m := postMarkerFrom(ctx); m != nil {
			m.attempted.Store(true)
		}
		return &APIError{Status: http.StatusTooManyRequests, Code: "rate_limited", RetryAfter: "1"}
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusTooManyRequests || ae.RetryAfter != "1" {
		t.Fatalf("expected preserved 429, got %v", err)
	}
	claims, _ := runs.NewStoreAt(home).List()
	if len(claims) != 0 {
		t.Fatalf("definite 429 must expire the claim, not quarantine: %+v", claims)
	}
	if err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil }); !errors.As(err, &ae) || ae.Status != http.StatusTooManyRequests {
		t.Fatalf("next request should revalidate and reclaim, got %v", err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("calls=%d, want 2", calls)
	}
}

// A failed claim listing must fail closed as claim_unavailable rather than
// proceeding as if no claims existed.
func TestScheduler_ClaimListErrorFailsClosed(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	var ups int
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		ups++
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	// Make the claims listing fail by replacing run/ with a regular file.
	runDir := home + "/run"
	if err := os.RemoveAll(runDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runDir, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	// Reconcile may already have quarantined the unreadable run entry, in which
	// case admission fails earlier with claim_unverified. Either way it must
	// fail closed as a 503 and never reach upstream.
	if !errors.As(err, &ae) || ae.Status != 503 {
		t.Fatalf("expected fail-closed 503, got %v", err)
	}
	if ae.Code != "claim_unavailable" && ae.Code != "claim_unverified" {
		t.Fatalf("unexpected code %q", ae.Code)
	}
	if ups != 0 {
		t.Fatalf("claim list error must block before upstream, ups=%d", ups)
	}
}
