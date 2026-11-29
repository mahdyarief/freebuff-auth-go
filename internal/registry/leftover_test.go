package registry

import (
	"os"
	"path/filepath"
	"testing"
)

func writeChat(t *testing.T, profileDir, project, chat string) {
	t.Helper()
	dir := filepath.Join(profileDir, "projects", project, "chats", chat)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "conversation.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func leftoverAt(t *testing.T, m *Manager, key string) Leftover {
	t.Helper()
	dir := filepath.Join(m.Root, "profiles", key)
	for _, lo := range m.Leftovers(State{}) {
		if lo.Dir == dir {
			return lo
		}
	}
	t.Fatalf("%s is not a leftover", key)
	return Leftover{}
}

func TestMeasureCountsOnlyUniqueChats(t *testing.T) {
	m := isolatedManager(t)
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	profiles := filepath.Join(m.Root, "profiles")
	onlyHere := filepath.Join(profiles, "only-here")
	inShared := filepath.Join(profiles, "in-shared")
	inOther := filepath.Join(profiles, "in-other")
	for _, d := range []string{onlyHere, inShared, inOther} {
		must(os.MkdirAll(d, 0o700))
	}
	writeChat(t, onlyHere, "proj", "2026-01-01T00-00-00.000Z")
	writeChat(t, onlyHere, "proj", "2026-01-02T00-00-00.000Z")
	writeChat(t, inShared, "proj", "2026-01-03T00-00-00.000Z")
	writeChat(t, filepath.Join(m.Root, "shared"), "proj", "2026-01-03T00-00-00.000Z")
	writeChat(t, inShared, "proj", "2026-01-04T00-00-00.000Z")
	writeChat(t, onlyHere, "proj", "2026-01-04T00-00-00.000Z")
	writeChat(t, inOther, "other", "2026-01-05T00-00-00.000Z")
	writeChat(t, onlyHere, "other", "2026-01-05T00-00-00.000Z")

	st, err := m.Measure(Leftover{Dir: onlyHere})
	must(err)
	if st.Chats != 2 {
		t.Fatalf("unique chats = %d, want 2", st.Chats)
	}
	st, err = m.Measure(Leftover{Dir: inShared})
	must(err)
	if st.Chats != 0 {
		t.Fatalf("chats of a fully-shared folder = %d, want 0", st.Chats)
	}
}

func TestMeasureRefusesNonProfileDirs(t *testing.T) {
	m := isolatedManager(t)
	for _, dir := range []string{m.Root, filepath.Join(m.Root, "profiles"), filepath.Join(m.Root, "profiles", "a", "b")} {
		if _, err := m.Measure(Leftover{Dir: dir}); err == nil {
			t.Fatalf("%s must be refused", dir)
		}
	}
	for _, dir := range []string{filepath.Join(m.Root, "profiles", "..", "shared"), filepath.Join(m.Root, "profiles", ".hidden")} {
		if _, err := m.Measure(Leftover{Dir: dir}); err == nil {
			t.Fatalf("%s must be refused", dir)
		}
	}
}

func TestDeleteLeftoverRemovesFolderLoginsAndKeepsBackup(t *testing.T) {
	m := isolatedManager(t)
	dir := filepath.Join(m.Root, "profiles", "removed-account")
	writeCreds(t, dir, "u9", "tok-u9")
	writeChat(t, dir, "proj", "2026-02-01T00-00-00.000Z")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cred := filepath.Join(dir, "credentials.json")
	if err := setKeychainToken(cred, "tok-u9"); err != nil {
		t.Fatal(err)
	}
	lo := leftoverAt(t, m, "removed-account")
	st, err := m.Measure(lo)
	if err != nil {
		t.Fatal(err)
	}
	if st.Chats != 1 || !st.Login {
		t.Fatalf("measure = %+v, want 1 chat and a login", st)
	}
	if err := m.DeleteLeftover(lo); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("the folder must be gone")
	}
	if _, ok := getKeychainToken(cred); ok {
		t.Fatal("the credential item must be gone")
	}
	backups, err := os.ReadDir(m.BackupsDir())
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %v, %v; want one", backups, err)
	}
	keep := filepath.Join(m.BackupsDir(), backups[0].Name())
	if _, err := os.Stat(filepath.Join(keep, "projects", "proj", "chats", "2026-02-01T00-00-00.000Z")); err != nil {
		t.Fatalf("the backup must keep the chat: %v", err)
	}
	if _, err := os.Stat(filepath.Join(keep, "credentials.json")); err != nil {
		t.Fatalf("the backup must keep the credentials: %v", err)
	}
}

func TestDeleteLeftoverRefusesUsedProfiles(t *testing.T) {
	m := isolatedManager(t)
	used := filepath.Join(m.Root, "profiles", "login-used")
	writeCreds(t, used, "u8", "t")
	if err := m.DeleteLeftover(Leftover{Dir: m.Root}); err == nil {
		t.Fatal("a folder outside profiles/ must be refused")
	}
	if err := m.DeleteLeftover(Leftover{Dir: m.Root}); err == nil {
		t.Fatal("the root must be refused")
	}
}
