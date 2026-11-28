package history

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

type tm struct{ id, variant string }

func msgs(list ...tm) []byte {
	var out []map[string]string
	for _, m := range list {
		e := map[string]string{"content": "text of " + m.id}
		if m.id != "" {
			e["id"] = m.id
		}
		if m.variant != "" {
			e["variant"] = m.variant
		}
		out = append(out, e)
	}
	data, _ := json.Marshal(out)
	return data
}

func TestDiverged(t *testing.T) {
	base := []tm{{"user-1", "user"}, {"ai-1", "ai"}}
	with := func(extra ...tm) []byte { return msgs(append(append([]tm{}, base...), extra...)...) }
	cases := []struct {
		name        string
		before, now []byte
		want        bool
		lost        int
		head        string
	}{
		{"normal extension", with(), with(tm{"user-2", "user"}, tm{"ai-2", "ai"}), false, 0, ""},
		{"same", with(), with(), false, 0, ""},
		{"one AI reply overwritten", with(tm{"ai-2", "ai"}), with(tm{"ai-3", "ai"}), true, 1, "ai-2"},
		{"a whole turn overwritten", with(tm{"user-2", "user"}, tm{"ai-2", "ai"}), with(tm{"user-3", "user"}, tm{"ai-3", "ai"}), true, 2, "user-2"},
		{"steering user message removed on interrupt", with(tm{"user-2", "user"}), with(tm{"user-3", "user"}), false, 1, "user-2"},
		{"messages without ids fall back to a hash", msgs(tm{"", ""}, tm{"", "ai"}), msgs(tm{"", ""}), true, 1, ""},
		{"empty snapshot", []byte("[]"), with(), false, 0, ""},
		{"current emptied (chat cleared)", with(), []byte("[]"), true, 2, "user-1"},
	}
	for _, c := range cases {
		d, got, err := Diverged(c.before, c.now)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got != c.want || d.Lost != c.lost || (c.head != "" && d.BranchHead != c.head) {
			t.Errorf("%s: diverged=%v lost=%d head=%q, want %v %d %q", c.name, got, d.Lost, d.BranchHead, c.want, c.lost, c.head)
		}
	}
	if _, _, err := Diverged([]byte("{broken"), with()); err == nil {
		t.Error("a damaged file must be an error, not a divergence")
	}
}

