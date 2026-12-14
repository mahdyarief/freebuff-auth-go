// Package fakefreebuff implements a stand-in for the official Freebuff CLI so
// integration tests can exercise freebuff-auth without the real binary.
//
// Behaviour (see docs/exec-plans, "Fake Freebuff"):
//
//	login              write $FREEBUFF_CONFIG_DIR/credentials.json for FAKE_USER_ID
//	(no args)          create a new chat under projects/<project>/chats/<chatId>/
//	--continue [id]    resume a chat (by id, or newest mtime); exit 3 if none
//	always             write $FAKE_REPORT_DIR/<pid>.json and honour FAKE_EXIT
//
// Concurrency knobs (mirroring Freebuff's saveChatState, which rewrites the
// whole transcript from memory on every checkpoint):
//
//	FAKE_CHECKPOINTS=n      after loading the chat, write it n more times,
//	                        adding one AI message each time
//	FAKE_CHECKPOINT_MS=ms   pause before each checkpoint
//	FAKE_CHAT_SELECT=<id>   launched without --continue, switch to chat <id>
//	                        as if picked in /history inside the TUI
//	FAKE_LOG_PID=1          include "pid" and an RFC3339 "timestamp" in every
//	                        log.jsonl line (on by default; =0 turns it off for
//	                        non-turn lines — turn lines always carry both)
//	FAKE_TURN=working|idle  after creating/continuing the chat, append a
//	                        "[send-message] Sending message with sdk run config"
//	                        line to log.jsonl; for idle also append
//	                        "Main prompt finished"; then linger FAKE_SLEEP_MS
package fakefreebuff

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ExitNoChat is the exit code used by `--continue` when no chat matches.
const ExitNoChat = 3

// maxHistorySize mirrors Freebuff's MAX_HISTORY_SIZE for message-history.json.
const maxHistorySize = 1000

// chatFiles are the five files a Freebuff chat directory holds.
var chatFiles = []string{
	"run-state.json",
	"chat-messages.json",
	"chat-meta.json",
	"chat-title.txt",
	"log.jsonl",
}

// Config mirrors the environment knobs the fake reads.
type Config struct {
	// ConfigDir is FREEBUFF_CONFIG_DIR, the profile the CLI was launched with.
	ConfigDir string
	// ReportDir is FAKE_REPORT_DIR where per-process reports are written.
	ReportDir string
	// UserID and Email are the identity `login` registers.
	UserID string
	Email  string
	// Sleep is how long a chat invocation lingers (FAKE_SLEEP_MS).
	Sleep time.Duration
	// ExitCode overrides the process exit code when non-zero (FAKE_EXIT).
	ExitCode int
	// Checkpoints is FAKE_CHECKPOINTS and CheckpointEvery FAKE_CHECKPOINT_MS.
	Checkpoints     int
	CheckpointEvery time.Duration
	// ChatSelect is FAKE_CHAT_SELECT: the chat picked from inside the TUI.
	ChatSelect string
	// LogPID adds "pid" and "timestamp" to log.jsonl lines (FAKE_LOG_PID).
	LogPID bool
	// Turn is FAKE_TURN ("working" or "idle"): append turn-boundary log
	// lines like a real Freebuff turn, so tests can exercise activity
	// detection without a model.
	Turn string
}

