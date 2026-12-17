package orca

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/monitor"
)

func TestRecoveryGuards(t *testing.T) {
	r := map[string]any{"state": "idle", "model": "Glyph Cluster", "dispatches": []string{"ctx_a"}, "dispatch_scope_complete": true, "queue_signal": false, "dialog_signal": false, "mail_count": 0, "child_active": false, "status": "draft_or_dialog", "screen": "draft_or_dialog"}
	if !safeInput(r, "ctx_a") {
		t.Fatal("valid")
	}
	for k, v := range map[string]any{"model": "other", "state": "working", "dispatches": []string{"ctx_b"}, "dispatch_scope_complete": false, "mail_count": 1, "child_active": true, "status": "changed", "screen": "expired", "dialog_signal": true, "queue_signal": true} {
		old := r[k]
		r[k] = v
		if safeInput(r, "ctx_a") {
			t.Error(k)
		}
		r[k] = old
	}
	since := time.Now().UTC().Add(-time.Minute)
	r["last_activity_at"] = since.Add(-time.Minute).Format(time.RFC3339)
	q := func(dst any, args ...string) error {
		return json.Unmarshal([]byte(`{"dispatchId":"ctx_a","preamble":"my task"}`), dst)
	}
	for _, draft := range []string{"my task", "other task", "📄 7 chars", "my task…"} {
		s := parseScreen(strings.Split(strings.Replace(idleView, "Enter a coding task or / for commands", draft, 1), "\n"))
		if matches(q, r, "ctx_a", s, since) != (draft == "my task") {
			t.Error(draft)
		}
	}
}

func TestRecoveryRecheck(t *testing.T) {
	s := monitor.Session{PID: 11, CWD: "/one", Started: "start", Last: "last", State: "idle"}
	r := s.Row()
	if !stillIdle([]monitor.Session{s}, r) {
		t.Fatal("unchanged")
	}
	for _, change := range []func(*monitor.Session){
		func(x *monitor.Session) { x.PID++ },
		func(x *monitor.Session) { x.Started = "new" },
		func(x *monitor.Session) { x.Last = "new" },
		func(x *monitor.Session) { x.State = "working" },
		func(x *monitor.Session) { x.CreditKnown = true },
		func(x *monitor.Session) { x.Expires = "2000-01-01T00:00:00Z" },
	} {
		x := s
		change(&x)
		if stillIdle([]monitor.Session{x}, r) {
			t.Fatal("accepted changed session")
		}
	}
}

func TestRecoveryOneEnter(t *testing.T) {
	for _, mode := range []string{"plain", "unfold", "persistent", "confirmed", "wrongID", "initial", "foreign", "warning", "changed"} {
		t.Run(mode, func(t *testing.T) { testDelivery(t, mode) })
	}
}
func testDelivery(t *testing.T, mode string) {
	t.Setenv("ORCA_AGENT_SESSION_ID", "owner")
	root := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	s := monitor.Session{PID: 42, CreditKnown: true, Credits: 0, CWD: "/project", Started: now.Add(-time.Hour).Format(time.RFC3339), Last: now.Add(-time.Minute).Format(time.RFC3339), State: "idle", Model: "Glyph Cluster"}
	r := s.Row()
	for k, v := range map[string]any{"terminal": "term_a", "terminal_info": map[string]any{"incarnation_id": "inc"}, "dispatches": []string{"ctx_a"}, "dispatch_scope_complete": true, "queue_signal": false, "dialog_signal": false, "mail_count": 0, "child_active": false, "status": "draft_or_dialog", "screen": "draft_or_dialog"} {
		r[k] = v
	}
	if _, ok, err := monitor.Reserve(root, "term_a", Identity(r), "owner", now.Add(-time.Second)); !ok || err != nil {
		t.Fatal(err)
	}
	untimed := strings.Replace(idleView, "34m left · 42% ✕ End session", "│ 0:00/0:00 hours remaining │", 1)
	view, _ := json.Marshal(strings.Split(strings.Replace(untimed, "Enter a coding task or / for commands", "my task", 1), "\n"))
	replies := map[string]string{
		"worker-show": `{"dispatch":{"id":"ctx_a","runId":"run","assigneeHandle":"term_a","status":"dispatched","dispatchedAt":"` + now.Format(time.RFC3339) + `"},"worker":{"dispatchId":"ctx_a","stage":"input_accepted","state":"ready","agentTerminalHandle":"term_a"},"terminal":{"handle":"term_a","incarnationId":"inc"}}`,
		"run-current": `{"runId":"run"}`,
		"brief":       `{"dispatchId":"ctx_a","preamble":"my task"}`,
		"inbox":       `{"messages":[]}`,
		"read":        `{"terminal":{"handle":"term_a","source":"screen","status":"running","tail":` + string(view) + `}}`,
		"list":        `{"terminals":[{"handle":"term_a","connected":true,"writable":true,"executionHostId":"local","incarnationId":"inc","ptyId":"pty"}]}`,
		"worker-list": `{"scope":{"source":"all"},"workers":[{"terminal":"term_a","dispatchId":"ctx_a","state":"ready"}]}`,
	}
	if mode == "confirmed" || mode == "wrongID" || mode == "initial" {
		prefix := "You are working inside Orca, a multi-age"
		draft := prefix + strings.Repeat("a", 4017-len(prefix))
		card := "Enter a coding task or / for commands ╰────╯ ┌────┐X " + prefix + "… 📄 4,017 chars └────┘"
		replies["read"] = strings.Replace(replies["read"], "my task", card, 1)
		replies["brief"] = strings.Replace(replies["brief"], "my task", draft, 1)
		if mode != "initial" {
			replies["worker-show"] = strings.Replace(replies["worker-show"], `"runId"`, `"followUpOf":"ctx_previous","runId"`, 1)
		}
		r["confirmed_card"] = "ctx_a"
		if mode == "wrongID" {
			r["confirmed_card"] = "ctx_b"
		}
	}
	reads := 0
	if mode != "plain" {
		r["status"], r["screen"] = "folded_draft", "folded_draft"
	}
	q := func(dst any, args ...string) error {
		reply := replies[args[1]]
		if args[1] == "read" {
			reads++
			switch {
			case mode == "persistent" || (mode == "unfold" && reads == 1):
				reply = strings.Replace(reply, "my task", "my t… 📄 4,062 chars", 1)
			case mode == "foreign" || (mode == "changed" && reads == 2):
				reply = strings.Replace(reply, "my task", "my mask", 1)
			case mode == "warning":
				reply = strings.Replace(reply, "my task", "account warning", 1)
			}
		}
		return json.Unmarshal([]byte(reply), dst)
	}
	want := 0
	if mode == "plain" || mode == "unfold" || mode == "confirmed" {
		want = 1
	}
	n := 0
	for i := 0; i < 2; i++ {
		sent, err := verifyWith(root, r, "ctx_a", true, func() ([]monitor.Session, error) { return []monitor.Session{s}, nil }, q, func(int, string, string) bool { return true }, func(h string) error { n++; return nil })
		if err != nil || sent != (want == 1 && i == 0) {
			t.Fatal(i, err, r)
		}
		if want == 0 {
			break
		}
	}
	if n != want {
		t.Fatal(n)
	}
}

