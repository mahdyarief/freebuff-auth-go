package cli

import (
	"testing"
	"time"
)

func TestAfterEnter(t *testing.T) {
	for _, tc := range []struct {
		status, progress string
		want             int
	}{
		{"busy", "working", 2}, {"dispatch_pending", "completed_unreported", 2}, {"dispatch_pending", "unconfirmed", 3}, {"folded_draft", "unconfirmed", 3},
	} {
		calls := 0
		observe := func(o monitorCommandOptions) (map[string]any, int, error) {
			if o.recoverInput || o.verify != "ctx_a" {
				t.Fatal("unsafe follow-up")
			}
			calls++
			status, progress, exit := "dispatch_pending", "unconfirmed", 1
			if calls > 1 {
				status, progress = tc.status, tc.progress
			}
			if progress == "working" {
				exit = 0
			}
			return map[string]any{"results": []map[string]any{{"status": status, "progress": progress}}}, exit, nil
		}
		got, code, err := afterEnter(monitorCommandOptions{verify: "ctx_a", recoverInput: true}, observe, func(time.Duration) {})
		if (got["submission"] == "observed") != (tc.progress != "unconfirmed") {
			t.Fatal(tc, got)
		}
		if err != nil || got["recovery"] != "enter_sent" || calls != tc.want || (code == 0) != (tc.progress == "working") {
			t.Fatal(tc, got, err, calls)
		}
	}
}

func TestConfirmFoldedScope(t *testing.T) {
	base := []string{"--cwd", t.TempDir(), "--terminal", "term_test", "--verify", "ctx_b"}
	for _, opts := range [][]string{
		{"--recover", "--confirm-folded", "ctx_b"},
		{"--confirm-folded", "ctx_b"},
		{"--recover", "--confirm-folded", "ctx_other"},
		{"--recover", "--confirm-folded", "ctx_b", "--watch", "5"},
	} {
		_, err := parseMonitorCommandOptions(append(base, opts...))
		if (err == nil) != (len(opts) == 3 && opts[2] == "ctx_b") {
			t.Errorf("unexpected parse result %v: %v", opts, err)
		}
	}
}

func TestFocusRequiresExplicitConfirmation(t *testing.T) {
	base := []string{"--cwd", t.TempDir(), "--terminal", "term_test", "--verify", "ctx_b", "--recover", "--focus-once"}
	if _, err := parseMonitorCommandOptions(base); err == nil {
		t.Fatal("missing dispatch confirmation")
	}
	opts, err := parseMonitorCommandOptions(append(base, "--confirm-folded", "ctx_b"))
	if err != nil || !opts.focusOnce {
		t.Fatal(err)
	}
}

func TestCompactLeaseRelease(t *testing.T) {
	for _, released := range []bool{true, false} {
		r := map[string]any{"progress": "dispatch_succeeded", "lease_released": released, "terminal_info": "private"}
		compactMonitor(r)
		if r["lease_released"] != released || r["progress"] != "dispatch_succeeded" || len(r) != 2 {
			t.Fatal(r)
		}
	}
}
