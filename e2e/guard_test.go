package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Concurrent chat guard (docs/adr/0006-concurrent-chat-guard.md).

// runArgs runs freebuff-auth as a fake user with extra environment.
func (e *env) runWith(fakeUserID string, env []string, args ...string) (string, error) {
	cmd := e.cmd(args...)
	cmd.Env = append(append(os.Environ(), "FAKE_USER_ID="+fakeUserID), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// hold starts a session on chatID that lingers, and waits until it is
// recorded as holding the chat.
func (e *env) hold(alias, fakeUserID, chatID string) *exec.Cmd {
	e.t.Helper()
	cmd := e.cmd("run", "-a", alias, "--", "--continue", chatID)
	cmd.Env = append(os.Environ(), "FAKE_USER_ID="+fakeUserID, "FAKE_SLEEP_MS=12000")
	if err := cmd.Start(); err != nil {
		e.t.Fatalf("starting the holder: %v", err)
	}
	e.t.Cleanup(func() { _ = cmd.Wait() })
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(e.mustRun("--json", "sessions"), chatID) {
			return cmd
		}
		time.Sleep(100 * time.Millisecond)
	}
	e.t.Fatal("the holding session never recorded the chat id")
	return nil
}

func (e *env) reportPIDs() map[int]bool {
	out := map[int]bool{}
	for _, r := range e.reports() {
		out[r.PID] = true
	}
	return out
}

// newReports are the reports written since reportPIDs returned before.
func (e *env) newReports(before map[int]bool) []report {
	var out []report
	for _, r := range e.reports() {
		if !before[r.PID] {
			out = append(out, r)
		}
	}
	return out
}

func (e *env) conflicts() map[string]struct {
	From string `json:"from"`
	Dir  string `json:"dir"`
} {
	e.t.Helper()
	out := map[string]struct {
		From string `json:"from"`
		Dir  string `json:"dir"`
	}{}
	data, err := os.ReadFile(filepath.Join(e.home, "shared", "conflicts.json"))
	if err != nil {
		return out
	}
	if err := json.Unmarshal(data, &out); err != nil {
		e.t.Fatalf("conflicts.json: %v", err)
	}
	return out
}

// allMessages is every message content in every chat anywhere in the sandbox.
func (e *env) allMessages() map[string]bool {
	e.t.Helper()
	seen := map[string]bool{}
	for _, pattern := range []string{
		filepath.Join(e.root, "profiles", "*", "projects", "*", "chats", "*"),
		filepath.Join(e.home, "shared", "projects", "*", "chats", "*"),
	} {
		dirs, _ := filepath.Glob(pattern)
		for _, dir := range dirs {
			if strings.HasPrefix(filepath.Base(dir), ".") {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, "chat-messages.json")); err != nil {
				continue
			}
			for _, m := range messagesAt(e.t, dir) {
				seen[m] = true
			}
		}
	}
	return seen
}

func (e *env) firstChat(userID string) string {
	e.t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(e.root, "profiles", userID, "projects", "*", "chats", "*"))
	if len(dirs) != 1 {
		e.t.Fatalf("want one chat for %s, got %v", userID, dirs)
	}
	return filepath.Base(dirs[0])
}

