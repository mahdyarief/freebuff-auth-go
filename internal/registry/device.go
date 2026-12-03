package registry

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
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
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return fmt.Errorf("encoding device key: %w", err)
	}
	key := deviceKey{
		Version: 1,
		// Freebuff's own format: raw 32-byte public key and the 48-byte PKCS#8
		// DER private key, both unpadded base64url. Any other shape is silently
		// discarded and replaced by Freebuff on first run.
		PublicKey:     base64.RawURLEncoding.EncodeToString(pub),
		PrivateKey:    base64.RawURLEncoding.EncodeToString(der),
		Registrations: map[string]json.RawMessage{},
	}
	data, err := json.Marshal(key)
	if err != nil {
		return err
	}
	return writeDeviceKeyOnce(filepath.Join(dir, deviceKeyName), data)
}

// writeDeviceKeyOnce creates path only when nothing is there yet. Two runs that
// start together each generate a candidate; whichever creates the file first
// wins, and the loser keeps that key instead of replacing it.
func writeDeviceKeyOnce(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		// A half-written identity would be read as a key on the next run.
		_ = os.Remove(path)
		return werr
	}
	return nil
}

// AdoptLiveDeviceKey copies the live profile's device identity into a managed
// profile that has none, but only for the account the live profile belongs to
// (original). Every other account keeps its own generated device, so two
// accounts never present one device id. The live key is left untouched.
func (m *Manager) AdoptLiveDeviceKey(dir string, original bool) error {
	if !original || dir == m.OriginalDir || hasDeviceKey(dir) {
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
	return writeDeviceKeyOnce(filepath.Join(dir, deviceKeyName), data)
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
