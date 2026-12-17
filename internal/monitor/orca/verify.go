package orca

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/monitor"
)

var dispatchPattern = regexp.MustCompile(`^ctx_[a-zA-Z0-9_-]+$`)

func Identity(r map[string]any) string {
	info, _ := r["terminal_info"].(map[string]any)
	if info["incarnation_id"] == nil || r["pid"] == nil {
		return ""
	}
	return fmt.Sprint(r["pid"], "/", r["started_at"], "/", info["incarnation_id"], "/", r["cwd"])
}

type evidence struct {
	Dispatch struct{ ID, RunID, DispatchedAt, Status, AssigneeHandle, TaskID, FollowUpOf, LastFailure, CompletedAt string }
	Worker   struct{ DispatchID, AgentTerminalHandle, Stage, State string }
	Terminal struct{ Handle, IncarnationID string }
}

func verify(q query, r map[string]any, id string, read monitor.Source) (time.Time, bool) {
	return inspect(q, r, id, read, &evidence{})
}

func inspect(q query, r map[string]any, id string, read monitor.Source, result *evidence) (time.Time, bool) {
	var d evidence
	if !dispatchPattern.MatchString(id) || q(&d, "orchestration", "worker-show", "--dispatch", id, "--full") != nil {
		return time.Time{}, false
	}
	info, _ := r["terminal_info"].(map[string]any)
	if d.Dispatch.ID != id || d.Worker.DispatchID != id || d.Worker.AgentTerminalHandle != r["terminal"] || d.Dispatch.AssigneeHandle != r["terminal"] || d.Terminal.Handle != r["terminal"] || d.Terminal.IncarnationID != info["incarnation_id"] || Identity(r) == "" {
		return time.Time{}, false
	}
	since, err := time.Parse("2006-01-02 15:04:05", d.Dispatch.DispatchedAt)
	if err != nil {
		since, err = time.Parse(time.RFC3339Nano, d.Dispatch.DispatchedAt)
	}
	if err != nil {
		return time.Time{}, false
	}
	*result = d
	r["follow_up_of"] = d.Dispatch.FollowUpOf
	r["dispatch_stage"] = d.Worker.Stage
	r["dispatch_state"] = d.Worker.State
	started, err := time.Parse(time.RFC3339Nano, fmt.Sprint(r["started_at"]))
	if err != nil || since.Before(started.Truncate(time.Second)) || since.After(time.Now()) {
		return time.Time{}, false
	}
	ids, _ := r["dispatches"].([]string)
	if completionCandidate(d, r, ids) && completedTurn(read, r, d, since) {
		r["progress"] = "completed_unreported"
		return since, false
	}
	// A later turn on this terminal cannot prove delivery for an old dispatch.
	if r["dispatch_scope_complete"] != true || len(ids) != 1 || ids[0] != id || d.Worker.Stage != "input_accepted" || d.Dispatch.Status != "dispatched" {
		r["progress"] = "unconfirmed"
		if len(ids) == 0 && d.Worker.State == "succeeded" && d.Worker.Stage == "settled" {
			r["progress"] = "dispatch_succeeded"
		}
		return since, false
	}
	r["progress"] = monitor.Progress(r, since, time.Now())
	if r["screen"] == "folded_draft" || r["status"] == "retry_prompt" || r["status"] == "draft_or_dialog" || r["dialog_signal"] == true || r["queue_signal"] == true || r["screen"] == "expired" || r["screen"] == "credits_exhausted" {
		r["progress"] = "unconfirmed"
	}
	var run struct{ RunID string }
	owned := d.Dispatch.RunID != "" && q(&run, "orchestration", "run-current") == nil && run.RunID == d.Dispatch.RunID
	return since, owned && d.Worker.Stage == "input_accepted" && d.Worker.State == "ready" && d.Dispatch.Status == "dispatched"
}

// Only a settled dispatch in this reservation can end its five-minute fallback.
func releaseSettled(root string, q query, r map[string]any, d evidence, since time.Time) (bool, error) {
	h, _ := r["terminal"].(string)
	ids, known := r["dispatches"].([]string)
	if h == "" || !known || len(ids) != 0 || r["dispatch_scope_complete"] != true ||
		r["status"] != "ready" || r["reason"] != "verified_idle" || r["screen"] != "idle" || r["state"] != "idle" ||
		r["draft"] != "empty" || r["queue_signal"] != false || r["dialog_signal"] != false || r["child_active"] != false || r["mail_count"] != 0 ||
		d.Dispatch.Status != "completed" || d.Dispatch.RunID == "" || d.Dispatch.LastFailure != "" {
		return false, nil
	}
	owner := os.Getenv("ORCA_AGENT_SESSION_ID")
	identity := Identity(r)
	l, err := monitor.ReadLease(root, h)
	now := time.Now()
	if err != nil || l.Created.IsZero() || !l.Allows(owner, identity, now) || since.Before(l.Created.Truncate(time.Second)) {
		return false, err
	}
	// dispatchedAt has second precision. completedAt disambiguates same-second reuse.
	end, err := time.Parse(time.RFC3339Nano, d.Dispatch.CompletedAt)
	if err != nil || !end.After(l.Created) || end.Before(since) || end.After(now) {
		return false, nil
	}
	var run struct{ RunID string }
	if q(&run, "orchestration", "run-current") != nil || run.RunID != d.Dispatch.RunID {
		return false, nil
	}
	return monitor.ReleaseLease(root, h, owner, identity, l)
}

