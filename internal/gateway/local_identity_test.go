//go:build linux || darwin

package gateway

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestLocalIdentitySigning(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	id, err := OpenLocalIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("offline diagnostic")
	sig, err := id.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := OpenLocalIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	pub := again.PublicKey()
	if !VerifyLocalSignature(pub, msg, sig) {
		t.Fatal("signature failed after reopen")
	}
	other, err := OpenLocalIdentity(filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	if VerifyLocalSignature(other.PublicKey(), msg, sig) || VerifyLocalSignature(pub, []byte("changed"), sig) || VerifyLocalSignature(nil, msg, sig) || VerifyLocalSignature(pub, msg, sig[:20]) || ed25519.Verify(pub, msg, sig) {
		t.Fatal("invalid signature or wrong context accepted")
	}
	sig[0] ^= 1
	if VerifyLocalSignature(pub, msg, sig) {
		t.Fatal("tamper accepted")
	}
}
func TestLocalIdentitySafety(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys")
	if _, err := OpenLocalIdentity(dir); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "gateway-local.ed25519")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	refuse := func() {
		t.Helper()
		if _, err := OpenLocalIdentity(dir); err == nil {
			t.Fatal("unsafe key accepted")
		}
	}
	check(os.Chmod(dir, 0755))
	refuse()
	check(os.Chmod(dir, 0700))
	check(os.Chmod(p, 0644))
	refuse()
	check(os.Chmod(p, 0600))
	check(os.Rename(p, p+".old"))
	check(os.Symlink(p+".old", p))
	refuse()
	check(os.Remove(p))
	check(os.WriteFile(p, []byte("bad"), 0600))
	refuse()
	b, err := os.ReadFile(p)
	check(err)
	if string(b) != "bad" {
		t.Fatal("invalid seed was replaced")
	}
}
func TestLocalIdentityConcurrent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "keys")
	var wg sync.WaitGroup
	pubs := make([]ed25519.PublicKey, 12)
	for i := range pubs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, err := OpenLocalIdentity(dir)
			if err != nil {
				t.Error(err)
				return
			}
			pubs[i] = id.PublicKey()
		}()
	}
	wg.Wait()
	for _, p := range pubs {
		if !bytes.Equal(p, pubs[0]) {
			t.Fatal("different keys")
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatal("temporary files left")
	}
}
