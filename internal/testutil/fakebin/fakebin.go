// Package fakebin compiles the fake Freebuff CLI once per test binary and
// makes it available through FREEBUFF_BIN, as required by the exec plans:
// "di-build sekali di TestMain, lalu FREEBUFF_BIN diarahkan ke hasilnya".
package fakebin

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

// importPath is the command that produces the fake binary.
const importPath = "github.com/mahdyarief/freebuff-auth-go/internal/testutil/fakefreebuff/cmd/fakefreebuff"

var (
	once sync.Once
	path string
	err  error
)

// Build returns the path to the fake Freebuff binary, compiling it on first use
// and reusing it for the rest of the test binary's lifetime.
func Build(t *testing.T) string {
	t.Helper()
	once.Do(func() { path, err = compile() })
	if err != nil {
		t.Fatalf("building fake freebuff: %v", err)
	}
	return path
}

// Install builds the fake binary and points FREEBUFF_BIN at it for this test.
// The environment change is reverted when the test finishes.
func Install(t *testing.T) string {
	t.Helper()
	bin := Build(t)
	t.Setenv("FREEBUFF_BIN", bin)
	return bin
}

func compile() (string, error) {
	dir, err := os.MkdirTemp("", "fakefreebuff-bin-*")
	if err != nil {
		return "", err
	}
	name := "fakefreebuff"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	out := filepath.Join(dir, name)

	cmd := exec.Command("go", "build", "-o", out, importPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("go build %s: %w: %s", importPath, err, stderr.String())
	}
	if _, err := os.Stat(out); err != nil {
		return "", fmt.Errorf("fake binary missing at %s: %w", out, err)
	}
	return out, nil
}
