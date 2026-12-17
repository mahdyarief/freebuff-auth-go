package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/activity"
	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/runs"
	"github.com/mahdyarief/freebuff-auth-go/internal/ui"
)

// TestSessionsHelperProcess is re-execed by startAlivePID; it just lingers.
func TestSessionsHelperProcess(t *testing.T) {
	if os.Getenv("FREEBUFF_TEST_HELPER") != "1" {
		return
	}
	time.Sleep(60 * time.Second)
	os.Exit(0)
}

func TestResolvedProjectsDir(t *testing.T) {
	if got := resolvedProjectsDir(""); got != "" {
		t.Fatalf("empty = %q, want empty", got)
	}
	missing := filepath.Join(t.TempDir(), "nope")
	if got := resolvedProjectsDir(missing); got != missing {
		t.Fatalf("missing projects dir = %q, want profile fallback %q", got, missing)
	}
	// A symlink to a shared dir resolves to the target, which is what makes
	// history-link accounts share a peer key.
	shared := t.TempDir()
	prof := t.TempDir()
	if err := os.Symlink(shared, filepath.Join(prof, "projects")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// macOS resolves /var to /private/var and Windows expands short names.
	canonical, err := filepath.EvalSymlinks(shared)
	if err != nil {
		t.Fatal(err)
	}
	if got := resolvedProjectsDir(prof); got != canonical {
		t.Fatalf("resolved = %q, want shared %q", got, shared)
	}
}

func TestSessionActivityPeersSharedProjects(t *testing.T) {
	shared := t.TempDir()
	profileA := t.TempDir()
	profileB := t.TempDir()
	for _, p := range []string{profileA, profileB} {
		if err := os.Symlink(shared, filepath.Join(p, "projects")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	state := &registry.State{Accounts: []registry.Account{
		{Key: "key-a", ConfigDir: profileA},
		{Key: "key-b", ConfigDir: profileB},
	}}
	records := []runs.RunRecord{
		{AccountKey: "key-a", PID: 1, CWD: "/work/proj"},
		{AccountKey: "key-b", PID: 2, CWD: "/work/proj"},
		{AccountKey: "key-a", PID: 3, CWD: "/work/other"},
	}
	seen := map[int]int{}
	origDetect, origLoad := detectActivity, loadProcTree
	detectActivity = func(in activity.Input, tree activity.ProcTree, peers int, now time.Time) activity.Result {
		seen[in.PID] = peers
		return activity.Result{State: activity.Unknown}
	}
	loadProcTree = func() (activity.ProcTree, error) { return nil, nil }
	defer func() { detectActivity, loadProcTree = origDetect, origLoad }()
	_ = sessionActivity(state, records)
	if seen[1] != 2 || seen[2] != 2 {
		t.Fatalf("shared-projects peers = %v, want 2 for both proj sessions", seen)
	}
	if seen[3] != 1 {
		t.Fatalf("other-dir peers = %d, want 1", seen[3])
	}
}

// startAlivePID spawns a lingering child so runs.List keeps its record.
func startAlivePID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestSessionsHelperProcess$")
	cmd.Env = append(os.Environ(), "FREEBUFF_TEST_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}

// stubActivity makes detectActivity return per-pid results and no tree.
func stubActivity(t *testing.T, results map[int]activity.Result) {
	t.Helper()
	oldDetect, oldLoad := detectActivity, loadProcTree
	detectActivity = func(in activity.Input, tree activity.ProcTree, peers int, now time.Time) activity.Result {
		if r, ok := results[in.PID]; ok {
			return r
		}
		return activity.Result{State: activity.Unknown, Reason: "stub"}
	}
	loadProcTree = func() (activity.ProcTree, error) { return nil, nil }
	t.Cleanup(func() { detectActivity, loadProcTree = oldDetect, oldLoad })
}

// writeRunRecords spawns count live helpers and writes one record each.
func writeRunRecords(t *testing.T, root string, count int, chatID string) []int {
	t.Helper()
	runDir := filepath.Join(root, "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pids := make([]int, 0, count)
	for i := 0; i < count; i++ {
		pid := startAlivePID(t)
		pids = append(pids, pid)
		rec := runs.RunRecord{
			AccountKey: "key-a",
			PID:        pid,
			StartedAt:  time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339),
			CWD:        root,
			ArgsHash:   "abcd1234",
			ChatID:     chatID,
		}
		data, _ := json.Marshal(rec)
		if err := os.WriteFile(filepath.Join(runDir, strconv.Itoa(pid)+".json"), append(data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return pids
}

func parseSessionsJSON(t *testing.T, out string) []map[string]interface{} {
	t.Helper()
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Sessions []map[string]interface{} `json:"sessions"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("sessions --json output is not JSON: %v\n%s", err, out)
	}
	if !env.OK {
		t.Fatalf("expected ok=true, got %s", out)
	}
	return env.Data.Sessions
}

func TestSessionsFlagParsing(t *testing.T) {
	_, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	for _, args := range [][]string{
		{"sessions"},
		{"--json", "sessions"},
		{"sessions", "--idle"},
		{"sessions", "--working"},
	} {
		out, err := captureStdout(t, func() error { return Run(args) })
		if err != nil {
			t.Fatalf("%v: unexpected error %v (out=%s)", args, err, out)
		}
	}

	usage := "usage: freebuff-auth sessions [--idle|--working]"
	for _, args := range [][]string{
		{"sessions", "--idle", "--working"},
		{"sessions", "--working", "--idle"},
		{"sessions", "--bogus"},
		{"sessions", "extra"},
	} {
		err := Run(args)
		if err == nil {
			t.Fatalf("%v: expected usage error", args)
		}
		if !strings.Contains(err.Error(), usage) {
			t.Fatalf("%v: error = %q, want it to contain %q", args, err.Error(), usage)
		}
		if got := ExitCodeFor(err); got != ExitUsage {
			t.Fatalf("%v: exit code = %d, want %d", args, got, ExitUsage)
		}
	}
}

func TestSessionsJSONWithStates(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	pids := writeRunRecords(t, root, 3, "")
	recent := time.Now().Add(-90 * time.Second).UTC().Truncate(time.Second)
	stubActivity(t, map[int]activity.Result{
		pids[0]: {State: activity.Working, Reason: "turn-started", ChatID: "chat-w", LastActivityAt: recent},
		pids[1]: {State: activity.Idle, Reason: "turn-finished", ChatID: "chat-i", LastActivityAt: recent},
		pids[2]: {State: activity.Unknown, Reason: "ambiguous"},
	})

	out, err := captureStdout(t, func() error { return Run([]string{"--json", "sessions"}) })
	if err != nil {
		t.Fatal(err)
	}
	sessions := parseSessionsJSON(t, out)
	if len(sessions) != 3 {
		t.Fatalf("expected 3 sessions, got %d: %v", len(sessions), sessions)
	}
	byPID := map[int]map[string]interface{}{}
	for _, s := range sessions {
		byPID[int(s["pid"].(float64))] = s
	}
	if byPID[pids[0]]["state"] != "working" || byPID[pids[0]]["active_chat_id"] != "chat-w" || byPID[pids[0]]["state_reason"] != "turn-started" {
		t.Fatalf("working session fields wrong: %v", byPID[pids[0]])
	}
	if byPID[pids[0]]["last_activity_at"] != recent.Format(time.RFC3339) {
		t.Fatalf("last_activity_at = %v, want %s", byPID[pids[0]]["last_activity_at"], recent.Format(time.RFC3339))
	}
	if byPID[pids[1]]["state"] != "idle" {
		t.Fatalf("expected idle session, got %v", byPID[pids[1]])
	}
	if byPID[pids[2]]["state"] != "unknown" {
		t.Fatalf("expected unknown session, got %v", byPID[pids[2]])
	}
	if _, ok := byPID[pids[2]]["last_activity_at"]; ok {
		t.Fatal("unknown session must omit last_activity_at")
	}
	if _, ok := byPID[pids[2]]["active_chat_id"]; ok {
		t.Fatal("unknown session must omit active_chat_id when empty")
	}
	for _, key := range []string{"account_key", "account_name", "pid", "started_at", "cwd", "args_hash", "chat_id"} {
		if _, ok := byPID[pids[0]][key]; !ok {
			t.Fatalf("session JSON lost key %q: %v", key, byPID[pids[0]])
		}
	}
}

func TestSessionsFilterExcludesUnknownAndEmpty(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	pids := writeRunRecords(t, root, 3, "")
	stubActivity(t, map[int]activity.Result{
		pids[0]: {State: activity.Working, Reason: "turn-started"},
		pids[1]: {State: activity.Idle, Reason: "turn-finished"},
		pids[2]: {State: activity.Unknown, Reason: "ambiguous"},
	})

	out, err := captureStdout(t, func() error { return Run([]string{"--json", "sessions", "--idle"}) })
	if err != nil {
		t.Fatal(err)
	}
	sessions := parseSessionsJSON(t, out)
	if len(sessions) != 1 || int(sessions[0]["pid"].(float64)) != pids[1] {
		t.Fatalf("--idle must list only the idle pid, got %v", sessions)
	}

	out, err = captureStdout(t, func() error { return Run([]string{"--json", "sessions", "--working"}) })
	if err != nil {
		t.Fatal(err)
	}
	sessions = parseSessionsJSON(t, out)
	if len(sessions) != 1 || int(sessions[0]["pid"].(float64)) != pids[0] {
		t.Fatalf("--working must list only the working pid, got %v", sessions)
	}

	// Text empty-filter messages: make every session working, then --idle is empty.
	stubActivity(t, map[int]activity.Result{
		pids[0]: {State: activity.Working},
		pids[1]: {State: activity.Working},
		pids[2]: {State: activity.Working},
	})
	out, err = captureStdout(t, func() error { return Run([]string{"sessions", "--idle"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "No idle sessions.") {
		t.Fatalf("--idle text = %q, want %q", out, "No idle sessions.")
	}
	out, err = captureStdout(t, func() error { return Run([]string{"--json", "sessions", "--idle"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"sessions":[]`) {
		t.Fatalf("empty --idle JSON = %s, want \"sessions\":[]", out)
	}

	// And the working empty message when nothing works.
	stubActivity(t, map[int]activity.Result{})
	out, err = captureStdout(t, func() error { return Run([]string{"sessions", "--working"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "No working sessions.") {
		t.Fatalf("--working text = %q, want %q", out, "No working sessions.")
	}
}

func TestSessionsTextTableShowsStates(t *testing.T) {
	state := &registry.State{Accounts: []registry.Account{{
		Key: "key-a", Email: "a@example.test", Alias: "work", ConfigDir: "/tmp/profile",
	}}}
	recent := time.Now().Add(-90 * time.Second)
	records := []runs.RunRecord{
		{AccountKey: "key-a", PID: 401, StartedAt: recent.Format(time.RFC3339), CWD: "/tmp/proj"},
		{AccountKey: "key-a", PID: 402, StartedAt: recent.Format(time.RFC3339), CWD: "/tmp/proj"},
		{AccountKey: "key-a", PID: 403, StartedAt: recent.Format(time.RFC3339), CWD: "/tmp/proj", ChatID: "chat-recorded"},
	}
	acts := map[int]activity.Result{
		401: {State: activity.Working, Reason: "turn-started", ChatID: "chat-active", LastActivityAt: recent},
		402: {State: activity.Idle, Reason: "turn-finished", ChatID: "chat-idle"},
		403: {State: activity.Unknown, Reason: "ambiguous", ChatID: "chat-x"},
	}
	var b strings.Builder
	printSessionTable(ui.Plain(&b), state, records, acts, "")
	out := b.String()
	for _, want := range []string{
		"Running sessions", "1 working", "1 idle", "1 unknown",
		"STATE", "ACTIVE", "working", "idle", "unknown",
		"chat-active",   // active_chat_id fallback when record has no chat
		"chat-recorded", // record chat wins over detected chat
		"1m ago",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("table missing %q:\n%s", want, out)
		}
	}
	head := strings.Split(out, "\n")[1]
	if idxA, idxS := strings.Index(head, "ACCOUNT"), strings.Index(head, "STATE"); idxA < 0 || idxS <= idxA {
		t.Fatalf("STATE must follow ACCOUNT in header %q", head)
	}
	// ACTIVE column follows STATE.
	if idxS, idxV := strings.Index(head, "STATE"), strings.Index(head, "ACTIVE"); idxV <= idxS {
		t.Fatalf("ACTIVE must follow STATE in header %q", head)
	}
}

func TestSessionsJSONPrivacyNoEmailFromLogFixture(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	// One live record; its log line carries a private email field.
	// Detection runs for real, so the JSON must not echo it.
	pids := writeRunRecords(t, root, 1, "")
	// StartedAt cutoff: Detect only accepts chats at/after start-5s. The
	// record was just written, so the log written now qualifies.
	const secretEmail = "private-log-email@example.test"
	chatDir := filepath.Join(root, "projects", filepath.Base(root), "chats", "chat-secret")
	if err := os.MkdirAll(chatDir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	content := fmt.Sprintf(`{"pid":%d,"timestamp":%q,"msg":"[send-message] Sending message with sdk run config","userEmail":%q}`+"\n",
		pids[0], now.Format(time.RFC3339Nano), secretEmail)
	if err := os.WriteFile(filepath.Join(chatDir, "log.jsonl"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := captureStdout(t, func() error { return Run([]string{"--json", "sessions"}) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, secretEmail) {
		t.Fatalf("sessions JSON leaked log email: %s", out)
	}
	sessions := parseSessionsJSON(t, out)
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session, got %d: %s", len(sessions), out)
	}
	if sessions[0]["state"] != "working" {
		t.Fatalf("expected working from fixture, got %v", sessions[0])
	}
	if sessions[0]["active_chat_id"] != "chat-secret" {
		t.Fatalf("expected active_chat_id chat-secret, got %v", sessions[0])
	}
}

func TestStatusJSONIncludesActivityState(t *testing.T) {
	root, cleanup := setupTestEnvWithAccounts(t, 1)
	defer cleanup()

	pids := writeRunRecords(t, root, 1, "")
	stubActivity(t, map[int]activity.Result{
		pids[0]: {State: activity.Idle, Reason: "turn-finished", ChatID: "chat-s"},
	})

	out, err := captureStdout(t, func() error { return Run([]string{"--json", "status"}) })
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Sessions []struct {
				PID          int    `json:"pid"`
				State        string `json:"state"`
				ActiveChatID string `json:"active_chat_id"`
				StateReason  string `json:"state_reason"`
				AccountName  string `json:"account_name"`
			} `json:"sessions"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("status --json is not JSON: %v\n%s", err, out)
	}
	if len(env.Data.Sessions) != 1 {
		t.Fatalf("expected 1 status session, got %d: %s", len(env.Data.Sessions), out)
	}
	s := env.Data.Sessions[0]
	if s.State != "idle" || s.ActiveChatID != "chat-s" || s.StateReason != "turn-finished" {
		t.Fatalf("status session activity fields wrong: %+v", s)
	}
	if s.AccountName != "" {
		t.Fatalf("status sessions must not add account_name (keeps old shape): %+v", s)
	}
}
