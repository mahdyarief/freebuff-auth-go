package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withoutFreebuff makes freebuff-auth see a machine where Freebuff was never
// installed. The sandbox insists on FREEBUFF_BIN, so this uses the
// sandbox-only simulation switch.
func withoutFreebuff(t *testing.T) {
	t.Helper()
	t.Setenv("FREEBUFF_AUTH_TEST_NO_FREEBUFF", "1")
}

// A stale FREEBUFF_BIN is reported before anything runs, naming the variable.
func TestSetup_StaleFreebuffBinFailsBeforeRunning(t *testing.T) {
	e := newEnv(t)
	e.addProfile("user-42", "rich")
	t.Setenv("FREEBUFF_BIN", filepath.Join(t.TempDir(), "gone", "freebuff"))

	out, err := e.run("run", "-a", "rich")
	if err == nil || !strings.Contains(out, "FREEBUFF_BIN") {
		t.Fatalf("want a FREEBUFF_BIN error, got err=%v\n%s", err, out)
	}
	if len(e.reports()) != 0 {
		t.Fatal("nothing may run with a stale FREEBUFF_BIN")
	}
}

// Without a terminal, a missing Freebuff fails fast with the fix: no prompt,
// no install behind the user's back, and no half-made login profile.
func TestSetup_MissingFreebuffNonInteractive(t *testing.T) {
	e := newEnv(t)
	withoutFreebuff(t)

	out, err := e.run("login", "--alias", "work")
	if err == nil || !strings.Contains(out, "npm install -g freebuff") {
		t.Fatalf("login without Freebuff: err=%v\n%s", err, out)
	}
	if entries, _ := os.ReadDir(filepath.Join(e.home, "profiles")); len(entries) != 0 {
		t.Fatalf("no login profile may be created without Freebuff, found %d", len(entries))
	}

	out, err = e.run("setup")
	if err == nil || !strings.Contains(out, "npm install -g freebuff") {
		t.Fatalf("setup without --yes must not install from a script: err=%v\n%s", err, out)
	}
}

// setup --yes runs `npm install -g freebuff`. The fake npm here is the fake
// Freebuff binary, which records the arguments it was given.
func TestSetup_YesRunsNpmInstall(t *testing.T) {
	e := newEnv(t)
	fake := os.Getenv("FREEBUFF_BIN")
	withoutFreebuff(t)
	t.Setenv("FREEBUFF_AUTH_TEST_NPM", fake)

	out, err := e.run("setup", "--yes")
	// The fake npm does not really put freebuff on PATH, so setup says so.
	if err == nil || !strings.Contains(out, "still not on PATH") {
		t.Fatalf("setup --yes: err=%v\n%s", err, out)
	}
	reports := e.reports()
	if len(reports) != 1 || strings.Join(reports[0].Args, " ") != "install -g freebuff" {
		t.Fatalf("npm must be run as `npm install -g freebuff`, reports=%+v", reports)
	}
}

// With Freebuff present, setup reports ready and points at the next step.
func TestSetup_ReadyWhenInstalled(t *testing.T) {
	e := newEnv(t)
	out := e.mustRun("setup")
	if !strings.Contains(out, "Ready") || !strings.Contains(out, "freebuff-auth login") {
		t.Fatalf("setup with Freebuff installed:\n%s", out)
	}
}
