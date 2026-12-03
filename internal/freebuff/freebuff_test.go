package freebuff

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadProfile_Valid(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, "credentials.json")

	cred := struct {
		Default struct {
			ID              string `json:"id"`
			Email           string `json:"email"`
			UserID          string `json:"user_id"`
			FingerprintID   string `json:"fingerprintId"`
			FingerprintHash string `json:"fingerprintHash"`
			AuthToken       string `json:"authToken"`
			TokenStore      string `json:"tokenStore"`
			Name            string `json:"name"`
		} `json:"default"`
	}{
		Default: struct {
			ID              string `json:"id"`
			Email           string `json:"email"`
			UserID          string `json:"user_id"`
			FingerprintID   string `json:"fingerprintId"`
			FingerprintHash string `json:"fingerprintHash"`
			AuthToken       string `json:"authToken"`
			TokenStore      string `json:"tokenStore"`
			Name            string `json:"name"`
		}{
			ID:              "user-123",
			Email:           "test@example.com",
			UserID:          "uid-456",
			FingerprintID:   "fp-789",
			FingerprintHash: "hash-abc",
			AuthToken:       "token-xyz",
			TokenStore:      "file",
			Name:            "Test User",
		},
	}

	data, err := json.MarshalIndent(cred, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	prof, err2 := ReadProfile(dir)
	if err2 != nil {
		t.Fatal(err2)
	}
	if prof == nil {
		t.Fatal("expected non-nil profile")
	}
	if prof.ID != "user-123" {
		t.Fatalf("expected ID user-123, got %s", prof.ID)
	}
	if prof.Email != "test@example.com" {
		t.Fatalf("expected email test@example.com, got %s", prof.Email)
	}
}

func TestReadProfile_MissingFile(t *testing.T) {
	dir := t.TempDir()

	prof, err := ReadProfile(dir)
	if err != nil {
		t.Fatal(err)
	}
	if prof != nil {
		t.Fatal("expected nil profile for missing file")
	}
	_ = prof
}

func TestReadProfile_InvalidJSON(t *testing.T) {
	dir := t.TempDir()
	credPath := filepath.Join(dir, "credentials.json")

	if err := os.WriteFile(credPath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err2 := ReadProfile(dir)
	if err2 == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestResolveBinary_FromEnv(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "freebuff")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FREEBUFF_BIN", bin)

	path, err := ResolveBinary()
	if err != nil {
		t.Fatal(err)
	}
	if path != bin {
		t.Fatalf("expected %s, got %s", bin, path)
	}
}

// A stale FREEBUFF_BIN is reported up front as "not installed", naming the
// variable, instead of failing later when Freebuff is started.
func TestResolveBinary_StaleEnvIsNotInstalled(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "gone", "freebuff")
	t.Setenv("FREEBUFF_BIN", missing)
	_, err := ResolveBinary()
	if !errors.Is(err, ErrNotInstalled) || !errors.Is(err, ErrStaleBin) || !strings.Contains(err.Error(), missing) {
		t.Fatalf("want ErrNotInstalled naming FREEBUFF_BIN, got %v", err)
	}
}

// A refused or crashed Freebuff leaves the alternate screen and mouse reporting
// on; the reset must cover every mode it can enable.
func TestResetTerminal_WritesFullTeardownOnTTY(t *testing.T) {
	var buf bytes.Buffer
	resetTerminal(&buf, true)
	got := buf.String()
	for _, seq := range []string{
		"\x1b[?1049l",
		"\x1b[?1000l", "\x1b[?1002l", "\x1b[?1003l", "\x1b[?1005l", "\x1b[?1006l", "\x1b[?1015l",
		"\x1b[?1004l", "\x1b[?2004l",
		"\x1b[<99u", "\x1b[>4;0m",
		"\x1b[?25h",
	} {
		if !strings.Contains(got, seq) {
			t.Errorf("reset missing %q; got %q", seq, got)
		}
	}
}

// Piped or scripted runs must stay byte-clean.
func TestResetTerminal_SilentWhenNotTTY(t *testing.T) {
	var buf bytes.Buffer
	resetTerminal(&buf, false)
	if buf.Len() != 0 {
		t.Fatalf("expected no output, got %q", buf.String())
	}
}

func TestRun_MissingBinaryIsAFriendlyError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-freebuff")
	t.Setenv("FREEBUFF_BIN", missing)
	err := Run(t.TempDir(), nil)
	if err == nil {
		t.Fatal("expected an error for a missing binary")
	}
	if !errors.Is(err, ErrNotInstalled) || !strings.Contains(err.Error(), missing) {
		t.Fatalf("unhelpful error: %v", err)
	}
}
