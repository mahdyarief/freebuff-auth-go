package sandbox

import "testing"

func TestRequireLoopback_NoSandboxIsNoop(t *testing.T) {
	t.Setenv("FREEBUFF_AUTH_SANDBOX", "")
	code := -1
	SetExitFunc(func(c int) { code = c })
	defer ResetExitFunc()

	RequireLoopback("https://codebuff.com")
	if code != -1 {
		t.Fatalf("expected no exit outside a sandbox, got %d", code)
	}
}

func TestRequireLoopback_SandboxAllowsLoopback(t *testing.T) {
	t.Setenv("FREEBUFF_AUTH_SANDBOX", t.TempDir())
	code := -1
	SetExitFunc(func(c int) { code = c })
	defer ResetExitFunc()

	RequireLoopback("http://127.0.0.1:9")
	if code != -1 {
		t.Fatalf("expected loopback to be allowed, got exit %d", code)
	}
}

func TestRequireLoopback_SandboxRejectsRemote(t *testing.T) {
	t.Setenv("FREEBUFF_AUTH_SANDBOX", t.TempDir())
	code := -1
	SetExitFunc(func(c int) { code = c })
	defer ResetExitFunc()

	RequireLoopback("https://codebuff.com")
	if code != ExitCodeSandboxViolation {
		t.Fatalf("expected exit %d, got %d", ExitCodeSandboxViolation, code)
	}
}
