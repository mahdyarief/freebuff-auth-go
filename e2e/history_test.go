package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
	"github.com/mahdyarief/freebuff-auth-go/internal/testutil/fakeapi"
)

// chats returns the chat ids under projects/*/chats/* in dir, sorted. dir may be
// a profile directory or the shared store; a link is followed transparently.
func (e *env) chats(dir string) []string {
	e.t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "projects", "*", "chats", "*"))
	if err != nil {
		e.t.Fatalf("globbing chats in %s: %v", dir, err)
	}
	ids := make([]string, 0, len(matches))
	for _, match := range matches {
		info, err := os.Stat(match)
		if err != nil || !info.IsDir() {
			continue
		}
		ids = append(ids, filepath.Base(match))
	}
	sort.Strings(ids)
	return ids
}

// isLink reports whether path is a symlink or Windows junction.
func (e *env) isLink(path string) bool {
	return fsx.IsLink(path)
}

// hashTree returns a checksum per file under dir, keyed by slash-separated
// relative path, so two copies can be compared byte for byte.
func hashTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	sums := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		sums[filepath.ToSlash(rel)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("hashing %s: %v", dir, err)
	}
	return sums
}

// runAs runs `run -a alias` with FAKE_USER_ID set for that child only, so the
// fake Freebuff behaves like the named account.
func (e *env) runAs(alias, fakeUserID string, args ...string) (string, error) {
	argv := append([]string{"run", "-a", alias, "--"}, args...)
	cmd := e.cmd(argv...)
	cmd.Env = append(os.Environ(), "FAKE_USER_ID="+fakeUserID)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// reportFor reads the report a specific process wrote.
func (e *env) reportFor(pid int) report {
	e.t.Helper()
	data, err := os.ReadFile(filepath.Join(e.report, strconv.Itoa(pid)+".json"))
	if err != nil {
		e.t.Fatalf("reading report for pid %d: %v", pid, err)
	}
	var r report
	if err := json.Unmarshal(data, &r); err != nil {
		e.t.Fatalf("parsing report for pid %d: %v", pid, err)
	}
	return r
}

// lastReport returns the report written most recently.
func (e *env) lastReport() report {
	e.t.Helper()
	entries, err := os.ReadDir(e.report)
	if err != nil {
		e.t.Fatalf("reading reports: %v", err)
	}
	var newest string
	var newestMod time.Time
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if newest == "" || info.ModTime().After(newestMod) {
			newest, newestMod = entry.Name(), info.ModTime()
		}
	}
	if newest == "" {
		e.t.Fatal("no reports were written")
	}
	data, err := os.ReadFile(filepath.Join(e.report, newest))
	if err != nil {
		e.t.Fatalf("reading report %s: %v", newest, err)
	}
	var r report
	if err := json.Unmarshal(data, &r); err != nil {
		e.t.Fatalf("parsing report %s: %v", newest, err)
	}
	return r
}

// exitCode extracts the exit status of a failed run, or -1 when the command
// never ran.
func exitCode(err error) int {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return -1
	}
	return exitErr.ExitCode()
}

// writeJSONFile writes v as indented JSON, the way the binaries do.
func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// seedHistory appends ids to a profile's message-history.json so tests can
// build histories longer than Freebuff's 1000-entry cap.
func seedHistory(t *testing.T, dir string, ids ...string) {
	t.Helper()
	path := filepath.Join(dir, "message-history.json")
	var entries []string
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &entries); err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
	}
	entries = append(entries, ids...)
	writeJSONFile(t, path, entries)
}

func readHistory(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	var entries []string
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	return entries
}

