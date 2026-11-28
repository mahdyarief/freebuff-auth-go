// Command fakeapi serves the fake balance endpoint for manual demos inside the
// sandbox. It prints its base URL, then serves until killed.
//
//	fakeapi -balance u1=42 -balance u2=0      # user id = balance
//	export FREEBUFF_AUTH_API_URL=<printed url>
//
// Tokens follow the fake Freebuff convention: "fake-token-<user id>".
package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/testutil/fakeapi"
)

type balances []string

func (b *balances) String() string     { return strings.Join(*b, ",") }
func (b *balances) Set(v string) error { *b = append(*b, v); return nil }

func main() {
	var bs balances
	flag.Var(&bs, "balance", "user-id=freebucks (repeatable)")
	urlFile := flag.String("url-file", "", "also write the base URL to this file")
	flag.Parse()

	srv := fakeapi.New()
	for _, b := range bs {
		id, v, ok := strings.Cut(b, "=")
		n, err := strconv.ParseFloat(v, 64)
		if !ok || err != nil {
			fmt.Fprintf(os.Stderr, "fakeapi: bad -balance %q (want user-id=number)\n", b)
			os.Exit(2)
		}
		srv.SetBalance("fake-token-"+id, n)
	}
	fmt.Println(srv.URL())
	if *urlFile != "" {
		if err := os.WriteFile(*urlFile, []byte(srv.URL()), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	select {}
}