// ConfigFromEnv builds a Config from the current process environment.
func ConfigFromEnv() Config {
	cfg := Config{
		ConfigDir: os.Getenv("FREEBUFF_CONFIG_DIR"),
		ReportDir: os.Getenv("FAKE_REPORT_DIR"),
		UserID:    envOr("FAKE_USER_ID", "user-1"),
		Email:     envOr("FAKE_EMAIL", "user-1@example.test"),
	}
	if ms, err := strconv.Atoi(os.Getenv("FAKE_SLEEP_MS")); err == nil && ms > 0 {
		cfg.Sleep = time.Duration(ms) * time.Millisecond
	}
	if code, err := strconv.Atoi(os.Getenv("FAKE_EXIT")); err == nil {
		cfg.ExitCode = code
	}
	if n, err := strconv.Atoi(os.Getenv("FAKE_CHECKPOINTS")); err == nil && n > 0 {
		cfg.Checkpoints = n
	}
	if ms, err := strconv.Atoi(os.Getenv("FAKE_CHECKPOINT_MS")); err == nil && ms > 0 {
		cfg.CheckpointEvery = time.Duration(ms) * time.Millisecond
	}
	cfg.ChatSelect = os.Getenv("FAKE_CHAT_SELECT")
	// Log lines carry pid/timestamp by default (harmless to existing tests);
	// FAKE_LOG_PID=0/false/off opts out.
	switch strings.ToLower(os.Getenv("FAKE_LOG_PID")) {
	case "0", "false", "off":
		cfg.LogPID = false
	default:
		cfg.LogPID = true
	}
	cfg.Turn = os.Getenv("FAKE_TURN")
	return cfg
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// Report is what the fake records for every invocation.
type Report struct {
	PID            int      `json:"pid"`
	ConfigDir      string   `json:"config_dir"`
	UserID         string   `json:"user_id"`
	Args           []string `json:"args"`
	ExitCode       int      `json:"exit_code"`
	ChatID         string   `json:"chat_id,omitempty"`
	TraceSessionID *string  `json:"trace_session_id,omitempty"`
	// HadCredentials is set by login when the profile already held a
	// credentials.json before logging in (a fresh login profile must not).
	HadCredentials bool `json:"had_credentials,omitempty"`
	// DeviceKey is the profile's device public key at launch, empty when the
	// profile has no device-key.json. Lets tests confirm each account ran with
	// a unique device.
	DeviceKey string `json:"device_key,omitempty"`
}

var loginFoundCredentials bool

// Main runs the fake CLI and returns the process exit code. Exactly one report
// is written per invocation, carrying whatever chat the run resolved.
func Main(args []string, cfg Config, stdout, stderr io.Writer) int {
	code, chatDir, trace := dispatch(args, cfg, stdout, stderr)
	if cfg.ExitCode != 0 {
		code = cfg.ExitCode
	}
	if err := writeReport(cfg, args, code, chatDir, trace); err != nil {
		fmt.Fprintf(stderr, "fakefreebuff: writing report: %v\n", err)
	}
	return code
}

// dispatch runs the requested mode and reports the chat it used, if any. A
// non-nil trace means the run resumed a chat, so its trace session id (possibly
// empty after a history pre-hook) is recorded in the report.
func dispatch(args []string, cfg Config, stdout, stderr io.Writer) (code int, chatDir string, trace *string) {
	if err := os.MkdirAll(cfg.ConfigDir, 0o700); err != nil {
		fmt.Fprintf(stderr, "fakefreebuff: %v\n", err)
		return 1, "", nil
	}
	switch {
	case len(args) > 0 && args[0] == "login":
		if err := login(cfg); err != nil {
			fmt.Fprintf(stderr, "fakefreebuff: login: %v\n", err)
			return 1, "", nil
		}
		fmt.Fprintf(stdout, "Logged in as %s\n", cfg.Email)
		return 0, "", nil
	case len(args) > 0 && args[0] == "--continue":
		id := ""
		if len(args) > 1 {
			id = args[1]
		}
		traceID, dir, err := continueChat(cfg, id, args)
		if err != nil {
			fmt.Fprintf(stderr, "fakefreebuff: %v\n", err)
			return ExitNoChat, "", nil
		}
		fmt.Fprintf(stdout, "traceSessionId=%s\n", traceID)
		return 0, dir, &traceID
	case cfg.ChatSelect != "":
		traceID, dir, err := continueChat(cfg, cfg.ChatSelect, args)
		if err != nil {
			fmt.Fprintf(stderr, "fakefreebuff: %v\n", err)
			return ExitNoChat, "", nil
		}
		return 0, dir, &traceID
	default:
		dir, err := newChat(cfg, args)
		if err != nil {
			fmt.Fprintf(stderr, "fakefreebuff: %v\n", err)
			return 1, "", nil
		}
		if cfg.Sleep > 0 {
			time.Sleep(cfg.Sleep)
		}
		return 0, dir, nil
	}
}

// login writes credentials.json for the configured identity.
func login(cfg Config) error {
	if _, err := os.Stat(filepath.Join(cfg.ConfigDir, "credentials.json")); err == nil {
		loginFoundCredentials = true
	}
	creds := map[string]any{
		"default": map[string]any{
			"id":              cfg.UserID,
			"user_id":         cfg.UserID,
			"email":           cfg.Email,
			"fingerprintId":   "fp-" + cfg.UserID,
			"fingerprintHash": "fph-" + cfg.UserID,
			"authToken":       "fake-token-" + cfg.UserID,
			"tokenStore":      "file",
		},
	}
	return writeJSON(filepath.Join(cfg.ConfigDir, "credentials.json"), creds, 0o600)
}

// newChat creates a chat directory with the five standard files.
func newChat(cfg Config, args []string) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	project := filepath.Base(cwd)
	// Chat ids have millisecond precision; two runs in the same millisecond
	// (fast CI runners) must still get distinct chats, so step past taken ids.
	chats := filepath.Join(cfg.ConfigDir, "projects", project, "chats")
	if err := os.MkdirAll(chats, 0o700); err != nil {
		return "", err
	}
	at := time.Now()
	var chatID, dir string
	for {
		chatID = chatIDAt(at)
		dir = filepath.Join(chats, chatID)
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			break
		}
		if !os.IsExist(err) {
			return "", err
		}
		at = at.Add(time.Millisecond)
	}

	traceID := newUUID()
	runState := map[string]any{
		"sessionState":   "idle",
		"output":         []string{},
		"traceSessionId": traceID,
	}
	if err := writeJSON(filepath.Join(dir, "run-state.json"), runState, 0o600); err != nil {
		return "", err
	}
	prompt := strings.Join(args, " ")
	if prompt == "" {
		prompt = "hello"
	}
	messages := []Message{newMessage("user", prompt)}
	if err := writeJSON(filepath.Join(dir, "chat-messages.json"), messages, 0o600); err != nil {
		return "", err
	}
	meta := map[string]any{
		"chatId":    chatID,
		"title":     truncate(prompt, 60),
		"createdAt": time.Now().UTC().Format(time.RFC3339Nano),
	}
	if err := writeJSON(filepath.Join(dir, "chat-meta.json"), meta, 0o600); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "chat-title.txt"), []byte(truncate(prompt, 60)+"\n"), 0o600); err != nil {
		return "", err
	}
	logLine := map[string]any{
		"ts":     time.Now().UTC().Format(time.RFC3339Nano),
		"level":  "info",
		"userId": cfg.UserID,
		"event":  "chat-created",
		"chatId": chatID,
	}
	if cfg.LogPID {
		logLine["pid"] = os.Getpid()
		logLine["timestamp"] = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if err := appendJSONLine(filepath.Join(dir, "log.jsonl"), logLine); err != nil {
		return "", err
	}
	if err := appendHistory(cfg.ConfigDir, chatID); err != nil {
		return "", err
	}
	if err := checkpoints(cfg, dir, runState, messages); err != nil {
		return "", err
	}
	if err := appendTurnLog(cfg, dir); err != nil {
		return "", err
	}
	return dir, nil
}

