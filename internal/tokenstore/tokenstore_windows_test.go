//go:build windows

package tokenstore

import "testing"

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
