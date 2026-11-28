//go:build windows

package tokenstore

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/danieljoos/wincred"
)

const credService = "freebuff-cli"

// wincredStore implements Store using Windows Credential Manager.
type wincredStore struct{}

func newWincred() (*wincredStore, error) {
	return &wincredStore{}, nil
}

func (s *wincredStore) credTarget(credPath string) string {
	absPath, err := filepath.Abs(credPath)
	if err != nil {
		return filepath.Join(credService, credPath)
	}
	return filepath.Join(credService, absPath)
}

func (s *wincredStore) Get(credPath string) (string, bool, error) {
	target := s.credTarget(credPath)
	cred, err := wincred.GetGenericCredential(target)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("wincred GetGenericCredential: %w", err)
	}
	if cred == nil {
		return "", false, nil
	}
	return string(cred.CredentialBlob), true, nil
}

func (s *wincredStore) Set(credPath, token string) error {
	target := s.credTarget(credPath)
	cred := wincred.NewGenericCredential(target)
	cred.CredentialBlob = []byte(token)
	if err := cred.Write(); err != nil {
		return fmt.Errorf("wincred Write: %w", err)
	}
	return nil
}

func (s *wincredStore) Delete(credPath string) error {
	target := s.credTarget(credPath)
	cred, err := wincred.GetGenericCredential(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("wincred Delete: %w", err)
	}
	if cred == nil {
		return nil
	}
	return cred.Delete()
}

// Stub types for Windows build (defined in unix file on Unix)
type keychainStore struct{}

func (s *keychainStore) Get(credPath string) (string, bool, error) {
	return "", false, nil
}

func (s *keychainStore) Set(credPath, token string) error {
	return nil
}

func (s *keychainStore) Delete(credPath string) error {
	return nil
}

type secretServiceStore struct{}

func (s *secretServiceStore) Get(credPath string) (string, bool, error) {
	return "", false, nil
}

func (s *secretServiceStore) Set(credPath, token string) error {
	return nil
}

func (s *secretServiceStore) Delete(credPath string) error {
	return nil
}

func resolveStoreOS() (Store, error) {
	return newWincredStore()
}

func newWincredOS() (Store, error) { return newWincred() }

func newKeychainOS() (Store, error) {
	return nil, fmt.Errorf("keychain is only available on macOS")
}

func newSecretServiceOS() (Store, error) {
	return nil, fmt.Errorf("Secret Service is only available on Linux")
}
