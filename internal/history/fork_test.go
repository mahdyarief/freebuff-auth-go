package history

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/config"
	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
)

func writeMessages(t *testing.T, chatDir, messages string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(chatDir, "chat-messages.json"), []byte(messages), 0o600); err != nil {
		t.Fatal(err)
	}
}

func ageChat(t *testing.T, chatDir string, d time.Duration) {
	t.Helper()
	old := time.Now().Add(-d)
	for _, name := range []string{"run-state.json", "chat-messages.json"} {
		if err := os.Chtimes(filepath.Join(chatDir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
}

func chatDirs(t *testing.T, chats string) []string {
	t.Helper()
	entries, err := os.ReadDir(chats)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out
}

func syncSetup(t *testing.T) (home string, p1 Profile, stored, local string) {
	t.Helper()
	home = t.TempDir()
	p1 = makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")
	p2 := makeProfile(t, filepath.Join(home, "profiles", "k2"), "chat-2")
	if err := Enable(home, EnableOptions{Profiles: []Profile{p1, p2}, Mode: config.HistorySync}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	stored = filepath.Join(Layout{Home: home}.SharedProjects(), "proj", "chats", "chat-1")
	local = filepath.Join(p1.Dir, "projects", "proj", "chats", "chat-1")
	return home, p1, stored, local
}

// An older copy that is only a prefix of the newer one lost nothing: another
// session simply moved the chat on. It must not become a conflict fork.
// Regression: every chat another session touched during a run was parked.
func TestSyncOut_OlderPrefixIsNotAConflict(t *testing.T) {
	home, p1, stored, local := syncSetup(t)
	writeMessages(t, local, `[{"id":"user-1","content":"a"}]`)
	ageChat(t, local, time.Hour)
	writeMessages(t, stored, `[{"id":"user-1","content":"a"},{"id":"user-2","content":"b"}]`)

	if err := (Layout{Home: home}).SyncOut(p1); err != nil {
		t.Fatalf("sync out: %v", err)
	}
	if got := chatDirs(t, filepath.Dir(stored)); len(got) != 2 {
		t.Fatalf("no fork expected, store chats = %v", got)
	}
	if _, err := os.Stat(filepath.Join(home, "shared", "conflicts.json")); err == nil {
		t.Fatal("conflicts.json must not be written without a real conflict")
	}
}

// A copy that holds messages the winner lacks becomes a fork chat in the store:
// visible in /history, resumable, with a fresh trace, and indexed.
func TestSyncOut_DivergedLoserBecomesAForkChat(t *testing.T) {
	home, p1, stored, local := syncSetup(t)
	writeMessages(t, local, `[{"id":"user-1","content":"a"},{"id":"user-9","content":"only-local"}]`)
	ageChat(t, local, time.Hour)
	writeMessages(t, stored, `[{"id":"user-1","content":"a"},{"id":"user-2","content":"b"}]`)

	if err := (Layout{Home: home}).SyncOut(p1); err != nil {
		t.Fatalf("sync out: %v", err)
	}

	if data, _ := os.ReadFile(filepath.Join(stored, "chat-messages.json")); !strings.Contains(string(data), `"b"`) {
		t.Fatalf("the newer copy must stay in place, got %s", data)
	}
	var forks []string
	for _, id := range chatDirs(t, filepath.Dir(stored)) {
		if id != "chat-1" && id != "chat-2" {
			forks = append(forks, id)
		}
	}
	if len(forks) != 1 {
		t.Fatalf("want exactly one fork chat, got %v", forks)
	}
	fork := filepath.Join(filepath.Dir(stored), forks[0])
	if data, _ := os.ReadFile(filepath.Join(fork, "chat-messages.json")); !strings.Contains(string(data), "only-local") {
		t.Fatalf("the fork must hold the losing version, got %s", data)
	}
	if strings.ContainsAny(forks[0], `/\:`) {
		t.Fatalf("fork id %q must be a plain folder name Freebuff accepts", forks[0])
	}
	var state map[string]any
	data, err := os.ReadFile(filepath.Join(fork, "run-state.json"))
	if err != nil || json.Unmarshal(data, &state) != nil {
		t.Fatalf("fork run-state unreadable: %v", err)
	}
	if _, ok := state["traceSessionId"]; ok {
		t.Fatal("a fork must start a fresh trace")
	}

	idx, err := (Layout{Home: home}).ReadConflicts()
	if err != nil {
		t.Fatal(err)
	}
	c, ok := idx[forks[0]]
	if !ok || c.From != "chat-1" || c.Project != "proj" {
		t.Fatalf("conflicts.json entry = %+v (found %v)", c, ok)
	}

	// Running the same sync again must not fork the same loser twice.
	if err := (Layout{Home: home}).SyncOut(p1); err != nil {
		t.Fatalf("second sync out: %v", err)
	}
	if got := chatDirs(t, filepath.Dir(stored)); len(got) != 3 {
		t.Fatalf("a repeated sync must not add forks, store chats = %v", got)
	}
}

func TestMessagesPrefix(t *testing.T) {
	cases := []struct {
		name          string
		short, long   string
		prefix, valid bool
	}{
		{"equal", `[{"a":1}]`, `[{"a":1}]`, true, true},
		{"extension", `[{"a":1}]`, `[{"a":1},{"b":2}]`, true, true},
		{"empty", `[]`, `[{"a":1}]`, true, true},
		{"diverged", `[{"a":1},{"c":3}]`, `[{"a":1},{"b":2}]`, false, true},
		{"longer loser", `[{"a":1},{"b":2}]`, `[{"a":1}]`, false, true},
		{"key order", `[{"a":1,"b":2}]`, `[{"b":2,"a":1}]`, true, true},
		{"broken", `[{`, `[]`, false, false},
	}
	for _, c := range cases {
		prefix, err := messagesPrefix([]byte(c.short), []byte(c.long))
		if (err == nil) != c.valid || prefix != c.prefix {
			t.Errorf("%s: prefix=%v err=%v, want prefix=%v valid=%v", c.name, prefix, err, c.prefix, c.valid)
		}
	}
}

// Sync mode keeps real projects/ copies on purpose: doctor must not report
// them, and --fix must not silently turn sync mode into link mode.
func TestDoctor_SyncModeRealCopiesAreFine(t *testing.T) {
	home, p1, _, _ := syncSetup(t)
	problems, err := Doctor(home, []Profile{p1}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		if p.Kind == "projects-not-linked" {
			t.Fatalf("sync mode reported as a problem: %+v", p)
		}
	}
	if fsx.IsLink(filepath.Join(p1.Dir, "projects")) {
		t.Fatal("doctor --fix linked projects/ in sync mode")
	}
}

// Copies parked by v0.1.2-dev under shared/conflicts/ are migrated by
// doctor --fix into fork chats so they show up in /history.
func TestDoctor_MigratesLegacyParkedCopies(t *testing.T) {
	home, p1, stored, _ := syncSetup(t)
	legacy := filepath.Join(home, "shared", "conflicts", "chat-1-2026-11-28T10-00-00.000Z")
	if err := copyTree(stored, legacy); err != nil {
		t.Fatal(err)
	}
	writeMessages(t, legacy, `[{"id":"user-7","content":"parked"}]`)

	problems, err := Doctor(home, []Profile{p1}, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range problems {
		found = found || p.Kind == "legacy-conflict"
	}
	if !found {
		t.Fatalf("legacy parked copy not reported: %+v", problems)
	}

	if _, err := Doctor(home, []Profile{p1}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy dir should be removed after migration (err=%v)", err)
	}
	idx, _ := (Layout{Home: home}).ReadConflicts()
	if len(idx) != 1 {
		t.Fatalf("want one migrated fork in conflicts.json, got %v", idx)
	}
	for id, c := range idx {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(stored), id, "chat-messages.json"))
		if err != nil || !strings.Contains(string(data), "parked") || c.From != "chat-1" {
			t.Fatalf("migrated fork %s wrong: %s %v %+v", id, data, err, c)
		}
	}
}
