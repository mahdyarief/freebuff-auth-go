package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/credits"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
)

func TestScheduler_CorruptOrQuarantineClaimBlocksAdmission(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	store := runs.NewStoreAt(home)
	if err := store.EnsureRoot(); err != nil {
		t.Fatal(err)
	}
	// NewScheduler runs recoverClaims and moves the corrupt JSON aside.
	if err := os.WriteFile(filepath.Join(home, "run", "broken.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	var ups int
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		ups++
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 503 || ae.Code != "claim_unverified" {
		t.Fatalf("expected claim_unverified 503, got %v", err)
	}
	if ups != 0 {
		t.Fatalf("corrupt claim must block before upstream, ups=%d", ups)
	}
	if _, err := os.Stat(filepath.Join(home, "run", "broken.json.quarantine")); err != nil {
		t.Fatalf("quarantine file missing: %v", err)
	}
}

func TestScheduler_RecoverDoesNotMutateLiveForeignClaim(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	foreignPID := os.Getppid()
	if foreignPID <= 0 {
		t.Skip("no parent pid")
	}
	store := runs.NewStoreAt(home)
	rec := runs.RunRecord{
		AccountKey: "k1", PID: foreignPID, Owner: runs.OwnerGateway,
		SessionID: "foreign-sess", Model: gatewayAutoModel, State: runs.StateIdle,
	}
	if err := store.Claim(rec); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(home, "run", recordPathFor(rec)))
	if err != nil {
		t.Fatal(err)
	}
	var ups int
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		ups++
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	after, err := os.ReadFile(filepath.Join(home, "run", recordPathFor(rec)))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("live foreign claim was mutated:\nbefore=%s\nafter=%s", before, after)
	}
	var c runs.RunRecord
	if err := json.Unmarshal(after, &c); err != nil || c.State != runs.StateIdle {
		t.Fatalf("foreign claim changed: %+v (%v)", c, err)
	}
	err = s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 503 {
		t.Fatalf("foreign claim must block admission, got %v", err)
	}
	if ups != 0 {
		t.Fatalf("upstream called despite foreign claim: ups=%d", ups)
	}
}

func TestScheduler_StopAdmissionsWakesQueuedRequest(t *testing.T) {
	home := schedSetupHome(t, schedTestAccount{key: "k1", name: "alpha", tok: "tok"})
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	s := NewScheduler(home, func(ctx context.Context, body []byte, emit func([]byte) error) error {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return emit([]byte(`{"id":"r1"}`))
	})
	s.fetchHook = func(ctx context.Context, acc registry.Account, force bool) (credits.Entry, error) {
		return schedSnap(100, schedFutureReset(), time.Now().UTC()), nil
	}
	first := make(chan error, 1)
	go func() {
		first <- s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	}()
	<-started
	second := make(chan error, 1)
	go func() {
		second <- s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if s.Snapshot()["queue_depth"].(int) >= 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second request did not queue")
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.StopAdmissions()
	select {
	case err := <-second:
		var ae *APIError
		if !errors.As(err, &ae) || ae.Status != 503 || ae.Code != "shutting_down" {
			t.Fatalf("queued request should fail with shutting_down, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("StopAdmissions did not wake queued request")
	}
	// New admissions are refused, while the active request can drain.
	err := s.Chat(context.Background(), schedBody(""), func([]byte) error { return nil })
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 503 || ae.Code != "shutting_down" {
		t.Fatalf("new admission not stopped: %v", err)
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatalf("active request failed: %v", err)
	}
}

// recordPathFor mirrors the claim file name used by Store for tests in this
// package.
func recordPathFor(r runs.RunRecord) string {
	if r.Owner == runs.OwnerGateway && r.SessionID != "" {
		return filepath.Base(r.Path())
	}
	return filepath.Base(r.Path())
}
