package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The bug (found 2026-11-29 on a real machine): `login` created the new
// profile as a copy of the live one, credentials and keychain token included,
// so every account logged in afterwards signed in as whoever was live, and all
// "accounts" spent one balance.
func TestLogin_StartsFromAnEmptyProfile(t *testing.T) {
	e := newEnv(t)
	writeJSONFile(t, filepath.Join(e.live, "credentials.json"), map[string]any{"default": map[string]any{
		"id": "user-live", "email": "live@test.com", "fingerprintId": "fp-live", "fingerprintHash": "fh-live", "authToken": "token-of-live",
	}})

	before := e.reportPIDs()
	t.Setenv("FAKE_USER_ID", "user-2")
	t.Setenv("FAKE_EMAIL", "two@test.com")
	e.mustRun("login", "--alias", "two")
	var login report
	for _, r := range e.newReports(before) {
		login = r
	}
	if len(login.Args) == 0 || login.Args[0] != "login" || login.HadCredentials {
		t.Fatalf("freebuff login must start in an empty profile, report = %+v", login)
	}
	if strings.Contains(readFile(t, filepath.Join(login.ConfigDir, "credentials.json")), "token-of-live") {
		t.Fatal("the live token leaked into the new account")
	}
	if out := e.mustRun("doctor", "--no-network"); !strings.Contains(out, "every account has its own login") {
		t.Fatalf("doctor:\n%s", out)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// shareLogin makes account b's profile hold account a's token, the state the
// bug left behind.
func (e *env) shareLogin(fromUser, toUser string) {
	e.t.Helper()
	path := filepath.Join(e.root, "profiles", toUser, "credentials.json")
	var creds map[string]map[string]any
	if err := json.Unmarshal([]byte(readFile(e.t, path)), &creds); err != nil {
		e.t.Fatal(err)
	}
	creds["default"]["authToken"] = "fake-token-" + fromUser
	writeJSONFile(e.t, path, creds)
}

func TestRelogin_FixesAccountsThatShareOneLogin(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.addProfile("user-c", "c")
	e.shareLogin("user-a", "user-b")

	out := e.mustRun("list", "--no-credits")
	if !strings.Contains(out, "Accounts #1, #2 use the same login") || !strings.Contains(out, "freebuff-auth relogin 2") {
		t.Fatalf("list must flag the shared login:\n%s", out)
	}
	if out, _ := e.run("doctor", "--no-network"); !strings.Contains(out, "share one login") {
		t.Fatalf("doctor must flag the shared login:\n%s", out)
	}
	var cj struct {
		Data struct {
			Accounts []struct {
				Email  string `json:"email"`
				Shares []int  `json:"shares_login_with"`
			} `json:"accounts"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(e.mustRun("--json", "credits", "--all", "--cached")), &cj); err != nil {
		t.Fatal(err)
	}
	if len(cj.Data.Accounts) != 3 || len(cj.Data.Accounts[1].Shares) != 1 || cj.Data.Accounts[1].Shares[0] != 1 || len(cj.Data.Accounts[2].Shares) != 0 {
		t.Fatalf("credits --json shares_login_with = %+v", cj.Data.Accounts)
	}
	if out, _ := e.runWith("user-a", nil, "run", "-a", "b", "--no-credits"); !strings.Contains(out, "shares its login with #1") {
		t.Fatalf("run must warn before starting a shared login:\n%s", out)
	}

	// Logging in as the wrong account changes nothing.
	out, err := e.runWith("user-x", []string{"FAKE_EMAIL=x@test.com"}, "relogin", "b")
	if err == nil || !strings.Contains(out, "logged in as x@test.com, but account #2") {
		t.Fatalf("relogin with the wrong account must fail:\n%s", out)
	}
	if !strings.Contains(e.mustRun("list", "--no-credits"), "use the same login") {
		t.Fatal("a failed relogin must put the previous login back")
	}

	out, err = e.runWith("user-b", []string{"FAKE_EMAIL=user-b@test.com"}, "relogin", "b")
	if err != nil || !strings.Contains(out, "Logged in again as") {
		t.Fatalf("relogin b: %v\n%s", err, out)
	}
	if out := e.mustRun("list", "--no-credits"); strings.Contains(out, "same login") {
		t.Fatalf("after relogin every account has its own login:\n%s", out)
	}
	if !strings.Contains(readFile(t, filepath.Join(e.root, "profiles", "user-b", "credentials.json")), "fake-token-user-b") {
		t.Fatal("relogin must leave b with its own token")
	}
}

// relogin refuses an account that has a running session; other accounts'
// sessions keep running untouched.
func TestRelogin_RefusesWhileThatAccountRuns(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	if out, err := e.runAs("a", "user-a", "start"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	holder := e.hold("a", "user-a", e.firstChat("user-a"))
	out, err := e.runWith("user-a", nil, "relogin", "a")
	if err == nil || !strings.Contains(out, "running Freebuff session") {
		t.Fatalf("relogin of a running account must be refused:\n%s", out)
	}
	if out, err := e.runWith("user-b", []string{"FAKE_EMAIL=user-b@test.com"}, "relogin", "b"); err != nil {
		t.Fatalf("relogin of another account must work while a runs: %v\n%s", err, out)
	}
	_ = holder.Wait()
}

// A login that fails leaves nothing behind, not even a token Freebuff saved
// before failing, and says how to go on.
func TestLogin_FailureLeavesNothingBehind(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	t.Setenv("FAKE_USER_ID", "user-new")
	t.Setenv("FAKE_EXIT", "1")
	out, err := e.run("login")
	if err == nil || !strings.Contains(out, "Nothing was saved; run freebuff-auth login again") {
		t.Fatalf("login must fail with a retry hint: %v\n%s", err, out)
	}
	entries, _ := os.ReadDir(filepath.Join(e.home, "profiles"))
	for _, en := range entries {
		if strings.HasPrefix(en.Name(), "login-") {
			t.Fatalf("failed login left %s behind", en.Name())
		}
	}
	if strings.Contains(e.mustRun("list", "--no-credits"), "user-new") {
		t.Fatal("a failed login must not register an account")
	}
}

func TestDoctor_ChecksAndFixes(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")

	out := e.mustRun("doctor", "--no-network")
	for _, want := range []string{"token-store", "save, read and delete work", "2 accounts signed in", "every account has its own login"} {
		if !strings.Contains(out, want) {
			t.Fatalf("healthy doctor lacks %q:\n%s", want, out)
		}
	}

	// A failed login from an old version: an empty folder, an hour old.
	stale := filepath.Join(e.home, "profiles", "login-old")
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	hour := time.Now().Add(-time.Hour)
	_ = os.Chtimes(stale, hour, hour)
	// A login still running elsewhere: empty and fresh, must be left alone.
	fresh := filepath.Join(e.home, "profiles", "login-now")
	_ = os.MkdirAll(fresh, 0o700)
	// A removed account's folder with a login: reported, never deleted.
	kept := filepath.Join(e.home, "profiles", "removed")
	_ = os.MkdirAll(kept, 0o700)
	writeJSONFile(t, filepath.Join(kept, "credentials.json"), map[string]any{"default": map[string]any{"id": "x"}})
	// An interrupted relogin of b.
	bDir := filepath.Join(e.root, "profiles", "user-b")
	if err := os.Rename(filepath.Join(bDir, "credentials.json"), filepath.Join(bDir, "credentials.json.relogin-backup")); err != nil {
		t.Fatal(err)
	}

	// A warning, not a failure: the other accounts still work.
	out = e.mustRun("doctor", "--no-network")
	for _, want := range []string{"#2 lost their login", "#2 has an interrupted relogin", "1 empty folder left by failed logins; run doctor --fix", "1 folder no account uses (1 still signed in)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor lacks %q:\n%s", want, out)
		}
	}

	out = e.mustRun("doctor", "--no-network", "--fix")
	for _, want := range []string{"put the previous login back", "removed 1 empty folder", "Everything looks healthy"} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor --fix lacks %q:\n%s", want, out)
		}
	}
	for dir, wantGone := range map[string]bool{stale: true, fresh: false, kept: false} {
		_, err := os.Stat(dir)
		if gone := os.IsNotExist(err); gone != wantGone {
			t.Fatalf("%s gone=%v, want %v", filepath.Base(dir), gone, wantGone)
		}
	}
}

// export then import on "another computer" (a fresh environment) brings the
// same account, with its own login.
func TestExport_ImportRoundTrip(t *testing.T) {
	out := filepath.Join(t.TempDir(), "moved")
	{
		e := newEnv(t)
		e.addProfile("user-a", "a")
		got := e.mustRun("export", "a", out)
		if !strings.Contains(got, "holds this account's login token") || !strings.Contains(got, "freebuff-auth import "+out) {
			t.Fatalf("export output:\n%s", got)
		}
		if again, err := e.run("export", "a", out); err == nil || !strings.Contains(again, "not empty") {
			t.Fatalf("a second export into the same folder must be refused:\n%s", again)
		}
	}
	e := newEnv(t)
	e.mustRun("import", out, "--alias", "moved")
	list := e.mustRun("list", "--no-credits")
	if !strings.Contains(list, "user-a@test.com") || strings.Contains(list, "same login") {
		t.Fatalf("imported account:\n%s", list)
	}
}

// export --chats carries the chats through import.
func TestExport_ChatsSurviveImport(t *testing.T) {
	out := filepath.Join(t.TempDir(), "moved")
	{
		e := newEnv(t)
		e.addProfile("user-a", "a")
		if o, err := e.runAs("a", "user-a", "first chat"); err != nil {
			t.Fatalf("%v\n%s", err, o)
		}
		if got := e.mustRun("export", "a", out, "--chats"); !strings.Contains(got, "1 chat") {
			t.Fatalf("export --chats:\n%s", got)
		}
	}
	e := newEnv(t)
	got := e.mustRun("--json", "import", out)
	var res struct {
		Data struct {
			Imported string `json:"imported"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(got), &res); err != nil || res.Data.Imported == "" {
		t.Fatalf("import --json: %v\n%s", err, got)
	}
	chats, _ := filepath.Glob(filepath.Join(res.Data.Imported, "projects", "*", "chats", "*", "chat-messages.json"))
	if len(chats) != 1 || !strings.Contains(readFile(t, chats[0]), "first chat") {
		t.Fatalf("the chat must arrive with the import, found %v", chats)
	}
}

// No path may register a second account holding a token another account
// already holds: the whole point of freebuff-auth is that accounts stay apart.
func TestSharedLogin_NeverRegistered(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")

	// import: an old folder (made by the buggy login) holding a's token.
	old := filepath.Join(t.TempDir(), "old-folder")
	_ = os.MkdirAll(old, 0o700)
	writeJSONFile(t, filepath.Join(old, "credentials.json"), map[string]any{"default": map[string]any{
		"id": "user-d", "email": "user-d@test.com", "fingerprintId": "fp", "fingerprintHash": "fh", "authToken": "fake-token-user-a",
	}})
	out, err := e.run("import", old)
	if err == nil || !strings.Contains(out, "same login as account #1") {
		t.Fatalf("import of a folder holding #1's login must be refused: %v\n%s", err, out)
	}

	// login: Freebuff hands back a token that account a already holds.
	e.shareLogin("user-x", "user-a")
	t.Setenv("FAKE_USER_ID", "user-x")
	out, err = e.run("login")
	if err == nil || !strings.Contains(out, "same login that account #1") {
		t.Fatalf("login returning #1's token must be refused: %v\n%s", err, out)
	}
	entries, _ := os.ReadDir(filepath.Join(e.home, "profiles"))
	for _, en := range entries {
		if strings.HasPrefix(en.Name(), "login-") {
			t.Fatalf("a refused login left %s behind", en.Name())
		}
	}

	// relogin: the new login of b would equal a's; b keeps its old one.
	e.shareLogin("user-b", "user-a")
	out, err = e.runWith("user-b", []string{"FAKE_EMAIL=user-b@test.com"}, "relogin", "b")
	if err == nil || !strings.Contains(out, "same login that account #1") {
		t.Fatalf("relogin returning #1's token must be refused: %v\n%s", err, out)
	}
	if !strings.Contains(readFile(t, filepath.Join(e.root, "profiles", "user-b", "credentials.json")), "fake-token-user-b") {
		t.Fatal("b must keep its previous login")
	}

	list := e.mustRun("list", "--no-credits")
	if strings.Contains(list, "user-d") || strings.Contains(list, "user-x") {
		t.Fatalf("nothing may be registered:\n%s", list)
	}
}
