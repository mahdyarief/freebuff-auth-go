package orca

import (
	"testing"
	"time"
)

func TestCursorBlink(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		visible bool
		reads   int
	}{
		{"blink", true, 5}, {"missing", false, 9}, {"changed", false, 2}, {"warning", false, 2}, {"expired", false, 2}, {"queued", false, 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			count := 0
			_, seen := awaitCursor(func() screen {
				count++
				s := screen{State: "folded_draft", Model: "Glyph Cluster", Card: "card", Remaining: "32m"}
				if count == 2 {
					switch tc.mode {
					case "changed":
						s.Card = "other"
					case "warning":
						s.Dialog = true
					case "expired":
						s.Remaining = "0m"
					case "queued":
						s.Queued = true
					}
				}
				s.Cursor = count == 5 && tc.mode != "missing"
				return s
			}, "card", func(time.Duration) {})
			if seen != tc.visible || count != tc.reads {
				t.Fatal(seen, count)
			}
		})
	}
}
