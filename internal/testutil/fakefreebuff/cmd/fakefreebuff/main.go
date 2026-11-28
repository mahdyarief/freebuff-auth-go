// Command fakefreebuff is the executable form of the fake Freebuff CLI.
// Tests point FREEBUFF_BIN at the binary built from this package.
package main

import (
	"os"

	"github.com/mahdyarief/freebuff-auth-go/internal/testutil/fakefreebuff"
)

func main() {
	os.Exit(fakefreebuff.Main(os.Args[1:], fakefreebuff.ConfigFromEnv(), os.Stdout, os.Stderr))
}
