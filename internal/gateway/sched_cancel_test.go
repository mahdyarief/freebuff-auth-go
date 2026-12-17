package gateway

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func waitQueued(t *testing.T, s *Scheduler, key string, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		rt := s.runtimes[key]
		q := 0
		if rt != nil {
			q = rt.queued
		}
		s.mu.Unlock()
		if q >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d queued turns", n)
}

func TestScheduler_CancelledQueuedTurnDoesNotDropActiveClaim(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	release := make(chan struct{})
	started := make(chan struct{})
	var calls int32
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		if atomic.AddInt32(&calls, 1) == 1 {
			close(started)
			if err := emit([]byte(`{"choices":[{"delta":{"content":"a"}}]}`)); err != nil {
				return err
			}
			<-release
			return nil
		}
		return emit([]byte(`{"choices":[{"delta":{"content":"c"}}]}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}

	aDone := make(chan error, 1)
	go func() {
		aDone <- s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("A never started streaming")
	}

	// B queues behind A and is then cancelled by its client.
	bCtx, cancelB := context.WithCancel(context.Background())
	bDone := make(chan error, 1)
	go func() {
		bDone <- s.Chat(bCtx, schedBody(""), func([]byte) error { return nil })
	}()
	waitQueued(t, s, "k1", 1)

	// C queues behind A too.
	cDone := make(chan error, 1)
	go func() {
		cDone <- s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	}()
	waitQueued(t, s, "k1", 2)

	cancelB()
	bErr := <-bDone
	var ae *APIError
	if !errors.As(bErr, &ae) || ae.Code != "session_busy" {
		t.Fatalf("B should fail with session_busy, got %v", bErr)
	}

	// A's claim must still exist and A must still be the only caller.
	claims, _ := runs.NewStoreAt(home).List()
	if len(claims) != 1 {
		t.Fatalf("B cancellation dropped A's claim: %+v", claims)
	}
	time.Sleep(50 * time.Millisecond)
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("C started while A was streaming: calls=%d", calls)
	}

	close(release)
	if err := <-aDone; err != nil {
		t.Fatalf("A failed: %v", err)
	}
	if err := <-cDone; err != nil {
		t.Fatalf("C failed after A finished: %v", err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected A then C, calls=%d", calls)
	}
	claims, _ = runs.NewStoreAt(home).List()
	if len(claims) != 1 || claims[0].State != runs.StateIdle {
		t.Fatalf("claim should be idle after C, got %+v", claims)
	}
	s.ReleaseIdleClaims()
	claims, _ = runs.NewStoreAt(home).List()
	if len(claims) != 0 {
		t.Fatalf("idle claim not released on drain: %+v", claims)
	}
}

func TestScheduler_PrePostCancellationReleasesOwnedClaimAndAllowsRetry(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	var calls int32
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		if atomic.AddInt32(&calls, 1) == 1 {
			// Cancellation before any billable POST: the marker is untouched.
			return &APIError{Status: 503, Code: "request_cancelled"}
		}
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != "request_cancelled" {
		t.Fatalf("expected request_cancelled, got %v", err)
	}
	claims, _ := runs.NewStoreAt(home).List()
	if len(claims) != 0 {
		t.Fatalf("pre-POST cancel must release the owned claim, got %+v", claims)
	}
	if err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil }); err != nil {
		t.Fatalf("next turn must succeed after pre-POST cancel: %v", err)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("calls=%d, want 2", calls)
	}
}

func TestScheduler_UpdateRequiredReleasesClaimNoRetry(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	var calls int32
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		atomic.AddInt32(&calls, 1)
		return &APIError{Status: 410, Code: "update_required"}
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != "update_required" {
		t.Fatalf("expected update_required, got %v", err)
	}
	claims, _ := runs.NewStoreAt(home).List()
	if len(claims) != 0 {
		t.Fatalf("definite 410 refusal must release the owned claim, got %+v", claims)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("calls=%d, want 1 (never retried)", calls)
	}
}

func TestScheduler_PostAttemptCancellationQuarantinesForExplicitRestart(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	var calls int32
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		atomic.AddInt32(&calls, 1)
		if m := postMarkerFrom(ctx); m != nil {
			m.attempted.Store(true)
		}
		return &APIError{Status: 503, Code: "request_cancelled"}
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Code != "request_cancelled" {
		t.Fatalf("expected request_cancelled, got %v", err)
	}
	claims, _ := runs.NewStoreAt(home).List()
	if len(claims) != 1 || claims[0].State != runs.Quarantined {
		t.Fatalf("ambiguous POST must be quarantined, got %+v", claims)
	}
	err = s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	if !errors.As(err, &ae) || ae.Status != 503 {
		t.Fatalf("quarantined claim must block until explicit restart, got %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("ambiguous POST replayed: calls=%d", calls)
	}
}
