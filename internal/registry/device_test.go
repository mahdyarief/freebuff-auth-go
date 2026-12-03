package registry

import (
	"crypto/ed25519"
	"crypto/x509"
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
	pub, err := base64.RawURLEncoding.DecodeString(k.PublicKey)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		t.Fatalf("publicKey invalid: len=%d err=%v", len(pub), err)
	}
	der, err := base64.RawURLEncoding.DecodeString(k.PrivateKey)
	if err != nil || len(der) != 48 {
		t.Fatalf("privateKey invalid: len=%d err=%v", len(der), err)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	priv, ok := parsed.(ed25519.PrivateKey)
	if err != nil || !ok {
		t.Fatalf("privateKey is not PKCS#8 Ed25519: %v", err)
	}
	got := priv.Public().(ed25519.PublicKey)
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

// Two `run` processes that start together on a keyless profile must end up
// sharing one device, not race a last-writer-wins rename over each other.
func TestEnsureDeviceKey_ConcurrentCallsKeepOneKey(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{Root: dir}
	const n = 8
	errs := make(chan error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func() {
			<-start
			errs <- m.EnsureDeviceKey(dir)
		}()
	}
	close(start)
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("EnsureDeviceKey: %v", err)
		}
	}
	k := readDeviceKey(t, dir)
	if k.PublicKey == "" {
		t.Fatal("no device key survived the race")
	}
}

// A key that is already there is the winner's; a later candidate must not
// replace it.
func TestWriteDeviceKeyOnce_KeepsWinner(t *testing.T) {
	path := filepath.Join(t.TempDir(), deviceKeyName)
	if err := os.WriteFile(path, []byte("winner"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeDeviceKeyOnce(path, []byte("loser")); err != nil {
		t.Fatalf("writeDeviceKeyOnce: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "winner" {
		t.Fatalf("existing key was replaced: %q", got)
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
	if err := m.AdoptLiveDeviceKey(acc, true); err != nil {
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
	if err := m.AdoptLiveDeviceKey(acc, true); err != nil {
		t.Fatal(err)
	}
	if readDeviceKey(t, acc).PublicKey != own {
		t.Fatal("adopt replaced a profile's own key")
	}
}

// Only the live profile's own account may inherit the live device. A second
// account that also runs without -a must not end up with the same key.
func TestAdoptLiveDeviceKey_NonOriginalKeepsOwnDevice(t *testing.T) {
	root := t.TempDir()
	live := filepath.Join(root, "live")
	m := &Manager{Root: root, OriginalDir: live}
	if err := m.EnsureDeviceKey(live); err != nil {
		t.Fatal(err)
	}
	orig := filepath.Join(root, "profiles", "orig")
	other := filepath.Join(root, "profiles", "other")
	if err := m.AdoptLiveDeviceKey(orig, true); err != nil {
		t.Fatal(err)
	}
	if err := m.AdoptLiveDeviceKey(other, false); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureDeviceKey(other); err != nil {
		t.Fatal(err)
	}
	if readDeviceKey(t, orig).PublicKey == readDeviceKey(t, other).PublicKey {
		t.Fatal("a non-original account inherited the live device key")
	}
}

func TestAdoptLiveDeviceKey_NoLiveKeyIsNoop(t *testing.T) {
	root := t.TempDir()
	m := &Manager{Root: root, OriginalDir: filepath.Join(root, "live")}
	acc := filepath.Join(root, "profiles", "a")
	if err := m.AdoptLiveDeviceKey(acc, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(acc, deviceKeyName)); !os.IsNotExist(err) {
		t.Fatal("adopt generated a key instead of doing nothing")
	}
}
