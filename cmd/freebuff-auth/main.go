package main

import (
	"os"

	"github.com/mahdyarief/freebuff-auth-go/internal/cli"
)

func main() {
	// EntryArgs handles the hidden --as-freebuff-switch used by the npm launcher.
	args := cli.EntryArgs(os.Args[1:])
	if cli.MonitorAlias(os.Args[0]) {
		args = cli.MonitorArgs(os.Args[0], os.Args[1:])
	}
	if err := cli.Run(args); err != nil {
		cli.PrintError(err, args)
		os.Exit(cli.ExitCodeFor(err))
	}
}
