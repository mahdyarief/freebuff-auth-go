package main

import (
	"fmt"
	"os"

	"github.com/mahdyarief/freebuff-auth-go/internal/cli"
)

// Run mirrors freebuff-auth but defaults to the interactive picker when no
// query is given; `--no-activate` picks an account and runs it without
// switching the active one.
func Run(args []string) error {
	return cli.Run(args)
}

func main() {
	if err := Run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		os.Exit(cli.ExitCodeFor(err))
	}
}