func TestVerifySettledLease(t *testing.T) {
	t.Setenv("ORCA_AGENT_SESSION_ID", "owner")
	root := t.TempDir()
	now := time.Now().UTC()
	r := map[string]any{"terminal": "term_a", "pid": 42, "cwd": "/test", "terminal_info": map[string]any{"incarnation_id": "inc"}, "started_at": now.Add(-time.Hour).Format(time.RFC3339), "dispatches": []string{}, "state": "idle", "status": "ready", "reason": "verified_idle", "dispatch_scope_complete": true, "screen": "idle", "draft": "empty", "child_active": false, "queue_signal": false, "dialog_signal": false, "mail_count": 0}
	var d evidence
	d.Dispatch.ID = "ctx_a"
	d.Dispatch.AssigneeHandle = "term_a"
	d.Dispatch.Status = "completed"
	d.Dispatch.RunID = "run"
	d.Dispatch.DispatchedAt = now.Add(-10 * time.Second).Format("2006-01-02 15:04:05")
	d.Dispatch.CompletedAt = now.Add(-time.Second).Format(time.RFC3339Nano)
	d.Worker.DispatchID = "ctx_a"
	d.Worker.AgentTerminalHandle = "term_a"
	d.Worker.Stage = "settled"
	d.Worker.State = "succeeded"
	d.Terminal.Handle = "term_a"
	d.Terminal.IncarnationID = "inc"
	q := func(dst any, args ...string) error {
		if args[1] == "worker-show" {
			*dst.(*evidence) = d
			return nil
		}
		return json.Unmarshal([]byte(`{"runId":"run"}`), dst)
	}
	reserve := func(at time.Time) {
		if _, ok, err := monitor.Reserve(root, "term_a", Identity(r), "owner", at); err != nil || !ok {
			t.Fatal("reserve", err)
		}
	}
	check := func(want bool) {
		t.Helper()
		delete(r, "lease_released")
		sent, err := verifyWith(root, r, "ctx_a", false, nil, q, nil, nil)
		if sent || err != nil || (r["lease_released"] == true) != want {
			t.Fatalf("want release %v, row %v, err %v", want, r, err)
		}
	}
	reserve(now.Add(-20 * time.Second))
	for k, v := range map[string]any{"screen": "folded_draft", "draft": "possible", "queue_signal": true, "mail_count": 1, "child_active": true, "dialog_signal": true, "dispatch_scope_complete": false, "status": "busy", "pid": 43, "dispatches": []string{"ctx_b"}} {
		old := r[k]
		r[k] = v
		check(false)
		r[k] = old
	}
	completed := d.Dispatch.CompletedAt
	for _, bad := range []string{"", "invalid", now.Add(time.Hour).Format(time.RFC3339Nano), now.Add(-time.Minute).Format(time.RFC3339Nano)} {
		d.Dispatch.CompletedAt = bad
		check(false)
	}
	d.Dispatch.CompletedAt = completed
	d.Dispatch.RunID = "other"
	check(false)
	d.Dispatch.RunID = "run"
	t.Setenv("ORCA_AGENT_SESSION_ID", "other")
	check(false)
	t.Setenv("ORCA_AGENT_SESSION_ID", "owner")
	d.Worker.State = "failed"
	check(false)
	d.Worker.State = "succeeded"
	check(true)
	if r["progress"] != "dispatch_succeeded" {
		t.Fatal(r)
	}
	reserve(now)
	d.Dispatch.DispatchedAt = now.Format("2006-01-02 15:04:05")
	d.Dispatch.CompletedAt = now.Format(time.RFC3339Nano)
	check(false)
}
