package activity

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func writeChat(t *testing.T, profile, project, chatID string, lines []string, mtime time.Time) string {
	t.Helper()
	dir := filepath.Join(profile, "projects", project, "chats", chatID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "log.jsonl")
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return path
}

func logJSON(pid int, ts time.Time, msg string) string {
	return fmt.Sprintf(`{"pid":%d,"timestamp":%q,"msg":%q,"userEmail":"secret@example.com"}`, pid, ts.Format(time.RFC3339), msg)
}

// Tree: record pid 100 (freebuff-auth) -> 200 (node launcher) -> 300 (real freebuff).
func grandchildTree() ProcTree {
	return ProcTree{100: {200}, 200: {300}}
}

func TestDetectGrandchildAttribution(t *testing.T) {
	profile := t.TempDir()
	started := testNow.Add(-5 * time.Minute)
	// Own chat: pid 300 (grandchild), working, newest log line.
	writeChat(t, profile, "proj", "chat-mine",
		[]string{logJSON(300, testNow.Add(-time.Minute), "[send-message] Sending message x")}, testNow.Add(-time.Minute))
	// A chat from another session (pid 999, not a descendant) with a newer line.
	writeChat(t, profile, "proj", "chat-other",
		[]string{logJSON(999, testNow.Add(-10*time.Second), "Main prompt finished")}, testNow.Add(-10*time.Second))

	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: started}
	res := Detect(in, grandchildTree(), 2, testNow)
	if res.State != Working || res.Reason != "turn-started" {
		t.Fatalf("res = %+v, want working/turn-started", res)
	}
	if res.ChatID != "chat-mine" || res.FreebuffPID != 300 {
		t.Fatalf("attribution = chat %q pid %d, want chat-mine/300", res.ChatID, res.FreebuffPID)
	}
	if !res.LastActivityAt.Equal(testNow.Add(-time.Minute)) {
		t.Fatalf("LastActivityAt = %v", res.LastActivityAt)
	}
	if strings.Contains(fmt.Sprint(res), "secret@example.com") {
		t.Fatal("Result leaks userEmail")
	}
}

func TestDetectTreeNoDescendantCandidate(t *testing.T) {
	profile := t.TempDir()
	writeChat(t, profile, "proj", "chat-a",
		[]string{logJSON(999, testNow.Add(-time.Minute), "Start agent x step 1")}, testNow.Add(-time.Minute))
	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-5 * time.Minute)}
	res := Detect(in, grandchildTree(), 1, testNow)
	if res.State != Unknown || res.Reason != "ambiguous" {
		t.Fatalf("res = %+v, want unknown/ambiguous", res)
	}
}

func TestDetectNoTreePeers(t *testing.T) {
	profile := t.TempDir()
	writeChat(t, profile, "proj", "chat-a",
		[]string{logJSON(55, testNow.Add(-time.Minute), "Main prompt finished")}, testNow.Add(-time.Minute))
	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-5 * time.Minute)}

	one := Detect(in, nil, 1, testNow)
	if one.State != Idle || one.ChatID != "chat-a" || one.FreebuffPID != 55 {
		t.Fatalf("1 peer = %+v, want idle chat-a/55", one)
	}
	two := Detect(in, nil, 2, testNow)
	if two.State != Unknown || two.Reason != "ambiguous" {
		t.Fatalf("2 peers = %+v, want unknown/ambiguous", two)
	}
}

func TestDetectChatSwitchViaHistory(t *testing.T) {
	// Record ChatID is chat-old, but the session now writes chat-new (pid in tree).
	profile := t.TempDir()
	writeChat(t, profile, "other-proj", "chat-old",
		[]string{logJSON(300, testNow.Add(-10*time.Minute), "Main prompt finished")}, testNow.Add(-10*time.Minute))
	writeChat(t, profile, "proj", "chat-new",
		[]string{logJSON(300, testNow.Add(-time.Minute), "Start agent x step 3")}, testNow.Add(-time.Minute))

	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-20 * time.Minute), ChatID: "chat-old"}
	res := Detect(in, grandchildTree(), 1, testNow)
	if res.ChatID != "chat-new" {
		t.Fatalf("ChatID = %q, want chat-new (switched chat wins)", res.ChatID)
	}
	if res.State != Working {
		t.Fatalf("state = %s, want working", res.State)
	}
}

func TestDetectRecordedChatFoundUnderAnyProject(t *testing.T) {
	profile := t.TempDir()
	writeChat(t, profile, "elsewhere", "chat-x",
		[]string{logJSON(300, testNow.Add(-time.Minute), "Main prompt finished")}, testNow.Add(-time.Minute))
	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-5 * time.Minute), ChatID: "chat-x"}
	res := Detect(in, grandchildTree(), 2, testNow)
	if res.ChatID != "chat-x" || res.State != Idle {
		t.Fatalf("res = %+v, want idle via recorded chat", res)
	}
}

func TestDetectNoLogThresholds(t *testing.T) {
	profile := t.TempDir()
	old := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-31 * time.Second)}
	if res := Detect(old, grandchildTree(), 1, testNow); res.State != Idle || res.Reason != "no-log" {
		t.Fatalf("31s no-log = %+v, want idle/no-log", res)
	}
	young := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-10 * time.Second)}
	if res := Detect(young, grandchildTree(), 1, testNow); res.State != Unknown || res.Reason != "no-log" {
		t.Fatalf("10s no-log = %+v, want unknown/no-log", res)
	}
	exact := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-30 * time.Second)}
	if res := Detect(exact, grandchildTree(), 1, testNow); res.State != Unknown {
		t.Fatalf("exactly 30s no-log = %+v, want unknown (rule is > 30s)", res)
	}
}

