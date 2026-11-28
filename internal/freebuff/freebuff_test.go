package freebuff

import (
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
