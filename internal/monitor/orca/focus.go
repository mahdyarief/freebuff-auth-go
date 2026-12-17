package orca

import (
	"context"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/monitor"
)

// Focus events affect the terminal application's input state, not the Orca tab.
// Only restore a focus change on the exact same terminal incarnation.
func focusEvent(q query, h, incarnation, sequence string) bool {
	tabs, err := inventory(q)
	if err != nil || tabs[h].problem() != "" || tabs[h].IncarnationID != incarnation {
		return false
	}
	var result any
	return q(&result, "terminal", "send", "--terminal", h, "--text", sequence) == nil
}

func restoreFocus(h, incarnation string, pid int, cwd string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if handle(pid) != h || identity(monitor.Session{PID: pid, CWD: cwd}) == "" {
		return false
	}
	return focusEvent(orcaQuery(ctx), h, incarnation, "\x1b[O")
}

// A focused composer blinks every 500 ms. Sample across a full cycle,
// stopping immediately on a changed card or any conflicting screen.
func awaitCursor(read func() screen, card string, sleep func(time.Duration)) (screen, bool) {
	for i := 0; i < 9; i++ {
		current := read()
		if current.State != "folded_draft" || current.Card != card || current.Model != "Glyph Cluster" || current.Dialog || current.Queued || current.ContextUsed >= 100 || (!current.Untimed && remainingSeconds(current.Remaining) <= 0) {
			return current, false
		}
		if current.Cursor {
			return current, true
		}
		if i < 8 {
			sleep(145 * time.Millisecond)
		}
	}
	return screen{}, false
}