// makeChat writes a Freebuff-like chat folder.
func makeChat(t *testing.T, chats, id string, messages []byte) string {
	t.Helper()
	dir := filepath.Join(chats, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"chat-messages.json": string(messages),
		"run-state.json":     `{"sessionState":"idle","traceSessionId":"trace-1"}`,
		"chat-meta.json":     `{"title":"x"}`,
		"chat-title.txt":     "Refactor auth\n",
		"log.jsonl":          "{}\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestForkChat_CopiesTranscriptWithoutTraceOrMeta(t *testing.T) {
	home := t.TempDir()
	chats := filepath.Join(t.TempDir(), "projects", "proj", "chats")
	src := makeChat(t, chats, "chat-x", msgs(tm{"user-1", "user"}))
	l := Layout{Home: home}

	res, err := l.ForkChat(chats, src, ForkOptions{From: "chat-x"})
	if err != nil || !res.Created || strings.ContainsAny(res.ID, `/\:`) {
		t.Fatalf("fork = %+v, %v", res, err)
	}
	fork := filepath.Join(chats, res.ID)
	a, _ := os.ReadFile(filepath.Join(src, "chat-messages.json"))
	b, _ := os.ReadFile(filepath.Join(fork, "chat-messages.json"))
	if string(a) != string(b) {
		t.Fatal("the fork transcript must be byte-identical")
	}
	if rs, _ := os.ReadFile(filepath.Join(fork, "run-state.json")); strings.Contains(string(rs), "traceSessionId") || !strings.Contains(string(rs), "sessionState") {
		t.Fatalf("fork run-state = %s", rs)
	}
	if _, err := os.Stat(filepath.Join(fork, "chat-meta.json")); !os.IsNotExist(err) {
		t.Fatal("chat-meta.json must not be copied")
	}
	if title, _ := os.ReadFile(filepath.Join(fork, "chat-title.txt")); !strings.Contains(string(title), "Refactor auth") {
		t.Fatal("the title must be kept so /history shows the fork by name")
	}
	idx, _ := l.ReadConflicts()
	if c := idx[res.ID]; c.From != "chat-x" || c.Dir != chats || c.Messages != 1 {
		t.Fatalf("conflicts.json entry = %+v", c)
	}

	// A launch-time fork is never deduplicated: each --fork run gets its own chat.
	again, _ := l.ForkChat(chats, src, ForkOptions{From: "chat-x"})
	if !again.Created || again.ID == res.ID {
		t.Fatalf("second --fork must be a new chat, got %+v", again)
	}
}

// A crash between writing and renaming leaves only a hidden temp folder, which
// neither /history (via the chat lookups here) nor the guard treats as a chat.
func TestForkChat_CrashLeavesNoVisibleFork(t *testing.T) {
	if os.Getenv("FA_FORK_CRASH_CHILD") == "1" {
		chats := os.Getenv("FA_CHATS")
		_, _ = (Layout{Home: os.Getenv("FA_HOME")}).ForkChat(chats, filepath.Join(chats, "chat-x"), ForkOptions{From: "chat-x"})
		os.Exit(0)
	}
	home := t.TempDir()
	profile := t.TempDir()
	chats := filepath.Join(profile, "projects", "proj", "chats")
	makeChat(t, chats, "chat-x", msgs(tm{"user-1", "user"}))

	cmd := exec.Command(os.Args[0], "-test.run=^TestForkChat_CrashLeavesNoVisibleFork$")
	cmd.Env = append(os.Environ(), "FA_FORK_CRASH_CHILD=1", "FA_CHATS="+chats, "FA_HOME="+home, "FREEBUFF_AUTH_TEST_CRASH_AT=fork-tmp")
	err := cmd.Run()
	if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 99 {
		t.Fatalf("child should have crashed at fork-tmp, got %v", err)
	}
	if got := chatDirs(t, chats); len(got) != 1 || got[0] != "chat-x" {
		t.Fatalf("visible chats after a crash = %v", got)
	}
	if id := MostRecentChatIn(profile, "proj"); id != "chat-x" {
		t.Fatalf("bare --continue must not pick the temp folder, got %q", id)
	}
	if idx, _ := (Layout{Home: home}).ReadConflicts(); len(idx) != 0 {
		t.Fatalf("no index entry for a fork that never appeared: %v", idx)
	}
}

// Two sessions overwriting each other five times produce at most one fork per
// branch, and each fork ends up with the longest version of its branch.
func TestForkChat_PingPongKeepsOneForkPerBranch(t *testing.T) {
	home := t.TempDir()
	chats := filepath.Join(t.TempDir(), "projects", "proj", "chats")
	src := makeChat(t, chats, "chat-x", msgs(tm{"user-0", "user"}))
	l := Layout{Home: home}

	base := []tm{{"user-0", "user"}}
	branch := func(who string, n int) []byte {
		list := append([]tm{}, base...)
		for i := 1; i <= n; i++ {
			list = append(list, tm{fmt.Sprintf("user-%s%d", who, i), "user"}, tm{fmt.Sprintf("ai-%s%d", who, i), "ai"})
		}
		return msgs(list...)
	}
	// Turn by turn the other side overwrites: a1 lost, b1 lost, a1..a2 lost, ...
	for round := 1; round <= 5; round++ {
		for _, who := range []string{"a", "b"} {
			loser := branch(who, round)
			d, diverged, _ := Diverged(loser, branch(map[string]string{"a": "b", "b": "a"}[who], round))
			if !diverged {
				t.Fatalf("round %d %s: expected a divergence", round, who)
			}
			if _, err := l.ForkChat(chats, src, ForkOptions{From: "chat-x", Messages: loser, Branch: d.BranchHead}); err != nil {
				t.Fatal(err)
			}
		}
	}
	idx, _ := l.ReadConflicts()
	if len(idx) != 2 {
		t.Fatalf("want one fork per branch (2), got %d: %v", len(idx), idx)
	}
	for id, c := range idx {
		data, _ := os.ReadFile(filepath.Join(chats, id, "chat-messages.json"))
		got, _ := parseMessages(data)
		if len(got) != 11 || c.Messages != 11 {
			t.Fatalf("fork %s (branch %s) holds %d messages, want the longest (11)", id, c.Branch, len(got))
		}
	}
}

// The watcher sees another writer drop this session's reply and saves it as
// a fork, without writing to the chat folder it watches.
func TestGuard_ForksAnOverwrittenBranch(t *testing.T) {
	home := t.TempDir()
	profile := t.TempDir()
	chats := filepath.Join(profile, "projects", "proj", "chats")
	dir := makeChat(t, chats, "chat-x", msgs(tm{"user-0", "user"}))

	g := &Guard{Layout: Layout{Home: home}, ProfileDir: profile, Interval: time.Hour, PID: 4120}
	g.Start("chat-x")

	write := func(data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "chat-messages.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		// Make sure the stamp changes even on coarse file systems.
		future := time.Now().Add(time.Duration(len(data)) * time.Millisecond)
		_ = os.Chtimes(filepath.Join(dir, "chat-messages.json"), future, future)
	}
	write(msgs(tm{"user-0", "user"}, tm{"user-a1", "user"}, tm{"ai-a1", "ai"}))
	g.Poll()
	beforeOverwrite, _ := os.ReadFile(filepath.Join(dir, "chat-messages.json"))
	write(msgs(tm{"user-0", "user"}, tm{"user-b1", "user"}, tm{"ai-b1", "ai"}, tm{"user-b2", "user"}))
	afterOverwrite, _ := os.ReadFile(filepath.Join(dir, "chat-messages.json"))

	forks, _ := g.Stop() // the final poll catches it
	if len(forks) != 1 || forks[0].Chat != "chat-x" || forks[0].Title != "Refactor auth" {
		t.Fatalf("forks = %+v", forks)
	}
	saved, _ := os.ReadFile(filepath.Join(chats, forks[0].Fork, "chat-messages.json"))
	if string(saved) != string(beforeOverwrite) {
		t.Fatalf("the fork must hold the overwritten branch:\n%s", saved)
	}
	if now, _ := os.ReadFile(filepath.Join(dir, "chat-messages.json")); string(now) != string(afterOverwrite) {
		t.Fatal("the guard must never write to the chat it watches")
	}
	if idx, _ := (Layout{Home: home}).ReadConflicts(); idx[forks[0].Fork].Sessions[0] != 4120 {
		t.Fatalf("the index must name the session: %+v", idx)
	}
}

func TestGuard_SkipsOversizedChatsAndNewChats(t *testing.T) {
	home := t.TempDir()
	profile := t.TempDir()
	chats := filepath.Join(profile, "projects", "proj", "chats")
	big := makeChat(t, chats, "chat-big", msgs(tm{"user-0", "user"}, tm{"ai-0", "ai"}))

	g := &Guard{Layout: Layout{Home: home}, ProfileDir: profile, Interval: time.Hour, MaxBytes: 10}
	g.Start("chat-big")
	makeChat(t, chats, "chat-new", msgs(tm{"user-n", "user"}))
	_ = os.WriteFile(filepath.Join(big, "chat-messages.json"), msgs(tm{"user-z", "user"}), 0o600)
	forks, skipped := g.Stop()
	if len(forks) != 0 {
		t.Fatalf("no fork expected, got %+v", forks)
	}
	if !contains(skipped, "chat-big") {
		t.Fatalf("skipped = %v", skipped)
	}
}
