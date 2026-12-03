package registry

import (
	"os"
	"path/filepath"
	"testing"
)

// The live config dir belongs to whichever account last switched to it. Syncing
// another account's credentials there must not copy its device identity, or the
// next run presents the wrong device and the accounts pool their allowance.
func TestSyncAccountToLive_KeepsDeviceIdentitySeparate(t *testing.T) {
	root := t.TempDir()
	live := filepath.Join(root, "live")
	acc := filepath.Join(root, "profiles", "a")
	m := &Manager{Root: root, OriginalDir: live}
	for _, d := range []string{live, acc} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "analytics-id.json"), []byte(`{"marker":"`+filepath.Base(d)+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.EnsureDeviceKey(live); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureDeviceKey(acc); err != nil {
		t.Fatal(err)
	}
	liveKey := readDeviceKey(t, live).PublicKey
	accKey := readDeviceKey(t, acc).PublicKey
	if err := m.SyncAccountToLive(Account{ConfigDir: acc}); err != nil {
		t.Fatal(err)
	}
	if got := readDeviceKey(t, live).PublicKey; got != liveKey {
		t.Fatal("sync replaced the live device key")
	}
	if got := readDeviceKey(t, acc).PublicKey; got != accKey {
		t.Fatal("sync replaced the account device key")
	}
	if data, err := os.ReadFile(filepath.Join(live, "analytics-id.json")); err == nil && string(data) == `{"marker":"a"}` {
		t.Fatal("sync copied the account's analytics id into the live dir")
	}
}
