package runs

import (
	"os"
	"path/filepath"
	"testing"
)

// Without FREEBUFF_AUTH_HOME the run store must live in the same default
// home as the registry (the default under HOME), not refuse to record runs.
// Regression: `freebuff-auth run` failed with "FREEBUFF_AUTH_HOME not set".
func TestStore_DefaultsToRegistryHome(t *testing.T) {
	allAlive(t)
	home := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_HOME", "")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	want := filepath.Join(home, ".config", "freebuff-auth", "run")
	s := NewStore()
	if err := s.EnsureRoot(); err != nil {
		t.Fatalf("EnsureRoot without FREEBUFF_AUTH_HOME: %v", err)
	}
	if s.dir() != want {
		t.Fatalf("store dir = %q, want %q", s.dir(), want)
	}
	pid := os.Getpid()
	if err := s.Start("acc-1", pid, "", "", ""); err != nil {
		t.Fatalf("Start: %v", err)
	}
	rec := RunRecord{PID: pid}
	if got := filepath.Dir(rec.Path()); got != want {
		t.Fatalf("record path dir = %q, want %q", got, want)
	}
	if _, err := os.Stat(rec.Path()); err != nil {
		t.Fatalf("record not written: %v", err)
	}
	if keys, err := s.RunningAccountKeys(); err != nil || len(keys) != 1 {
		t.Fatalf("RunningAccountKeys = %v, %v; want the recorded run", keys, err)
	}
}
