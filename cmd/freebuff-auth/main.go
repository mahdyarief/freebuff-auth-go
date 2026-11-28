package main

import (
	"os"

	"github.com/mahdyarief/freebuff-auth-go/internal/cli"
)

func main() {
	args := os.Args[1:]
	if err := cli.Run(args); err != nil {
		cli.PrintError(err, args)
		os.Exit(cli.ExitCodeFor(err))
	}
}
