//go:build windows

package tokenstore

import (
	"errors"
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

// credTarget is the Credential Manager target Freebuff itself uses:
// "freebuff-cli/<absolute credentials.json path>". The separator is a literal
// "/" on every OS; filepath.Join would turn it into "\" on Windows and miss
// every real item.
func (s *wincredStore) credTarget(credPath string) string {
	absPath, err := filepath.Abs(credPath)
	if err != nil {
		absPath = credPath
	}
	return credService + "/" + absPath
}

func (s *wincredStore) Get(credPath string) (string, bool, error) {
	target := s.credTarget(credPath)
	cred, err := wincred.GetGenericCredential(target)
	if err != nil {
		if notFound(err) {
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
		if notFound(err) {
			return nil
		}
		return fmt.Errorf("wincred Delete: %w", err)
	}
	if cred == nil {
		return nil
	}
	if err := cred.Delete(); err != nil && !notFound(err) {
		return fmt.Errorf("wincred Delete: %w", err)
	}
	return nil
}

// notFound reports a missing credential item. Credential Manager answers
// "Element not found" (ERROR_NOT_FOUND, 1168), which os.IsNotExist does not
// recognise.
func notFound(err error) bool {
	return errors.Is(err, wincred.ErrElementNotFound) || os.IsNotExist(err)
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
