//go:build unix

package freebuff

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A closed terminal sends SIGHUP (the npm wrapper forwards it, and SIGQUIT).
// Run must outlive both so the terminal reset and the caller's cleanup run;
// unhandled, either signal kills this test binary.
func TestRun_SurvivesHangupAndQuit(t *testing.T) {
	for _, tc := range []struct {
		name string
		sig  syscall.Signal
	}{{"HUP", syscall.SIGHUP}, {"QUIT", syscall.SIGQUIT}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ready := filepath.Join(dir, "ready")
			bin := filepath.Join(dir, "fake-freebuff")
			script := "#!/bin/sh\ntrap 'exit 0' " + tc.name + "\n: > \"" + ready + "\"\nwhile :; do sleep 0.05; done\n"
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("FREEBUFF_BIN", bin)

			go func() {
				// The child's trap is set once ready exists. Never signal before
				// that: Run may not be listening yet, and the test binary dies.
				for i := 0; i < 900; i++ {
					if _, err := os.Stat(ready); err == nil {
						_ = syscall.Kill(os.Getpid(), tc.sig)
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()

			done := make(chan error, 1)
			go func() { done <- Run(dir, nil) }()
			select {
			case err := <-done:
				if err != nil {
					t.Fatalf("Run returned %v; the forwarded signal should end the child cleanly", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("Run did not return: the signal was not forwarded to the child")
			}
		})
	}
}
