package runs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/registry"
)

// allAlive stubs the liveness probe so tests can use synthetic pids.
func allAlive(t *testing.T) {
	t.Helper()
	old := probeAliveFunc
	probeAliveFunc = func(int) bool { return true }
	t.Cleanup(func() { probeAliveFunc = old })
}

func TestStore_StartAndList(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_HOME", root)

	s := NewStore()
	if err := s.EnsureRoot(); err != nil {
		t.Fatal(err)
	}

	pid := os.Getpid()
	if err := s.Start("acc1", pid, "/cwd", ArgsHash([]string{"--", "--help"}), "chat-1"); err != nil {
		t.Fatal(err)
	}

	records, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
	if records[0].AccountKey != "acc1" || records[0].PID != pid {
		t.Fatalf("unexpected record: %+v", records[0])
	}

	// Stop removes the record.
	if err := s.Stop(pid); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(); err != nil {
		t.Fatal(err)
	}
}

func TestStore_RunsForAccount(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_HOME", root)

	allAlive(t)

	s := NewStore()
	if err := s.EnsureRoot(); err != nil {
		t.Fatal(err)
	}

	if err := s.Start("acc1", 101, "/cwd", ArgsHash([]string{}), ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Start("acc2", 102, "/cwd", ArgsHash([]string{}), ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Start("acc1", 103, "/cwd", ArgsHash([]string{}), ""); err != nil {
		t.Fatal(err)
	}

	got, err := s.RunsForAccount("acc1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 runs for acc1, got %d", len(got))
	}
}

func TestStore_IsAccountRunning(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_HOME", root)

	s := NewStore()
	if err := s.EnsureRoot(); err != nil {
		t.Fatal(err)
	}

	if running, err := s.IsAccountRunning("x"); err != nil || running {
		t.Fatalf("expected no running for unknown account, got %v/%v", running, err)
	}

	if err := s.Start("a", os.Getpid(), "/cwd", ArgsHash([]string{}), ""); err != nil {
		t.Fatal(err)
	}
	if running, err := s.IsAccountRunning("a"); err != nil || !running {
		t.Fatalf("expected running true for acc a, got %v/%v", running, err)
	}
}

func TestStore_RunningAccountKeys(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_HOME", root)

	allAlive(t)

	s := NewStore()
	if err := s.EnsureRoot(); err != nil {
		t.Fatal(err)
	}

	if err := s.Start("a", 201, "/cwd", ArgsHash([]string{}), ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Start("b", 202, "/cwd", ArgsHash([]string{}), ""); err != nil {
		t.Fatal(err)
	}

	keys, err := s.RunningAccountKeys()
	if err != nil {
		t.Fatal(err)
	}
	if !keys["a"] || !keys["b"] {
		t.Fatal("expected both accounts in running set")
	}
}

func TestStore_ListCleansStaleRecord(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_HOME", root)

	s := NewStore()
	if err := s.EnsureRoot(); err != nil {
		t.Fatal(err)
	}

	// Write a record with a fake pid that cannot be alive.
	fakePID := 999999
	s.Start("x", fakePID, "/cwd", ArgsHash([]string{}), "")

	// List should drop the stale record.
	records, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("expected stale record cleaned, got %d", len(records))
	}
}

func TestAccountDisplayName(t *testing.T) {
	acc := AccountDisplayName(registry.Account{Alias: "work", Email: "e@x.com", UserID: "u1"})
	if acc != "work <u1>" {
		t.Fatalf("expected 'work <u1>', got %q", acc)
	}

	acc2 := AccountDisplayName(registry.Account{Email: "e@x.com", UserID: "u1"})
	if acc2 != "e@x.com <u1>" {
		t.Fatalf("expected 'e@x.com <u1>', got %q", acc2)
	}
}

func TestNameForAccount(t *testing.T) {
	if NameForAccount(registry.Account{Alias: "w"}) != "w" {
		t.Fatal("expected alias name")
	}
	if NameForAccount(registry.Account{Email: "e@x.com"}) != "e@x.com" {
		t.Fatal("expected email name")
	}
}

func TestResolveIndex(t *testing.T) {
	state := &registry.State{
		Accounts: []registry.Account{
			{Key: "k1", Email: "a@b.com"},
			{Key: "k2", Email: "b@c.com"},
		},
	}
	idx, err := ResolveIndex(state, "1")
	if err != nil || idx != 0 {
		t.Fatalf("expected index 0, got %d/%v", idx, err)
	}
	idx, err = ResolveIndex(state, "k2")
	if err != nil || idx != 1 {
		t.Fatalf("expected index 1, got %d/%v", idx, err)
	}
}

func TestArgsHashRoundTrip(t *testing.T) {
	args := []string{"--", "--project", "x", "--continue", "id"}
	h := ArgsHash(args)
	if h == "" {
		t.Fatal("expected non-empty hash")
	}
	decoded, err := json.Marshal(map[string]string{"args_hash": h})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ArgsHash string `json:"args_hash"`
	}
	if err := json.Unmarshal(decoded, &out); err != nil {
		t.Fatal(err)
	}
	if out.ArgsHash != h {
		t.Fatalf("hash mismatch after marshal/unmarshal")
	}
}

func TestStore_Path(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_HOME", root)
	r := RunRecord{PID: 123}
	expected := filepath.Join(root, "run", "123.json")
	if r.Path() != expected {
		t.Fatalf("expected %q, got %q", expected, r.Path())
	}
}

func TestStore_StartWritesFile(t *testing.T) {
	root := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_HOME", root)
	s := NewStore()
	if err := s.EnsureRoot(); err != nil {
		t.Fatal(err)
	}
	pid := 77
	if err := s.Start("a", pid, "/cwd", ArgsHash([]string{"--", "--help"}), "c1"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "run", "77.json"))
	if err != nil {
		t.Fatal(err)
	}
	var r RunRecord
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatal(err)
	}
	if r.AccountKey != "a" || r.ChatID != "c1" {
		t.Fatalf("unexpected record: %+v", r)
	}
}

func TestIsNumber(t *testing.T) {
	if !IsNumber("1") || IsNumber("0") || IsNumber("-1") || IsNumber("abc") {
		t.Fatal("IsNumber mismatch")
	}
}
