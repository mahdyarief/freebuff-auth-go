package e2e

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

// sessJSON is one session object in `sessions --json` / `status --json`.
type sessJSON struct {
	PID            int    `json:"pid"`
	AccountKey     string `json:"account_key"`
	State          string `json:"state"`
	LastActivityAt string `json:"last_activity_at"`
	ActiveChatID   string `json:"active_chat_id"`
	StateReason    string `json:"state_reason"`
}

func sessionsList(t *testing.T, e *env, extra ...string) []sessJSON {
	t.Helper()
	args := append([]string{"--json", "sessions"}, extra...)
	out := e.mustRun(args...)
	var envelope struct {
		OK   bool `json:"ok"`
		Data struct {
			Sessions []sessJSON `json:"sessions"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("sessions --json is not JSON: %v\n%s", err, out)
	}
	if !envelope.OK {
		t.Fatalf("sessions --json not ok: %s", out)
	}
	return envelope.Data.Sessions
}

func statusSessions(t *testing.T, e *env) []sessJSON {
	t.Helper()
	out := e.mustRun("--json", "status")
	var envelope struct {
		OK   bool `json:"ok"`
		Data struct {
			Sessions []sessJSON `json:"sessions"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatalf("status --json is not JSON: %v\n%s", err, out)
	}
	return envelope.Data.Sessions
}

// TestSessionsActivityE2E starts one working and one idle fake session and
// checks that `sessions` (and its --idle/--working filters) and
// `status --json` report the right activity state.
func killRun(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if cmd.Process == nil || cmd.ProcessState != nil {
		return
	}
	// Windows cannot forward SIGTERM. Let the bounded fake child exit
	// before removing the temporary working directory.
	if runtime.GOOS == "windows" {
		if err := cmd.Wait(); err != nil {
			t.Errorf("wait for fake session: %v", err)
		}
		return
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		_ = cmd.Process.Kill()
		<-done
		return
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		<-done
	}
}

func TestSessionsActivityE2E(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-w", "awork")
	e.addProfile("user-i", "aidle")

	startRun := func(turn, alias string) *exec.Cmd {
		cmd := e.cmd("run", "-a", alias, "--", "hello")
		// cmd inherits the test process env via e.cmd's caller env? exec.Cmd
		// with Env nil inherits os.Environ; set the per-run knobs explicitly.
		env := os.Environ()
		env = append(env,
			"FAKE_TURN="+turn,
			"FAKE_SLEEP_MS=20000",
		)
		cmd.Env = env
		cmd.Stdout = nil
		cmd.Stderr = nil
		if err := cmd.Start(); err != nil {
			t.Fatalf("starting %s run: %v", turn, err)
		}
		t.Cleanup(func() {
			killRun(t, cmd)
		})
		return cmd
	}

	workCmd := startRun("working", "awork")
	idleCmd := startRun("idle", "aidle")

	// Poll sessions until both appear with their expected states.
	deadline := time.Now().Add(30 * time.Second)
	var got []sessJSON
	for time.Now().Before(deadline) {
		got = sessionsList(t, e)
		states := map[string]string{}
		for _, s := range got {
			states[s.AccountKey] = s.State
		}
		if len(got) == 2 && states[wantKey(t, e, "awork")] == "working" && states[wantKey(t, e, "aidle")] == "idle" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 sessions, got %d: %+v", len(got), got)
	}

	byAlias := map[string]sessJSON{}
	for _, s := range got {
		byAlias[aliasForKey(t, e, s.AccountKey)] = s
	}
	work, idle := byAlias["awork"], byAlias["aidle"]
	if work.State != "working" {
		t.Fatalf("awork state = %q, want working (sessions=%+v)", work.State, got)
	}
	if idle.State != "idle" {
		t.Fatalf("aidle state = %q, want idle (sessions=%+v)", idle.State, got)
	}
	if work.PID == 0 || idle.PID == 0 || work.PID == idle.PID {
		t.Fatalf("bad pids: %+v", got)
	}
	if work.LastActivityAt == "" || idle.LastActivityAt == "" {
		t.Fatalf("last_activity_at must be set: %+v", got)
	}
	if work.ActiveChatID == "" || idle.ActiveChatID == "" {
		t.Fatalf("active_chat_id must be set: %+v", got)
	}

	// The local monitor reuses activity attribution without account or chat data.
	t.Setenv("ORCA_AGENT_SESSION_ID", "")
	t.Setenv("ORCA_TERMINAL_HANDLE", "")
	report := e.mustRun("monitor", "--json")
	var snapshot struct {
		OK   bool
		Data struct {
			Total   int
			Results []sessJSON
		}
	}
	if err := json.Unmarshal([]byte(report), &snapshot); err != nil || !snapshot.OK || snapshot.Data.Total != 2 {
		t.Fatalf("monitor response: %s (%v)", report, err)
	}
	observed := map[int]string{}
	for _, r := range snapshot.Data.Results {
		if r.AccountKey != "" || r.ActiveChatID != "" || r.LastActivityAt == "" {
			t.Fatal("unexpected monitor fields")
		}
		observed[r.PID] = r.State
	}
	if observed[idle.PID] != "idle" || observed[work.PID] != "working" {
		t.Fatalf("monitor states: %v", observed)
	}

	// Filters: --idle lists only the idle pid, --working only the working pid.
	idleOnly := sessionsList(t, e, "--idle")
	if len(idleOnly) != 1 || idleOnly[0].PID != idle.PID {
		t.Fatalf("--idle = %+v, want only pid %d", idleOnly, idle.PID)
	}
	workOnly := sessionsList(t, e, "--working")
	if len(workOnly) != 1 || workOnly[0].PID != work.PID {
		t.Fatalf("--working = %+v, want only pid %d", workOnly, work.PID)
	}

	// status --json carries state for both.
	st := statusSessions(t, e)
	if len(st) != 2 {
		t.Fatalf("status sessions = %d, want 2", len(st))
	}
	stByAlias := map[string]string{}
	for _, s := range st {
		stByAlias[aliasForKey(t, e, s.AccountKey)] = s.State
	}
	if stByAlias["awork"] != "working" || stByAlias["aidle"] != "idle" {
		t.Fatalf("status states = %v, want awork=working aidle=idle", stByAlias)
	}

	// SIGTERM the wrappers; freebuff-auth forwards it to the fake children,
	// so neither leaks. Fall back to Kill only on timeout. The run defer
	// removes each record as the wrapper exits.
	killRun(t, workCmd)
	killRun(t, idleCmd)
	// Give the deferred record removal a moment, then assert empty.
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(sessionsList(t, e)) == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if left := sessionsList(t, e); len(left) != 0 {
		t.Fatalf("sessions left after kill: %+v", left)
	}
}

// wantKey/aliasForKey map between account alias and registry key by reading
// the sandbox registry, so the test does not hardcode key derivation.
func wantKey(t *testing.T, e *env, alias string) string {
	t.Helper()
	return keyForAlias(t, e, alias)
}

func aliasForKey(t *testing.T, e *env, key string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.home, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Accounts []struct {
			Key   string `json:"key"`
			Alias string `json:"alias"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	for _, a := range doc.Accounts {
		if a.Key == key {
			return a.Alias
		}
	}
	t.Fatalf("no account with key %s", key)
	return ""
}

func keyForAlias(t *testing.T, e *env, alias string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.home, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Accounts []struct {
			Key   string `json:"key"`
			Alias string `json:"alias"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	for _, a := range doc.Accounts {
		if a.Alias == alias {
			return a.Key
		}
	}
	t.Fatalf("no account with alias %s", alias)
	return ""
}

var _ = sort.Strings
var _ = strings.Contains
