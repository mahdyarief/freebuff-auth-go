// Package e2e drives the real freebuff-auth binary against the fake Freebuff
// CLI and the fake balance API, entirely inside temporary directories. It never
// touches the user's config, keychain or the real network.
package e2e

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
	"github.com/mahdyarief/freebuff-auth-go/internal/testutil/fakeapi"
)

var (
	binPath  string
	fakePath string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "freebuff-e2e-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "e2e: %v\n", err)
		os.Exit(1)
	}
	defer os.RemoveAll(dir)

	binPath = filepath.Join(dir, "freebuff-auth"+exeSuffix())
	fakePath = filepath.Join(dir, "fakefreebuff"+exeSuffix())

	for _, build := range []struct{ out, pkg string }{
		{binPath, "./cmd/freebuff-auth"},
		{fakePath, "./internal/testutil/fakefreebuff/cmd/fakefreebuff"},
	} {
		cmd := exec.Command("go", "build", "-o", build.out, build.pkg)
		cmd.Dir = ".."
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "e2e: building %s: %v: %s\n", build.pkg, err, out)
			os.Exit(1)
		}
	}

	os.Exit(m.Run())
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// env is one isolated freebuff-auth installation.
type env struct {
	t                        *testing.T
	root, home, live, report string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{
		t:      t,
		root:   root,
		home:   filepath.Join(root, "home"),
		live:   filepath.Join(root, "live"),
		report: filepath.Join(root, "reports"),
	}
	for _, dir := range []string{e.home, e.live, e.report} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("FREEBUFF_AUTH_HOME", e.home)
	t.Setenv("FREEBUFF_CONFIG_DIR", e.live)
	t.Setenv("FREEBUFF_AUTH_STORAGE", "file")
	t.Setenv("FREEBUFF_BIN", fakePath)
	t.Setenv("FAKE_REPORT_DIR", e.report)
	// Point the balance endpoint at a closed loopback port so no test can ever
	// reach codebuff.com; the balance test overrides this with fakeapi.
	t.Setenv("FREEBUFF_AUTH_API_URL", "http://127.0.0.1:1")
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	return e
}

func (e *env) cmd(args ...string) *exec.Cmd {
	cmd := exec.Command(binPath, args...)
	cmd.Dir = e.root
	return cmd
}

func (e *env) run(args ...string) (string, error) {
	out, err := e.cmd(args...).CombinedOutput()
	return string(out), err
}

