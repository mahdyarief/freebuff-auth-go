package registry

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// deviceKeyName is Freebuff's per-device identity file. It holds one Ed25519
// keypair plus the per-user registrations signed with it, so it never moves
// between profiles. A profile that inherited another account's key presents
// that account's device to the server.
const deviceKeyName = "device-key.json"

type deviceKey struct {
	Version       int                        `json:"version"`
	PublicKey     string                     `json:"publicKey"`
	PrivateKey    string                     `json:"privateKey"`
	Registrations map[string]json.RawMessage `json:"registrations"`
}

// hasDeviceKey reports whether dir already holds a device identity.
func hasDeviceKey(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, deviceKeyName))
	return err == nil
}

// EnsureDeviceKey gives dir its own device identity, generating a fresh
// Ed25519 keypair when the file is missing. An existing key is kept. Callers
// use this on run profiles so `run -a` never presents a device shared with
// another account.
func (m *Manager) EnsureDeviceKey(dir string) error {
	if hasDeviceKey(dir) {
		return nil
	}
	if err := privateDir(dir); err != nil {
		return err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("generating device key: %w", err)
	}
	key := deviceKey{
		Version:   1,
		PublicKey: base64.RawStdEncoding.EncodeToString(pub),
		// Ed25519 private key = seed || public key; Freebuff stores all 64
		// bytes and strips the base64 padding.
		PrivateKey:    base64.RawStdEncoding.EncodeToString(priv),
		Registrations: map[string]json.RawMessage{},
	}
	data, err := json.Marshal(key)
	if err != nil {
		return err
	}
	return writeSecureFile(filepath.Join(dir, deviceKeyName), data)
}

// AdoptLiveDeviceKey copies the live profile's device identity into a managed
// profile that has none. It is for the active account only: that account is
// the one the live device belongs to, so keeping its key avoids re-registering
// a new device on every switch. The live key is left untouched; we never
// generate a key that would overwrite it.
func (m *Manager) AdoptLiveDeviceKey(dir string) error {
	if dir == m.OriginalDir || hasDeviceKey(dir) {
		return nil
	}
	src := filepath.Join(m.OriginalDir, deviceKeyName)
	data, err := os.ReadFile(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := privateDir(dir); err != nil {
		return err
	}
	return writeSecureFile(filepath.Join(dir, deviceKeyName), data)
}

// EqualDeviceKey reports whether two profile folders hold the same device
// identity file (byte-for-byte, not just the key).
func EqualDeviceKey(a, b string) (bool, error) {
	da, err := os.ReadFile(filepath.Join(a, deviceKeyName))
	if err != nil {
		return false, err
	}
	db, err := os.ReadFile(filepath.Join(b, deviceKeyName))
	if err != nil {
		return false, err
	}
	return bytes.Equal(da, db), nil
}
