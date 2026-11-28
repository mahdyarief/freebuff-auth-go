package sandbox

import (
	"os"
	"testing"
)

func TestGuard_NoEnv(t *testing.T) {
	os.Unsetenv("FREEBUFF_AUTH_SANDBOX")
	os.Unsetenv("FREEBUFF_AUTH_HOME")
	os.Unsetenv("FREEBUFF_CONFIG_DIR")
	os.Unsetenv("FREEBUFF_BIN")

	ResetExitFunc()
	captured := 0
	SetExitFunc(func(code int) { captured = code })

	Guard()
	if captured != 0 {
		t.Fatalf("expected no exit, got %d", captured)
	}
	ResetExitFunc()
}

func TestGuard_SandboxSet_EnvNotUnderSandbox(t *testing.T) {
	sandboxDir := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_SANDBOX", sandboxDir)

	t.Setenv("FREEBUFF_AUTH_HOME", "/tmp/outside-home")
	t.Setenv("FREEBUFF_CONFIG_DIR", "/tmp/outside-config")
	t.Setenv("FREEBUFF_BIN", "/tmp/outside-bin")

	captured := 0
	SetExitFunc(func(code int) { captured = code })
	defer ResetExitFunc()

	Guard()
	if captured != ExitCodeSandboxViolation {
		t.Fatalf("expected exit %d, got %d", ExitCodeSandboxViolation, captured)
	}
}

func TestGuard_SandboxSet_EnvUnderSandbox(t *testing.T) {
	sandboxDir := t.TempDir()
	t.Setenv("FREEBUFF_AUTH_SANDBOX", sandboxDir)

	t.Setenv("FREEBUFF_AUTH_HOME", sandboxDir)
	t.Setenv("FREEBUFF_CONFIG_DIR", sandboxDir)
	t.Setenv("FREEBUFF_BIN", sandboxDir)

	captured := 0
	SetExitFunc(func(code int) { captured = code })
	defer ResetExitFunc()

	Guard()
	if captured != 0 {
		t.Fatalf("expected no exit, got %d", captured)
	}
}
