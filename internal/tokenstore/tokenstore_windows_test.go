//go:build windows

package tokenstore

import (
	"errors"
	"fmt"
	"testing"

	"github.com/danieljoos/wincred"
)

// Freebuff stores each token under "freebuff-cli/<absolute credentials.json
// path>" with a forward slash, even on Windows. filepath.Join would produce a
// backslash and miss every real item.
func TestWincredTarget_MatchesFreebuffFormat(t *testing.T) {
	s := &wincredStore{}
	got := s.credTarget(`C:\Users\me\.config\manicode\credentials.json`)
	want := `freebuff-cli/C:\Users\me\.config\manicode\credentials.json`
	if got != want {
		t.Fatalf("credTarget = %q, want %q", got, want)
	}
}

// Credential Manager reports a missing item as ERROR_NOT_FOUND (1168), not
// as fs.ErrNotExist; `login` failed on every fresh profile until this was
// mapped ("wincred Delete: Element not found").
func TestNotFound_RecognisesCredentialManagerMissing(t *testing.T) {
	if !notFound(wincred.ErrElementNotFound) {
		t.Fatal("ERROR_NOT_FOUND must count as a missing item")
	}
	if !notFound(fmt.Errorf("wrapped: %w", wincred.ErrElementNotFound)) {
		t.Fatal("a wrapped ERROR_NOT_FOUND must count as missing")
	}
	if notFound(errors.New("access denied")) {
		t.Fatal("other errors are real errors")
	}
}
