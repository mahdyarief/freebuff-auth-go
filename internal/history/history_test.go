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

// makeProfile builds a profile dir with one chat per given id.
func makeProfile(t *testing.T, dir string, chatIDs ...string) Profile {
	t.Helper()
	for _, id := range chatIDs {
		chat := filepath.Join(dir, "projects", "proj", "chats", id)
		if err := os.MkdirAll(chat, 0o700); err != nil {
			t.Fatal(err)
		}
		state := map[string]any{"sessionState": "idle", "traceSessionId": "trace-" + id}
		data, _ := json.Marshal(state)
		if err := os.WriteFile(filepath.Join(chat, "run-state.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(chat, "chat-messages.json"), []byte("[]"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(chat, "log.jsonl"), []byte("{\"userId\":\"x\"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Credentials that must never be shared.
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(`{"default":{"id":"x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return Profile{Key: filepath.Base(dir), Dir: dir}
}

func TestMergeMessageHistory_OrderDedupAndCap(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.json")
	b := filepath.Join(dir, "b.json")

	write := func(path string, entries []string) {
		data, _ := json.Marshal(entries)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(a, []string{"one", "two", "two"})
	write(b, []string{"two", "three"})

	merged, err := MergeMessageHistory(a, b)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	want := []string{"one", "two", "three"}
	if len(merged) != len(want) {
		t.Fatalf("expected %v, got %v", want, merged)
	}
	for i := range want {
		if merged[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, merged)
		}
	}

	// Missing files are skipped.
	if got, err := MergeMessageHistory(filepath.Join(dir, "missing.json"), a); err != nil || len(got) != 2 {
		t.Fatalf("expected missing file to be skipped, got %v/%v", got, err)
	}
}

func TestMergeMessageHistory_KeepsLastThousand(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "h.json")
	entries := make([]string, 0, MaxMessageHistory+10)
	for i := 0; i < MaxMessageHistory+10; i++ {
		entries = append(entries, string(rune('a'+i%26))+strings.Repeat("x", i%5)+string(rune(i)))
	}
	data, _ := json.Marshal(entries)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	merged, err := MergeMessageHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(merged) != MaxMessageHistory {
		t.Fatalf("expected cap %d, got %d", MaxMessageHistory, len(merged))
	}
	if merged[len(merged)-1] != entries[len(entries)-1] {
		t.Fatal("expected the newest entries to be kept")
	}
}

func TestEnable_LinksProfilesAndKeepsCredentialsPerAccount(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")
	p2 := makeProfile(t, filepath.Join(home, "profiles", "k2"), "chat-2")

	if err := Enable(home, EnableOptions{Profiles: []Profile{p1, p2}, FreshTrace: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	l := Layout{Home: home}
	for _, p := range []Profile{p1, p2} {
		if !fsx.IsLink(filepath.Join(p.Dir, "projects")) {
			t.Fatalf("%s projects should be a link", p.Dir)
		}
		if _, err := os.Stat(filepath.Join(p.Dir, "credentials.json")); err != nil {
			t.Fatalf("credentials must stay per account: %v", err)
		}
	}

	// Both chats are visible through every link.
	for _, p := range []Profile{p1, p2} {
		for _, chat := range []string{"chat-1", "chat-2"} {
			if _, err := os.Stat(filepath.Join(p.Dir, "projects", "proj", "chats", chat)); err != nil {
				t.Fatalf("%s missing chat %s: %v", p.Dir, chat, err)
			}
		}
	}

	owners, err := l.ReadOwners()
	if err != nil {
		t.Fatal(err)
	}
	if owners["chat-1"].LastAccountKey != "k1" || owners["chat-2"].LastAccountKey != "k2" {
		t.Fatalf("unexpected owners: %+v", owners)
	}

	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode() != config.HistoryLink {
		t.Fatalf("expected link mode, got %q", cfg.Mode())
	}
}

func TestEnable_NoChatLoss(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1", "chat-2")
	p2 := makeProfile(t, filepath.Join(home, "profiles", "k2"), "chat-3")

	if err := Enable(home, EnableOptions{Profiles: []Profile{p1, p2}, FreshTrace: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	st, err := StatusOf(home, []Profile{p1, p2})
	if err != nil {
		t.Fatal(err)
	}
	if st.SharedChats != 3 {
		t.Fatalf("expected 3 shared chats, got %d", st.SharedChats)
	}
	if st.LinkedProfiles != 2 {
		t.Fatalf("expected 2 linked profiles, got %d", st.LinkedProfiles)
	}
}

func TestEnable_IsIdempotent(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")

	for i := 0; i < 2; i++ {
		if err := Enable(home, EnableOptions{Profiles: []Profile{p1}, FreshTrace: true}); err != nil {
			t.Fatalf("enable %d: %v", i, err)
		}
	}
	st, err := StatusOf(home, []Profile{p1})
	if err != nil {
		t.Fatal(err)
	}
	if st.SharedChats != 1 {
		t.Fatalf("expected 1 chat after re-running enable, got %d", st.SharedChats)
	}
	if st.PendingMigr {
		t.Fatal("migration should be marked done")
	}
}

func TestDisable_RestoresFullCopy(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")
	p2 := makeProfile(t, filepath.Join(home, "profiles", "k2"), "chat-2")

	if err := Enable(home, EnableOptions{Profiles: []Profile{p1, p2}, FreshTrace: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if err := Disable(home, DisableOptions{Profiles: []Profile{p1, p2}}); err != nil {
		t.Fatalf("disable: %v", err)
	}

	for _, p := range []Profile{p1, p2} {
		if fsx.IsLink(filepath.Join(p.Dir, "projects")) {
			t.Fatalf("%s should no longer be a link", p.Dir)
		}
		for _, chat := range []string{"chat-1", "chat-2"} {
			if _, err := os.Stat(filepath.Join(p.Dir, "projects", "proj", "chats", chat)); err != nil {
				t.Fatalf("%s missing chat %s after disable: %v", p.Dir, chat, err)
			}
		}
	}

	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode() != config.HistoryOff {
		t.Fatalf("expected off mode, got %q", cfg.Mode())
	}
}

func TestFreshTraceFor_StripsForeignTraceOnly(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")
	p2 := makeProfile(t, filepath.Join(home, "profiles", "k2"), "chat-2")

	if err := Enable(home, EnableOptions{Profiles: []Profile{p1, p2}, FreshTrace: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	l := Layout{Home: home}
	changed, err := l.FreshTraceFor("k2")
	if err != nil {
		t.Fatalf("fresh trace: %v", err)
	}
	if changed != 1 {
		t.Fatalf("expected 1 chat to be rewritten, got %d", changed)
	}

	// chat-1 belongs to k1 and was resumed by k2: its trace must be gone.
	data, err := os.ReadFile(filepath.Join(l.SharedProjects(), "proj", "chats", "chat-1", "run-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "traceSessionId") {
		t.Fatalf("traceSessionId should be stripped: %s", data)
	}

	// chat-2 already belongs to k2: untouched.
	data, err = os.ReadFile(filepath.Join(l.SharedProjects(), "proj", "chats", "chat-2", "run-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "traceSessionId") {
		t.Fatalf("own chat must keep its trace: %s", data)
	}
}

func TestSyncInAndOut_MergeMessageHistory(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")
	if err := Enable(home, EnableOptions{Profiles: []Profile{p1}, FreshTrace: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	l := Layout{Home: home}
	profileHistory := filepath.Join(p1.Dir, "message-history.json")
	if err := os.WriteFile(profileHistory, []byte(`["from-profile"]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.SharedMessageHistory(), []byte(`["shared"]`), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := l.SyncOut(p1); err != nil {
		t.Fatalf("sync out: %v", err)
	}
	shared, err := os.ReadFile(l.SharedMessageHistory())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(shared), "from-profile") || !strings.Contains(string(shared), "shared") {
		t.Fatalf("expected merged shared history, got %s", shared)
	}

	if err := l.SyncIn(p1); err != nil {
		t.Fatalf("sync in: %v", err)
	}
	profile, err := os.ReadFile(profileHistory)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(profile), "from-profile") {
		t.Fatalf("expected profile history preserved, got %s", profile)
	}
}

func TestDoctor_FindsAndFixesUnlinkedProfile(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")
	if err := Enable(home, EnableOptions{Profiles: []Profile{p1}, FreshTrace: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// Simulate Freebuff recreating projects/ as a real directory.
	if err := fsx.Unlink(filepath.Join(p1.Dir, "projects")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(p1.Dir, "projects"), 0o700); err != nil {
		t.Fatal(err)
	}

	problems, err := Doctor(home, []Profile{p1}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) == 0 || problems[0].Kind != "projects-not-linked" {
		t.Fatalf("expected projects-not-linked, got %+v", problems)
	}

	if _, err := Doctor(home, []Profile{p1}, true); err != nil {
		t.Fatalf("doctor --fix: %v", err)
	}
	if !fsx.IsLink(filepath.Join(p1.Dir, "projects")) {
		t.Fatal("fix should re-link projects/")
	}
}

func TestDoctor_FlagsBYOKChats(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1", "chat-2")
	if err := Enable(home, EnableOptions{Profiles: []Profile{p1}}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	l := Layout{Home: home}
	byok := filepath.Join(l.SharedProjects(), "proj", "chats", "chat-2", "run-state.json")
	state := map[string]any{
		"sessionState": "idle",
		"inference":    map[string]any{"source": "byok", "model": "secret-model"},
	}
	data, _ := json.Marshal(state)
	if err := os.WriteFile(byok, data, 0o600); err != nil {
		t.Fatal(err)
	}

	problems, err := Doctor(home, []Profile{p1}, false)
	if err != nil {
		t.Fatalf("doctor: %v", err)
	}
	var byokCount int
	for _, p := range problems {
		if p.Kind == "byok-chat" {
			byokCount++
			if p.Path != "chat-2" {
				t.Fatalf("unexpected chat flagged: %+v", p)
			}
			if strings.Contains(p.Detail, "secret-model") {
				t.Fatal("doctor must not report other inference fields")
			}
		}
	}
	if byokCount != 1 {
		t.Fatalf("expected exactly the BYOK chat to be flagged, got %d (%+v)", byokCount, problems)
	}
}

func TestExport_SkipsLogFile(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")
	if err := Enable(home, EnableOptions{Profiles: []Profile{p1}, FreshTrace: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	dst := filepath.Join(t.TempDir(), "export")
	n, err := Layout{Home: home}.Export(ExportOptions{Dst: dst})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 exported chat, got %d", n)
	}
	if _, err := os.Stat(filepath.Join(dst, "proj", "chats", "chat-1", "log.jsonl")); !os.IsNotExist(err) {
		t.Fatal("log.jsonl must not be exported")
	}
	if _, err := os.Stat(filepath.Join(dst, "proj", "chats", "chat-1", "run-state.json")); err != nil {
		t.Fatalf("expected run-state.json in the export: %v", err)
	}
}

func TestStatusOf_OffByDefault(t *testing.T) {
	home := t.TempDir()
	st, err := StatusOf(home, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode != config.HistoryOff {
		t.Fatalf("expected off, got %q", st.Mode)
	}
}

func TestEnable_SyncModeCopiesInsteadOfLinking(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")
	p2 := makeProfile(t, filepath.Join(home, "profiles", "k2"), "chat-2")

	if err := Enable(home, EnableOptions{Profiles: []Profile{p1, p2}, Mode: config.HistorySync}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode() != config.HistorySync {
		t.Fatalf("expected sync mode, got %q", cfg.Mode())
	}
	for _, p := range []Profile{p1, p2} {
		if fsx.IsLink(filepath.Join(p.Dir, "projects")) {
			t.Fatalf("%s should not be linked in sync mode", p.Dir)
		}
		for _, chat := range []string{"chat-1", "chat-2"} {
			if _, err := os.Stat(filepath.Join(p.Dir, "projects", "proj", "chats", chat)); err != nil {
				t.Fatalf("%s missing chat %s: %v", p.Dir, chat, err)
			}
		}
	}
}

func TestEnable_FallsBackToSyncWhenLinksUnavailable(t *testing.T) {
	t.Setenv("FREEBUFF_AUTH_SANDBOX", t.TempDir())
	t.Setenv("FREEBUFF_AUTH_TEST_NO_LINKS", "1")

	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")

	if err := Enable(home, EnableOptions{Profiles: []Profile{p1}}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	cfg, err := config.Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode() != config.HistorySync {
		t.Fatalf("expected the sync fallback, got %q", cfg.Mode())
	}
	if fsx.IsLink(filepath.Join(p1.Dir, "projects")) {
		t.Fatal("projects/ must be a real copy after the fallback")
	}
	if _, err := os.Stat(filepath.Join(p1.Dir, "projects", "proj", "chats", "chat-1")); err != nil {
		t.Fatalf("the fallback must still expose the chats: %v", err)
	}
	if !(Layout{Home: home}).FallbackUsed() {
		t.Fatal("the fallback should be recorded in .migration.json")
	}
}

func TestSyncOut_ParksTheLosingCopy(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")
	p2 := makeProfile(t, filepath.Join(home, "profiles", "k2"), "chat-2")
	if err := Enable(home, EnableOptions{Profiles: []Profile{p1, p2}, Mode: config.HistorySync}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// The store holds a newer version of chat-1 than profile k1 does.
	l := Layout{Home: home}
	stored := filepath.Join(l.SharedProjects(), "proj", "chats", "chat-1")
	if err := os.WriteFile(filepath.Join(stored, "chat-messages.json"), []byte(`[{"role":"user","content":"new"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(p1.Dir, "projects", "proj", "chats", "chat-1")
	old := time.Now().Add(-time.Hour)
	for _, name := range []string{"run-state.json", "chat-messages.json"} {
		if err := os.Chtimes(filepath.Join(local, name), old, old); err != nil {
			t.Fatal(err)
		}
	}

	if err := l.SyncOut(p1); err != nil {
		t.Fatalf("sync out: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(stored, "chat-messages.json")); err != nil || !strings.Contains(string(data), "new") {
		t.Fatalf("the newer copy should win, got %s (%v)", data, err)
	}
	parked, err := filepath.Glob(filepath.Join(l.Shared(), "conflicts", "chat-1*"))
	if err != nil || len(parked) == 0 {
		t.Fatalf("the losing copy must be kept aside, got %v (%v)", parked, err)
	}
}

func TestAdopt_NewAccountInheritsSharedHistory(t *testing.T) {
	home := t.TempDir()
	p1 := makeProfile(t, filepath.Join(home, "profiles", "k1"), "chat-1")
	if err := Enable(home, EnableOptions{Profiles: []Profile{p1}, FreshTrace: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// A brand new account with its own chat.
	p2 := makeProfile(t, filepath.Join(home, "profiles", "k2"), "chat-2")
	if err := (Layout{Home: home}).Adopt(p2); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	if !fsx.IsLink(filepath.Join(p2.Dir, "projects")) {
		t.Fatal("new profile should be linked")
	}
	for _, chat := range []string{"chat-1", "chat-2"} {
		if _, err := os.Stat(filepath.Join(p2.Dir, "projects", "proj", "chats", chat)); err != nil {
			t.Fatalf("new profile cannot see %s: %v", chat, err)
		}
	}
}
