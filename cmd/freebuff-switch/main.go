package main

import (
	"fmt"
	"os"

	"github.com/mahdyarief/freebuff-auth-go/internal/cli"
)

// Run runs the freebuff-switch CLI. It mirrors freebuff-auth but delegates
// interactive selection to the picker when no query is given and supports
// --no-activate to pick without switching state.
func Run(args []string) error {
	return cli.Run(args)
}

func main() {
	if err := Run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		if cli.IsUsageOrNoAccountsError(err) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

// IsUsageOrNoAccountsError returns true for usage and "no accounts" errors.
func IsUsageOrNoAccountsError(err error) bool {
	msg := err.Error()
	return cli.IsUsageError(msg) || cli.IsNoAccountsError(msg)
}