// Message is one entry of chat-messages.json, with the fields freebuff-auth
// reads from a real Freebuff ChatMessage.
type Message struct {
	ID        string `json:"id,omitempty"`
	Variant   string `json:"variant,omitempty"`
	Content   string `json:"content"`
	Timestamp string `json:"timestamp,omitempty"`
}

var msgSeq int

// newMessage builds a message with an id in Freebuff's style: user-<ms> and
// ai-<ms>-<random>. The pid and a counter keep ids from two fakes distinct.
func newMessage(variant, content string) Message {
	msgSeq++
	now := time.Now()
	id := fmt.Sprintf("%s-%d-%d-%d", variant, now.UnixMilli(), os.Getpid(), msgSeq)
	return Message{ID: id, Variant: variant, Content: content, Timestamp: now.UTC().Format(time.RFC3339Nano)}
}

// checkpoints rewrites the chat from memory cfg.Checkpoints times, adding an
// AI message each time, exactly as Freebuff's saveChatState does: whatever
// another process wrote in between is overwritten. Like saveChatState, a
// failed save is logged and the run goes on (on Windows a rename over a file
// another process is reading fails); the next save rewrites everything, and
// Freebuff saves once more on exit, as the last line here does.
func checkpoints(cfg Config, dir string, runState any, messages []Message) error {
	if cfg.Checkpoints == 0 {
		return nil
	}
	for i := 1; i <= cfg.Checkpoints; i++ {
		if cfg.CheckpointEvery > 0 {
			time.Sleep(cfg.CheckpointEvery)
		}
		messages = append(messages, newMessage("ai", fmt.Sprintf("reply %d from pid %d", i, os.Getpid())))
		saveChatState(dir, runState, messages)
	}
	saveChatState(dir, runState, messages) // the exit handler's save
	return nil
}

