package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/fsx"
)

func TestExportProfile(t *testing.T) {
	isolatedManager(t)
	src := t.TempDir()
	writeCreds(t, src, "u9", "") // tokenStore keychain, token in the store
	if err := setKeychainToken(filepath.Join(src, "credentials.json"), "token-u9"); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"settings.json": "{}", "device-key.json": "secret", "analytics-id.json": "id", "message-history.json": "[]"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Chats behind a shared-history link, as in link mode.
	shared := filepath.Join(t.TempDir(), "chats")
	if err := os.MkdirAll(filepath.Join(shared, "2026-11-29T01-00-00.000Z"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "2026-11-29T01-00-00.000Z", "chat-messages.json"), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "projects", "app"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := fsx.Link(shared, filepath.Join(src, "projects", "app", "chats")); err != nil {
		t.Fatal(err)
	}
	acc := Account{Key: "k", UserID: "u9", Email: "u9@x.test", ConfigDir: src}

	dst := filepath.Join(t.TempDir(), "out")
	res, err := ExportProfile(acc, dst, true)
	if err != nil {
		t.Fatal(err)
	}
	creds, _ := os.ReadFile(filepath.Join(dst, "credentials.json"))
	if !strings.Contains(string(creds), `"authToken": "token-u9"`) || strings.Contains(string(creds), "tokenStore") {
		t.Fatalf("the token must travel in the file, without a keychain pointer:\n%s", creds)
	}
	if tok, _ := ReadToken(dst); tok != "token-u9" {
		t.Fatal("the export must read back as the same login")
	}
	for _, gone := range []string{"device-key.json", "analytics-id.json"} {
		if _, err := os.Stat(filepath.Join(dst, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s is bound to this device and must not be exported", gone)
		}
	}
	chat := filepath.Join(dst, "projects", "app", "chats", "2026-11-29T01-00-00.000Z", "chat-messages.json")
	if _, err := os.Stat(chat); err != nil || res.Chats != 1 {
		t.Fatalf("chats behind a link must be copied as content (chats=%d): %v", res.Chats, err)
	}
	if fsx.IsLink(filepath.Join(dst, "projects", "app", "chats")) {
		t.Fatal("the export must hold real folders, not links back into this machine")
	}

	if _, err := ExportProfile(acc, dst, false); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("must refuse a folder that is not empty, got %v", err)
	}
	bare := filepath.Join(t.TempDir(), "bare")
	if _, err := ExportProfile(acc, bare, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(bare, "projects")); !os.IsNotExist(err) {
		t.Fatal("without --chats no chats are exported")
	}
}
