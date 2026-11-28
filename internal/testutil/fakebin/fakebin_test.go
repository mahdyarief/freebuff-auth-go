package fakebin

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInstallPointsFREEBUFFBinAtRunnableFake(t *testing.T) {
	bin := Install(t)

	if got := os.Getenv("FREEBUFF_BIN"); got != bin {
		t.Fatalf("FREEBUFF_BIN = %q, want %q", got, bin)
	}
	if info, err := os.Stat(bin); err != nil || info.IsDir() {
		t.Fatalf("fake binary not usable: %v", err)
	}

	// Same path on repeat calls: the build must be cached.
	if again := Build(t); again != bin {
		t.Fatalf("Build returned %q on second call, want %q", again, bin)
	}

	// The binary must actually behave like the fake: `login` writes credentials
	// for the profile named by FREEBUFF_CONFIG_DIR.
	profile := t.TempDir()
	cmd := exec.Command(bin, "login")
	cmd.Env = append(os.Environ(),
		"FREEBUFF_CONFIG_DIR="+profile,
		"FAKE_USER_ID=user-9",
		"FAKE_EMAIL=user-9@example.test",
		"FAKE_REPORT_DIR="+filepath.Join(profile, "reports"),
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("running fake login: %v: %s", err, out)
	}

	creds := filepath.Join(profile, "credentials.json")
	data, err := os.ReadFile(creds)
	if err != nil {
		t.Fatalf("expected credentials.json: %v", err)
	}
	if !contains(string(data), "user-9@example.test") {
		t.Fatalf("credentials.json does not carry the fake identity: %s", data)
	}
}

func contains(haystack, needle string) bool {
	return len(haystack) >= len(needle) && (func() bool {
		for i := 0; i+len(needle) <= len(haystack); i++ {
			if haystack[i:i+len(needle)] == needle {
				return true
			}
		}
		return false
	})()
}