func TestDetectIgnoresChatsOlderThanStart(t *testing.T) {
	profile := t.TempDir()
	// Log written before StartedAt-5s must not be a candidate.
	writeChat(t, profile, "proj", "chat-old",
		[]string{logJSON(300, testNow.Add(-time.Hour), "Start agent x step 1")}, testNow.Add(-time.Hour))
	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-5 * time.Minute)}
	res := Detect(in, grandchildTree(), 1, testNow)
	if res.State != Idle || res.Reason != "no-log" {
		t.Fatalf("res = %+v, want idle/no-log (stale chat ignored)", res)
	}
}

func TestDetectTwoSessionsSameDir(t *testing.T) {
	profile := t.TempDir()
	writeChat(t, profile, "proj", "chat-a",
		[]string{logJSON(300, testNow.Add(-2*time.Minute), "[send-message] Sending message x")}, testNow.Add(-2*time.Minute))
	writeChat(t, profile, "proj", "chat-b",
		[]string{logJSON(400, testNow.Add(-time.Minute), "Main prompt finished")}, testNow.Add(-time.Minute))
	tree := ProcTree{100: {200}, 200: {300}, 500: {600}, 600: {400}}
	inA := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-10 * time.Minute)}
	inB := Input{PID: 500, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-10 * time.Minute)}
	if a, b := Detect(inA, tree, 2, testNow), Detect(inB, tree, 2, testNow); a.ChatID != "chat-a" || a.State != Working || b.ChatID != "chat-b" || b.State != Idle {
		t.Fatalf("A=%+v B=%+v", a, b)
	}
}

func TestDetectStaleWorkingViaFiles(t *testing.T) {
	profile := t.TempDir()
	writeChat(t, profile, "proj", "chat-a",
		[]string{logJSON(300, testNow.Add(-16*time.Minute), "Start agent x step 1")}, testNow.Add(-16*time.Minute))
	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-time.Hour)}
	res := Detect(in, grandchildTree(), 1, testNow)
	if res.State != Unknown || res.Reason != "stale" {
		t.Fatalf("res = %+v, want unknown/stale", res)
	}
}

func TestDetectLargeMidTurnLineStaysWorking(t *testing.T) {
	profile := t.TempDir()
	started := testNow.Add(-5 * time.Minute)
	// Start-of-turn line, then one mid-turn line of ~100 KiB (over the old
	// 64 KiB tail window). The wide read must still see the start event.
	big := strings.Repeat("x", 100<<10)
	writeChat(t, profile, "proj", "chat-big", []string{
		logJSON(300, testNow.Add(-2*time.Minute), "[send-message] Sending message x"),
		logJSON(300, testNow.Add(-time.Minute), "End agent x step 1 "+big),
	}, testNow.Add(-time.Minute))
	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: started}
	res := Detect(in, nil, 1, testNow)
	if res.State != Working || res.Reason != "turn-started" {
		t.Fatalf("100 KiB last line = %+v, want working/turn-started", res)
	}
	if res.ChatID != "chat-big" {
		t.Fatalf("ChatID = %q, want chat-big", res.ChatID)
	}
}

func TestDetectOversizeOnlyLineIsUnknownNotIdle(t *testing.T) {
	profile := t.TempDir()
	started := testNow.Add(-5 * time.Minute)
	// One single line over the 4 MiB tail cap: the log exists in the mtime
	// window but yields no parseable line, so this must be Unknown/unreadable.
	big := strings.Repeat("y", (4<<20)+1024)
	writeChat(t, profile, "proj", "chat-huge", []string{
		logJSON(300, testNow.Add(-time.Minute), "End agent x step 1 "+big),
	}, testNow.Add(-time.Minute))
	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: started}
	res := Detect(in, nil, 1, testNow)
	if res.State != Unknown || res.Reason != "unreadable" {
		t.Fatalf("oversize-only log = %+v, want unknown/unreadable", res)
	}
}

func TestDetectUnreadableExistingLogIsUnknownNotIdle(t *testing.T) {
	profile := t.TempDir()
	started := testNow.Add(-5 * time.Minute)
	writeChat(t, profile, "proj", "chat-bad", []string{
		"this is not json at all",
		`{"pid":300,"timestamp":"bad"`,
	}, testNow.Add(-time.Minute))
	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: started}
	res := Detect(in, nil, 1, testNow)
	if res.State != Unknown || res.Reason != "unreadable" {
		t.Fatalf("corrupt log = %+v, want unknown/unreadable", res)
	}
}

func TestDetectZeroStartedAtNoLogIsUnknown(t *testing.T) {
	profile := t.TempDir()
	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj"}
	res := Detect(in, grandchildTree(), 1, testNow)
	if res.State != Unknown || res.Reason != "no-log" {
		t.Fatalf("zero StartedAt no-log = %+v, want unknown/no-log", res)
	}
}

func TestDetectPrivacyInResultJSONShape(t *testing.T) {
	profile := t.TempDir()
	writeChat(t, profile, "proj", "chat-a",
		[]string{logJSON(300, testNow.Add(-time.Minute), "[send-message] Sending message x")}, testNow.Add(-time.Minute))
	in := Input{PID: 100, ProfileDir: profile, CWD: "/work/proj", StartedAt: testNow.Add(-5 * time.Minute)}
	res := Detect(in, grandchildTree(), 1, testNow)
	if strings.Contains(fmt.Sprintf("%+v", res), "@example.com") {
		t.Fatal("Result contains email from fixture")
	}
}