// saveChatState mirrors Freebuff's: errors are logged, never fatal.
func saveChatState(dir string, runState any, messages []Message) {
	if err := writeJSON(filepath.Join(dir, "run-state.json"), runState, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "fakefreebuff: Failed to save chat state:", err)
		return
	}
	if err := writeJSON(filepath.Join(dir, "chat-messages.json"), messages, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, "fakefreebuff: Failed to save chat state:", err)
	}
}

// continueChat resumes an existing chat, appending a message, and returns the
// traceSessionId it read from run-state.json, the resolved chat directory, and
// any error.
func continueChat(cfg Config, id string, args []string) (string, string, error) {
	dir, err := findChat(cfg.ConfigDir, id)
	if err != nil {
		return "", "", err
	}

	var runState struct {
		TraceSessionID string `json:"traceSessionId"`
	}
	if err := readJSON(filepath.Join(dir, "run-state.json"), &runState); err != nil {
		return "", "", err
	}
	var rawState map[string]any
	_ = readJSON(filepath.Join(dir, "run-state.json"), &rawState)

	var messages []Message
	if err := readJSON(filepath.Join(dir, "chat-messages.json"), &messages); err != nil && !os.IsNotExist(err) {
		return "", "", err
	}
	prompt := strings.Join(args, " ")
	if prompt == "" {
		prompt = "continued"
	}
	messages = append(messages, newMessage("user", prompt))
	if err := writeJSON(filepath.Join(dir, "chat-messages.json"), messages, 0o600); err != nil {
		return "", "", err
	}
	if err := checkpoints(cfg, dir, rawState, messages); err != nil {
		return "", "", err
	}
	if err := appendTurnLog(cfg, dir); err != nil {
		return "", "", err
	}
	if cfg.Sleep > 0 {
		time.Sleep(cfg.Sleep)
	}
	return runState.TraceSessionID, dir, nil
}

// findChat resolves a chat directory by id, or the most recently modified chat
// when id is empty (matching Freebuff's getMostRecentChatDir).
func findChat(configDir, id string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(configDir, "projects", "*", "chats", "*"))
	if err != nil {
		return "", err
	}
	type candidate struct {
		dir string
		mod time.Time
	}
	var found []candidate
	for _, dir := range matches {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		if id != "" && filepath.Base(dir) != id {
			continue
		}
		mod := chatModTime(dir)
		found = append(found, candidate{dir: dir, mod: mod})
	}
	if len(found) == 0 {
		if id == "" {
			return "", fmt.Errorf("no chat found")
		}
		return "", fmt.Errorf("chat %q not found", id)
	}
	sort.Slice(found, func(i, j int) bool { return found[i].mod.After(found[j].mod) })
	return found[0].dir, nil
}

