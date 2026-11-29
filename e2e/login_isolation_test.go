package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