func (e *env) mustRun(args ...string) string {
	e.t.Helper()
	out, err := e.run(args...)
	if err != nil {
		e.t.Fatalf("freebuff-auth %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// addProfile registers a synthetic profile without touching Freebuff.
func (e *env) addProfile(userID, alias string) {
	e.t.Helper()
	dir := filepath.Join(e.root, "profiles", userID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		e.t.Fatal(err)
	}
	creds := fmt.Sprintf(`{"default":{"id":%q,"email":%q,"fingerprintId":"fp-%s",`+
		`"fingerprintHash":"fh-%s","authToken":"fake-token-%s","tokenStore":"file"}}`,
		userID, userID+"@test.com", userID, userID, userID)
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(creds), 0o600); err != nil {
		e.t.Fatal(err)
	}
	e.register(dir, alias)
}

// register puts the profile in dir into the registry in place (there is no
// CLI command for that since 0.1.7; login and import create their own
// folders). It runs in-process against the sandboxed FREEBUFF_AUTH_HOME.
func (e *env) register(dir, alias string) {
	e.t.Helper()
	mgr, err := registry.FromEnv()
	if err != nil {
		e.t.Fatal(err)
	}
	prof, err := registry.ReadProfile(dir)
	if err != nil || prof == nil {
		e.t.Fatalf("reading %s: %v", dir, err)
	}
	if err := mgr.Edit(func(st *registry.State) error {
		_, err := registry.Register(st, *prof, dir, false, alias)
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) registryHash() string {
	e.t.Helper()
	data, err := os.ReadFile(filepath.Join(e.home, "accounts.json"))
	if err != nil {
		e.t.Fatalf("reading registry: %v", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (e *env) reports() []report {
	e.t.Helper()
	entries, err := os.ReadDir(e.report)
	if err != nil {
		e.t.Fatalf("reading reports: %v", err)
	}
	out := make([]report, 0, len(entries))
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(e.report, entry.Name()))
		if err != nil {
			continue
		}
		var r report
		if err := json.Unmarshal(data, &r); err != nil {
			continue
		}
		out = append(out, r)
	}
	return out
}

type report struct {
	PID            int      `json:"pid"`
	ConfigDir      string   `json:"config_dir"`
	UserID         string   `json:"user_id"`
	Args           []string `json:"args"`
	ExitCode       int      `json:"exit_code"`
	ChatID         string   `json:"chat_id"`
	HadCredentials bool     `json:"had_credentials"`
	TraceSessionID *string  `json:"trace_session_id"`
	DeviceKey      string   `json:"device_key"`
}

// J2: login through the fake Freebuff registers an isolated, active account.
func TestJ2_LoginAddsIsolatedAccount(t *testing.T) {
	e := newEnv(t)
	t.Setenv("FAKE_USER_ID", "user-login")
	t.Setenv("FAKE_EMAIL", "login@test.com")

	// Seed the registry so there is previous state worth backing up.
	e.addProfile("user-seed", "seed")

	e.mustRun("login", "--alias", "work")

	var state struct {
		Accounts []struct {
			Key       string `json:"key"`
			UserID    string `json:"user_id"`
			Alias     string `json:"alias"`
			ConfigDir string `json:"config_dir"`
		} `json:"accounts"`
		Active string `json:"active"`
	}
	data, err := os.ReadFile(filepath.Join(e.home, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Accounts) != 2 {
		t.Fatalf("expected 2 accounts, got %d", len(state.Accounts))
	}
	acc := state.Accounts[1]
	if acc.UserID != "user-login" || acc.Alias != "work" {
		t.Fatalf("unexpected account: %+v", acc)
	}
	if state.Active != acc.Key {
		t.Fatal("new account should become active")
	}
	if filepath.Dir(acc.ConfigDir) != filepath.Join(e.home, "profiles") {
		t.Fatalf("profile not isolated: %s", acc.ConfigDir)
	}

	// A backup of the registry must exist by now.
	backups, err := filepath.Glob(filepath.Join(e.home, "backups", "registry-*.json"))
	if err != nil || len(backups) == 0 {
		t.Fatalf("expected a registry backup, got %v (%v)", backups, err)
	}
}

// J3: rename shows the new name and refuses a colliding one.
func TestJ3_RenameAndCollision(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "work")
	e.addProfile("user-b", "home")

	e.mustRun("rename", "work", "kantor")
	out := e.mustRun("list")
	if !strings.Contains(out, "kantor") {
		t.Fatalf("renamed alias missing from list:\n%s", out)
	}

	out, err := e.run("rename", "home", "kantor")
	if err == nil {
		t.Fatal("expected a collision error")
	}
	if !strings.Contains(out, "collides") {
		t.Fatalf("expected collision message, got %q", out)
	}
	// A conflict has its own stable exit code (4).
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 4 {
		t.Fatalf("expected exit code 4, got %v", err)
	}
}

// J4/J5: two accounts run in parallel without touching global state, and a
// switch in the middle does not disturb the running sessions.
func TestJ4_J5_ParallelRunsAndSwitch(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-a", "a")
	e.addProfile("user-b", "b")
	e.addProfile("user-c", "c")

	t.Setenv("FAKE_SLEEP_MS", "1500")
	before := e.registryHash()

	var wg sync.WaitGroup
	outputs := make([]string, 2)
	errs := make([]error, 2)
	for i, query := range []string{"a", "b"} {
		wg.Add(1)
		go func(i int, query string) {
			defer wg.Done()
			outputs[i], errs[i] = e.run("run", "-a", query, "--", "hello")
		}(i, query)
	}

	// Wait until both sessions are visible.
	deadline := time.Now().Add(10 * time.Second)
	var sessions string
	for time.Now().Before(deadline) {
		sessions = e.mustRun("--json", "sessions")
		if strings.Count(sessions, `"pid"`) >= 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if strings.Count(sessions, `"pid"`) < 2 {
		t.Fatalf("expected 2 running sessions, got:\n%s", sessions)
	}

	// Switching while runs are in flight is allowed.
	e.mustRun("switch", "c")

	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("run %d failed: %v\n%s", i, err, outputs[i])
		}
	}

	// Each run used its own profile dir and its own identity.
	reports := e.reports()
	if len(reports) != 2 {
		t.Fatalf("expected 2 run reports, got %d", len(reports))
	}
	seen := map[string]bool{}
	for _, r := range reports {
		seen[r.ConfigDir] = true
	}
	if len(seen) != 2 {
		t.Fatalf("both runs used the same config dir: %+v", reports)
	}

	// -- each run presented a distinct device identity.
	devices := map[string]bool{}
	for _, r := range reports {
		if r.DeviceKey == "" {
			t.Fatalf("run used a profile with no device key: %+v", r)
		}
		devices[r.DeviceKey] = true
	}
	if len(devices) != 2 {
		t.Fatalf("run -a shared one device across accounts, keys=%v", devices)
	}

	// -- run -a must not change active/previous or the registry bytes.
	if after := e.registryHash(); after != before {
		t.Fatal("run -a and switch c mutated the registry; only switch should")
	}

	// And sessions are gone once the runs exit.
	if out := e.mustRun("sessions"); !strings.Contains(out, "No running sessions") {
		t.Fatalf("stale sessions left behind:\n%s", out)
	}
}

// J14/J16: the Bucks column reflects the API, and tokens never leak.
func TestJ14_J16_BucksColumnAndTokenSafety(t *testing.T) {
	e := newEnv(t)

	srv := fakeapi.New()
	defer srv.Close()
	t.Setenv("FREEBUFF_AUTH_API_URL", srv.URL())

	e.addProfile("user-42", "rich")
	e.addProfile("user-0", "empty")
	e.addProfile("user-x", "revoked")

	srv.SetBalance("fake-token-user-42", 42)
	srv.SetBalance("fake-token-user-0", 0)
	// user-x is not registered with the fake: it answers 401.

	credsHash := hashFile(t, filepath.Join(e.root, "profiles", "user-42", "credentials.json"))

	out := e.mustRun("list")
	// The list is a table: each account's row carries its Bucks cell.
	for name, want := range map[string]string{"rich": "42", "empty": "0", "revoked": "!auth"} {
		row := tableRow(out, name)
		if row == "" {
			t.Fatalf("no row for %s in list output:\n%s", name, out)
		}
		if !strings.Contains(" "+row+" ", " "+want+" ") {
			t.Fatalf("row for %s has no Bucks %q: %q\n%s", name, want, row, out)
		}
	}
	// HOURS is Bucks / 5 as hours:minutes, the way Freebuff shows balances.
	for name, want := range map[string]string{"rich": "8:24", "empty": "0:00"} {
		if row := tableRow(out, name); !strings.Contains(" "+row+" ", " "+want+" ") {
			t.Fatalf("row for %s has no Hours %q: %q\n%s", name, want, row, out)
		}
	}
	if row := tableRow(out, "revoked"); strings.Contains(row, ":") {
		t.Fatalf("a revoked token must not show hours: %q", row)
	}
	// RESETS says when each daily pool comes back (fixture resetAt is fixed,
	// so it reads either as a duration or, once that date passes, "now").
	if !strings.Contains(out, "RESETS") {
		t.Fatalf("list has no RESETS column:\n%s", out)
	}
	resetCell := regexp.MustCompile(`(\d+h \d+m|\d+m|now)\s`)
	if row := tableRow(out, "rich"); !resetCell.MatchString(row) {
		t.Fatalf("row for rich has no reset time: %q", row)
	}

	// J16: no token in any output, and credentials are untouched.
	for _, token := range []string{"fake-token-user-42", "fake-token-user-0", "fake-token-user-x"} {
		if strings.Contains(out, token) {
			t.Fatalf("token %s leaked into list output", token)
		}
	}
	if got := hashFile(t, filepath.Join(e.root, "profiles", "user-42", "credentials.json")); got != credsHash {
		t.Fatal("list modified credentials.json")
	}

	// Only plain GETs reached the fake.
	for _, req := range srv.Requests() {
		if req.Method != "GET" {
			t.Fatalf("unexpected %s request", req.Method)
		}
		if req.Header.Get("x-fb-heartbeat") != "" {
			t.Fatal("heartbeat header must never be sent")
		}
	}

	// --no-credits makes no requests at all.
	before := len(srv.Requests())
	e.mustRun("list", "--no-credits")
	if after := len(srv.Requests()); after != before {
		t.Fatalf("--no-credits still made %d request(s)", after-before)
	}

	// No token in the query string (the fake records the path and query).
	for _, req := range srv.Requests() {
		if strings.Contains(req.Query, "fake-token") || strings.Contains(req.Path, "fake-token") {
			t.Fatal("token leaked into the request URL")
		}
	}

	// The on-disk cache must not contain tokens either.
	cacheData, err := os.ReadFile(filepath.Join(e.home, "cache", "credits.json"))
	if err != nil {
		t.Fatalf("expected a credits cache: %v", err)
	}
	if strings.Contains(string(cacheData), "fake-token") {
		t.Fatal("token cached on disk")
	}
}

// J1: a registry written by Rust v0.2.0 is read unchanged, and read-only
// commands leave the file byte-identical while still understanding its order.
func TestJ1_RustGoldenRegistry(t *testing.T) {
	e := newEnv(t)

	fixture, err := os.ReadFile(filepath.Join("..", "internal", "registry", "testdata", "rust-v0.2.0", "accounts.json"))
	if err != nil {
		t.Fatalf("reading the golden fixture: %v", err)
	}

	// Point each account at a real profile directory in this sandbox.
	var doc struct {
		Version  int `json:"version"`
		Accounts []struct {
			Key       string `json:"key"`
			UserID    string `json:"user_id"`
			Email     string `json:"email"`
			Name      string `json:"name"`
			Alias     string `json:"alias,omitempty"`
			ConfigDir string `json:"config_dir"`
			Original  bool   `json:"original"`
			CreatedAt uint64 `json:"created_at_unix,omitempty"`
		} `json:"accounts"`
		Active             string `json:"active"`
		Previous           string `json:"previous"`
		OriginalDiscovered bool   `json:"original_discovered"`
	}
	if err := json.Unmarshal(fixture, &doc); err != nil {
		t.Fatalf("the fixture must be valid JSON: %v", err)
	}
	if doc.Version != 1 || len(doc.Accounts) != 3 {
		t.Fatalf("unexpected fixture shape: version=%d accounts=%d", doc.Version, len(doc.Accounts))
	}

	for i := range doc.Accounts {
		dir := filepath.Join(e.root, "profiles", doc.Accounts[i].Key)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		creds := fmt.Sprintf(`{"default":{"id":%q,"email":%q,"fingerprintId":"fp-%d",`+
			`"fingerprintHash":"fh-%d","authToken":"fake-token-%d","tokenStore":"file"}}`,
			doc.Accounts[i].UserID, doc.Accounts[i].UserID+"@test.com", i, i, i)
		if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(creds), 0o600); err != nil {
			t.Fatal(err)
		}
		doc.Accounts[i].ConfigDir = dir
	}

	patched, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	regPath := filepath.Join(e.home, "accounts.json")
	if err := os.WriteFile(regPath, append(patched, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	before := hashFile(t, regPath)

	out := e.mustRun("list", "--json", "--no-credits")

	var envelope struct {
		OK   bool `json:"ok"`
		Data struct {
			Accounts []struct {
				Key       string `json:"key"`
				UserID    string `json:"user_id"`
				Email     string `json:"email"`
				Alias     string `json:"alias"`
				Active    bool   `json:"active"`
				CreatedAt uint64 `json:"created_at_unix"`
			} `json:"accounts"`
			Active string `json:"active"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("list --json output is not JSON: %v\n%s", err, out)
	}
	// stdout must be JSON only: a human table here would break `| jq`.
	if !strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Fatalf("stdout must start with the JSON document:\n%s", out)
	}
	if !envelope.OK {
		t.Fatalf("expected ok=true, got %v\n%s", envelope.OK, out)
	}
	listed := envelope.Data

	if len(listed.Accounts) != 3 {
		t.Fatalf("expected 3 accounts, got %d:\n%s", len(listed.Accounts), out)
	}
	for i, want := range []string{"user-rust-aaa", "user-rust-bbb", "user-rust-ccc"} {
		if listed.Accounts[i].UserID != want {
			t.Fatalf("order changed at %d: got %q, want %q", i, listed.Accounts[i].UserID, want)
		}
		if listed.Accounts[i].CreatedAt != uint64(1700000001+i) {
			t.Fatalf("created_at_unix changed at %d: %d", i, listed.Accounts[i].CreatedAt)
		}
	}
	if listed.Accounts[0].Alias != "work" {
		t.Fatalf("alias lost: %+v", listed.Accounts[0])
	}
	if listed.Active != doc.Active || !listed.Accounts[2].Active {
		t.Fatalf("active account misreported: %+v (active=%s)", listed.Accounts, listed.Active)
	}

	// A read-only command must not rewrite the Rust file at all.
	if after := hashFile(t, regPath); after != before {
		t.Fatal("list rewrote accounts.json")
	}

	// Switching keeps every account and still produces a v1 document.
	e.mustRun("switch", "2")
	state, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	var afterSwitch struct {
		Version  int `json:"version"`
		Accounts []struct {
			UserID    string `json:"user_id"`
			CreatedAt uint64 `json:"created_at_unix"`
		} `json:"accounts"`
		Active   string `json:"active"`
		Previous string `json:"previous"`
	}
	if err := json.Unmarshal(state, &afterSwitch); err != nil {
		t.Fatalf("switch produced an unreadable registry: %v", err)
	}
	if afterSwitch.Version != 1 || len(afterSwitch.Accounts) != 3 {
		t.Fatalf("switch changed the schema: %+v", afterSwitch)
	}
	for i, want := range []string{"user-rust-aaa", "user-rust-bbb", "user-rust-ccc"} {
		if afterSwitch.Accounts[i].UserID != want || afterSwitch.Accounts[i].CreatedAt != uint64(1700000001+i) {
			t.Fatalf("switch dropped account data at %d: %+v", i, afterSwitch.Accounts[i])
		}
	}
	if afterSwitch.Active != doc.Accounts[1].Key {
		t.Fatalf("switch did not activate account 2: %q", afterSwitch.Active)
	}
	if afterSwitch.Previous != doc.Active {
		t.Fatalf("switch lost previous: %q", afterSwitch.Previous)
	}
}

func hashFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// tableRow returns the first line of a rendered table that names the account.
func tableRow(out, name string) string {
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(" "+line+" ", " "+name+" ") {
			return line
		}
	}
	return ""
}
