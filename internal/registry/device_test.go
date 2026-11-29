package registry

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func readDeviceKey(t *testing.T, dir string) deviceKey {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, deviceKeyName))
	if err != nil {
		t.Fatalf("reading device key: %v", err)
	}
	var k deviceKey
	if err := json.Unmarshal(data, &k); err != nil {
		t.Fatalf("parsing device key: %v", err)
	}
	return k
}

func TestEnsureDeviceKey_GeneratesValidEd25519(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{Root: dir}
	if err := m.EnsureDeviceKey(dir); err != nil {
		t.Fatalf("EnsureDeviceKey: %v", err)
	}
	k := readDeviceKey(t, dir)
	if k.Version != 1 {
		t.Fatalf("version = %d, want 1", k.Version)
	}
	pub, err := base64.RawStdEncoding.DecodeString(k.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		t.Fatalf("publicKey invalid: len=%d err=%v", len(pub), err)
	}
	priv, err := base64.RawStdEncoding.DecodeString(k.PrivateKey)
	if err != nil || len(priv) != ed25519.PrivateKeySize {
		t.Fatalf("privateKey invalid: len=%d err=%v", len(priv), err)
	}
	got := ed25519.PrivateKey(priv).Public().(ed25519.PublicKey)
	if string(got) != string(pub) {
		t.Fatal("public key does not match private key")
	}
	if k.Registrations == nil {
		t.Fatal("registrations must be an empty object, not null")
	}
}

func TestEnsureDeviceKey_KeepsExisting(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{Root: dir}
	if err := m.EnsureDeviceKey(dir); err != nil {
		t.Fatal(err)
	}
	first := readDeviceKey(t, dir)
	if err := m.EnsureDeviceKey(dir); err != nil {
		t.Fatal(err)
	}
	if readDeviceKey(t, dir).PublicKey != first.PublicKey {
		t.Fatal("EnsureDeviceKey replaced an existing key")
	}
}

func TestEnsureDeviceKey_EachProfileUnique(t *testing.T) {
	root := t.TempDir()
	m := &Manager{Root: root}
	a := filepath.Join(root, "profiles", "a")
	b := filepath.Join(root, "profiles", "b")
	for _, d := range []string{a, b} {
		if err := m.EnsureDeviceKey(d); err != nil {
			t.Fatal(err)
		}
	}
	if readDeviceKey(t, a).PublicKey == readDeviceKey(t, b).PublicKey {
		t.Fatal("two profiles share one device key")
	}
}

func TestAdoptLiveDeviceKey_CopiesLiveKey(t *testing.T) {
	root := t.TempDir()
	live := filepath.Join(root, "live")
	acc := filepath.Join(root, "profiles", "a")
	m := &Manager{Root: root, OriginalDir: live}
	if err := m.EnsureDeviceKey(live); err != nil {
		t.Fatal(err)
	}
	if err := m.AdoptLiveDeviceKey(acc); err != nil {
		t.Fatal(err)
	}
	same, err := EqualDeviceKey(live, acc)
	if err != nil {
		t.Fatal(err)
	}
	if !same {
		t.Fatal("adopted key differs from the live key")
	}
	// Adopting never touches the live key.
	if readDeviceKey(t, live).PublicKey == "" {
		t.Fatal("live key was emptied")
	}
}

func TestAdoptLiveDeviceKey_KeepsProfileOwnKey(t *testing.T) {
	root := t.TempDir()
	live := filepath.Join(root, "live")
	acc := filepath.Join(root, "profiles", "a")
	m := &Manager{Root: root, OriginalDir: live}
	if err := m.EnsureDeviceKey(acc); err != nil {
		t.Fatal(err)
	}
	own := readDeviceKey(t, acc).PublicKey
	if err := m.AdoptLiveDeviceKey(acc); err != nil {
		t.Fatal(err)
	}
	if readDeviceKey(t, acc).PublicKey != own {
		t.Fatal("adopt replaced a profile's own key")
	}
}

func TestAdoptLiveDeviceKey_NoLiveKeyIsNoop(t *testing.T) {
	root := t.TempDir()
	m := &Manager{Root: root, OriginalDir: filepath.Join(root, "live")}
	acc := filepath.Join(root, "profiles", "a")
	if err := m.AdoptLiveDeviceKey(acc); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(acc, deviceKeyName)); !os.IsNotExist(err) {
		t.Fatal("adopt generated a key instead of doing nothing")
	}
}
