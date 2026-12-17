package monitor

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAtomicReservation(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC()
	var winners, attempts atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ok, err := Reserve(root, "term_a", "same", "owner", now)
			if err != nil {
				t.Error(err)
			}
			if ok {
				winners.Add(1)
			}
			if ClaimAttempt(root, "ctx_a") == nil {
				attempts.Add(1)
			}
		}()
	}
	wg.Wait()
	if winners.Load() != 1 || attempts.Load() != 1 {
		t.Fatal(winners.Load(), attempts.Load())
	}
	l, err := ReadLease(root, "term_a")
	if err != nil || !l.Allows("owner", "same", now) || l.Allows("other", "same", now) || l.Allows("owner", "replaced", now) || l.Allows("owner", "same", l.Until) {
		t.Fatal("lease identity or expiration")
	}
	if _, ok, err := Reserve(root, "term_a", "new", "owner", l.Until); err != nil || !ok {
		t.Fatal(err)
	}
}
func TestRanking(t *testing.T) {
	rows := []map[string]any{}
	for i := 0; i < 6; i++ {
		rows = append(rows, map[string]any{"status": "ready", "reuse_eligible": true, "remaining_seconds": i, "credits": 1})
	}
	rows[5]["credits"] = 0
	rows[4]["reuse_eligible"] = false
	rows[3]["context_used_pct"] = 100
	delete(rows[2], "credits")
	got := Ranked(rows)
	if len(got) != 3 || got[0]["remaining_seconds"] != 1 || got[2]["remaining_seconds"] != 2 {
		t.Fatal(got)
	}
}
func TestProgressEvidence(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-10 * time.Minute)
	r := map[string]any{"last_activity_at": now.Format(time.RFC3339), "state": "working", "screen": "busy"}
	for _, tc := range []struct {
		offset time.Duration
		want   string
	}{{0, "working"}, {2 * time.Minute, "inspect_process"}, {5 * time.Minute, "possible_stall"}} {
		if got := Progress(r, start, now.Add(tc.offset)); got != tc.want {
			t.Error(got)
		}
	}
	r["child_active"] = true
	if Progress(r, start, now.Add(time.Hour)) != "process_active" {
		t.Fatal("child")
	}
	r["child_active"] = false
	if Progress(r, now, now) != "unconfirmed" {
		t.Fatal("old activity")
	}
}

func TestGlyphZeroBalance(t *testing.T) {
	zero := map[string]any{"model": "Glyph Cluster", "credits": 0.0, "status": "ready", "reuse_eligible": true, "context_free_pct": 80}
	paid := map[string]any{"model": "Glyph Cluster", "credits": 20.0, "status": "ready", "reuse_eligible": true, "context_free_pct": 40}
	ranked := Ranked([]map[string]any{paid, zero})
	if len(ranked) != 2 || ranked[0]["credits"] != 0.0 || Action(zero) != "verify_owner" {
		t.Fatal(ranked, Action(zero))
	}
	zero["status"] = "busy"
	if Action(zero) != "wait" || len(Ranked([]map[string]any{zero})) != 0 {
		t.Fatal("busy")
	}
	zero["screen"] = "credits_exhausted"
	if Action(zero) != "check_credits" {
		t.Fatal("explicit rejection")
	}
}

func TestReleaseLeaseOnce(t *testing.T) {
	root := t.TempDir()
	l, ok, err := Reserve(root, "term_a", "same", "owner", time.Now().UTC().Add(-time.Second))
	if !ok || err != nil {
		t.Fatal(err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			released, err := ReleaseLease(root, "term_a", "owner", "same", l)
			if err != nil {
				t.Error(err)
			}
			if released {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal(wins.Load())
	}
	next, ok, err := Reserve(root, "term_a", "same", "owner", time.Now().UTC())
	if err != nil || !ok {
		t.Fatal("immediate reservation", err)
	}
	if ok, err := ReleaseLease(root, "term_a", "owner", "same", l); ok || err != nil {
		t.Fatal("stale release", err)
	}
	if got, err := ReadLease(root, "term_a"); err != nil || got != next {
		t.Fatal("lost successor", err)
	}
}
