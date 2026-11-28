package main

import (
	"os"

	"github.com/mahdyarief/freebuff-auth-go/internal/cli"
)

// freebuff-switch is the account picker: `freebuff-switch [<query>] [--run]
// [--no-activate]` is `freebuff-auth switch ...`. Without a query it shows the
// interactive picker; `--no-activate` runs the chosen account without changing
// the active one.
func main() {
	args := cli.SwitchArgs(os.Args[1:])
	if err := cli.Run(args); err != nil {
		cli.PrintError(err, args)
		os.Exit(cli.ExitCodeFor(err))
	}
}
