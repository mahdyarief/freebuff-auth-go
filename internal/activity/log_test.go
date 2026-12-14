package activity

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func line(pid int, ts time.Time, msg string) logLine {
	return logLine{PID: pid, TS: ts, Msg: msg}
}

func TestClassifyEvents(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-time.Minute)
	cases := []struct {
		name       string
		lines      []logLine
		wantState  State
		wantReason string
	}{
		{"send-message start", []logLine{line(1, recent, "[send-message] Sending message with sdk run config")}, Working, "turn-started"},
		{"start agent", []logLine{line(1, recent, "Start agent foo step 1")}, Working, "turn-started"},
		{"main prompt finished", []logLine{line(1, recent, "Main prompt finished")}, Idle, "turn-finished"},
		{"lock released", []logLine{line(1, recent, "[message-queue] Processing lock released")}, Idle, "turn-finished"},
		{"agent failed", []logLine{line(1, recent, "Agent execution failed: boom")}, Idle, "turn-finished"},
		{"free session ended", []logLine{line(1, recent, "Free session ended in AI SDK stream")}, Idle, "turn-finished"},
		{"session over", []logLine{line(1, recent, "[chat-runtime] Freebuff session over; holding")}, Idle, "turn-finished"},
		{"no boundary", []logLine{line(1, recent, "something else entirely")}, Unknown, "unrecognized"},
		{"empty", nil, Unknown, "unrecognized"},
		{"newest boundary wins start", []logLine{line(1, recent, "Main prompt finished"), line(1, recent, "Start agent x step 2")}, Working, "turn-started"},
		{"newest boundary wins end", []logLine{line(1, recent, "Start agent x step 1"), line(1, recent, "Main prompt finished")}, Idle, "turn-finished"},
		{"housekeeping skipped", []logLine{line(1, recent, "Start agent x step 1"), line(1, recent, "Conversation summary completed"), line(1, recent, "Compaction attempt finished")}, Working, "turn-started"},
		{"housekeeping only", []logLine{line(1, recent, "Context compaction completed")}, Unknown, "unrecognized"},
		{"intermediate lines ignored", []logLine{line(1, recent, "[send-message] Sending message x"), line(1, recent, "Tool call finished after text"), line(1, recent, "End agent x step 1")}, Working, "turn-started"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotState, gotReason := classify(tc.lines, now)
			if gotState != tc.wantState || gotReason != tc.wantReason {
				t.Fatalf("classify = %s/%s, want %s/%s", gotState, gotReason, tc.wantState, tc.wantReason)
			}
		})
	}
}

func TestClassifyStaleValve(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	old := []logLine{line(1, now.Add(-16*time.Minute), "Start agent x step 1"), line(1, now.Add(-16*time.Minute), "Tool call finished")}
	if s, r := classify(old, now); s != Unknown || r != "stale" {
		t.Fatalf("16m stale working = %s/%s, want unknown/stale", s, r)
	}
	fresh := []logLine{line(1, now.Add(-14*time.Minute), "Start agent x step 1")}
	if s, r := classify(fresh, now); s != Working || r != "turn-started" {
		t.Fatalf("14m working = %s/%s, want working/turn-started", s, r)
	}
	// The valve applies only to Working, never to Idle.
	idleOld := []logLine{line(1, now.Add(-time.Hour), "Main prompt finished")}
	if s, _ := classify(idleOld, now); s != Idle {
		t.Fatalf("old idle = %s, want idle", s)
	}
}

func TestParseLineMalformedAndPrivacy(t *testing.T) {
	raw := `{"pid":4242,"timestamp":"2026-12-14T11:59:00Z","msg":"Start agent x step 1","userEmail":"secret@example.com","level":30,"hostname":"h"}`
	got, ok := parseLine([]byte(raw))
	if !ok {
		t.Fatal("valid line not parsed")
	}
	if got.PID != 4242 || got.Msg != "Start agent x step 1" || got.TS.IsZero() {
		t.Fatalf("parsed = %+v", got)
	}
	for _, bad := range []string{"", "  ", "not json", `{"pid":`, `{"msg":123}`, `[1,2]`} {
		if _, ok := parseLine([]byte(bad)); ok {
			t.Fatalf("bad line %q parsed ok", bad)
		}
	}
	// Numeric (epoch millis) timestamp also parses.
	if _, ok := parseLine([]byte(`{"pid":7,"timestamp":1734000000000,"msg":"x"}`)); !ok {
		t.Fatal("epoch-millis timestamp line not parsed")
	}
}

func TestTailLinesAcross64KiBBoundary(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "log.jsonl")
	var b strings.Builder
	// Pad well past 64 KiB with many lines, keep a known final boundary.
	for i := 0; i < 3000; i++ {
		fmt.Fprintf(&b, "{\"pid\":99,\"timestamp\":\"2026-12-14T11:00:00Z\",\"msg\":\"filler %d\"}\n", i)
	}
	b.WriteString(`{"pid":99,"timestamp":"2026-12-14T11:59:59Z","msg":"Main prompt finished"}` + "\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	lines, err := tailLines(path, 64<<10)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) == 0 {
		t.Fatal("no lines")
	}
	if !strings.Contains(lines[len(lines)-1], "Main prompt finished") {
		t.Fatalf("last line = %q, want Main prompt finished", lines[len(lines)-1])
	}
	// Every returned line must be complete JSON (partial first line dropped).
	for _, l := range lines {
		if _, ok := parseLine([]byte(l)); !ok {
			t.Fatalf("incomplete/malformed line survived tail: %.60q", l)
		}
	}
	// A small file is returned whole.
	small := filepath.Join(dir, "small.jsonl")
	os.WriteFile(small, []byte("a\nb"), 0o644)
	got, err := tailLines(small, 64<<10)
	if err != nil || len(got) != 2 || got[1] != "b" {
		t.Fatalf("small tail = %q err=%v", got, err)
	}
	// Missing file errors.
	if _, err := tailLines(filepath.Join(dir, "nope"), 64<<10); err == nil {
		t.Fatal("missing file: want error")
	}
}