// G1.3: a chat another session holds is refused by default, forked with
// --fork or on_busy_chat=fork, and shared with --force. A bare --continue is
// resolved to the same chat first.
func TestGuard_BusyChatPolicies(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.mustRun("history", "enable", "--yes")
	if out, err := e.runAs("a", "user-a", "start the chat"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	chatID := e.chats(filepath.Join(e.home, "shared"))[0]
	holder := e.hold("b", "user-b", chatID)

	for _, args := range [][]string{{"--continue", chatID}, {"--continue"}} {
		out, err := e.runAs("a", "user-a", args...)
		if code := exitCode(err); code != 6 || !strings.Contains(out, chatID) || !strings.Contains(out, "--fork") {
			t.Fatalf("refuse %v: exit %d\n%s", args, code, out)
		}
	}

	before := e.reportPIDs()
	out, err := e.runWith("user-a", nil, "run", "-a", "a", "--fork", "--", "--continue", chatID)
	if err != nil || !strings.Contains(out, "continuing in a copy") {
		t.Fatalf("--fork: %v\n%s", err, out)
	}
	var forked report
	for _, r := range e.newReports(before) {
		forked = r
	}
	if forked.ChatID == "" || forked.ChatID == chatID || strings.Join(forked.Args, " ") != "--continue "+forked.ChatID {
		t.Fatalf("--fork must continue in a new chat, report = %+v", forked)
	}
	if c, ok := e.conflicts()[forked.ChatID]; !ok || c.From != chatID {
		t.Fatalf("the fork must be indexed in conflicts.json: %+v", e.conflicts())
	}

	var cfg map[string]map[string]any
	data, _ := os.ReadFile(filepath.Join(e.home, "config.json"))
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["history"]["on_busy_chat"] = "fork"
	writeJSONFile(t, filepath.Join(e.home, "config.json"), cfg)
	// A bare --continue would now pick the newest chat, the fork made above,
	// which nobody holds; name the busy chat.
	if out, err := e.runAs("a", "user-a", "--continue", chatID); err != nil || !strings.Contains(out, "continuing in a copy") {
		t.Fatalf("on_busy_chat=fork: %v\n%s", err, out)
	}

	before = e.reportPIDs()
	if out, err := e.runWith("user-a", nil, "run", "-a", "a", "--force", "--", "--continue", chatID); err != nil {
		t.Fatalf("--force: %v\n%s", err, out)
	}
	for _, r := range e.newReports(before) {
		if r.ChatID != chatID {
			t.Fatalf("--force must use the busy chat itself, got %+v", r)
		}
	}
	if err := holder.Wait(); err != nil {
		t.Fatalf("holder: %v", err)
	}
}

func TestGuard_ContinueShortFormRefusesBusyChat(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.mustRun("history", "enable", "--yes")
	if out, err := e.runAs("a", "user-a", "start the chat"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	chatID := e.chats(filepath.Join(e.home, "shared"))[0]
	holder := e.hold("b", "user-b", chatID)
	defer func() { _ = holder.Wait() }()

	// Short form: run -a a --continue <chatID>
	out, err := e.runWith("user-a", nil, "run", "-a", "a", "--continue", chatID)
	if code := exitCode(err); code != 6 || !strings.Contains(out, chatID) || !strings.Contains(out, "--fork") {
		t.Fatalf("short form: exit %d, want 6 refusing a busy chat\n%s", code, out)
	}

	// Long form for comparison: run -a a -- --continue <chatID>
	out, err = e.runAs("a", "user-a", "--continue", chatID)
	if code := exitCode(err); code != 6 || !strings.Contains(out, chatID) || !strings.Contains(out, "--fork") {
		t.Fatalf("long form: exit %d, want 6 refusing a busy chat\n%s", code, out)
	}
}

// pingPong runs two sessions on one chat that keep overwriting each other and
// checks that no message is lost: every reply of both sessions is in the chat
// or in a fork, and the user is told.
func pingPong(t *testing.T, e *env, chatID string, sessions [][2]string, extraB []string) {
	t.Helper()
	// Writes alternate, so each version is on disk for only half the
	// checkpoint interval; the guard must poll inside that window. A 150ms
	// window was too short for a loaded CI runner, so widen it to 400ms.
	env := []string{"FAKE_CHECKPOINTS=5", "FAKE_CHECKPOINT_MS=800", "FREEBUFF_AUTH_TEST_GUARD_MS=25"}
	type result struct {
		out string
		err error
	}
	done := make(chan result, 2)
	seeded := e.reportPIDs()
	for i, s := range sessions {
		args := []string{"run", "-a", s[0], "--force", "--", "--continue", chatID}
		extra := env
		if i == 1 {
			// Half a checkpoint interval, so the writes interleave.
			time.Sleep(400 * time.Millisecond)
			if extraB != nil {
				args = []string{"run", "-a", s[0]}
				extra = append(append([]string{}, env...), extraB...)
			}
		}
		go func(user string, args, extra []string) {
			out, err := e.runWith(user, extra, args...)
			done <- result{out, err}
		}(s[1], args, extra)
	}
	notices := 0
	for range sessions {
		r := <-done
		if r.err != nil {
			t.Fatalf("session failed: %v\n%s", r.err, r.out)
		}
		if strings.Contains(r.out, "was also written by another session") {
			notices++
		}
	}

	seen := e.allMessages()
	runs := e.newReports(seeded)
	if len(runs) != 2 {
		t.Fatalf("want 2 session reports, got %d", len(runs))
	}
	for _, r := range runs {
		if r.ChatID != chatID {
			t.Fatalf("session used chat %q, want %q", r.ChatID, chatID)
		}
		for i := 1; i <= 5; i++ {
			if want := fmt.Sprintf("reply %d from pid %d", i, r.PID); !seen[want] {
				t.Errorf("lost %q", want)
			}
		}
	}
	if t.Failed() {
		t.Logf("conflicts: %+v", e.conflicts())
		for m := range seen {
			t.Logf("seen: %s", m)
		}
		for _, r := range runs {
			t.Logf("run report: pid=%d chat=%s args=%v", r.PID, r.ChatID, r.Args)
		}
	}
	if len(e.conflicts()) == 0 {
		t.Fatal("conflicts.json must record the saved branch")
	}
	if notices == 0 {
		t.Fatal("at least one session must tell the user about the saved branch")
	}
}

// G2.4 with one account in two terminals: both sessions write the very same
// files, so the watcher is what saves the overwritten branch.
func TestGuard_PingPongSameAccount(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	if out, err := e.runAs("a", "user-a", "start"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	pingPong(t, e, e.firstChat("user-a"), [][2]string{{"a", "user-a"}, {"a", "user-a"}}, nil)
}

// G2.4 with shared history and two accounts.
func TestGuard_PingPongSharedHistory(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.mustRun("history", "enable", "--yes")
	if out, err := e.runAs("a", "user-a", "start"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	pingPong(t, e, e.chats(filepath.Join(e.home, "shared"))[0], [][2]string{{"a", "user-a"}, {"b", "user-b"}}, nil)
}

// G2.5: the second session starts without --continue and picks the chat
// inside the TUI, so freebuff-auth cannot refuse it; the watcher still saves
// the overwritten branch.
func TestGuard_ChatPickedInsideTheTUI(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	if out, err := e.runAs("a", "user-a", "start"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	chatID := e.firstChat("user-a")
	pingPong(t, e, chatID, [][2]string{{"a", "user-a"}, {"a", "user-a"}}, []string{"FAKE_CHAT_SELECT=" + chatID})
}

// The guard can be turned off.
func TestGuard_Off(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	writeJSONFile(t, filepath.Join(e.home, "config.json"), map[string]any{"history": map[string]any{"guard": false}})
	if out, err := e.runAs("a", "user-a", "start"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	chatID := e.firstChat("user-a")
	env := []string{"FAKE_CHECKPOINTS=3", "FAKE_CHECKPOINT_MS=200", "FREEBUFF_AUTH_TEST_GUARD_MS=40"}
	done := make(chan error, 1)
	go func() {
		_, err := e.runWith("user-a", env, "run", "-a", "a", "--force", "--", "--continue", chatID)
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if out, err := e.runWith("user-a", env, "run", "-a", "a", "--force", "--", "--continue", chatID); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	<-done
	if len(e.conflicts()) != 0 {
		t.Fatal("with history.guard=false nothing is forked")
	}
}

// G3.2: forks are listed with a --continue hint, can be forgotten without
// deleting the chat, and doctor reports a fork whose chat was deleted.
func TestGuard_HistoryConflictsCommand(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	if out := e.mustRun("history", "conflicts"); !strings.Contains(out, "No saved forks") {
		t.Fatalf("empty list:\n%s", out)
	}
	if out, err := e.runAs("a", "user-a", "start"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	chatID := e.firstChat("user-a")
	holder := e.hold("a", "user-a", chatID)
	if out, err := e.runWith("user-a", nil, "run", "-a", "a", "--fork", "--", "--continue", chatID); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	_ = holder.Wait()

	var forkID string
	for id := range e.conflicts() {
		forkID = id
	}
	out := e.mustRun("history", "conflicts")
	if !strings.Contains(out, forkID) || !strings.Contains(out, "run -a a -- --continue "+forkID) {
		t.Fatalf("history conflicts:\n%s", out)
	}
	if out := e.mustRun("history", "status"); !strings.Contains(out, "1 fork was saved") {
		t.Fatalf("history status should mention the fork:\n%s", out)
	}

	// Deleting the fork chat makes doctor report it; --fix forgets it.
	forkDir := filepath.Join(e.root, "profiles", "user-a", "projects")
	dirs, _ := filepath.Glob(filepath.Join(forkDir, "*", "chats", forkID))
	if len(dirs) != 1 {
		t.Fatalf("fork chat folder not found: %v", dirs)
	}
	if err := os.RemoveAll(dirs[0]); err != nil {
		t.Fatal(err)
	}
	if out := e.mustRun("history", "doctor"); !strings.Contains(out, "missing-fork") {
		t.Fatalf("doctor should report the deleted fork:\n%s", out)
	}
	e.mustRun("history", "doctor", "--fix")
	if len(e.conflicts()) != 0 {
		t.Fatal("doctor --fix should forget the deleted fork")
	}

	// --clear forgets an entry and keeps the chat.
	holder = e.hold("a", "user-a", chatID)
	e.mustRun("run", "-a", "a", "--fork", "--", "--continue", chatID)
	_ = holder.Wait()
	for id := range e.conflicts() {
		forkID = id
	}
	e.mustRun("history", "conflicts", "--clear", forkID)
	if len(e.conflicts()) != 0 {
		t.Fatal("--clear should drop the index entry")
	}
	if dirs, _ := filepath.Glob(filepath.Join(forkDir, "*", "chats", forkID)); len(dirs) != 1 {
		t.Fatal("--clear must never delete the chat")
	}
	if _, err := e.run("history", "conflicts", "--clear", "nope"); exitCode(err) != 3 {
		t.Fatalf("clearing an unknown fork should exit 3, got %v", err)
	}
}

// G3.3: two live sessions on one chat show up in list.
func TestGuard_ListMarksTwoSessionsOnOneChat(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	if out, err := e.runAs("a", "user-a", "start"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	chatID := e.firstChat("user-a")
	first := e.hold("a", "user-a", chatID)
	second := e.cmd("run", "-a", "a", "--force", "--", "--continue", chatID)
	second.Env = append(os.Environ(), "FAKE_USER_ID=user-a", "FAKE_SLEEP_MS=6000")
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Wait() })
	deadline := time.Now().Add(10 * time.Second)
	out := ""
	for time.Now().Before(deadline) {
		out = e.mustRun("list", "--no-credits")
		if strings.Contains(out, "running ×2") && strings.Contains(out, "(same chat)") {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if !strings.Contains(out, "running ×2") || !strings.Contains(out, "(same chat)") {
		t.Fatalf("list should mark two sessions on one chat:\n%s", out)
	}
	_ = first.Wait()
	_ = second.Wait()
}
