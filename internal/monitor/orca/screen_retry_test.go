package orca

import (
	"strings"
	"testing"
)

func TestScreenRetry(t *testing.T) {
	const retry = "Network error\nPress Enter to retry\n"
	for _, c := range []struct{ input, want string }{
		{retry + idleView, "retry_prompt"},
		{"Press Enter to retry\n" + idleView, "warning_or_dialog"},
		{"Account warning\n" + retry + idleView, "warning_or_dialog"},
		{"Queued\n" + retry + idleView, "queue_signal"},
		{"Working...\n" + retry + idleView, "busy"},
		{retry + strings.Replace(idleView, "34m", "0:00", 1), "expired"},
		{retry + strings.Replace(idleView, "34m left", "expiring…", 1), "expired"},
		{"│ 0:00/0:00 hours remaining │\n" + idleView, "idle"},
		{"│ 0:00/0:00 hours remaining │\n" + strings.Replace(idleView, "Glyph Cluster", "DeepSeek V4", 1), "credits_exhausted"},
		{strings.Replace(idleView, "34m left · 42% ✕ End session", "│ 0:00/0:00 hours remaining │", 1), "idle"},
		{"│ 0:00/0:00 hours remaining │\n" + strings.Replace(idleView, "34m", "0:00", 1), "expired"},
		{"│ 10:00/10:00 hours remaining │\n" + idleView, "idle"},
		{"Out of credits\n" + retry + idleView, "credits_exhausted"},
		{retry + strings.Replace(idleView, "Enter a coding task or / for commands", "draft", 1), "draft_or_dialog"},
		{retry + "older output\n" + idleView, "idle"},
	} {
		if got := parseScreen(strings.Split(c.input, "\n")); got.State != c.want {
			t.Errorf("%q got %s want %s", c.input, got.State, c.want)
		}
	}
}