func chatModTime(dir string) time.Time {
	var newest time.Time
	for _, name := range []string{"run-state.json", "chat-messages.json"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest
}

// appendTurnLog writes the turn-boundary lines a real Freebuff turn writes,
// for FAKE_TURN=working|idle. Turn lines always carry pid and timestamp (an
// activity detector needs them even when FAKE_LOG_PID=0). Any other FAKE_TURN
// value writes nothing. The linger is the caller's FAKE_SLEEP_MS sleep.
func appendTurnLog(cfg Config, dir string) error {
	if cfg.Turn != "working" && cfg.Turn != "idle" {
		return nil
	}
	path := filepath.Join(dir, "log.jsonl")
	turnLine := func(msg string) map[string]any {
		return map[string]any{
			"level":     "info",
			"pid":       os.Getpid(),
			"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
			"msg":       msg,
		}
	}
	if err := appendJSONLine(path, turnLine("[send-message] Sending message with sdk run config")); err != nil {
		return err
	}
	if cfg.Turn == "idle" {
		if err := appendJSONLine(path, turnLine("Main prompt finished")); err != nil {
			return err
		}
	}
	return nil
}

// appendHistory records chatID in message-history.json, keeping the cap.
func appendHistory(configDir, chatID string) error {
	path := filepath.Join(configDir, "message-history.json")
	var entries []string
	if err := readJSON(path, &entries); err != nil && !os.IsNotExist(err) {
		return err
	}
	entries = append(entries, chatID)
	if len(entries) > maxHistorySize {
		entries = entries[len(entries)-maxHistorySize:]
	}
	return writeJSON(path, entries, 0o600)
}

// writeReport records the invocation. chatDir is the chat the run touched (empty
// for login and failed runs) and trace is non-nil only for `--continue`, where a
// pointer to the empty string means the pre-hook stripped the trace session id.
func writeReport(cfg Config, args []string, code int, chatDir string, trace *string) error {
	if cfg.ReportDir == "" {
		return nil
	}
	if err := os.MkdirAll(cfg.ReportDir, 0o700); err != nil {
		return err
	}
	chatID := ""
	if chatDir != "" {
		chatID = filepath.Base(chatDir)
	}
	report := Report{
		PID:            os.Getpid(),
		ConfigDir:      cfg.ConfigDir,
		UserID:         userIDFromCredentials(cfg.ConfigDir),
		Args:           args,
		ExitCode:       code,
		ChatID:         chatID,
		TraceSessionID: trace,
		HadCredentials: loginFoundCredentials,
		DeviceKey:      devicePublicKey(cfg.ConfigDir),
	}
	path := filepath.Join(cfg.ReportDir, strconv.Itoa(os.Getpid())+".json")
	return writeJSON(path, report, 0o600)
}

// userIDFromCredentials reads the user id the profile currently holds, so tests
// can prove which account a run actually used.
func userIDFromCredentials(configDir string) string {
	var root struct {
		Default struct {
			ID     string `json:"id"`
			UserID string `json:"user_id"`
		} `json:"default"`
	}
	if err := readJSON(filepath.Join(configDir, "credentials.json"), &root); err != nil {
		return ""
	}
	if root.Default.ID != "" {
		return root.Default.ID
	}
	return root.Default.UserID
}

// devicePublicKey reads the profile's device public key, so tests can prove
// each account ran with its own device identity.
func devicePublicKey(configDir string) string {
	var k struct {
		PublicKey string `json:"publicKey"`
	}
	if err := readJSON(filepath.Join(configDir, "device-key.json"), &k); err != nil {
		return ""
	}
	return k.PublicKey
}

func chatIDAt(t time.Time) string {
	return strings.ReplaceAll(t.UTC().Format("2006-01-02T15:04:05.000Z"), ":", "-")
}

// newUUID returns a random RFC 4122 v4 UUID string.
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func writeJSON(path string, v any, perm os.FileMode) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, perm); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func appendJSONLine(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Write(append(data, '\n')); err != nil {
		return err
	}
	return nil
}