func sortedUnique(ids ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// J6: enable moves every profile's chats into one store, links `projects/`, keeps
// a backup, merges prompt history under the cap, and is idempotent.
func TestJ6_EnableSharedHistory(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")

	profiles := map[string]string{
		"user-a": filepath.Join(e.root, "profiles", "user-a"),
		"user-b": filepath.Join(e.root, "profiles", "user-b"),
	}
	var wantChats []string
	for _, user := range []string{"user-a", "user-b"} {
		alias := user[len("user-"):]
		for i := 0; i < 2; i++ {
			if out, err := e.runAs(alias, user, "hello"); err != nil {
				t.Fatalf("run -a %s: %v\n%s", alias, err, out)
			}
		}
		wantChats = append(wantChats, e.chats(profiles[user])...)
	}
	if len(wantChats) != 4 {
		t.Fatalf("expected 4 chats before enable, got %v", wantChats)
	}
	wantChats = sortedUnique(wantChats...)

	// Push each profile's prompt history past the cap so the merge has to trim.
	for _, user := range []string{"user-a", "user-b"} {
		var filler []string
		for i := 0; i < 700; i++ {
			filler = append(filler, "filler-"+user+"-"+string(rune('a'+i%26)))
		}
		seedHistory(t, profiles[user], filler...)
	}

	e.mustRun("history", "enable", "--yes")

	// The shared store is the union of every profile's chats.
	shared := filepath.Join(e.home, "shared", "projects")
	if got := sortedUnique(e.chats(filepath.Join(e.home, "shared"))...); !equalSlices(got, wantChats) {
		t.Fatalf("shared chats = %v, want %v", got, wantChats)
	}

	// Every profile and the live dir now point at the store.
	if e.isLink(shared) {
		t.Fatal("shared/projects must be a real directory, not a link")
	}
	for name, dir := range profiles {
		path := filepath.Join(dir, "projects")
		if !e.isLink(path) {
			t.Fatalf("%s: projects/ is not a link", name)
		}
		if got, want := sortedUnique(e.chats(dir)...), wantChats; !equalSlices(got, want) {
			t.Fatalf("%s sees chats %v, want %v", name, got, want)
		}
	}
	if !e.isLink(filepath.Join(e.live, "projects")) {
		t.Fatal("live dir projects/ is not a link")
	}

	// A backup of the pre-enable trees exists.
	backups, err := filepath.Glob(filepath.Join(e.home, "backups", "history-*"))
	if err != nil || len(backups) == 0 {
		t.Fatalf("expected a history backup, got %v (%v)", backups, err)
	}

	// Merged prompt history is capped and shared by everyone.
	merged := readHistory(t, filepath.Join(e.home, "shared", "message-history.json"))
	if len(merged) > 1000 {
		t.Fatalf("shared message-history has %d entries, cap is 1000", len(merged))
	}
	for name, dir := range profiles {
		if got := readHistory(t, filepath.Join(dir, "message-history.json")); !equalSlices(got, merged) {
			t.Fatalf("%s message-history does not match the shared one", name)
		}
	}

	// status --json reports link mode.
	var status struct {
		OK   bool `json:"ok"`
		Data struct {
			History struct {
				Mode           string `json:"mode"`
				SharedChats    int    `json:"shared_chats"`
				LinkedProfiles int    `json:"linked_profiles"`
				PendingMigr    bool   `json:"pending_migration"`
			} `json:"history"`
		} `json:"data"`
	}
	out := e.mustRun("history", "status", "--json")
	if err := json.Unmarshal([]byte(out), &status); err != nil {
		t.Fatalf("history status --json is not JSON: %v\n%s", err, out)
	}
	if status.Data.History.Mode != "link" {
		t.Fatalf("expected link mode, got %q", status.Data.History.Mode)
	}
	if status.Data.History.SharedChats != len(wantChats) {
		t.Fatalf("status reports %d shared chats, want %d", status.Data.History.SharedChats, len(wantChats))
	}
	if status.Data.History.PendingMigr {
		t.Fatal("a finished migration must not be reported as pending")
	}

	// Running enable again changes nothing.
	tree := hashTree(t, filepath.Join(e.home, "shared"))
	registry := e.registryHash()
	e.mustRun("history", "enable", "--yes")
	if after := hashTree(t, filepath.Join(e.home, "shared")); !sameTree(tree, after) {
		t.Fatal("a second history enable rewrote the shared store")
	}
	if after := e.registryHash(); after != registry {
		t.Fatal("a second history enable rewrote accounts.json")
	}
}

// profileDir returns the config dir accounts.json records for an alias.
func (e *env) profileDir(alias string) string {
	e.t.Helper()
	data, err := os.ReadFile(filepath.Join(e.home, "accounts.json"))
	if err != nil {
		e.t.Fatalf("reading accounts.json: %v", err)
	}
	var state struct {
		Accounts []struct {
			Alias     string `json:"alias"`
			ConfigDir string `json:"config_dir"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		e.t.Fatalf("parsing accounts.json: %v", err)
	}
	for _, acc := range state.Accounts {
		if acc.Alias == alias {
			return acc.ConfigDir
		}
	}
	e.t.Fatalf("no account with alias %q", alias)
	return ""
}

// keysByAlias maps each account alias to its registry key.
func (e *env) keysByAlias() map[string]string {
	e.t.Helper()
	data, err := os.ReadFile(filepath.Join(e.home, "accounts.json"))
	if err != nil {
		e.t.Fatalf("reading accounts.json: %v", err)
	}
	var state struct {
		Accounts []struct {
			Key   string `json:"key"`
			Alias string `json:"alias"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		e.t.Fatalf("parsing accounts.json: %v", err)
	}
	out := map[string]string{}
	for _, acc := range state.Accounts {
		out[acc.Alias] = acc.Key
	}
	return out
}

// J7: account B resumes account A's chat, which starts a fresh trace and records
// B as the chat's owner.
func TestJ7_ResumeAcrossAccounts(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.mustRun("history", "enable", "--yes")

	if out, err := e.runAs("a", "user-a", "hello"); err != nil {
		t.Fatalf("run -a a: %v\n%s", err, out)
	}
	chats := e.chats(filepath.Join(e.root, "profiles", "user-a"))
	if len(chats) != 1 {
		t.Fatalf("expected 1 chat after the first run, got %v", chats)
	}
	chatID := chats[0]
	if trace := traceOf(t, filepath.Join(e.home, "shared")); trace == "" {
		t.Fatal("the new chat should carry account A's trace session id")
	}

	reportsBefore := len(e.reports())
	out, err := e.runAs("b", "user-b", "--continue", chatID)
	if err != nil {
		t.Fatalf("run -a b --continue: %v\n%s", err, out)
	}

	reports := e.reports()
	if len(reports) != reportsBefore+1 {
		t.Fatalf("expected one new report, got %d (was %d)", len(reports), reportsBefore)
	}
	report := e.lastReport()
	if report.UserID != "user-b" {
		t.Fatalf("the run should use account B, got %q", report.UserID)
	}
	if report.ChatID != chatID {
		t.Fatalf("report chat id = %q, want %q", report.ChatID, chatID)
	}
	if report.TraceSessionID == nil {
		t.Fatal("a --continue report must carry a trace session id field")
	}
	if *report.TraceSessionID != "" {
		t.Fatalf("resuming another account's chat must start a fresh trace, got %q", *report.TraceSessionID)
	}

	// B is now the chat's owner.
	var owners map[string]struct {
		LastAccountKey string `json:"last_account_key"`
	}
	data, err := os.ReadFile(filepath.Join(e.home, "shared", "owners.json"))
	if err != nil {
		t.Fatalf("reading owners.json: %v", err)
	}
	if err := json.Unmarshal(data, &owners); err != nil {
		t.Fatalf("parsing owners.json: %v", err)
	}
	if got, want := owners[chatID].LastAccountKey, e.keysByAlias()["b"]; got != want {
		t.Fatalf("owners[%s] = %q, want %q", chatID, got, want)
	}

	// The trace id A started is gone from the shared run-state.json.
	if trace := traceOf(t, filepath.Join(e.home, "shared")); trace != "" {
		t.Fatalf("the shared run-state.json still holds a trace session id: %q", trace)
	}

	// Both accounts see the resumed chat, with B's message appended.
	for _, user := range []string{"user-a", "user-b"} {
		if got := e.chats(filepath.Join(e.root, "profiles", user)); !contains(got, chatID) {
			t.Fatalf("%s does not see chat %s: %v", user, chatID, got)
		}
	}
}

// J8: two accounts running at the same time in shared mode both land in the one
// store, and neither touches the registry.
func TestJ8_ParallelRunsInSharedMode(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.mustRun("history", "enable", "--yes")

	before := e.registryHash()
	t.Setenv("FAKE_SLEEP_MS", "1500")

	type result struct {
		out string
		err error
	}
	results := make([]result, 2)
	var wg sync.WaitGroup
	for i, user := range []string{"user-a", "user-b"} {
		wg.Add(1)
		go func(i int, user string) {
			defer wg.Done()
			results[i].out, results[i].err = e.runAs(user[len("user-"):], user, "parallel "+user)
		}(i, user)
	}
	wg.Wait()
	for i, res := range results {
		if res.err != nil {
			t.Fatalf("parallel run %d failed: %v\n%s", i, res.err, res.out)
		}
	}

	shared := filepath.Join(e.home, "shared")
	chats := e.chats(shared)
	if len(chats) != 2 {
		t.Fatalf("expected 2 chats in the shared store, got %v", chats)
	}

	// Every view of the store sees both chats.
	for name, dir := range map[string]string{
		"profile a": filepath.Join(e.root, "profiles", "user-a"),
		"profile b": filepath.Join(e.root, "profiles", "user-b"),
		"live":      e.live,
	} {
		if got := e.chats(dir); !equalSlices(got, chats) {
			t.Fatalf("%s sees %v, want %v", name, got, chats)
		}
	}

	// Prompt history kept an entry from each session.
	entries := readHistory(t, filepath.Join(shared, "message-history.json"))
	for _, id := range chats {
		if !contains(entries, id) {
			t.Fatalf("message-history is missing chat %s: %v", id, entries)
		}
	}

	if after := e.registryHash(); after != before {
		t.Fatal("parallel shared runs rewrote accounts.json")
	}
}

// J9: an account added after shared history is on immediately sees and can
// resume the existing chats.
func TestJ9_NewAccountInheritsHistory(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.mustRun("history", "enable", "--yes")

	if out, err := e.runAs("a", "user-a", "hello"); err != nil {
		t.Fatalf("run -a a: %v\n%s", err, out)
	}
	chats := e.chats(filepath.Join(e.root, "profiles", "user-a"))
	if len(chats) != 1 {
		t.Fatalf("expected 1 chat, got %v", chats)
	}
	chatID := chats[0]

	t.Setenv("FAKE_USER_ID", "user-new")
	t.Setenv("FAKE_EMAIL", "new@test.com")
	e.mustRun("login", "--alias", "c")

	profile := e.profileDir("c")
	if !e.isLink(filepath.Join(profile, "projects")) {
		t.Fatal("a new account must be linked into the shared store")
	}
	if got := e.chats(profile); !contains(got, chatID) {
		t.Fatalf("the new account sees %v, want chat %s", got, chatID)
	}

	out, err := e.runAs("c", "user-new", "--continue", chatID)
	if err != nil {
		t.Fatalf("run -a c --continue: %v\n%s", err, out)
	}
	report := e.lastReport()
	if report.ChatID != chatID {
		t.Fatalf("report chat id = %q, want %q", report.ChatID, chatID)
	}
	if report.TraceSessionID == nil || *report.TraceSessionID != "" {
		t.Fatalf("a new account must resume with a fresh trace, got %+v", report.TraceSessionID)
	}
}

// J10: disabling shared history gives every profile a real, complete copy of
// the store and leaves the registry schema untouched.
func TestJ10_DisableRollsBack(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.mustRun("history", "enable", "--yes")
	for _, user := range []string{"user-a", "user-b"} {
		if out, err := e.runAs(user[len("user-"):], user, "hello from "+user); err != nil {
			t.Fatalf("run -a %s: %v\n%s", user, err, out)
		}
	}

	shared := filepath.Join(e.home, "shared")
	before := hashTree(t, filepath.Join(shared, "projects"))
	if len(before) == 0 {
		t.Fatal("expected chats in the shared store before disabling")
	}
	registry := e.registryHash()
	chats := e.chats(shared)

	e.mustRun("history", "disable", "--yes")

	for _, alias := range []string{"a", "b"} {
		dir := e.profileDir(alias)
		if e.isLink(filepath.Join(dir, "projects")) {
			t.Fatalf("%s: projects/ is still a link after disable", alias)
		}
		if got := hashTree(t, filepath.Join(dir, "projects")); !sameTree(before, got) {
			t.Fatalf("%s does not hold a byte-identical copy of the shared store", alias)
		}
		if got := e.chats(dir); !equalSlices(got, chats) {
			t.Fatalf("%s sees %v, want %v", alias, got, chats)
		}
	}

	// The registry itself is untouched by history changes.
	if after := e.registryHash(); after != registry {
		t.Fatal("history disable rewrote accounts.json")
	}
	data, err := os.ReadFile(filepath.Join(e.home, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Version  int `json:"version"`
		Accounts []struct {
			Key       string `json:"key"`
			UserID    string `json:"user_id"`
			Email     string `json:"email"`
			ConfigDir string `json:"config_dir"`
		} `json:"accounts"`
		Active string `json:"active"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("accounts.json is unreadable: %v", err)
	}
	if state.Version != 1 || len(state.Accounts) != 2 || state.Active == "" {
		t.Fatalf("unexpected registry shape after disable: %+v", state)
	}

	// status reports off.
	var status struct {
		Data struct {
			History struct {
				Mode           string `json:"mode"`
				LinkedProfiles int    `json:"linked_profiles"`
			} `json:"history"`
		} `json:"data"`
	}
	out := e.mustRun("history", "status", "--json")
	if err := json.Unmarshal([]byte(out), &status); err != nil {
		t.Fatalf("history status --json is not JSON: %v\n%s", err, out)
	}
	if status.Data.History.Mode != "off" {
		t.Fatalf("mode after disable = %q, want off", status.Data.History.Mode)
	}
	if status.Data.History.LinkedProfiles != 0 {
		t.Fatalf("still %d linked profiles after disable", status.Data.History.LinkedProfiles)
	}
}

// J11: sync mode keeps real directories per profile, propagates chats on the
// next run, and resolves conflicting copies by keeping the newest one.
func TestJ11_SyncMode(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.mustRun("history", "enable", "--yes", "--mode", "sync")

	profileA := e.profileDir("a")
	profileB := e.profileDir("b")
	for alias, dir := range map[string]string{"a": profileA, "b": profileB} {
		if e.isLink(filepath.Join(dir, "projects")) {
			t.Fatalf("sync mode must not link %s's projects/", alias)
		}
	}
	var status struct {
		Data struct {
			History struct {
				Mode string `json:"mode"`
			} `json:"history"`
		} `json:"data"`
	}
	if out := e.mustRun("history", "status", "--json"); json.Unmarshal([]byte(out), &status) != nil || status.Data.History.Mode != "sync" {
		t.Fatalf("status should report sync mode:\n%s", out)
	}

	if out, err := e.runAs("a", "user-a", "hello from a"); err != nil {
		t.Fatalf("run -a a: %v\n%s", err, out)
	}
	chats := e.chats(profileA)
	if len(chats) != 1 {
		t.Fatalf("expected 1 chat, got %v", chats)
	}
	chatID := chats[0]
	if got := e.chats(filepath.Join(e.home, "shared")); !contains(got, chatID) {
		t.Fatalf("the shared store is missing chat %s: %v", chatID, got)
	}

	// B picks the chat up on its next run and resumes it with a fresh trace.
	out, err := e.runAs("b", "user-b", "--continue", chatID)
	if err != nil {
		t.Fatalf("run -a b --continue: %v\n%s", err, out)
	}
	if !contains(e.chats(profileB), chatID) {
		t.Fatalf("b did not sync chat %s in: %v", chatID, e.chats(profileB))
	}
	report := e.lastReport()
	if report.ChatID != chatID {
		t.Fatalf("report chat id = %q, want %q", report.ChatID, chatID)
	}
	if report.TraceSessionID == nil || *report.TraceSessionID != "" {
		t.Fatalf("resuming another account's chat must start a fresh trace, got %+v", report.TraceSessionID)
	}
	if got, want := ownersOf(t, e.home)[chatID], e.keysByAlias()["b"]; got != want {
		t.Fatalf("owners[%s] = %q, want %q", chatID, got, want)
	}

	// Same chat changed in both profiles: the newest copy wins, the other one is
	// parked under shared/conflicts so nothing is lost.
	appendMessage(t, filepath.Join(profileA, "projects"), chatID, "from a")
	old := time.Now().Add(-2 * time.Hour)
	touchChat(t, filepath.Join(profileA, "projects"), chatID, old)
	appendMessage(t, filepath.Join(profileB, "projects"), chatID, "from b")

	e.mustRun("history", "sync")

	store := filepath.Join(e.home, "shared", "projects")
	if got := messagesOf(t, store, chatID); !contains(got, "from b") || contains(got, "from a") {
		t.Fatalf("the newest copy should win, store has %v", got)
	}
	// The losing copy becomes a fork chat in the store (visible in /history)
	// and is indexed in shared/conflicts.json.
	var index map[string]struct {
		From    string `json:"from"`
		Project string `json:"project"`
	}
	data, err := os.ReadFile(filepath.Join(e.home, "shared", "conflicts.json"))
	if err != nil || json.Unmarshal(data, &index) != nil || len(index) != 1 {
		t.Fatalf("conflicts.json must index one fork, got %s (%v)", data, err)
	}
	for forkID, c := range index {
		if c.From != chatID {
			t.Fatalf("fork %s points at %q, want %q", forkID, c.From, chatID)
		}
		if !contains(e.chats(filepath.Join(e.home, "shared")), forkID) {
			t.Fatalf("fork %s is not a chat in the store: %v", forkID, e.chats(filepath.Join(e.home, "shared")))
		}
		if got := messagesOf(t, store, forkID); !contains(got, "from a") {
			t.Fatalf("the fork should hold the losing version, got %v", got)
		}
	}
	if _, err := os.Stat(filepath.Join(e.home, "shared", "conflicts")); !os.IsNotExist(err) {
		t.Fatalf("no legacy shared/conflicts/ dir expected (err=%v)", err)
	}
}

// J11 fallback: when the platform cannot link, enable quietly switches to sync
// mode and still shares every chat.
func TestJ11_FallbackWhenLinksUnavailable(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")

	// The fake chat was created before enabling, so there is history to adopt.
	if out, err := e.runAs("a", "user-a", "hello"); err != nil {
		t.Fatalf("run -a a: %v\n%s", err, out)
	}
	t.Setenv("FREEBUFF_AUTH_TEST_NO_LINKS", "1")
	out := e.mustRun("history", "enable", "--yes")
	if !strings.Contains(out, "links unavailable") {
		t.Fatalf("enable should report the fallback:\n%s", out)
	}

	var status struct {
		Data struct {
			History struct {
				Mode        string `json:"mode"`
				SharedChats int    `json:"shared_chats"`
			} `json:"history"`
		} `json:"data"`
	}
	if got := e.mustRun("history", "status", "--json"); json.Unmarshal([]byte(got), &status) != nil || status.Data.History.Mode != "sync" {
		t.Fatalf("expected sync mode after the fallback:\n%s", got)
	}
	for _, alias := range []string{"a", "b"} {
		if e.isLink(filepath.Join(e.profileDir(alias), "projects")) {
			t.Fatalf("%s must not be linked after the fallback", alias)
		}
		if len(e.chats(e.profileDir(alias))) != 1 {
			t.Fatalf("%s does not hold the adopted chat", alias)
		}
	}
}

// J12: shared history never touches credentials, and live sessions block both
// removal and migration.
func TestJ12_SecurityBoundaries(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.mustRun("history", "enable", "--yes")
	if out, err := e.runAs("a", "user-a", "hello"); err != nil {
		t.Fatalf("run -a a: %v\n%s", err, out)
	}

	secretFiles := func() map[string]string {
		out := map[string]string{}
		for _, alias := range []string{"a", "b"} {
			for _, name := range []string{"credentials.json", "device-key.json"} {
				path := filepath.Join(e.profileDir(alias), name)
				if _, err := os.Stat(path); err != nil {
					continue
				}
				out[alias+"/"+name] = hashFile(t, path)
			}
		}
		return out
	}

	before := secretFiles()
	if len(before) == 0 {
		t.Fatal("expected at least one credentials.json to compare")
	}
	e.mustRun("history", "disable", "--yes")
	e.mustRun("history", "enable", "--yes")
	if after := secretFiles(); !sameTree(before, after) {
		t.Fatalf("shared history changed account secrets:\nbefore %v\nafter  %v", before, after)
	}

	// A live session blocks remove and history enable.
	t.Setenv("FAKE_SLEEP_MS", "4000")
	cmd := e.cmd("run", "-a", "a", "--", "still running")
	cmd.Env = append(os.Environ(), "FAKE_USER_ID=user-a")
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the run: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(e.mustRun("--json", "sessions"), `"pid"`) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(e.mustRun("--json", "sessions"), `"pid"`) {
		t.Fatal("the session never showed up in sessions")
	}

	out, err := e.run("remove", "a", "--yes")
	if code := exitCode(err); code != 6 {
		t.Fatalf("remove of a running account should exit 6, got %d\n%s", code, out)
	}
	if !strings.Contains(out, "running") {
		t.Fatalf("expected a running-session refusal, got %q", out)
	}

	out, err = e.run("history", "enable", "--yes")
	if err == nil {
		t.Fatalf("history enable should refuse while a session runs:\n%s", out)
	}
	if !strings.Contains(out, "running") {
		t.Fatalf("expected a running-session refusal, got %q", out)
	}

	if err := cmd.Wait(); err != nil {
		t.Fatalf("the background run failed: %v", err)
	}
}

// J13: a migration killed at any step can be finished by running it again,
// without losing a chat or leaving a broken link behind.
func TestJ13_CrashDuringMigration(t *testing.T) {
	enableSteps := []string{"adopt:0", "adopt:1", "adopt:2", "message-history", "link:0", "link:1", "link:2", "before-config"}
	disableSteps := []string{"unlink:0", "unlink:1", "unlink:2", "before-config"}

	for _, step := range enableSteps {
		t.Run("enable/"+step, func(t *testing.T) {
			e := newEnv(t)
			e.addProfile("user-a", "a")
			e.addProfile("user-b", "b")
			e.seedChats(t)

			t.Setenv("FREEBUFF_AUTH_TEST_CRASH_AT", step)
			if out, err := e.run("history", "enable", "--yes"); exitCode(err) != 99 {
				t.Fatalf("expected the injected crash (99), got %v\n%s", err, out)
			}
			if err := os.Unsetenv("FREEBUFF_AUTH_TEST_CRASH_AT"); err != nil {
				t.Fatal(err)
			}

			e.mustRun("history", "enable", "--yes")
			e.assertMigrated(t)
		})
	}

	for _, step := range disableSteps {
		t.Run("disable/"+step, func(t *testing.T) {
			e := newEnv(t)
			e.addProfile("user-a", "a")
			e.addProfile("user-b", "b")
			e.seedChats(t)
			e.mustRun("history", "enable", "--yes")
			chats := len(e.chats(filepath.Join(e.home, "shared")))

			t.Setenv("FREEBUFF_AUTH_TEST_CRASH_AT", step)
			if out, err := e.run("history", "disable", "--yes"); exitCode(err) != 99 {
				t.Fatalf("expected the injected crash (99), got %v\n%s", err, out)
			}
			if err := os.Unsetenv("FREEBUFF_AUTH_TEST_CRASH_AT"); err != nil {
				t.Fatal(err)
			}

			e.mustRun("history", "disable", "--yes")
			for _, alias := range []string{"a", "b"} {
				dir := e.profileDir(alias)
				if e.isLink(filepath.Join(dir, "projects")) {
					t.Fatalf("%s is still linked after the resumed disable", alias)
				}
				if got := len(e.chats(dir)); got != chats {
					t.Fatalf("%s holds %d chats after disable, want %d", alias, got, chats)
				}
			}
			if n := e.doctorProblems(t); n != 0 {
				t.Fatalf("doctor reports %d problem(s) after the resumed disable", n)
			}
		})
	}
}

// seedChats creates one chat per account through the fake so the files match
// what Freebuff really writes.
func (e *env) seedChats(t *testing.T) {
	t.Helper()
	for _, user := range []string{"user-a", "user-b"} {
		if out, err := e.runAs(user[len("user-"):], user, "hello from "+user); err != nil {
			t.Fatalf("run -a %s: %v\n%s", user, err, out)
		}
	}
}

// assertMigrated checks the invariants a finished enable must satisfy.
func (e *env) assertMigrated(t *testing.T) {
	t.Helper()
	var want []string
	for _, alias := range []string{"a", "b"} {
		want = append(want, e.chats(e.profileDir(alias))...)
	}
	want = sortedUnique(want...)
	if len(want) != 2 {
		t.Fatalf("expected 2 chats across the profiles, got %v", want)
	}

	for _, alias := range []string{"a", "b"} {
		path := filepath.Join(e.profileDir(alias), "projects")
		if !e.isLink(path) {
			t.Fatalf("%s is not linked after the resumed enable", alias)
		}
	}
	if extra := sortedUnique(e.chats(filepath.Join(e.home, "shared"))...); !equalSlices(extra, want) {
		t.Fatalf("shared store holds %v, want %v", extra, want)
	}

	if n := e.doctorProblems(t); n != 0 {
		t.Fatalf("doctor reports %d problem(s) after the resumed enable", n)
	}
}

// doctorProblems counts the problems `history doctor --json` reports.
func (e *env) doctorProblems(t *testing.T) int {
	t.Helper()
	out := e.mustRun("history", "doctor", "--json")
	var doc struct {
		Data struct {
			Problems []struct {
				Kind string `json:"kind"`
			} `json:"problems"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("history doctor --json is not JSON: %v\n%s", err, out)
	}
	for _, p := range doc.Data.Problems {
		t.Logf("doctor problem: %s", p.Kind)
	}
	return len(doc.Data.Problems)
}

// J15: balances are cached, a dead endpoint falls back to the cache with a `*`
// marker, --no-credits never calls out, and refresh failures exit 5.
func TestJ15_CacheAndOffline(t *testing.T) {
	e := newEnv(t)
	srv := fakeapi.New()
	t.Cleanup(srv.Close)
	t.Setenv("FREEBUFF_AUTH_API_URL", srv.URL())
	e.addProfile("user-42", "rich")
	srv.SetBalance("fake-token-user-42", 42)

	out := e.mustRun("list")
	if row := tableRow(out, "rich"); !strings.Contains(" "+row+" ", " 42 ") || !strings.Contains(" "+row+" ", " 8:24 ") {
		t.Fatalf("expected fresh 42 and 8:24, got %q", row)
	}
	requests := len(srv.Requests())
	if requests == 0 {
		t.Fatal("list should have asked the API for the balance")
	}

	// --no-credits must not make a request at all.
	e.mustRun("list", "--no-credits")
	if after := len(srv.Requests()); after != requests {
		t.Fatalf("--no-credits made %d request(s)", after-requests)
	}

	srv.Close()

	// Age the cached entries past the TTL so the next list has to fall back.
	ageCreditsCache(t, e.home)

	out = e.mustRun("list")
	for _, want := range []string{"42*", "8:24*"} {
		row := tableRow(out, "rich")
		if !strings.Contains(" "+row+" ", " "+want+" ") {
			t.Fatalf("offline list should show the cached %q: %q", want, row)
		}
	}

	// Cached data is enough for --no-credits too, with no network access.
	out = e.mustRun("list", "--no-credits")
	if !strings.Contains(tableRow(out, "rich"), "42") {
		t.Fatalf("--no-credits should still show the cached balance: %q", tableRow(out, "rich"))
	}

	// A cached value lets credits succeed offline; it is shown with a marker.
	out = e.mustRun("credits", "--all")
	if !strings.Contains(out, "cached value") {
		t.Fatalf("credits offline should fall back to the cache:\n%s", out)
	}

	// With nothing cached, a dead endpoint is a network failure (exit 5).
	if err := os.Remove(filepath.Join(e.home, "cache", "credits.json")); err != nil {
		t.Fatal(err)
	}
	out, err := e.run("credits", "--all")
	if code := exitCode(err); code != 5 {
		t.Fatalf("credits --all with no cache and the API down should exit 5, got %d\n%s", code, out)
	}
}

// C1: when the session endpoint is missing, the balance comes from the usage
// fallback and the token never appears in a URL.
func TestC1_UsageFallback(t *testing.T) {
	e := newEnv(t)
	srv := fakeapi.New()
	t.Cleanup(srv.Close)
	srv.SetMode(fakeapi.ModeSession404)
	srv.SetBalance("fake-token-user-42", 33)
	t.Setenv("FREEBUFF_AUTH_API_URL", srv.URL())
	e.addProfile("user-42", "rich")

	out := e.mustRun("credits", "rich")
	if !strings.Contains(out, "33") {
		t.Fatalf("expected the usage fallback balance:\n%s", out)
	}

	for _, req := range srv.Requests() {
		if strings.Contains(req.Path, "fake-token") || strings.Contains(req.Query, "fake-token") {
			t.Fatal("the token leaked into the request URL")
		}
	}

	// --source session must not fall back. Drop the cache so the failure is
	// visible instead of being covered by a stale value.
	if err := os.Remove(filepath.Join(e.home, "cache", "credits.json")); err != nil {
		t.Fatal(err)
	}
	out, err := e.run("credits", "rich", "--source", "session")
	if code := exitCode(err); code != 5 {
		t.Fatalf("--source session on a 404 endpoint should exit 5, got %d\n%s", code, out)
	}

	// --source usage works even when the session endpoint would have answered.
	srv.SetMode(fakeapi.ModeNormal)
	out = e.mustRun("credits", "rich", "--source=usage", "--refresh")
	if !strings.Contains(out, "33") {
		t.Fatalf("--source usage should read the usage endpoint:\n%s", out)
	}
}

// ageCreditsCache rewrites each cached snapshot's fetchedAt into the past, so
// the balance cache counts as stale without waiting out the TTL.
func ageCreditsCache(t *testing.T, home string) {
	t.Helper()
	path := filepath.Join(home, "cache", "credits.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the credits cache: %v", err)
	}
	var file struct {
		Accounts map[string]struct {
			Snapshot map[string]any `json:"snapshot"`
			Status   string         `json:"status"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parsing the credits cache: %v", err)
	}
	if len(file.Accounts) == 0 {
		t.Fatal("no cached balances to age")
	}
	old := time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339Nano)
	for key, entry := range file.Accounts {
		if entry.Snapshot != nil {
			entry.Snapshot["fetched_at"] = old
		}
		file.Accounts[key] = entry
	}
	writeJSONFile(t, path, file)
}

// C2b: a bare --continue in shared mode is resolved to a real chat id, so the
// busy-chat guard can refuse a chat another session is holding.
func TestC2b_BareContinueRefusesBusyChat(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.mustRun("history", "enable", "--yes")

	if out, err := e.runAs("a", "user-a", "start the chat"); err != nil {
		t.Fatalf("run -a a: %v\n%s", err, out)
	}
	chats := e.chats(filepath.Join(e.home, "shared"))
	if len(chats) != 1 {
		t.Fatalf("expected 1 chat, got %v", chats)
	}
	chatID := chats[0]

	// A second session holds the chat for a while.
	t.Setenv("FAKE_SLEEP_MS", "4000")
	hold := e.cmd("run", "-a", "b", "--", "--continue", chatID)
	hold.Env = append(os.Environ(), "FAKE_USER_ID=user-b")
	if err := hold.Start(); err != nil {
		t.Fatalf("starting the holder: %v", err)
	}
	t.Cleanup(func() { _ = hold.Wait() })

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(e.mustRun("--json", "sessions"), chatID) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(e.mustRun("--json", "sessions"), chatID) {
		t.Fatal("the holding session never recorded the chat id")
	}

	out, err := e.runAs("a", "user-a", "--continue")
	if code := exitCode(err); code != 6 {
		t.Fatalf("a bare --continue on a busy chat should exit 6, got %d\n%s", code, out)
	}
	if !strings.Contains(out, chatID) || !strings.Contains(out, "--force") {
		t.Fatalf("the refusal should name the chat and suggest --force:\n%s", out)
	}

	if err := hold.Wait(); err != nil {
		t.Fatalf("the holding run failed: %v", err)
	}
}

func ownersOf(t *testing.T, home string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "shared", "owners.json"))
	if err != nil {
		t.Fatalf("reading owners.json: %v", err)
	}
	var owners map[string]struct {
		LastAccountKey string `json:"last_account_key"`
	}
	if err := json.Unmarshal(data, &owners); err != nil {
		t.Fatalf("parsing owners.json: %v", err)
	}
	out := make(map[string]string, len(owners))
	for id, owner := range owners {
		out[id] = owner.LastAccountKey
	}
	return out
}

// appendMessage appends a user message to a chat's transcript.
func appendMessage(t *testing.T, projectsDir, chatID, content string) {
	t.Helper()
	path := filepath.Join(chatPath(t, projectsDir, chatID), "chat-messages.json")
	var messages []map[string]string
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	if err := json.Unmarshal(data, &messages); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	messages = append(messages, map[string]string{"role": "user", "content": content})
	writeJSONFile(t, path, messages)
}

func messagesOf(t *testing.T, projectsDir, chatID string) []string {
	t.Helper()
	return messagesAt(t, chatPath(t, projectsDir, chatID))
}

// messagesAt reads the transcript contents of one chat directory.
func messagesAt(t *testing.T, chatDir string) []string {
	t.Helper()
	path := filepath.Join(chatDir, "chat-messages.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	var messages []struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(data, &messages); err != nil {
		t.Fatalf("parsing %s: %v", path, err)
	}
	out := make([]string, len(messages))
	for i, m := range messages {
		out[i] = m.Content
	}
	return out
}

// touchChat gives a chat's files a fixed mtime so "newest wins" is unambiguous.
func touchChat(t *testing.T, projectsDir, chatID string, at time.Time) {
	t.Helper()
	dir := chatPath(t, projectsDir, chatID)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := os.Chtimes(filepath.Join(dir, entry.Name()), at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// chatPath resolves projects/*/chats/<id> and fails if it is missing.
func chatPath(t *testing.T, projectsDir, chatID string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(projectsDir, "*", "chats", chatID))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("expected exactly 1 chat %s under %s, got %v", chatID, projectsDir, matches)
	}
	return matches[0]
}

// traceOf returns the trace session id stored in the single project's chat.
func traceOf(t *testing.T, dir string) string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "projects", "*", "chats", "*", "run-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 {
		t.Fatalf("expected exactly 1 run-state.json under %s, got %v", dir, paths)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("parsing %s: %v", paths[0], err)
	}
	raw, ok := state["traceSessionId"]
	if !ok {
		return ""
	}
	var trace string
	if err := json.Unmarshal(raw, &trace); err != nil {
		t.Fatalf("parsing traceSessionId: %v", err)
	}
	return trace
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func equalSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for path, sum := range a {
		if b[path] != sum {
			return false
		}
	}
	return true
}
