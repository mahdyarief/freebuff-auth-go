//go:build linux || darwin

package gateway

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// LocalIdentity signs local diagnostic data only. No account or network binding.
type LocalIdentity struct{ private ed25519.PrivateKey }

const localSigningContext = "freebuff-auth-go/local-diagnostic/v1"

func (id *LocalIdentity) PublicKey() ed25519.PublicKey {
	return id.private.Public().(ed25519.PublicKey)
}
func (id *LocalIdentity) Sign(message []byte) ([]byte, error) {
	return id.private.Sign(nil, message, &ed25519.Options{Context: localSigningContext})
}
func VerifyLocalSignature(pub ed25519.PublicKey, message, signature []byte) bool {
	return len(pub) == ed25519.PublicKeySize && ed25519.VerifyWithOptions(pub, message, signature, &ed25519.Options{Context: localSigningContext}) == nil
}

func localOwner(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}

// OpenLocalIdentity uses a trusted private directory. A hard link publishes
// a fully written seed without replacing another concurrent creator's key.
func OpenLocalIdentity(dir string) (*LocalIdentity, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() || fi.Mode().Perm()&0077 != 0 || !localOwner(fi) {
		return nil, errors.New("unsafe local identity directory")
	}
	path := filepath.Join(dir, "gateway-local.ed25519")
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		if err := publishLocalSeed(dir, path); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm() != 0600 || !localOwner(fi) || fi.Size() != ed25519.SeedSize {
		return nil, errors.New("unsafe or invalid local identity seed")
	}
	seed := make([]byte, ed25519.SeedSize)
	defer clear(seed)
	if _, err := io.ReadFull(f, seed); err != nil {
		return nil, err
	}
	return &LocalIdentity{private: ed25519.NewKeyFromSeed(seed)}, nil
}

func publishLocalSeed(dir, path string) error {
	seed := make([]byte, ed25519.SeedSize)
	defer clear(seed)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".local-seed-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(seed); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	err = os.Link(f.Name(), path)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}
