package freebuff

import (
	"encoding/json"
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
	t.Setenv("FREEBUFF_BIN", "/fake/path/freebuff")

	path, err := ResolveBinary()
	if err != nil {
		t.Fatal(err)
	}
	if path != "/fake/path/freebuff" {
		t.Fatalf("expected /fake/path/freebuff, got %s", path)
	}
}

func TestRun_MissingBinaryIsAFriendlyError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-freebuff")
	t.Setenv("FREEBUFF_BIN", missing)
	err := Run(t.TempDir(), nil)
	if err == nil {
		t.Fatal("expected an error for a missing binary")
	}
	if !strings.Contains(err.Error(), "freebuff binary not found") || !strings.Contains(err.Error(), missing) {
		t.Fatalf("unhelpful error: %v", err)
	}
}
