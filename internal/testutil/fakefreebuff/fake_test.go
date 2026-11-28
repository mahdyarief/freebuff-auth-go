package fakefreebuff

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testConfig(t *testing.T) Config {
	t.Helper()
	dir := t.TempDir()
	return Config{
		ConfigDir: filepath.Join(dir, "config"),
		ReportDir: filepath.Join(dir, "report"),
		UserID:    "user-42",
		Email:     "user-42@example.test",
	}
}

func run(cfg Config, args ...string) (code int, stdout, stderr string) {
	var out, errb bytes.Buffer
	code = Main(args, cfg, &out, &errb)
	return code, out.String(), errb.String()
}

func TestLoginWritesCredentials(t *testing.T) {
	cfg := testConfig(t)
	if code, _, stderr := run(cfg, "login"); code != 0 {
		t.Fatalf("login exit=%d stderr=%s", code, stderr)
	}

	var creds struct {
		Default struct {
			ID         string `json:"id"`
			UserID     string `json:"user_id"`
			Email      string `json:"email"`
			AuthToken  string `json:"authToken"`
			TokenStore string `json:"tokenStore"`
		} `json:"default"`
	}
	path := filepath.Join(cfg.ConfigDir, "credentials.json")
	if err := readJSON(path, &creds); err != nil {
		t.Fatalf("reading credentials: %v", err)
	}
	if creds.Default.ID != cfg.UserID || creds.Default.UserID != cfg.UserID {
		t.Fatalf("unexpected id/user_id: %+v", creds.Default)
	}
	if creds.Default.Email != cfg.Email {
		t.Fatalf("unexpected email: %q", creds.Default.Email)
	}
	if creds.Default.AuthToken == "" || creds.Default.TokenStore != "file" {
		t.Fatalf("expected file token store with token, got %+v", creds.Default)
	}
}

