package orca

import (
	"strings"
	"testing"
	"time"
)

func TestFinalResponse(t *testing.T) {
	var d evidence
	d.Dispatch.ID = "ctx_test"
	d.Dispatch.TaskID = "task_test"
	d.Terminal.Handle = "term_test"
	start := time.Date(2026, 12, 17, 15, 16, 57, 0, time.UTC)
	end := start.Add(30 * time.Second)
	result := `{"pid":101,"timestamp":"2026-12-17T15:17:13.352Z","msg":"End agent example","data":{"shouldEndTurn":true,"prompt":"  orca orchestration send --from term_test --type worker_done --subject test --task-id task_test --dispatch-id ctx_test --outcome succeeded","fullResponse":"PIEPEER-018-OK"}}`
	done := `{"pid":101,"timestamp":"2026-12-17T15:17:13.374Z","msg":"Main prompt finished","data":{"outputType":"lastMessage"}}`
	lines := result + "\n" + done
	replace := func(from, to string) string { return strings.Replace(lines, from, to, 1) }
	for name, raw := range map[string]string{
		"ok": lines, "wrong PID": replace("101", "102"), "wrong task": replace("task_test", "task_other"),
		"wrong dispatch": replace("ctx_test", "ctx_other"), "wrong terminal": replace("term_test", "term_other"),
		"stale": replace("15:17:13.352", "15:16:42.000"), "later": replace("15:17:13.374", "15:17:29.000"),
		"no output": replace("PIEPEER-018-OK", " "), "tool only": replace("true", "false"),
		"missing end": result, "finish alone": done, "error": replace("lastMessage", "error"),
		"reversed": done + "\n" + result, "corrupt": lines + "\n{",
		"next turn": lines + "\n" + strings.Replace(done, "Main prompt finished", "Start agent other", 1),
		"failure":   lines + "\n" + strings.Replace(done, "Main prompt finished", "Agent execution failed", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if got := hasFinalResponse(strings.NewReader(raw), 101, d, start, end); got != (name == "ok") {
				t.Fatalf("got %v", got)
			}
		})
	}
}

func TestCompletionCandidate(t *testing.T) {
	var d evidence
	d.Dispatch.ID = "ctx_test"
	d.Dispatch.TaskID = "task_test"
	d.Dispatch.Status = "dispatched"
	d.Worker.Stage = "input_accepted"
	d.Worker.State = "ready"
	r := map[string]any{"status": "dispatch_pending", "state": "idle", "state_reason": "turn-finished", "screen": "idle", "model": "Glyph Cluster", "draft": "empty", "dispatch_scope_complete": true, "mail_count": 0, "queue_signal": false, "dialog_signal": false}
	ids := []string{"ctx_test"}
	if !completionCandidate(d, r, ids) || completionCandidate(d, r, nil) || completionCandidate(d, r, append(ids, "ctx_other")) {
		t.Fatal("dispatch identity")
	}
	for k, v := range map[string]any{"state": "working", "draft": "possible", "screen": "expired", "status": "changed", "dispatch_scope_complete": false, "mail_count": 1, "queue_signal": true, "dialog_signal": true} {
		old := r[k]
		r[k] = v
		if completionCandidate(d, r, ids) {
			t.Error(k)
		}
		r[k] = old
	}
	d.Dispatch.Status = "failed"
	d.Worker.Stage = "abandoned"
	d.Worker.State = "abandoned"
	r["status"] = "ready"
	if completionCandidate(d, r, nil) {
		t.Error("generic failure")
	}
	d.Dispatch.LastFailure = "abandoned"
	if !completionCandidate(d, r, nil) || completionCandidate(d, r, ids) {
		t.Error("abandoned with overlapping dispatch")
	}
}