func safeInput(r map[string]any, id string) bool {
	return idleDispatch(r, id) && (r["status"] == "draft_or_dialog" || r["status"] == "retry_prompt") && r["status"] == r["screen"]
}

func idleDispatch(r map[string]any, id string) bool {
	ids, _ := r["dispatches"].([]string)
	model, _ := r["model"].(string)
	if n, known := r["credits"].(float64); known && n <= 0 && !monitor.Unmetered(model) {
		return false
	}
	return len(ids) == 1 && ids[0] == id && r["dispatch_scope_complete"] == true &&
		r["mail_count"] == 0 && r["state"] == "idle" && r["model"] == "Glyph Cluster" &&
		r["queue_signal"] == false && r["dialog_signal"] == false && r["child_active"] == false
}

func matches(q query, r map[string]any, id string, s screen, since time.Time) bool {
	if s.Model != "Glyph Cluster" || s.State != r["screen"] || s.Queued || s.Dialog || (!s.Untimed && remainingSeconds(s.Remaining) <= 0) || s.ContextUsed >= 100 {
		return false
	}
	last, err := time.Parse(time.RFC3339Nano, fmt.Sprint(r["last_activity_at"]))
	if err != nil {
		return false
	}
	if s.State == "retry_prompt" {
		return s.Draft == "empty" && last.After(since) && last.Before(time.Now())
	}
	if s.State == "folded_draft" && r["confirmed_card"] == id && last.Before(since) {
		var brief struct{ DispatchID, Preamble string }
		return q(&brief, "orchestration", "brief", "--dispatch", id) == nil && brief.DispatchID == id && previewMatches(s.Card, brief.Preamble)
	}
	if s.State != "draft_or_dialog" || s.InputHash == "" || !last.Before(since) {
		return false
	}
	var b struct{ DispatchID, Preamble string }
	return q(&b, "orchestration", "brief", "--dispatch", id) == nil && b.DispatchID == id && s.InputHash == composerHash(strings.Split(b.Preamble, "\n"))
}