func TestNewChatCreatesStandardFiles(t *testing.T) {
	cfg := testConfig(t)

	// The project directory is named after the cwd basename.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Base(cwd)

	if code, _, stderr := run(cfg, "--", "hello", "world"); code != 0 {
		t.Fatalf("new chat exit=%d stderr=%s", code, stderr)
	}

	chats, err := filepath.Glob(filepath.Join(cfg.ConfigDir, "projects", project, "chats", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 1 {
		t.Fatalf("expected 1 chat dir, got %d (%v)", len(chats), chats)
	}
	for _, name := range chatFiles {
		if _, err := os.Stat(filepath.Join(chats[0], name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}

	var runState struct {
		TraceSessionID string `json:"traceSessionId"`
	}
	if err := readJSON(filepath.Join(chats[0], "run-state.json"), &runState); err != nil {
		t.Fatal(err)
	}
	if runState.TraceSessionID == "" {
		t.Fatal("expected a random traceSessionId")
	}

	var history []string
	if err := readJSON(filepath.Join(cfg.ConfigDir, "message-history.json"), &history); err != nil {
		t.Fatalf("reading message-history: %v", err)
	}
	if len(history) != 1 || history[0] != filepath.Base(chats[0]) {
		t.Fatalf("expected chat id in message-history, got %v", history)
	}

	// A new chat report now carries the chat id and the initial trace.
	reports, err := filepath.Glob(filepath.Join(cfg.ReportDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 {
		t.Fatalf("expected 1 report, got %d", len(reports))
	}
	var report Report
	if err := readJSON(reports[0], &report); err != nil {
		t.Fatal(err)
	}
	if report.ChatID != filepath.Base(chats[0]) {
		t.Fatalf("expected chat id %q in the report, got %q", filepath.Base(chats[0]), report.ChatID)
	}
	// Only --continue reports a trace session id.
	if report.TraceSessionID != nil {
		t.Fatalf("new chat report should not carry a trace session id, got %q", *report.TraceSessionID)
	}
}

func TestContinueByIDPrintsTraceSessionID(t *testing.T) {
	cfg := testConfig(t)
	if code, _, stderr := run(cfg); code != 0 {
		t.Fatalf("new chat exit=%d stderr=%s", code, stderr)
	}
	id := onlyChatID(t, cfg)

	var runState struct {
		TraceSessionID string `json:"traceSessionId"`
	}
	if err := readJSON(filepath.Join(chatDir(cfg, id), "run-state.json"), &runState); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := run(cfg, "--continue", id, "--", "next")
	if code != 0 {
		t.Fatalf("continue exit=%d stderr=%s", code, stderr)
	}
	if stdout != "traceSessionId="+runState.TraceSessionID+"\n" {
		t.Fatalf("unexpected stdout %q", stdout)
	}

	var messages []Message
	if err := readJSON(filepath.Join(chatDir(cfg, id), "chat-messages.json"), &messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 {
		t.Fatalf("expected appended message, got %v", messages)
	}

	reports, err := filepath.Glob(filepath.Join(cfg.ReportDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 {
		t.Fatalf("expected 1 continue report, got %d", len(reports))
	}
	var report Report
	if err := readJSON(reports[0], &report); err != nil {
		t.Fatal(err)
	}
	if report.ChatID != id {
		t.Fatalf("expected chat id %q in report, got %q", id, report.ChatID)
	}
	if report.TraceSessionID == nil || *report.TraceSessionID != runState.TraceSessionID {
		t.Fatalf("unexpected trace session id in report: %+v", report)
	}
}

func TestContinueWithoutIDPicksNewest(t *testing.T) {
	cfg := testConfig(t)
	if code, _, stderr := run(cfg); code != 0 {
		t.Fatalf("first chat exit=%d stderr=%s", code, stderr)
	}
	older := onlyChatID(t, cfg)

	// Force a clearly older mtime so "newest" is unambiguous.
	old := time.Now().Add(-time.Hour)
	for _, name := range []string{"run-state.json", "chat-messages.json"} {
		if err := os.Chtimes(filepath.Join(chatDir(cfg, older), name), old, old); err != nil {
			t.Fatal(err)
		}
	}

	if code, _, stderr := run(cfg); code != 0 {
		t.Fatalf("second chat exit=%d stderr=%s", code, stderr)
	}
	newer := newestChatID(t, cfg)
	if newer == older {
		t.Fatal("expected a distinct newer chat")
	}

	code, stdout, stderr := run(cfg, "--continue")
	if code != 0 {
		t.Fatalf("continue exit=%d stderr=%s", code, stderr)
	}
	if !strings.HasPrefix(stdout, "traceSessionId=") {
		t.Fatalf("unexpected stdout %q", stdout)
	}

	var messages []Message
	if err := readJSON(filepath.Join(chatDir(cfg, newer), "chat-messages.json"), &messages); err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 {
		t.Fatalf("expected newest chat to be resumed, got %v", messages)
	}
}

func TestContinueMissingChatExitsNoChat(t *testing.T) {
	cfg := testConfig(t)
	code, _, stderr := run(cfg, "--continue", "does-not-exist")
	if code != ExitNoChat {
		t.Fatalf("expected exit %d, got %d", ExitNoChat, code)
	}
	if !strings.Contains(stderr, "not found") {
		t.Fatalf("expected not-found message, got %q", stderr)
	}
}

func TestContinueWithFreshTracePrintsEmptyID(t *testing.T) {
	cfg := testConfig(t)
	if code, _, stderr := run(cfg); code != 0 {
		t.Fatalf("new chat exit=%d stderr=%s", code, stderr)
	}
	id := onlyChatID(t, cfg)

	// Simulate the history pre-hook stripping traceSessionId (fresh trace).
	path := filepath.Join(chatDir(cfg, id), "run-state.json")
	if err := writeJSON(path, map[string]any{"sessionState": "idle"}, 0o600); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := run(cfg, "--continue", id)
	if code != 0 {
		t.Fatalf("continue exit=%d stderr=%s", code, stderr)
	}
	if stdout != "traceSessionId=\n" {
		t.Fatalf("expected empty trace id, got %q", stdout)
	}

	reports, err := filepath.Glob(filepath.Join(cfg.ReportDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 {
		t.Fatalf("expected 1 report, got %d", len(reports))
	}
	var report Report
	if err := readJSON(reports[0], &report); err != nil {
		t.Fatal(err)
	}
	if report.ChatID != id {
		t.Fatalf("expected chat id %q in report, got %q", id, report.ChatID)
	}
	if report.TraceSessionID == nil {
		t.Fatalf("expected a trace session id pointer")
	}
	if *report.TraceSessionID != "" {
		t.Fatalf("expected empty trace session id in report, got %q", *report.TraceSessionID)
	}
}

func TestReportRecordsInvocation(t *testing.T) {
	cfg := testConfig(t)
	if code, _, stderr := run(cfg, "login"); code != 0 {
		t.Fatalf("login exit=%d stderr=%s", code, stderr)
	}

	reports, err := filepath.Glob(filepath.Join(cfg.ReportDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 {
		t.Fatalf("expected 1 report, got %d", len(reports))
	}

	var report Report
	if err := readJSON(reports[0], &report); err != nil {
		t.Fatal(err)
	}
	if report.ConfigDir != cfg.ConfigDir {
		t.Fatalf("unexpected config dir %q", report.ConfigDir)
	}
	if report.UserID != cfg.UserID {
		t.Fatalf("expected user id %q, got %q", cfg.UserID, report.UserID)
	}
	if report.ExitCode != 0 {
		t.Fatalf("unexpected exit code %d", report.ExitCode)
	}
	if len(report.Args) != 1 || report.Args[0] != "login" {
		t.Fatalf("unexpected args %v", report.Args)
	}
	if report.PID != os.Getpid() {
		t.Fatalf("expected pid %d, got %d", os.Getpid(), report.PID)
	}
	if report.ChatID != "" {
		t.Fatalf("login report should not carry a chat id, got %q", report.ChatID)
	}
	if report.TraceSessionID != nil {
		t.Fatalf("login report should not carry a trace session id, got %+v", report.TraceSessionID)
	}
}

func TestExitCodeOverride(t *testing.T) {
	cfg := testConfig(t)
	cfg.ExitCode = 7
	code, _, _ := run(cfg, "login")
	if code != 7 {
		t.Fatalf("expected FAKE_EXIT override 7, got %d", code)
	}

	var report Report
	if err := readJSON(filepath.Join(cfg.ReportDir, fmt.Sprintf("%d.json", os.Getpid())), &report); err != nil {
		t.Fatal(err)
	}
	if report.ExitCode != 7 {
		t.Fatalf("report should record the overridden exit code, got %d", report.ExitCode)
	}
	if report.ChatID != "" || report.TraceSessionID != nil {
		t.Fatalf("FAKE_EXIT login report should not carry chat or trace fields, got %+v", report)
	}
}

func onlyChatID(t *testing.T, cfg Config) string {
	t.Helper()
	chats, err := filepath.Glob(filepath.Join(cfg.ConfigDir, "projects", "*", "chats", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 1 {
		t.Fatalf("expected exactly 1 chat, got %v", chats)
	}
	return filepath.Base(chats[0])
}

func newestChatID(t *testing.T, cfg Config) string {
	t.Helper()
	chats, err := filepath.Glob(filepath.Join(cfg.ConfigDir, "projects", "*", "chats", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) == 0 {
		t.Fatal("no chats found")
	}
	newest, newestMod := chats[0], chatModTime(chats[0])
	for _, dir := range chats[1:] {
		if mod := chatModTime(dir); mod.After(newestMod) {
			newest, newestMod = dir, mod
		}
	}
	return filepath.Base(newest)
}

func chatDir(cfg Config, id string) string {
	matches, _ := filepath.Glob(filepath.Join(cfg.ConfigDir, "projects", "*", "chats", id))
	if len(matches) == 0 {
		return ""
	}
	return matches[0]
}

// keep json imported for readers of this file that decode fixtures.
var _ = json.Marshal

func readMessages(t *testing.T, dir string) []Message {
	t.Helper()
	var msgs []Message
	if err := readJSON(filepath.Join(dir, "chat-messages.json"), &msgs); err != nil {
		t.Fatal(err)
	}
	return msgs
}

func onlyChat(t *testing.T, cfg Config) string {
	t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(cfg.ConfigDir, "projects", "*", "chats", "*"))
	if len(dirs) != 1 {
		t.Fatalf("want one chat, got %v", dirs)
	}
	return dirs[0]
}

// Messages carry Freebuff-style ids and variants, and checkpoints add one AI
// message per rewrite.
func TestCheckpointsAddAIMessagesWithIDs(t *testing.T) {
	cfg := testConfig(t)
	cfg.Checkpoints = 3
	if code, _, stderr := run(cfg, "hi"); code != 0 {
		t.Fatalf("exit=%d %s", code, stderr)
	}
	msgs := readMessages(t, onlyChat(t, cfg))
	if len(msgs) != 4 || msgs[0].Variant != "user" || msgs[3].Variant != "ai" {
		t.Fatalf("messages = %+v", msgs)
	}
	seen := map[string]bool{}
	for _, m := range msgs {
		if !strings.HasPrefix(m.ID, m.Variant+"-") || seen[m.ID] {
			t.Fatalf("bad or duplicate id %q", m.ID)
		}
		seen[m.ID] = true
	}
}

// Two fakes on the same chat overwrite each other: the last writer's memory
// is what ends up on disk, like Freebuff's saveChatState.
func TestCheckpointsOverwriteAnotherWriter(t *testing.T) {
	cfg := testConfig(t)
	if code, _, _ := run(cfg, "start"); code != 0 {
		t.Fatal("seed failed")
	}
	dir := onlyChat(t, cfg)
	id := filepath.Base(dir)

	slow := cfg
	slow.Checkpoints, slow.CheckpointEvery = 2, 150*time.Millisecond
	done := make(chan int)
	go func() { code, _, _ := run(slow, "--continue", id); done <- code }()
	time.Sleep(50 * time.Millisecond)
	fast := cfg
	fast.Checkpoints = 1
	if code, _, _ := run(fast, "--continue", id); code != 0 {
		t.Fatal("fast writer failed")
	}
	fastMsgs := readMessages(t, dir)
	<-done
	final := readMessages(t, dir)
	// The fast writer's own AI reply is gone once the slow one checkpoints.
	fastReply := fastMsgs[len(fastMsgs)-1]
	for _, f := range final {
		if f.ID == fastReply.ID {
			t.Fatalf("the slow writer should have overwritten %s", fastReply.ID)
		}
	}
}

func TestChatSelectSwitchesToAChatWithoutContinue(t *testing.T) {
	cfg := testConfig(t)
	run(cfg, "seed")
	dir := onlyChat(t, cfg)
	sel := cfg
	sel.ChatSelect = filepath.Base(dir)
	if code, _, stderr := run(sel); code != 0 {
		t.Fatalf("exit=%d %s", code, stderr)
	}
	if got := len(readMessages(t, dir)); got != 2 {
		t.Fatalf("selected chat should have grown to 2 messages, got %d", got)
	}
	onlyChat(t, cfg) // no new chat was created
}
