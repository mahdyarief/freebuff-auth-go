package main

import (
	"fmt"
	"os"

	"github.com/mahdyarief/freebuff-auth-go/internal/cli"
)

func main() {
	if err := cli.Run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "[ERROR] %v\n", err)
		os.Exit(cli.ExitCodeFor(err))
	}
}
