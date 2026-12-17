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
		{"busy", "working", 2}, {"dispatch_pending", "completed_unreported", 2}, {"dispatch_pending", "unconfirmed", 3}, {"folded_draft", "unconfirmed", 2},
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
		if err != nil || got["recovery"] != "enter_sent" || calls != tc.want || (code == 0) != (tc.progress == "working") {
			t.Fatal(tc, got, err, calls)
		}
	}
}
