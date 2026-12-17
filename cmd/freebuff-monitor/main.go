// The standalone entry point can only inspect sessions. It can be installed
// independently of the account manager used by live Freebuff processes.
package main

import (
	"os"

	"github.com/mahdyarief/freebuff-auth-go/internal/cli"
)

func main() {
	args := cli.MonitorArgs(os.Args[0], os.Args[1:])
	if err := cli.Run(args); err != nil {
		cli.PrintError(err, args)
		os.Exit(cli.ExitCodeFor(err))
	}
}
