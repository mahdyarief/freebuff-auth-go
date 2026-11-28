package registry

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mahdyarief/freebuff-auth-go/internal/tokenstore"
)

// Real Freebuff profiles keep the token in the OS credential store and only a
// "tokenStore" marker in credentials.json. ReadToken must find it there on
// every OS (it used to give up on Windows and macOS).
func TestReadToken_UsesTheTokenStore(t *testing.T) {
	t.Setenv("FREEBUFF_AUTH_STORAGE", "file")
	t.Setenv("FREEBUFF_AUTH_STORE_DIR", t.TempDir())

	dir := t.TempDir()
	cred := filepath.Join(dir, "credentials.json")
	body := `{"default":{"id":"u1","email":"a@example.com","name":"A","fingerprintId":"f","fingerprintHash":"h","tokenStore":"keychain"}}`
	if err := os.WriteFile(cred, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadToken(dir); ok {
		t.Fatal("no token stored yet, ReadToken must report none")
	}

	store, err := tokenstore.ResolveStore()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set(cred, "tok-from-store"); err != nil {
		t.Fatal(err)
	}
	got, ok := ReadToken(dir)
	if !ok || got != "tok-from-store" {
		t.Fatalf("ReadToken = %q, %v; want the stored token", got, ok)
	}
}