// Verify reports progress without input unless recovery was explicitly requested.
// A live lease from before the dispatch, current run, and two consistent reads
// are required. The persistent attempt fence survives ambiguous CLI failures.
func Verify(root string, r map[string]any, id string, recoverInput bool, confirmed string, focusOnce bool, read monitor.Source) (bool, error) {
	if recoverInput && confirmed == id && id != "" {
		r["confirmed_card"] = id
		if focusOnce {
			r["allow_focus"] = true
			defer delete(r, "allow_focus")
		}
		defer delete(r, "confirmed_card")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	defer cancel()
	return verifyWith(root, r, id, recoverInput, read, orcaQuery(ctx), func(pid int, h, cwd string) bool {
		process := identity(monitor.Session{PID: pid, CWD: cwd})
		return handle(pid) == h && process != "" && !hasChild(process)
	}, func(h string) error {
		bin := os.Getenv("ORCA_CLI_COMMAND")
		if bin == "" {
			bin = "orca"
		}
		// Same executable as the validated query. No prompt text, no retries.
		cmd := exec.CommandContext(ctx, bin, "terminal", "send", "--terminal", h, "--enter")
		cmd.WaitDelay = time.Second
		if cmd.Run() != nil {
			return errors.New("Enter delivery uncertain; do not repeat")
		}
		return nil
	})
}

func verifyWith(root string, r map[string]any, id string, recoverInput bool, read monitor.Source, q query, valid func(int, string, string) bool, send func(string) error) (bool, error) {
	var d evidence
	since, owned := inspect(q, r, id, read, &d)
	if r["progress"] == "dispatch_succeeded" && !since.IsZero() {
		released, err := releaseSettled(root, q, r, d, since)
		r["lease_released"] = released
		return false, err
	}
	if since.IsZero() {
		r["progress"] = "unknown"
	}
	if !recoverInput {
		return false, nil
	}
	r["recovery"] = "blocked"
	if !owned {
		return false, nil
	}
	// Never authorize a card using its preview. Allow a short rendering
	// transition to a complete composer, then repeat normal proof checks.
	folded := r["status"] == "folded_draft" && r["screen"] == "folded_draft"
	if !safeInput(r, id) && !(folded && idleDispatch(r, id)) {
		return false, nil
	}
	h := r["terminal"].(string)
	owner := os.Getenv("ORCA_AGENT_SESSION_ID")
	l, err := monitor.ReadLease(root, h)
	if err != nil || !l.Allows(owner, Identity(r), time.Now()) || since.Before(l.Created.Truncate(time.Second)) {
		return false, nil
	}
	a := readScreen(q, h)
	proof := r
	if r["confirmed_card"] == id {
		prev, _ := r["follow_up_of"].(string)
		if !folded || !dispatchPattern.MatchString(prev) || prev == id || a.State != "folded_draft" {
			return false, nil
		}
	} else if folded {
		for i := 0; i < 3 && a.State == "folded_draft"; i++ {
			if a.Model != "Glyph Cluster" || a.Queued || a.Dialog {
				return false, nil
			}
			time.Sleep(400 * time.Millisecond)
			a = readScreen(q, h)
		}
		if a.State != "draft_or_dialog" || a.InputHash == "" {
			return false, nil
		}
		proof = map[string]any{"screen": a.State, "last_activity_at": r["last_activity_at"]}
	}
	if !matches(q, proof, id, a, since) {
		return false, nil
	}
	var inbox struct{ Messages []any }
	if q(&inbox, "orchestration", "inbox", "--terminal", h) != nil || inbox.Messages == nil || len(inbox.Messages) > 0 {
		return false, nil
	}
	if t, ok := verify(q, r, id, read); !ok || !t.Equal(since) {
		return false, nil
	}
	list, err := inventory(q)
	if err != nil || list[h].problem() != "" || list[h].IncarnationID != r["terminal_info"].(map[string]any)["incarnation_id"] {
		return false, nil
	}
	ledger := ledger{ids: map[string][]string{h: {}}, details: map[string][]worker{}}
	if ledger.dispatches(q, false) != nil || ledger.partial || len(ledger.ids[h]) != 1 || ledger.ids[h][0] != id {
		return false, nil
	}
	pid := r["pid"].(int)
	if !valid(pid, h, r["cwd"].(string)) {
		return false, nil
	}
	b := readScreen(q, h)
	if a.Card != b.Card || a.InputHash != b.InputHash || !matches(q, proof, id, b, since) || !l.Allows(owner, Identity(r), time.Now()) {
		return false, nil
	}
	sessions, err := read()
	if err != nil || !stillIdle(sessions, r) {
		return false, nil
	}
	// Do not restore to blurred if a cursor was visible on an earlier read.
	if folded && r["confirmed_card"] == id && !b.Cursor && (a.Cursor || r["input_cursor"] == true || r["allow_focus"] != true) {
		r["recovery"] = "focus_unconfirmed"
		return false, nil
	}
	if err := monitor.ClaimAttempt(root, id); err != nil {
		r["recovery"] = "attempt_locked"
		return false, nil
	}
	if folded && r["confirmed_card"] == id && !b.Cursor {
		inc := list[h].IncarnationID
		defer func() {
			time.Sleep(350 * time.Millisecond)
			r["focus_restore"] = restoreFocus(h, inc, pid, r["cwd"].(string))
		}()
		if !focusEvent(q, h, inc, "\x1b[I") {
			return false, nil
		}
		r["recovery"] = "focus_unconfirmed"
		readCurrent := func() screen { return readScreen(q, h) }
		now, seen := awaitCursor(readCurrent, b.Card, time.Sleep)
		if !seen || !matches(q, proof, id, now, since) {
			return false, nil
		}
		r["cursor_observed"] = true
		if t, ok := verify(q, r, id, read); !ok || !t.Equal(since) {
			return false, nil
		}
		var pending struct{ Messages []any }
		if q(&pending, "orchestration", "inbox", "--terminal", h) != nil || pending.Messages == nil || len(pending.Messages) > 0 {
			return false, nil
		}
		if !valid(pid, h, r["cwd"].(string)) || !l.Allows(owner, Identity(r), time.Now()) {
			return false, nil
		}
		latest, err := read()
		if err != nil || !stillIdle(latest, r) {
			return false, nil
		}
		final, visible := awaitCursor(readCurrent, b.Card, time.Sleep)
		if !visible || !final.Cursor || !l.Allows(owner, Identity(r), time.Now()) {
			return false, nil
		}
	}
	if err := send(h); err != nil {
		return false, err
	}
	return true, nil
}

func stillIdle(sessions []monitor.Session, r map[string]any) bool {
	model, _ := r["model"].(string)
	for _, s := range sessions {
		if s.PID == r["pid"] {
			return !s.Gateway && s.Started == r["started_at"] && s.CWD == r["cwd"] && s.Last == r["last_activity_at"] && s.State == "idle" && s.Row()["status"] == "idle" && (!s.CreditKnown || s.Credits > 0 || monitor.Unmetered(model))
		}
	}
	return false
}
